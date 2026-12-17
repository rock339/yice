package api_test

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"yice/internal/api"
	"yice/internal/auth"
	"yice/internal/store"
	"yice/internal/web"
)

type testEnv struct {
	t     *testing.T
	st    *store.Store
	ts    *httptest.Server
	token string
}

func newTestEnv(t *testing.T) *testEnv {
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
	srv := api.New(st, log.New(io.Discard, "", 0))
	srv.AdminHandler = web.Handler()
	srv.Startup = api.StartupInfo{ListenAddr: ":0", DataDir: st.Dir, DBPath: st.Path, AdminPath: "/admin"}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() { ts.Close(); st.Close() })
	return &testEnv{t: t, st: st, ts: ts, token: raw}
}

func makePNGBytes(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	img.Set(0, 0, color.RGBA{R: 0x22, G: 0x88, B: 0xee, A: 0xff})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func uploadAttachmentBytes(t *testing.T, owner *testClient, itemID, filename, declaredContentType string, data []byte) []byte {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if err := mw.WriteField("item_id", itemID); err != nil {
		t.Fatalf("write item_id: %v", err)
	}
	header := make(textproto.MIMEHeader)
	header.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, filename))
	if declaredContentType != "" {
		header.Set("Content-Type", declaredContentType)
	}
	part, err := mw.CreatePart(header)
	if err != nil {
		t.Fatalf("create part: %v", err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatalf("write file: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart: %v", err)
	}
	req, err := http.NewRequest("POST", owner.base+"/api/v1/attachments", &body)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if owner.csrf != "" {
		req.Header.Set("X-CSRF-Token", owner.csrf)
	}
	resp, err := owner.hc.Do(req)
	if err != nil {
		t.Fatalf("upload attachment: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("upload attachment: status=%d body=%s", resp.StatusCode, string(raw))
	}
	return raw
}

func postAttachmentForStatus(t *testing.T, owner *testClient, itemID, filename, declaredContentType string, data []byte) (int, []byte, http.Header) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("item_id", itemID)
	header := make(textproto.MIMEHeader)
	header.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, filename))
	if declaredContentType != "" {
		header.Set("Content-Type", declaredContentType)
	}
	part, err := mw.CreatePart(header)
	if err != nil {
		t.Fatalf("create part: %v", err)
	}
	_, _ = part.Write(data)
	_ = mw.Close()
	req, err := http.NewRequest("POST", owner.base+"/api/v1/attachments", &body)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if owner.csrf != "" {
		req.Header.Set("X-CSRF-Token", owner.csrf)
	}
	resp, err := owner.hc.Do(req)
	if err != nil {
		t.Fatalf("upload attachment: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw, resp.Header
}

func TestIdempotencyConcurrentSameKeyCreatesOnce(t *testing.T) {
	e := newTestEnv(t)
	owner := e.setupOwner(t)
	payload := []byte(`{"title":"并发幂等"}`)
	start := make(chan struct{})
	type result struct {
		status int
		body   []byte
		replay string
		err    error
	}
	results := make(chan result, 2)
	for i := 0; i < 2; i++ {
		go func() {
			<-start
			req, err := http.NewRequest("POST", e.ts.URL+"/api/v1/memos", bytes.NewReader(payload))
			if err != nil {
				results <- result{err: err}
				return
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Idempotency-Key", "race-key-1")
			req.Header.Set("X-CSRF-Token", owner.csrf)
			resp, err := owner.hc.Do(req)
			if err != nil {
				results <- result{err: err}
				return
			}
			defer resp.Body.Close()
			raw, _ := io.ReadAll(resp.Body)
			results <- result{status: resp.StatusCode, body: raw, replay: resp.Header.Get("X-Idempotency-Replayed")}
		}()
	}
	close(start)
	var firstID string
	replayed := 0
	for i := 0; i < 2; i++ {
		res := <-results
		if res.err != nil {
			t.Fatalf("concurrent request failed: %v", res.err)
		}
		if res.status != 201 {
			t.Fatalf("concurrent request status=%d body=%s", res.status, string(res.body))
		}
		var m map[string]any
		if err := json.Unmarshal(res.body, &m); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		id, _ := m["id"].(string)
		if id == "" {
			t.Fatalf("missing id in response: %s", string(res.body))
		}
		if firstID == "" {
			firstID = id
		} else if id != firstID {
			t.Fatalf("concurrent responses have different ids: %s vs %s", firstID, id)
		}
		if res.replay == "true" {
			replayed++
		}
	}
	if replayed != 1 {
		t.Fatalf("want exactly one replayed response, got %d", replayed)
	}
	var count int
	if err := e.st.DB.QueryRow(`SELECT COUNT(*) FROM yice_items WHERE type='memo' AND deleted_at IS NULL`).Scan(&count); err != nil {
		t.Fatalf("count memos: %v", err)
	}
	if count != 1 {
		t.Fatalf("concurrent same-key requests created %d memos, want 1", count)
	}
}

func TestAttachmentContentDetectionAndHeaders(t *testing.T) {
	e := newTestEnv(t)
	owner := e.setupOwner(t)
	status, item := owner.json("POST", "/api/v1/memos", map[string]any{"title": "附件测试"}, map[string]string{"Idempotency-Key": "att-item-1"})
	if status != 201 {
		t.Fatalf("create memo: %d %v", status, item)
	}
	itemID := item["id"].(string)

	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"><script>alert(2)</script></svg>`)
	html := []byte(`<!doctype html><html><body><script>alert(1)</script></body></html>`)

	cases := []struct {
		name        string
		filename    string
		contentType string
		data        []byte
	}{
		{"svg-declared", "evil.svg", "image/svg+xml", svg},
		{"svg-spoofed-png", "evil.png", "image/png", svg},
		{"html-spoofed-png", "fake.png", "image/png", html},
		{"html-with-png-magic", "fake.png", "image/png", append([]byte("\x89PNG\r\n\x1a\n"), html...)},
	}
	for _, tc := range cases {
		status, raw, _ := postAttachmentForStatus(t, owner, itemID, tc.filename, tc.contentType, tc.data)
		if status != 400 {
			t.Fatalf("%s: want 400, got %d body=%s", tc.name, status, string(raw))
		}
	}

	pngData := makePNGBytes(t, 3, 2)
	// 声明类型故意写错，服务端必须存检测出的 image/png。
	status, raw, _ := postAttachmentForStatus(t, owner, itemID, "real.png", "image/jpeg", pngData)
	if status != 201 {
		t.Fatalf("normal png upload: status=%d body=%s", status, string(raw))
	}
	var att map[string]any
	if err := json.Unmarshal(raw, &att); err != nil {
		t.Fatalf("decode attachment: %v", err)
	}
	if att["mime"] != "image/png" {
		t.Fatalf("stored mime should be detected image/png, got %v", att["mime"])
	}
	if att["width"].(float64) != 3 || att["height"].(float64) != 2 {
		t.Fatalf("stored dimensions: %v x %v", att["width"], att["height"])
	}
	attID := att["id"].(string)
	status, fileBytes, hdr := owner.do("GET", "/api/v1/attachments/"+attID+"/file", nil, nil)
	if status != 200 {
		t.Fatalf("download attachment: %d %s", status, string(fileBytes))
	}
	if hdr.Get("Content-Type") != "image/png" {
		t.Fatalf("download content-type: %q", hdr.Get("Content-Type"))
	}
	if !strings.Contains(hdr.Get("Content-Disposition"), "attachment") {
		t.Fatalf("download content-disposition: %q", hdr.Get("Content-Disposition"))
	}
	if hdr.Get("Content-Security-Policy") != "default-src 'none'; sandbox" {
		t.Fatalf("download CSP: %q", hdr.Get("Content-Security-Policy"))
	}
	if hdr.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("download nosniff: %q", hdr.Get("X-Content-Type-Options"))
	}
	if !bytes.Equal(fileBytes, pngData) {
		t.Fatalf("downloaded bytes differ from uploaded png")
	}
}

type testClient struct {
	t    *testing.T
	base string
	hc   *http.Client
	csrf string
}

func newClient(t *testing.T, base string) *testClient {
	jar, _ := cookiejar.New(nil)
	return &testClient{t: t, base: base, hc: &http.Client{Jar: jar, Timeout: 10 * time.Second}}
}

func (c *testClient) do(method, path string, body any, headers map[string]string) (int, []byte, http.Header) {
	c.t.Helper()
	var rdr io.Reader
	if body != nil {
		switch b := body.(type) {
		case string:
			rdr = strings.NewReader(b)
		case []byte:
			rdr = bytes.NewReader(b)
		default:
			bb, err := json.Marshal(body)
			if err != nil {
				c.t.Fatalf("marshal: %v", err)
			}
			rdr = bytes.NewReader(bb)
		}
	}
	req, err := http.NewRequest(method, c.base+path, rdr)
	if err != nil {
		c.t.Fatalf("new request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	unsafe := !(method == "GET" || method == "HEAD" || method == "OPTIONS")
	if unsafe && c.csrf != "" {
		req.Header.Set("X-CSRF-Token", c.csrf)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		c.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw, resp.Header
}

func (c *testClient) json(method, path string, body any, headers ...map[string]string) (int, map[string]any) {
	c.t.Helper()
	var hdr map[string]string
	if len(headers) > 0 {
		hdr = headers[0]
	}
	status, raw, _ := c.do(method, path, body, hdr)
	var m map[string]any
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &m); err != nil {
			c.t.Fatalf("%s %s: non-JSON response (status %d): %s", method, path, status, string(raw))
		}
	}
	return status, m
}

func (e *testEnv) setupOwner(t *testing.T) *testClient {
	t.Helper()
	c := newClient(t, e.ts.URL)
	status, body := c.json("POST", "/api/v1/setup", map[string]any{
		"token": e.token, "username": "owner", "email": "owner@example.com", "password": "password12345",
	})
	if status != 201 {
		t.Fatalf("setup: %d %v", status, body)
	}
	c.csrf, _ = body["csrf_token"].(string)
	if c.csrf == "" {
		t.Fatal("missing csrf_token from setup")
	}
	return c
}

func expectStatus(t *testing.T, got, want int, raw []byte) {
	t.Helper()
	if got != want {
		t.Fatalf("status=%d want=%d body=%s", got, want, string(raw))
	}
}

func errCode(t *testing.T, body map[string]any) (string, map[string]any) {
	t.Helper()
	e, ok := body["error"].(map[string]any)
	if !ok {
		t.Fatalf("missing error envelope: %v", body)
	}
	if e["request_id"] == nil || e["request_id"] == "" {
		t.Fatalf("missing request_id: %v", e)
	}
	code, _ := e["code"].(string)
	details, _ := e["details"].(map[string]any)
	return code, details
}

func idemHeaders(key string) map[string]string {
	return map[string]string{"Idempotency-Key": key}
}

func TestSetupAuthSessionsTokensAndCSRF(t *testing.T) {
	e := newTestEnv(t)
	anon := newClient(t, e.ts.URL)
	status, st := anon.json("GET", "/api/v1/setup/status", nil)
	if status != 200 || st["setup_required"] != true || st["initialized"] != false {
		t.Fatalf("setup status: %d %v", status, st)
	}
	// All API endpoints except setup/status and setup require initialization.
	status, body := anon.json("GET", "/api/v1/todos", nil)
	if status != 403 {
		t.Fatalf("pre-setup status=%d %v", status, body)
	}
	if code, _ := errCode(t, body); code != "setup_required" {
		t.Fatalf("pre-setup code=%s", code)
	}
	// Bad token.
	status, raw, _ := anon.do("POST", "/api/v1/setup", map[string]any{"token": "bad", "username": "owner", "password": "password12345"}, nil)
	expectStatus(t, status, 400, raw)
	// Valid setup.
	owner := e.setupOwner(t)
	status, st = anon.json("GET", "/api/v1/setup/status", nil)
	if status != 200 || st["initialized"] != true || st["setup_required"] != false {
		t.Fatalf("post-setup status: %v", st)
	}
	status, raw, _ = anon.do("POST", "/api/v1/setup", map[string]any{"token": "any", "username": "x", "password": "password12345"}, nil)
	expectStatus(t, status, 409, raw)
	status, me := owner.json("GET", "/api/v1/auth/me", nil)
	if status != 200 || me["csrf_token"] == "" || me["user"].(map[string]any)["username"] != "owner" {
		t.Fatalf("me: %d %v", status, me)
	}
	// Cookie CSRF: missing token rejected.
	status, raw, _ = owner.do("POST", "/api/v1/todos", map[string]any{"title": "x"}, map[string]string{
		"Idempotency-Key": "k1", "X-CSRF-Token": "wrong",
	})
	expectStatus(t, status, 403, raw)
	if code, _ := errCode(t, mustJSON(t, raw)); code != "csrf_failed" {
		t.Fatalf("csrf code=%s", code)
	}
	// Idempotency-Key required.
	status, raw, _ = owner.do("POST", "/api/v1/todos", map[string]any{"title": "x"}, nil)
	expectStatus(t, status, 400, raw)
	if code, _ := errCode(t, mustJSON(t, raw)); code != "idempotency_key_required" {
		t.Fatalf("idem code=%s", code)
	}
	// Create with idempotency + replay + conflict.
	status, first := owner.json("POST", "/api/v1/todos", map[string]any{"title": "幂等"}, idemHeaders("k1"))
	if status != 201 {
		t.Fatalf("create todo: %d %v", status, first)
	}
	status, raw, hdr := owner.do("POST", "/api/v1/todos", map[string]any{"title": "幂等"}, idemHeaders("k1"))
	expectStatus(t, status, 201, raw)
	if hdr.Get("X-Idempotency-Replayed") != "true" {
		t.Fatalf("replay header missing: %v", hdr)
	}
	var replayed map[string]any
	_ = json.Unmarshal(raw, &replayed)
	if replayed["id"] != first["id"] {
		t.Fatalf("replay mismatch: %v vs %v", replayed["id"], first["id"])
	}
	status, raw, _ = owner.do("POST", "/api/v1/todos", map[string]any{"title": "不同"}, idemHeaders("k1"))
	expectStatus(t, status, 409, raw)
	if code, _ := errCode(t, mustJSON(t, raw)); code != "idempotency_conflict" {
		t.Fatalf("idem conflict code=%s", code)
	}

	// Native login returns bearer token (no CSRF needed for mutations).
	native := newClient(t, e.ts.URL)
	status, loginBody := native.json("POST", "/api/v1/auth/login", map[string]any{
		"login": "owner", "password": "password12345", "client_kind": "ios", "device_name": "iPhone",
	})
	if status != 200 {
		t.Fatalf("native login: %d %v", status, loginBody)
	}
	nativeToken, _ := loginBody["token"].(string)
	if !strings.HasPrefix(nativeToken, "") || nativeToken == "" {
		t.Fatalf("missing native token: %v", loginBody)
	}
	authHeaders := map[string]string{"Authorization": "Bearer " + nativeToken}
	status, me = native.json("GET", "/api/v1/auth/me", nil, authHeaders)
	if status != 200 || me["auth"].(map[string]any)["type"] != "session" {
		t.Fatalf("native me: %d %v", status, me)
	}
	status, created := native.json("POST", "/api/v1/memos", map[string]any{"title": "原生创建"}, merge(authHeaders, idemHeaders("native-k1")))
	if status != 201 {
		t.Fatalf("native create: %d %v", status, created)
	}
	// Wrong login -> invalid_credentials envelope.
	status, raw, _ = anon.do("POST", "/api/v1/auth/login", map[string]any{"login": "owner", "password": "wrong"}, nil)
	expectStatus(t, status, 401, raw)
	if code, _ := errCode(t, mustJSON(t, raw)); code != "invalid_credentials" {
		t.Fatalf("login error code=%s", code)
	}
	// Sessions: list, revoke native, revoked session returns session_revoked.
	status, sessBody := owner.json("GET", "/api/v1/me/sessions", nil)
	if status != 200 || len(sessBody["sessions"].([]any)) != 2 {
		t.Fatalf("sessions: %d %v", status, sessBody)
	}
	var nativeSessID string
	for _, s := range sessBody["sessions"].([]any) {
		sm := s.(map[string]any)
		if sm["client_kind"] == "ios" {
			nativeSessID, _ = sm["id"].(string)
		}
		if sm["csrf_token"] != nil {
			t.Fatal("session list must not expose csrf_token of other sessions")
		}
	}
	if nativeSessID == "" {
		t.Fatalf("native session missing: %v", sessBody)
	}
	if status, _ := owner.json("DELETE", "/api/v1/me/sessions/"+nativeSessID, nil); status != 200 {
		t.Fatalf("revoke native: %d", status)
	}
	status, raw, _ = native.do("GET", "/api/v1/auth/me", nil, authHeaders)
	expectStatus(t, status, 401, raw)
	if code, _ := errCode(t, mustJSON(t, raw)); code != "session_revoked" {
		t.Fatalf("revoked code=%s", code)
	}
	// API tokens: read scope cannot write; tokens cannot access sessions/admin/security.
	status, tokBody := owner.json("POST", "/api/v1/me/tokens", map[string]any{"name": "ro", "scopes": "read", "expires_in_days": 30})
	if status != 201 {
		t.Fatalf("create token: %d %v", status, tokBody)
	}
	secret := tokBody["secret"].(string)
	if !strings.HasPrefix(secret, "yice_pat_") {
		t.Fatalf("token secret prefix: %s", secret)
	}
	tokID := tokBody["token"].(map[string]any)["id"].(string)
	tokenClient := newClient(t, e.ts.URL)
	tokHeaders := map[string]string{"Authorization": "Bearer " + secret}
	status, me = tokenClient.json("GET", "/api/v1/auth/me", nil, tokHeaders)
	if status != 200 || me["auth"].(map[string]any)["type"] != "token" || me["auth"].(map[string]any)["scopes"] != "read" {
		t.Fatalf("token me: %d %v", status, me)
	}
	if status, _ := tokenClient.json("GET", "/api/v1/todos", nil, tokHeaders); status != 200 {
		t.Fatalf("read token GET todos: %d", status)
	}
	status, raw, _ = tokenClient.do("POST", "/api/v1/todos", map[string]any{"title": "x"}, merge(tokHeaders, idemHeaders("ro-1")))
	expectStatus(t, status, 403, raw)
	if code, _ := errCode(t, mustJSON(t, raw)); code != "forbidden" {
		t.Fatalf("read-only code=%s", code)
	}
	for _, path := range []string{"/api/v1/me/sessions", "/api/v1/me/tokens", "/api/v1/admin/users", "/api/v1/admin/overview"} {
		status, raw, _ = tokenClient.do("GET", path, nil, tokHeaders)
		expectStatus(t, status, 403, raw)
	}
	status, raw, _ = tokenClient.do("POST", "/api/v1/auth/password", map[string]any{"current_password": "password12345", "new_password": "newpassword123"}, tokHeaders)
	expectStatus(t, status, 403, raw)
	// Write token works.
	status, tokW := owner.json("POST", "/api/v1/me/tokens", map[string]any{"name": "rw", "scopes": "write", "expires_in_days": 30})
	if status != 201 {
		t.Fatalf("create write token: %d %v", status, tokW)
	}
	wSecret := tokW["secret"].(string)
	wHeaders := map[string]string{"Authorization": "Bearer " + wSecret}
	status, _ = tokenClient.json("POST", "/api/v1/memos", map[string]any{"title": "token写入"}, merge(wHeaders, idemHeaders("rw-1")))
	if status != 201 {
		t.Fatalf("write token create: %d", status)
	}
	// Password change: wrong current rejected; success revokes other sessions and rotates current.
	client2 := newClient(t, e.ts.URL)
	client2.json("POST", "/api/v1/auth/login", map[string]any{"login": "owner", "password": "password12345"})
	client2.csrf = owner.csrf
	status, raw, _ = owner.do("POST", "/api/v1/auth/password", map[string]any{"current_password": "bad", "new_password": "newpassword123"}, nil)
	expectStatus(t, status, 400, raw)
	status, pwBody := owner.json("POST", "/api/v1/auth/password", map[string]any{"current_password": "password12345", "new_password": "newpassword123"})
	if status != 200 || pwBody["ok"] != true {
		t.Fatalf("change password: %d %v", status, pwBody)
	}
	if status, _ := client2.json("GET", "/api/v1/auth/me", nil); status != 401 {
		t.Fatalf("other session should be revoked: %d", status)
	}
	if status, _ := owner.json("GET", "/api/v1/auth/me", nil); status != 200 {
		t.Fatalf("rotated current session should work: %d", status)
	}
	// Forgot always accepted; reset via recovery token.
	if status, _ := anon.json("POST", "/api/v1/auth/password/forgot", map[string]any{"email": "owner@example.com"}); status != 202 {
		t.Fatalf("forgot: %d", status)
	}
	if status, _ := anon.json("POST", "/api/v1/auth/password/forgot", map[string]any{"email": "nope@example.com"}); status != 202 {
		t.Fatalf("forgot unknown: %d", status)
	}
	ownerUser, _ := e.st.GetOwner(context.Background())
	recRaw, _, err := e.st.CreateRecoveryToken(context.Background(), ownerUser.ID, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	status, raw, _ = anon.do("POST", "/api/v1/auth/password/reset", map[string]any{"token": "bad", "new_password": "resetpassword123"}, nil)
	expectStatus(t, status, 400, raw)
	if status, _ := anon.json("POST", "/api/v1/auth/password/reset", map[string]any{"token": recRaw, "new_password": "resetpassword123"}); status != 200 {
		t.Fatalf("reset: %d", status)
	}
	if status, _ := owner.json("GET", "/api/v1/auth/me", nil); status != 401 {
		t.Fatalf("reset should revoke sessions: %d", status)
	}
	// Token revoked via admin should return 401.
	status, adminLogin := anon.json("POST", "/api/v1/auth/login", map[string]any{"login": "owner", "password": "resetpassword123"})
	if status != 200 {
		t.Fatalf("login after reset: %d %v", status, adminLogin)
	}
	_ = tokID
}

func merge(a, b map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}

func mustJSON(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("invalid json: %s", string(raw))
	}
	return m
}

func TestTypedResourceAPIsProjectionSearchQuickInputExports(t *testing.T) {
	e := newTestEnv(t)
	owner := e.setupOwner(t)
	// Dictionaries.
	status, list := owner.json("POST", "/api/v1/lists", map[string]any{"name": "工作"}, idemHeaders("list-1"))
	if status != 201 {
		t.Fatalf("create list: %d %v", status, list)
	}
	status, acc := owner.json("POST", "/api/v1/accounts", map[string]any{"name": "现金", "currency": "CNY"}, idemHeaders("acc-1"))
	if status != 201 {
		t.Fatalf("create account: %d %v", status, acc)
	}
	status, cat := owner.json("POST", "/api/v1/categories", map[string]any{"name": "餐饮", "direction": "expense"}, idemHeaders("cat-1"))
	if status != 201 {
		t.Fatalf("create category: %d %v", status, cat)
	}
	status, tag := owner.json("POST", "/api/v1/tags", map[string]any{"name": "重要"}, idemHeaders("tag-1"))
	if status != 201 {
		t.Fatalf("create tag: %d %v", status, tag)
	}
	listID, accID, catID, tagID := list["id"].(string), acc["id"].(string), cat["id"].(string), tag["id"].(string)

	// Todo + If-Match version conflict + complete + restore.
	status, todo := owner.json("POST", "/api/v1/todos", map[string]any{
		"title": "交房租", "list_id": listID, "due_date": "2026-12-20", "due_tz": "UTC", "priority": 2, "tag_ids": []string{tagID},
	}, idemHeaders("todo-1"))
	if status != 201 {
		t.Fatalf("create todo: %d %v", status, todo)
	}
	todoID := todo["id"].(string)
	status, raw, _ := owner.do("PUT", "/api/v1/todos/"+todoID, map[string]any{"title": "新标题", "status": "open", "due_date": "2026-12-20", "due_tz": "UTC"}, nil)
	expectStatus(t, status, 400, raw)
	if code, _ := errCode(t, mustJSON(t, raw)); code != "if_match_required" {
		t.Fatalf("if-match code=%s", code)
	}
	status, raw, _ = owner.do("PUT", "/api/v1/todos/"+todoID, map[string]any{"title": "新标题", "status": "open", "due_date": "2026-12-20", "due_tz": "UTC"}, map[string]string{"If-Match": "99"})
	expectStatus(t, status, 409, raw)
	body := mustJSON(t, raw)
	if code, details := errCode(t, body); code != "version_conflict" || details["current"] == nil {
		t.Fatalf("version conflict: %v", body)
	}
	status, todo2 := owner.json("PUT", "/api/v1/todos/"+todoID, map[string]any{
		"title": "交房租（改）", "status": "open", "list_id": listID, "due_date": "2026-12-20", "due_tz": "UTC", "priority": 3, "tag_ids": []string{tagID},
	}, map[string]string{"If-Match": "1"})
	if status != 200 || todo2["rev"].(float64) != 2 {
		t.Fatalf("put todo: %d %v", status, todo2)
	}
	if status, _ := owner.json("DELETE", "/api/v1/todos/"+todoID, nil); status != 200 {
		t.Fatalf("delete todo: %d", status)
	}
	if status, _ := owner.json("GET", "/api/v1/todos/"+todoID, nil); status != 404 {
		t.Fatalf("deleted todo get: %d", status)
	}
	if status, _ := owner.json("POST", "/api/v1/todos/"+todoID+"/restore", nil); status != 200 {
		t.Fatalf("restore todo: %d", status)
	}

	// Diary unique date + revive.
	status, diary := owner.json("POST", "/api/v1/diaries", map[string]any{"title": "今天", "diary_date": "2026-12-17"}, idemHeaders("diary-1"))
	if status != 201 {
		t.Fatalf("create diary: %d %v", status, diary)
	}
	diaryID := diary["id"].(string)
	status, raw, _ = owner.do("POST", "/api/v1/diaries", map[string]any{"title": "重复", "diary_date": "2026-12-17"}, idemHeaders("diary-2"))
	expectStatus(t, status, 409, raw)
	if code, _ := errCode(t, mustJSON(t, raw)); code != "diary_date_taken" {
		t.Fatalf("diary code=%s", code)
	}
	if status, b := owner.json("GET", "/api/v1/diaries/by-date/2026-12-17", nil); status != 200 || b["id"] != diaryID {
		t.Fatalf("diary by date: %d %v", status, b)
	}
	if status, _ := owner.json("DELETE", "/api/v1/diaries/"+diaryID, nil); status != 200 {
		t.Fatalf("delete diary: %d", status)
	}
	status, revived := owner.json("POST", "/api/v1/diaries", map[string]any{"title": "复活", "diary_date": "2026-12-17"}, idemHeaders("diary-3"))
	if status != 201 || revived["id"] != diaryID {
		t.Fatalf("revive diary: %d %v", status, revived)
	}

	// Event recurrence + skip/override + calendar occurrences.
	status, ev := owner.json("POST", "/api/v1/events", map[string]any{
		"title": "站会", "starts_at": "2026-12-21T09:00:00Z", "ends_at": "2026-12-21T09:30:00Z", "tz": "UTC",
		"recurrence": map[string]any{"freq": "WEEKLY", "interval": 1, "byday": []string{"MO", "WE"}, "count": 3, "tz": "UTC", "invalid_date_policy": "skip"},
	}, idemHeaders("ev-1"))
	if status != 201 {
		t.Fatalf("create event: %d %v", status, ev)
	}
	evID := ev["id"].(string)
	key2 := "2026-12-23T09:00:00:" + evID
	status, skipBody := owner.json("POST", "/api/v1/events/"+evID+"/occurrences/"+key2+"/skip", nil)
	if status != 200 || skipBody["skipped"] != true {
		t.Fatalf("skip occurrence: %d %v", status, skipBody)
	}
	key3 := "2026-12-28T09:00:00:" + evID
	status, ovBody := owner.json("PUT", "/api/v1/events/"+evID+"/occurrences/"+key3, map[string]any{
		"starts_at": "2026-12-29T10:00:00Z", "ends_at": "2026-12-29T11:00:00Z",
	}, nil)
	if status != 200 {
		t.Fatalf("override occurrence: %d %v", status, ovBody)
	}
	status, raw, _ = owner.do("POST", "/api/v1/events", map[string]any{
		"title": "坏规则", "starts_at": "2026-12-21T09:00:00Z", "ends_at": "2026-12-21T10:00:00Z",
		"recurrence": map[string]any{"freq": "MONTHLY", "byday": []string{"MO"}},
	}, idemHeaders("ev-bad"))
	expectStatus(t, status, 400, raw)
	if code, _ := errCode(t, mustJSON(t, raw)); code != "unsupported_recurrence" {
		t.Fatalf("recurrence code=%s", code)
	}

	// Calendar occurrences: required from/to, max 1y, layers.
	status, raw, _ = owner.do("GET", "/api/v1/calendar/occurrences", nil, nil)
	expectStatus(t, status, 400, raw)
	status, raw, _ = owner.do("GET", "/api/v1/calendar/occurrences?from=2026-01-01T00:00:00Z&to=2028-01-01T00:00:00Z", nil, nil)
	expectStatus(t, status, 400, raw)
	status, cal := owner.json("GET", "/api/v1/calendar/occurrences?from=2026-12-01T00:00:00Z&to=2027-01-01T00:00:00Z&tz=UTC&layers=event,todo,occurred", nil)
	if status != 200 || cal["projection_epoch"] == nil {
		t.Fatalf("calendar: %d %v", status, cal)
	}
	occs := cal["occurrences"].([]any)
	var sawEvent, sawDiary bool
	for _, o := range occs {
		om := o.(map[string]any)
		if om["type"] == "event" && om["occurrence_key"] == key3 {
			sawEvent = true
			if om["starts_at"] != "2026-12-29T10:00:00Z" {
				t.Fatalf("override time not reflected: %v", om)
			}
		}
		if om["type"] == "diary" {
			sawDiary = true
		}
	}
	if !sawEvent || !sawDiary {
		t.Fatalf("calendar missing entries: event=%v diary=%v all=%v", sawEvent, sawDiary, occs)
	}
	// Default layers exclude occurred (diary).
	_, calDef := owner.json("GET", "/api/v1/calendar/occurrences?from=2026-12-01T00:00:00Z&to=2027-01-01T00:00:00Z&tz=UTC", nil)
	for _, o := range calDef["occurrences"].([]any) {
		if o.(map[string]any)["type"] == "diary" {
			t.Fatalf("occurred layer should be off by default: %v", o)
		}
	}

	// Ledger entry + void + restore.
	status, led := owner.json("POST", "/api/v1/ledger/entries", map[string]any{
		"title": "=cmd|' /C calc'!A0", "occurred_date": "2026-12-17", "direction": "expense", "amount_minor": 3500, "currency": "CNY",
		"account_id": accID, "category_id": catID,
	}, idemHeaders("led-1"))
	if status != 201 {
		t.Fatalf("create ledger: %d %v", status, led)
	}
	ledID := led["id"].(string)
	status, voided := owner.json("DELETE", "/api/v1/ledger/entries/"+ledID, nil, map[string]string{"If-Match": "1"})
	if status != 200 || voided["voided_at"] == nil {
		t.Fatalf("void ledger: %d %v", status, voided)
	}
	if status, _ := owner.json("POST", "/api/v1/ledger/entries/"+ledID+"/restore", nil); status != 200 {
		t.Fatalf("restore ledger: %d", status)
	}

	// Subscription terms + settle + duplicate settle + summary.
	status, sub := owner.json("POST", "/api/v1/subscriptions", map[string]any{
		"title": "云盘", "status": "active", "start_date": "2026-12-01", "tz": "UTC", "account_id": accID, "category_id": catID,
		"terms": []map[string]any{{"effective_from": "2026-12-01", "amount_minor": 1200, "currency": "CNY", "freq": "MONTHLY", "interval": 1, "month_end_policy": "clamp", "tz": "UTC"}},
	}, idemHeaders("sub-1"))
	if status != 201 {
		t.Fatalf("create subscription: %d %v", status, sub)
	}
	subID := sub["id"].(string)
	status, sub2 := owner.json("POST", "/api/v1/subscriptions/"+subID+"/terms", map[string]any{
		"effective_from": "2027-01-01", "amount_minor": 1500, "currency": "CNY", "freq": "MONTHLY", "interval": 1, "month_end_policy": "clamp", "tz": "UTC",
	})
	if status != 201 || len(sub2["terms"].([]any)) != 2 {
		t.Fatalf("add term: %d %v", status, sub2)
	}
	status, settle := owner.json("POST", "/api/v1/subscriptions/"+subID+"/settle", map[string]any{"period_key": "2026-12-01"})
	if status != 201 || settle["amount_minor"].(float64) != 1200 {
		t.Fatalf("settle: %d %v", status, settle)
	}
	status, raw, _ = owner.do("POST", "/api/v1/subscriptions/"+subID+"/settle", map[string]any{"period_key": "2026-12-01"}, nil)
	expectStatus(t, status, 409, raw)
	if code, _ := errCode(t, mustJSON(t, raw)); code != "occurrence_already_settled" {
		t.Fatalf("settle code=%s", code)
	}
	if status, sum := owner.json("GET", "/api/v1/subscriptions/summary", nil); status != 200 || len(sum["summary"].([]any)) != 1 {
		t.Fatalf("summary: %d %v", status, sum)
	}

	// Reminders under /me/reminders + notification channels.
	status, rem := owner.json("POST", "/api/v1/me/reminders", map[string]any{
		"item_id": evID, "trigger_type": "relative", "anchor": "start", "offset_sec": 600, "channels_mask": 2,
	}, idemHeaders("rem-1"))
	if status != 201 || rem["rev"].(float64) != 1 {
		t.Fatalf("create reminder: %d %v", status, rem)
	}
	remID := rem["id"].(string)
	status, rem2 := owner.json("PUT", "/api/v1/me/reminders/"+remID, map[string]any{
		"trigger_type": "relative", "anchor": "start", "offset_sec": 300, "channels_mask": 2, "enabled": true,
	}, map[string]string{"If-Match": "1"})
	if status != 200 || rem2["offset_sec"].(float64) != 300 {
		t.Fatalf("put reminder: %d %v", status, rem2)
	}
	if status, _ := owner.json("GET", "/api/v1/me/notification-channels", nil); status != 200 {
		t.Fatalf("notification channels get: %d", status)
	}
	status, chSettings := owner.json("PUT", "/api/v1/me/notification-channels/settings", map[string]any{
		"timezone": "UTC", "locale": "zh-CN", "notify_email": "owner@example.com", "quiet_hours_enabled": true,
		"quiet_start_min": 1320, "quiet_end_min": 480, "default_channels_mask": 3, "include_content": true,
	})
	if status != 200 || chSettings["include_content"] != true {
		t.Fatalf("put user settings: %d %v", status, chSettings)
	}
	status, bark := owner.json("POST", "/api/v1/me/notification-channels/bark", map[string]any{"label": "phone", "server_url": "https://api.day.app", "device_key": "secret-key"})
	if status != 201 || bark["device_key"] != nil || bark["device_key_set"] != true {
		t.Fatalf("create bark device: %d %v", status, bark)
	}
	status, raw, _ = owner.do("POST", "/api/v1/me/notification-channels/bark", map[string]any{"label": "x", "server_url": "bad", "device_key": "k"}, nil)
	expectStatus(t, status, 400, raw)

	// Attachment upload/download/delete.
	attRaw := uploadAttachmentBytes(t, owner, evID, "note.png", "image/png", makePNGBytes(t, 2, 2))
	var att map[string]any
	_ = json.Unmarshal(attRaw, &att)
	if att["mime"] != "image/png" {
		t.Fatalf("attachment mime: %v", att)
	}
	attID := att["id"].(string)
	status, fileBytes, hdr := owner.do("GET", "/api/v1/attachments/"+attID+"/file", nil, nil)
	expectStatus(t, status, 200, fileBytes)
	if !strings.HasPrefix(hdr.Get("Content-Type"), "image/") || len(fileBytes) == 0 {
		t.Fatalf("attachment file: ct=%s len=%d", hdr.Get("Content-Type"), len(fileBytes))
	}
	if !strings.Contains(hdr.Get("Content-Disposition"), "attachment") {
		t.Fatalf("attachment disposition: %v", hdr)
	}
	if status, _ := owner.json("DELETE", "/api/v1/attachments/"+attID, nil); status != 200 {
		t.Fatalf("delete attachment: %d", status)
	}

	// Search: >=3 runes uses FTS5 trigram, 1-2 CJK uses LIKE fallback, with filters.
	status, sr := owner.json("GET", "/api/v1/search?q=%E4%BA%A4%E6%88%BF%E7%A7%9F", nil) // 交房租 (3 runes)
	if status != 200 || sr["backend"] != "fts5_trigram" || sr["total"].(float64) < 1 {
		t.Fatalf("search fts: %d %v", status, sr)
	}
	status, sr2 := owner.json("GET", "/api/v1/search?q=%E6%88%BF", nil) // 房 (1 rune)
	if status != 200 || sr2["backend"] != "like" || sr2["total"].(float64) < 1 {
		t.Fatalf("search like: %d %v", status, sr2)
	}
	if res := sr2["results"].([]any); len(res) > 0 {
		if hl, ok := res[0].(map[string]any)["highlights"].([]any); !ok || len(hl) == 0 {
			t.Fatalf("search highlights missing: %v", res[0])
		}
	}
	status, sr3 := owner.json("GET", "/api/v1/search?types=ledger_entry&amount_min=3000&amount_max=4000", nil)
	if status != 200 || sr3["total"].(float64) != 1 {
		t.Fatalf("search ledger filter: %d %v", status, sr3)
	}

	// Quick input parse: pure (no DB write), relative dates, prefixes, amount.
	ownerUser, _ := e.st.GetOwner(context.Background())
	before, _ := e.st.ExportAllItems(context.Background(), ownerUser.ID, false)
	status, qi := owner.json("POST", "/api/v1/quick-input/parse", map[string]any{
		"text": "/t 明天 10:00 交报告", "now": "2026-12-17T01:00:00Z", "tz": "Asia/Shanghai",
	})
	if status != 200 || qi["parser_version"] != "1" {
		t.Fatalf("quick parse: %d %v", status, qi)
	}
	cand := qi["candidates"].([]any)[0].(map[string]any)
	if cand["type"] != "todo" {
		t.Fatalf("quick type: %v", cand)
	}
	fields := cand["fields"].(map[string]any)
	if fields["due_at"] != "2026-12-18T02:00:00Z" || fields["title"] != "交报告" {
		t.Fatalf("quick fields: %v", fields)
	}
	status, qi2 := owner.json("POST", "/api/v1/quick-input/parse", map[string]any{
		"text": "¥35 午饭", "now": "2026-12-17T01:00:00Z", "tz": "Asia/Shanghai",
	})
	c2 := qi2["candidates"].([]any)[0].(map[string]any)
	f2 := c2["fields"].(map[string]any)
	if c2["type"] != "ledger_entry" || f2["amount_minor"].(float64) != 3500 {
		t.Fatalf("quick ledger: %v", c2)
	}
	after, _ := e.st.ExportAllItems(context.Background(), ownerUser.ID, false)
	if len(before) != len(after) {
		t.Fatalf("quick-input must not write to DB: %d -> %d", len(before), len(after))
	}

	// Export endpoints with headers.
	status, raw, hdr = owner.do("GET", "/api/v1/export/json", nil, nil)
	expectStatus(t, status, 200, raw)
	if hdr.Get("Cache-Control") != "no-store" || !strings.Contains(hdr.Get("Content-Disposition"), "attachment") {
		t.Fatalf("export json headers: %v", hdr)
	}
	var expDoc map[string]any
	_ = json.Unmarshal(raw, &expDoc)
	if expDoc["manifest"].(map[string]any)["format"] != "yice.export.v1" {
		t.Fatalf("export manifest: %v", expDoc["manifest"])
	}
	status, raw, _ = owner.do("GET", "/api/v1/export/ledger.csv", nil, nil)
	expectStatus(t, status, 200, raw)
	rows, err := csv.NewReader(bytes.NewReader(raw)).ReadAll()
	if err != nil || len(rows) < 2 || rows[0][0] != "occurred_date" {
		t.Fatalf("ledger csv: %v len=%d", err, len(rows))
	}
	for _, row := range rows[1:] {
		if row[0] == "2026-12-17" && (row[2] != "35.00" || !strings.HasPrefix(row[6], "'=cmd")) {
			t.Fatalf("ledger csv formula/amount: %v", row)
		}
	}
	status, raw, _ = owner.do("GET", "/api/v1/export/ical?from=2026-12-01&to=2027-01-31", nil, nil)
	expectStatus(t, status, 200, raw)
	if !strings.Contains(string(raw), "BEGIN:VCALENDAR") || !strings.Contains(string(raw), "RRULE:FREQ=WEEKLY") {
		t.Fatalf("ical export: %s", string(raw)[:200])
	}
	status, raw, _ = owner.do("GET", "/api/v1/export/ical?from=2024-01-01&to=2026-12-31", nil, nil)
	expectStatus(t, status, 400, raw)
	// Default current year works.
	if status, _, _ := owner.do("GET", "/api/v1/export/ical", nil, nil); status != 200 {
		t.Fatalf("default ical range: %d", status)
	}
}

func TestSyncBootstrapPullPushBatchAPI(t *testing.T) {
	e := newTestEnv(t)
	owner := e.setupOwner(t)
	status, boot := owner.json("GET", "/api/v1/sync/bootstrap", nil)
	if status != 200 || boot["cursor"].(float64) != 0 || len(boot["entities"].([]any)) != 0 {
		t.Fatalf("bootstrap: %d %v", status, boot)
	}
	id1, id2 := auth.NewUUIDv7(), auth.NewUUIDv7()
	push := map[string]any{"mutations": []any{
		map[string]any{"op_id": "op-1", "kind": "item", "id": id1, "op": "upsert", "base_rev": 0, "data": map[string]any{"type": "todo", "title": "同步待办", "due_date": "2026-12-20", "due_tz": "UTC"}},
		map[string]any{"op_id": "op-2", "kind": "item", "id": id2, "op": "upsert", "base_rev": 0, "data": map[string]any{"type": "memo", "title": "同步备忘"}},
	}}
	status, raw, _ := owner.do("POST", "/api/v1/sync/push", push, nil)
	expectStatus(t, status, 400, raw)
	if code, _ := errCode(t, mustJSON(t, raw)); code != "idempotency_key_required" {
		t.Fatalf("sync idem code=%s", code)
	}
	status, res := owner.json("POST", "/api/v1/sync/push", push, idemHeaders("push-1"))
	if status != 200 || len(res["results"].([]any)) != 2 || res["projection_epoch"] == nil {
		t.Fatalf("sync push: %d %v", status, res)
	}
	results := res["results"].([]any)
	if results[0].(map[string]any)["status"] != "applied" || results[0].(map[string]any)["rev"].(float64) != 1 {
		t.Fatalf("sync result: %v", results)
	}
	// Batch endpoint shares the mutation shape.
	status, batch := owner.json("POST", "/api/v1/batch", map[string]any{"mutations": []any{
		map[string]any{"op_id": "op-b1", "kind": "item", "id": id1, "op": "delete", "base_rev": 1},
	}}, idemHeaders("batch-1"))
	if status != 200 || batch["results"].([]any)[0].(map[string]any)["status"] != "applied" {
		t.Fatalf("batch: %d %v", status, batch)
	}
	// Pull: cursor advances, tombstone included, epoch present.
	status, pull := owner.json("GET", "/api/v1/sync/pull?cursor=0&limit=100", nil)
	if status != 200 || pull["cursor"].(float64) <= 0 || pull["projection_epoch"] == nil {
		t.Fatalf("pull: %d %v", status, pull)
	}
	var sawDelete bool
	for _, c := range pull["changes"].([]any) {
		cm := c.(map[string]any)
		if cm["kind"] == "item" && cm["id"] == id1 && cm["op"] == "delete" {
			sawDelete = true
		}
	}
	if !sawDelete {
		t.Fatalf("tombstone missing: %v", pull["changes"])
	}
	cursor := int64(pull["cursor"].(float64))
	if status, p2 := owner.json("GET", "/api/v1/sync/pull?cursor="+itoa(cursor), nil); status != 200 || len(p2["changes"].([]any)) != 0 {
		t.Fatalf("empty pull: %d %v", status, p2)
	}
	status, raw, _ = owner.do("GET", "/api/v1/sync/pull?cursor=999999", nil, nil)
	expectStatus(t, status, 409, raw)
	body := mustJSON(t, raw)
	if code, details := errCode(t, body); code != "cursor_expired" || details["resync_required"] != true {
		t.Fatalf("cursor expired: %v", body)
	}
	// Bootstrap reflects current state.
	_, boot2 := owner.json("GET", "/api/v1/sync/bootstrap", nil)
	var foundMemo, foundTodo bool
	for _, e := range boot2["entities"].([]any) {
		em := e.(map[string]any)
		if em["kind"] == "item" && em["id"] == id2 {
			foundMemo = true
		}
		if em["kind"] == "item" && em["id"] == id1 {
			foundTodo = true
		}
	}
	if !foundMemo || foundTodo {
		t.Fatalf("bootstrap state: %v", boot2["entities"])
	}
}

func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func TestAdminAPIEmbeddedUIAndAccountDelete(t *testing.T) {
	e := newTestEnv(t)
	owner := e.setupOwner(t)
	// SPA routes + assets.
	for _, path := range []string{"/admin/setup", "/admin/login", "/admin", "/admin/users", "/admin/sessions", "/admin/settings", "/admin/audit"} {
		status, raw, hdr := owner.do("GET", path, nil, nil)
		expectStatus(t, status, 200, raw)
		if !strings.Contains(hdr.Get("Content-Type"), "text/html") || !strings.Contains(string(raw), "管理后台") {
			t.Fatalf("admin page %s: ct=%s body=%s", path, hdr.Get("Content-Type"), string(raw))
		}
	}
	status, raw, _ := owner.do("GET", "/admin/assets/app.js", nil, nil)
	expectStatus(t, status, 200, raw)
	if !strings.Contains(string(raw), "/api/v1/setup/status") || !strings.Contains(string(raw), "X-CSRF-Token") {
		t.Fatal("app.js missing new contract paths/csrf")
	}
	status, raw, _ = owner.do("GET", "/admin/assets/app.css", nil, nil)
	expectStatus(t, status, 200, raw)
	if strings.Contains(strings.ToLower(string(raw)), "gradient") || !strings.Contains(string(raw), "--ds-") {
		t.Fatal("app.css violates design constraints")
	}

	status, ov := owner.json("GET", "/api/v1/admin/overview", nil)
	if status != 200 || ov["version"] == nil || ov["reminder_stats"] == nil || ov["recent_audit"] == nil {
		t.Fatalf("overview: %d %v", status, ov)
	}
	status, users := owner.json("GET", "/api/v1/admin/users", nil)
	if status != 200 || len(users["users"].([]any)) != 1 {
		t.Fatalf("single owner users: %d %v", status, users)
	}
	ownerID := users["users"].([]any)[0].(map[string]any)["id"].(string)
	status, patched := owner.json("PATCH", "/api/v1/admin/users/"+ownerID, map[string]any{"email": "new@example.com"})
	if status != 200 || patched["user"].(map[string]any)["email"] != "new@example.com" {
		t.Fatalf("patch email: %d %v", status, patched)
	}
	status, resetResp := owner.json("POST", "/api/v1/admin/users/"+ownerID+"/send-reset", nil)
	if status != 200 || resetResp["accepted"] != true || resetResp["smtp_configured"] != false || resetResp["cli_hint"] == nil {
		t.Fatalf("send reset without smtp: %d %v", status, resetResp)
	}

	// Settings: secret write-only, validation, test endpoints.
	status, settings := owner.json("GET", "/api/v1/admin/settings", nil)
	if status != 200 || settings["smtp"].(map[string]any)["password_set"] != false || settings["startup"] == nil {
		t.Fatalf("settings get: %d %v", status, settings)
	}
	status, raw, _ = owner.do("PUT", "/api/v1/admin/settings", map[string]any{
		"instance": map[string]any{"base_url": "not a url"},
	}, nil)
	expectStatus(t, status, 400, raw)
	status, raw, _ = owner.do("PUT", "/api/v1/admin/settings", map[string]any{
		"instance": map[string]any{"base_url": "https://yice.example.com"},
		"smtp":     map[string]any{"host": "127.0.0.1", "port": 1, "tls_mode": "none", "username": "u", "password": "secretpw", "from_address": "a@example.com", "from_name": "一册", "enabled": true},
		"bark":     map[string]any{"default_server_url": "https://api.day.app"},
		"backup":   map[string]any{"dir": filepath.Join(e.st.Dir, "backups"), "retention": 5},
	}, nil)
	expectStatus(t, status, 200, raw)
	if strings.Contains(string(raw), "secretpw") {
		t.Fatal("settings response leaked smtp password")
	}
	sv := mustJSON(t, raw)
	if sv["smtp"].(map[string]any)["password_set"] != true || sv["instance"].(map[string]any)["base_url"] != "https://yice.example.com" {
		t.Fatalf("settings updated: %v", sv)
	}
	cfg, _ := e.st.GetSMTP(context.Background())
	if cfg.Password != "secretpw" {
		t.Fatalf("secret not stored encrypted: %q", cfg.Password)
	}
	var enc string
	_ = e.st.DB.QueryRow(`SELECT password_enc FROM yice_smtp_settings WHERE id=1`).Scan(&enc)
	if !strings.HasPrefix(enc, "enc:v1:") || strings.Contains(enc, "secretpw") {
		t.Fatalf("smtp password not encrypted: %q", enc)
	}
	status, raw, _ = owner.do("POST", "/api/v1/admin/settings/test-bark", map[string]any{}, nil)
	expectStatus(t, status, 400, raw)
	status, raw, _ = owner.do("POST", "/api/v1/admin/settings/test-smtp", map[string]any{"to": "a@example.com"}, nil)
	if status != 502 {
		t.Fatalf("test-smtp against closed port: %d %s", status, string(raw))
	}

	// Backups create/list.
	status, bk := owner.json("POST", "/api/v1/admin/backups", nil)
	if status != 201 || bk["path"] == nil {
		t.Fatalf("create backup: %d %v", status, bk)
	}
	status, bks := owner.json("GET", "/api/v1/admin/backups", nil)
	if status != 200 || len(bks["backups"].([]any)) != 1 {
		t.Fatalf("list backups: %d %v", status, bks)
	}
	// Audit list + export.
	status, audit := owner.json("GET", "/api/v1/admin/audit?limit=100", nil)
	if status != 200 || len(audit["logs"].([]any)) == 0 {
		t.Fatalf("audit: %d %v", status, audit)
	}
	status, raw, hdr := owner.do("GET", "/api/v1/admin/audit/export?format=csv", nil, nil)
	expectStatus(t, status, 200, raw)
	if hdr.Get("Cache-Control") != "no-store" || !strings.Contains(hdr.Get("Content-Disposition"), "attachment") {
		t.Fatalf("audit export headers: %v", hdr)
	}
	status, raw, _ = owner.do("GET", "/api/v1/admin/audit/export?format=json", nil, nil)
	expectStatus(t, status, 200, raw)
	if status, raw, _ := owner.do("GET", "/api/v1/admin/audit?action=user.email_updated", nil, nil); status != 200 || !strings.Contains(string(raw), "user.email_updated") {
		t.Fatalf("audit filter: %d %s", status, string(raw))
	}

	// Disable requires password; login then returns account_disabled.
	status, raw, _ = owner.do("POST", "/api/v1/admin/users/"+ownerID+"/disable", map[string]any{"password": "wrong"}, nil)
	expectStatus(t, status, 400, raw)
	// Create a session + token before disabling to verify revocation.
	second := newClient(t, e.ts.URL)
	status, loginBody := second.json("POST", "/api/v1/auth/login", map[string]any{"login": "owner", "password": "password12345"})
	if status != 200 {
		t.Fatalf("second login: %d %v", status, loginBody)
	}
	second.csrf, _ = loginBody["csrf_token"].(string)
	status, tokBody := owner.json("POST", "/api/v1/me/tokens", map[string]any{"name": "t", "scopes": "read"})
	if status != 201 {
		t.Fatalf("token create: %d %v", status, tokBody)
	}
	status, dis := owner.json("POST", "/api/v1/admin/users/"+ownerID+"/disable", map[string]any{"password": "password12345"})
	if status != 200 || dis["disabled"] != true || dis["enable_hint"] == nil {
		t.Fatalf("disable: %d %v", status, dis)
	}
	if status, _ := owner.json("GET", "/api/v1/auth/me", nil); status != 401 {
		t.Fatalf("disabled owner me: %d", status)
	}
	status, raw, _ = second.do("POST", "/api/v1/auth/login", map[string]any{"login": "owner", "password": "password12345"}, nil)
	expectStatus(t, status, 403, raw)
	if code, _ := errCode(t, mustJSON(t, raw)); code != "account_disabled" {
		t.Fatalf("disabled code=%s", code)
	}
	// CLI re-enable (store method mirrors yice admin enable).
	if _, err := e.st.SetOwnerDisabled(context.Background(), ownerID, false, ""); err != nil {
		t.Fatal(err)
	}
	owner = newClient(t, e.ts.URL)
	status, loginBody = owner.json("POST", "/api/v1/auth/login", map[string]any{"login": "owner", "password": "password12345"})
	if status != 200 {
		t.Fatalf("login after enable: %d %v", status, loginBody)
	}
	owner.csrf, _ = loginBody["csrf_token"].(string)

	// Delete requires username + password; returns setup-required and writes new token file.
	status, raw, _ = owner.do("DELETE", "/api/v1/admin/users/"+ownerID, map[string]any{"password": "password12345", "username": "wrong"}, nil)
	expectStatus(t, status, 400, raw)
	if code, _ := errCode(t, mustJSON(t, raw)); code != "username_mismatch" {
		t.Fatalf("delete username code=%s", code)
	}
	status, raw, _ = owner.do("DELETE", "/api/v1/admin/users/"+ownerID, map[string]any{"password": "wrong", "username": "owner"}, nil)
	expectStatus(t, status, 400, raw)
	status, delBody := owner.json("DELETE", "/api/v1/admin/users/"+ownerID, map[string]any{"password": "password12345", "username": "owner"})
	if status != 200 || delBody["setup_required"] != true || delBody["setup_token_file"] == nil {
		t.Fatalf("delete account: %d %v", status, delBody)
	}
	_, st2 := newClient(t, e.ts.URL).json("GET", "/api/v1/setup/status", nil)
	if st2["setup_required"] != true {
		t.Fatalf("setup_required after delete: %v", st2)
	}
	// New setup token was written to the file.
	fileBytes, err := os.ReadFile(e.st.SetupTokenPath())
	if err != nil {
		t.Fatalf("read setup-token file: %v", err)
	}
	newRaw := strings.TrimSpace(string(fileBytes))
	c := newClient(t, e.ts.URL)
	status, newSetup := c.json("POST", "/api/v1/setup", map[string]any{"token": newRaw, "username": "owner2", "password": "password12345"})
	if status != 201 {
		t.Fatalf("re-setup: %d %v", status, newSetup)
	}
}
