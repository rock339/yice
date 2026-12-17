package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"yice/internal/api"
	"yice/internal/backup"
	"yice/internal/export"
	"yice/internal/store"
	"yice/internal/version"
	"yice/internal/web"
)

func newLoggedTestEnv(t *testing.T, buf *bytes.Buffer) *testEnv {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "yice.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	raw, _, err := st.EnsureSetupToken(context.Background(), time.Hour)
	if err != nil {
		t.Fatalf("setup token: %v", err)
	}
	srv := api.New(st, log.New(buf, "", 0))
	srv.AdminHandler = web.Handler()
	srv.Startup = api.StartupInfo{ListenAddr: ":0", DataDir: st.Dir, DBPath: st.Path, AdminPath: "/admin"}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() { ts.Close(); st.Close() })
	return &testEnv{t: t, st: st, ts: ts, token: raw}
}

func TestPolishValidationFailedIncludesField(t *testing.T) {
	e := newTestEnv(t)
	owner := e.setupOwner(t)

	// Common item validation: title too long.
	status, raw, _ := owner.do("POST", "/api/v1/memos", map[string]any{"title": strings.Repeat("x", 501)}, idemHeaders("polish-long-title"))
	expectStatus(t, status, 400, raw)
	body := mustJSON(t, raw)
	code, details := errCode(t, body)
	if code != "validation_failed" || details["field"] != "title" {
		t.Fatalf("long title: code=%s details=%v body=%s", code, details, raw)
	}
	if msg, _ := body["error"].(map[string]any)["message"].(string); !strings.Contains(msg, "title too long") {
		t.Fatalf("message not actionable: %q", msg)
	}

	// Type validation: invalid due_date points at the field.
	status, raw, _ = owner.do("POST", "/api/v1/todos", map[string]any{"title": "bad date", "due_date": "not-a-date"}, idemHeaders("polish-bad-date"))
	expectStatus(t, status, 400, raw)
	code, details = errCode(t, mustJSON(t, raw))
	if code != "validation_failed" || details["field"] != "due_date" {
		t.Fatalf("bad due_date: code=%s details=%v raw=%s", code, details, raw)
	}

	// Range validation: priority.
	status, raw, _ = owner.do("POST", "/api/v1/todos", map[string]any{"title": "bad priority", "priority": 9}, idemHeaders("polish-bad-priority"))
	expectStatus(t, status, 400, raw)
	code, details = errCode(t, mustJSON(t, raw))
	if code != "validation_failed" || details["field"] != "priority" {
		t.Fatalf("bad priority: code=%s details=%v raw=%s", code, details, raw)
	}

	// JSON type mismatch must identify the field and not leak Go type internals in message.
	status, raw, _ = owner.do("POST", "/api/v1/memos", map[string]any{"title": 123}, idemHeaders("polish-json-type"))
	expectStatus(t, status, 400, raw)
	code, details = errCode(t, mustJSON(t, raw))
	if code != "invalid_json" || details["field"] != "title" {
		t.Fatalf("json type mismatch: code=%s details=%v raw=%s", code, details, raw)
	}

	// Handler-level validation also exposes field.
	status, raw, _ = owner.do("POST", "/api/v1/quick-input/parse", map[string]any{"text": " ", "now": "2026-12-17T00:00:00Z"}, nil)
	expectStatus(t, status, 400, raw)
	code, details = errCode(t, mustJSON(t, raw))
	if code != "validation_failed" || details["field"] != "text" {
		t.Fatalf("quick input: code=%s details=%v raw=%s", code, details, raw)
	}
}

func TestPolishCompleteTodoAllowsChunkedEmptyBody(t *testing.T) {
	e := newTestEnv(t)
	owner := e.setupOwner(t)
	status, todo := owner.json("POST", "/api/v1/todos", map[string]any{"title": "空 body 完成"}, idemHeaders("polish-complete-empty"))
	if status != 201 {
		t.Fatalf("create todo: %d %v", status, todo)
	}
	id := todo["id"].(string)
	req, err := http.NewRequest("POST", owner.base+"/api/v1/todos/"+id+"/complete", io.NopCloser(strings.NewReader("")))
	if err != nil {
		t.Fatal(err)
	}
	req.ContentLength = -1 // force chunked transfer with unknown length
	req.Header.Set("X-CSRF-Token", owner.csrf)
	resp, err := owner.hc.Do(req)
	if err != nil {
		t.Fatalf("complete request: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	expectStatus(t, resp.StatusCode, 200, raw)
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode complete response: %v", err)
	}
	if out["status"] != "done" {
		t.Fatalf("todo not completed: %v", out)
	}
}

func TestPolishInternalErrorLogsRequestID(t *testing.T) {
	var logs bytes.Buffer
	e := newLoggedTestEnv(t, &logs)
	owner := e.setupOwner(t)

	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	badDir := filepath.Join(blocker, "backups")
	if err := e.st.SetRuntime(context.Background(), map[string]string{store.RuntimeBackupDir: badDir}); err != nil {
		t.Fatal(err)
	}
	status, raw, hdr := owner.do("POST", "/api/v1/admin/backups", nil, nil)
	expectStatus(t, status, 500, raw)
	body := mustJSON(t, raw)
	code, _ := errCode(t, body)
	if code != "backup_failed" {
		t.Fatalf("code=%s body=%s", code, raw)
	}
	errObj := body["error"].(map[string]any)
	reqID, _ := errObj["request_id"].(string)
	if reqID == "" || hdr.Get("X-Request-ID") != reqID {
		t.Fatalf("request id mismatch: body=%q header=%q", reqID, hdr.Get("X-Request-ID"))
	}
	msg, _ := errObj["message"].(string)
	if strings.Contains(msg, badDir) || strings.Contains(msg, "not a directory") {
		t.Fatalf("internal detail leaked in message: %q", msg)
	}
	if !strings.Contains(logs.String(), "request_id="+reqID) || !strings.Contains(logs.String(), "backup_failed") {
		t.Fatalf("missing request_id/internal detail in logs: %q", logs.String())
	}
}

func TestPolishVersionSourcesAgree(t *testing.T) {
	if version.Version != "0.4.0" || api.Version != version.Version ||
		backup.ProgramVersion != version.Version || export.ProgramVersion != version.Version {
		t.Fatalf("version sources disagree: version=%q api=%q backup=%q export=%q",
			version.Version, api.Version, backup.ProgramVersion, export.ProgramVersion)
	}
	if store.SchemaVersion != 2 {
		t.Fatalf("SchemaVersion=%d want 2", store.SchemaVersion)
	}
	e := newTestEnv(t)
	anon := newClient(t, e.ts.URL)
	status, health := anon.json("GET", "/healthz", nil)
	if status != 200 || health["version"] != version.Version {
		t.Fatalf("healthz: %d %v", status, health)
	}
	status, st := anon.json("GET", "/api/v1/setup/status", nil)
	if status != 200 || st["version"] != version.Version {
		t.Fatalf("setup/status: %d %v", status, st)
	}
}
