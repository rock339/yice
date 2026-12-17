package api_test

import (
	"strings"
	"testing"
)

func TestDecodeJSONBodyRequiresJSONContentType(t *testing.T) {
	env := newTestEnv(t)
	owner := env.setupOwner(t)

	// text/plain must not be parsed as JSON.
	status, raw, _ := owner.do("POST", "/api/v1/memos", `{"title":"plain"}`, map[string]string{
		"Content-Type": "text/plain", "Idempotency-Key": "ct-text-plain",
	})
	expectStatus(t, status, 415, raw)
	code, _ := errCode(t, mustJSON(t, raw))
	if code != "unsupported_media_type" {
		t.Fatalf("text/plain code=%q want unsupported_media_type", code)
	}

	// Missing Content-Type is rejected as well, including on public login.
	anon := newClient(t, env.ts.URL)
	status, raw, _ = anon.do("POST", "/api/v1/auth/login", `{"login":"owner","password":"password12345"}`, map[string]string{
		"Content-Type": "",
	})
	expectStatus(t, status, 415, raw)

	// JSON media type with parameters and +json suffix are accepted.
	status, raw, _ = owner.do("POST", "/api/v1/memos", `{"title":"json ok"}`, map[string]string{
		"Content-Type": "application/json; charset=utf-8", "Idempotency-Key": "ct-json-ok",
	})
	expectStatus(t, status, 201, raw)
	status, raw, _ = owner.do("POST", "/api/v1/memos", `{"title":"vendor json"}`, map[string]string{
		"Content-Type": "application/vnd.yice+json", "Idempotency-Key": "ct-vendor-json",
	})
	expectStatus(t, status, 201, raw)

	var count int
	if err := env.st.DB.QueryRow(`SELECT COUNT(*) FROM yice_items WHERE type='memo' AND deleted_at IS NULL`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("memo count=%d want 2 (text/plain request must not create)", count)
	}
}

func TestIfMatchRejectsNumericPrefix(t *testing.T) {
	env := newTestEnv(t)
	owner := env.setupOwner(t)
	status, todo := owner.json("POST", "/api/v1/todos", map[string]any{"title": "If-Match 回归"}, idemHeaders("ifmatch-create"))
	if status != 201 {
		t.Fatalf("create todo: %d %v", status, todo)
	}
	id := todo["id"].(string)

	for _, bad := range []string{"1abc", "1 2", "abc", "0", "-1"} {
		status, raw, _ := owner.do("PUT", "/api/v1/todos/"+id, map[string]any{"title": "x"}, map[string]string{"If-Match": bad})
		expectStatus(t, status, 400, raw)
		code, details := errCode(t, mustJSON(t, raw))
		if code != "validation_failed" || details["field"] != "If-Match" {
			t.Fatalf("If-Match %q code=%s details=%v", bad, code, details)
		}
	}

	status, updated := owner.json("PUT", "/api/v1/todos/"+id, map[string]any{"title": "正确更新"}, map[string]string{"If-Match": "1"})
	if status != 200 || updated["title"] != "正确更新" {
		t.Fatalf("valid If-Match failed: %d %v", status, updated)
	}
	// Quoted rev form stays supported.
	status, updated = owner.json("PUT", "/api/v1/todos/"+id, map[string]any{"title": "带引号"}, map[string]string{"If-Match": `"2"`})
	if status != 200 || updated["title"] != "带引号" {
		t.Fatalf("quoted If-Match failed: %d %v", status, updated)
	}
}

func TestExportAuditRecordsFailureInsteadOfSuccess(t *testing.T) {
	env := newTestEnv(t)
	owner := env.setupOwner(t)
	// Break the item table so every export fails after authentication.
	if _, err := env.st.DB.Exec(`ALTER TABLE yice_items RENAME TO yice_items_broken`); err != nil {
		t.Fatalf("rename items table: %v", err)
	}
	endpoints := []struct{ path, action string }{
		{"/api/v1/export/json", "export.json"},
		{"/api/v1/export/ledger.csv", "export.ledger_csv"},
		{"/api/v1/export/subscriptions.csv", "export.subscriptions_csv"},
		{"/api/v1/export/todos.csv", "export.todos_csv"},
		{"/api/v1/export/ical?from=2026-12-01&to=2026-12-31", "export.ical"},
	}
	for _, ep := range endpoints {
		owner.do("GET", ep.path, nil, nil)
		var success, failure int
		if err := env.st.DB.QueryRow(`SELECT COUNT(*) FROM yice_audit_log WHERE action=? AND result='success'`, ep.action).Scan(&success); err != nil {
			t.Fatal(err)
		}
		if err := env.st.DB.QueryRow(`SELECT COUNT(*) FROM yice_audit_log WHERE action=? AND result='failure'`, ep.action).Scan(&failure); err != nil {
			t.Fatal(err)
		}
		if success != 0 || failure != 1 {
			t.Fatalf("%s audit success=%d failure=%d, want 0/1", ep.path, success, failure)
		}
	}

	// Invalid audit export format must be rejected before writing any audit row.
	status, raw, _ := owner.do("GET", "/api/v1/admin/audit/export?format=xml", nil, nil)
	expectStatus(t, status, 400, raw)
	if !strings.Contains(string(raw), "validation_failed") {
		t.Fatalf("audit export bad format body=%s", string(raw))
	}
	var exported int
	if err := env.st.DB.QueryRow(`SELECT COUNT(*) FROM yice_audit_log WHERE action='audit.exported'`).Scan(&exported); err != nil {
		t.Fatal(err)
	}
	if exported != 0 {
		t.Fatalf("invalid audit export wrote %d audit rows", exported)
	}
}
