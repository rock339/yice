package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"yice/internal/store"
)

func writeStoreErrForTest(t *testing.T, err error) (*httptest.ResponseRecorder, map[string]any, string) {
	t.Helper()
	var logs bytes.Buffer
	req := httptest.NewRequest(http.MethodPost, "/api/v1/test", nil)
	ctx := context.WithValue(req.Context(), ctxRequestID, "req-unit-1")
	ctx = context.WithValue(ctx, ctxLogger, log.New(&logs, "", 0))
	req = req.WithContext(ctx)
	rec := httptest.NewRecorder()
	writeStoreErr(rec, req, err)
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode error body: %v raw=%s", err, rec.Body.String())
	}
	return rec, body, logs.String()
}

func TestPolishWriteStoreErrClassification(t *testing.T) {
	// Field validation error.
	rec, body, _ := writeStoreErrForTest(t, &store.ValidationError{Field: "title", Reason: "title too long"})
	if rec.Code != 400 {
		t.Fatalf("validation status=%d", rec.Code)
	}
	e := body["error"].(map[string]any)
	if e["code"] != "validation_failed" || e["details"].(map[string]any)["field"] != "title" {
		t.Fatalf("validation body=%v", body)
	}

	// Unique constraint must be 409 conflict, not 500, and must not leak SQL.
	rec, body, logs := writeStoreErrForTest(t, errors.New("UNIQUE constraint failed: yice_tags.name"))
	if rec.Code != 409 {
		t.Fatalf("constraint status=%d", rec.Code)
	}
	e = body["error"].(map[string]any)
	if e["code"] != "conflict" || strings.Contains(e["message"].(string), "constraint") {
		t.Fatalf("constraint body=%v", body)
	}
	if !strings.Contains(logs, "request_id=req-unit-1") || !strings.Contains(logs, "constraint_violation") {
		t.Fatalf("constraint log=%q", logs)
	}

	// SQLite busy -> 503 retryable with Retry-After.
	rec, body, _ = writeStoreErrForTest(t, errors.New("database is locked"))
	if rec.Code != 503 || rec.Header().Get("Retry-After") != "1" {
		t.Fatalf("busy status=%d retry=%q", rec.Code, rec.Header().Get("Retry-After"))
	}
	e = body["error"].(map[string]any)
	if e["code"] != "database_busy" || e["details"].(map[string]any)["retryable"] != true {
		t.Fatalf("busy body=%v", body)
	}

	// Storage failure -> 503 database_unavailable.
	rec, body, logs = writeStoreErrForTest(t, errors.New("database or disk is full"))
	if rec.Code != 503 || rec.Header().Get("Retry-After") != "5" {
		t.Fatalf("storage status=%d retry=%q", rec.Code, rec.Header().Get("Retry-After"))
	}
	e = body["error"].(map[string]any)
	if e["code"] != "database_unavailable" || e["details"].(map[string]any)["retryable"] != true {
		t.Fatalf("storage body=%v", body)
	}
	if !strings.Contains(logs, "request_id=req-unit-1") || !strings.Contains(logs, "database_unavailable") {
		t.Fatalf("storage log=%q", logs)
	}

	// Unknown error -> 500 stable code/message; root cause only in logs with request_id.
	rec, body, logs = writeStoreErrForTest(t, errors.New("secret internal boom"))
	if rec.Code != 500 {
		t.Fatalf("internal status=%d", rec.Code)
	}
	e = body["error"].(map[string]any)
	if e["code"] != "internal_error" || e["request_id"] != "req-unit-1" {
		t.Fatalf("internal body=%v", body)
	}
	if msg := e["message"].(string); strings.Contains(msg, "secret") || strings.Contains(msg, "boom") {
		t.Fatalf("internal detail leaked: %q", msg)
	}
	if !strings.Contains(logs, "request_id=req-unit-1") || !strings.Contains(logs, "internal_error: secret internal boom") {
		t.Fatalf("internal log=%q", logs)
	}
}
