package api_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"

	"yice/internal/auth"
)

func TestClientUUIDv7CreateAccepted(t *testing.T) {
	env := newTestEnv(t)
	owner := env.setupOwner(t)
	id := auth.NewUUIDv7()
	now := time.Now().UTC().Format(time.RFC3339)
	body := map[string]any{"mutations": []map[string]any{{
		"op_id": auth.NewUUIDv7(), "kind": "item", "id": id, "op": "upsert", "base_rev": 0,
		"data": map[string]any{
			"id": id, "type": "todo", "title": "客户端新建待办", "body_md": "",
			"created_at": now, "updated_at": now, "rev": 0,
			"status": "open", "due_tz": "Asia/Shanghai",
		},
	}}}
	st, res := owner.json("POST", "/api/v1/sync/push", body, map[string]string{"Idempotency-Key": "client-uuidv7-create"})
	if st != 200 {
		t.Fatalf("sync/push status=%d body=%v", st, res)
	}
	results := res["results"].([]any)
	if len(results) != 1 {
		t.Fatalf("results=%v", res)
	}
	first := results[0].(map[string]any)
	if first["status"] != "applied" {
		t.Fatalf("expected UUIDv7 create applied, got %v", first)
	}
	st, got := owner.json("GET", "/api/v1/todos/"+id, nil)
	if st != 200 || got["title"] != "客户端新建待办" {
		t.Fatalf("created todo not readable: status=%d body=%v", st, got)
	}
}

func TestClientSubscriptionUpdateWithoutTermsAccepted(t *testing.T) {
	env := newTestEnv(t)
	owner := env.setupOwner(t)
	id := auth.NewUUIDv7()
	today := time.Now().UTC().Format("2006-01-02")
	now := time.Now().UTC().Format(time.RFC3339)
	createData := map[string]any{
		"id": id, "type": "subscription", "title": "视频会员", "body_md": "",
		"created_at": now, "updated_at": now, "rev": 0,
		"status": "active", "start_date": today, "tz": "Asia/Shanghai",
		"terms": []map[string]any{{
			"id": auth.NewUUIDv7(), "subscription_id": id, "effective_from": today,
			"amount_minor": 2500, "currency": "CNY", "freq": "MONTHLY", "interval": 1,
			"billing_day": 17, "month_end_policy": "clamp", "tz": "Asia/Shanghai",
		}},
	}
	body := map[string]any{"mutations": []map[string]any{{
		"op_id": auth.NewUUIDv7(), "kind": "item", "id": id, "op": "upsert", "base_rev": 0, "data": createData,
	}}}
	st, res := owner.json("POST", "/api/v1/sync/push", body, map[string]string{"Idempotency-Key": "client-sub-create"})
	if st != 200 {
		t.Fatalf("create push status=%d body=%v", st, res)
	}
	first := res["results"].([]any)[0].(map[string]any)
	if first["status"] != "applied" {
		t.Fatalf("expected subscription create applied, got %v", first)
	}
	rev := int64(first["rev"].(float64))

	// Update without terms (server rejects terms on update) and valid server status.
	updateData := map[string]any{
		"id": id, "type": "subscription", "title": "视频会员(改)", "body_md": "",
		"created_at": now, "updated_at": now, "rev": rev,
		"status": "ended", "start_date": today, "tz": "Asia/Shanghai",
	}
	body = map[string]any{"mutations": []map[string]any{{
		"op_id": auth.NewUUIDv7(), "kind": "item", "id": id, "op": "upsert", "base_rev": rev, "data": updateData,
	}}}
	st, res = owner.json("POST", "/api/v1/sync/push", body, map[string]string{"Idempotency-Key": "client-sub-update"})
	if st != 200 {
		t.Fatalf("update push status=%d body=%v", st, res)
	}
	updated := res["results"].([]any)[0].(map[string]any)
	if updated["status"] != "applied" {
		t.Fatalf("expected subscription update without terms applied, got %v", updated)
	}
	st, got := owner.json("GET", "/api/v1/subscriptions/"+id, nil)
	if st != 200 || got["title"] != "视频会员(改)" || got["status"] != "ended" {
		t.Fatalf("updated subscription mismatch: status=%d body=%v", st, got)
	}
}

func TestBugRestoreLedgerUniqueViolation(t *testing.T) {
	env := newTestEnv(t)
	owner := env.setupOwner(t)
	today := time.Now().UTC().Format("2006-01-02")
	st, body := owner.json("POST", "/api/v1/subscriptions", map[string]any{
		"title": "视频会员", "status": "active", "start_date": today, "tz": "Asia/Shanghai",
		"terms": []map[string]any{{
			"effective_from": today, "amount_minor": 2500, "currency": "CNY",
			"freq": "MONTHLY", "interval": 1, "month_end_policy": "clamp", "tz": "Asia/Shanghai",
		}},
	}, idemHeaders("restore-conflict-sub"))
	if st != 201 {
		t.Fatalf("create sub: %d %v", st, body)
	}
	subID := body["id"].(string)
	st, first := owner.json("POST", "/api/v1/subscriptions/"+subID+"/settle", map[string]any{"period_key": today})
	if st != 201 {
		t.Fatalf("settle1: %d %v", st, first)
	}
	firstID := first["id"].(string)
	if st, _ := owner.json("DELETE", "/api/v1/ledger/entries/"+firstID, nil); st != 200 {
		t.Fatalf("void: %d", st)
	}
	st, second := owner.json("POST", "/api/v1/subscriptions/"+subID+"/settle", map[string]any{"period_key": today})
	if st != 201 {
		t.Fatalf("settle2: %d %v", st, second)
	}
	st, raw, _ := owner.do("POST", "/api/v1/ledger/entries/"+firstID+"/restore", nil, nil)
	expectStatus(t, st, 409, raw)
	code, _ := errCode(t, mustJSON(t, raw))
	if code != "occurrence_already_settled" {
		t.Fatalf("restore conflict code=%q want occurrence_already_settled", code)
	}
	// The old entry must remain voided after the failed restore.
	st, old := owner.json("GET", "/api/v1/ledger/entries/"+firstID, nil)
	if st != 200 || old["voided_at"] == nil {
		t.Fatalf("old entry should remain voided: status=%d body=%v", st, old)
	}
}

func TestBugSubscriptionSummaryOverflow(t *testing.T) {
	env := newTestEnv(t)
	owner := env.setupOwner(t)
	today := time.Now().UTC().Format("2006-01-02")

	// New subscriptions with absurd amounts must be rejected up front.
	st, body := owner.json("POST", "/api/v1/subscriptions", map[string]any{
		"title": "大额订阅", "status": "active", "start_date": "2020-01-01", "tz": "Asia/Shanghai",
		"terms": []map[string]any{{
			"effective_from": "2020-01-01", "amount_minor": int64(1_000_000_000_000_000_000), "currency": "CNY",
			"freq": "MONTHLY", "interval": 1, "month_end_policy": "clamp", "tz": "Asia/Shanghai",
		}},
	}, idemHeaders("summary-huge-create"))
	rawBody, _ := json.Marshal(body)
	expectStatus(t, st, 400, rawBody)
	if code, details := errCode(t, body); code != "validation_failed" || details["field"] == nil {
		t.Fatalf("huge amount create code=%s details=%v", code, details)
	}

	// Legacy rows that bypassed validation must still aggregate without overflow.
	st, sub := owner.json("POST", "/api/v1/subscriptions", map[string]any{
		"title": "历史订阅", "status": "active", "start_date": "2020-01-01", "tz": "Asia/Shanghai",
		"terms": []map[string]any{{
			"effective_from": "2020-01-01", "amount_minor": 2500, "currency": "CNY",
			"freq": "MONTHLY", "interval": 1, "month_end_policy": "clamp", "tz": "Asia/Shanghai",
		}},
	}, idemHeaders("summary-legacy-sub"))
	if st != 201 {
		t.Fatalf("create legacy sub: %d %v", st, sub)
	}
	if _, err := env.st.DB.Exec(`UPDATE yice_subscription_terms SET amount_minor=? WHERE subscription_id=?`, int64(1_000_000_000_000_000_000), sub["id"].(string)); err != nil {
		t.Fatal(err)
	}
	st, sum := owner.json("GET", "/api/v1/subscriptions/summary?date="+today+"&tz=Asia/Shanghai", nil)
	if st != 200 {
		t.Fatalf("summary status=%d body=%v", st, sum)
	}
	arr := sum["summary"].([]any)
	if len(arr) != 1 {
		t.Fatalf("summary=%v", sum)
	}
	row := arr[0].(map[string]any)
	monthly := row["monthly_minor"].(float64)
	yearly := row["yearly_minor"].(float64)
	upcoming := row["upcoming_30d_minor"].(float64)
	if monthly <= 0 || yearly <= 0 || upcoming <= 0 {
		t.Fatalf("summary overflowed negative: %v", row)
	}
	if yearly < monthly {
		t.Fatalf("yearly should be >= monthly after saturation: %v", row)
	}
}

func TestBugSyncPullLimitOver500(t *testing.T) {
	env := newTestEnv(t)
	owner := env.setupOwner(t)
	for _, limit := range []string{"501", "600", "1000"} {
		st, raw, _ := owner.do("GET", "/api/v1/sync/pull?cursor=0&limit="+limit, nil, nil)
		expectStatus(t, st, 400, raw)
		code, _ := errCode(t, mustJSON(t, raw))
		if code != "invalid_request" {
			t.Fatalf("limit=%s code=%s", limit, code)
		}
	}
	st, raw, _ := owner.do("GET", "/api/v1/sync/pull?cursor=0&limit=500", nil, nil)
	expectStatus(t, st, 200, raw)
}

func TestBugConcurrentWriteNoSilent500(t *testing.T) {
	env := newTestEnv(t)
	owner := env.setupOwner(t)
	const n = 16
	var wg sync.WaitGroup
	statuses := make(chan int, n)
	bodies := make(chan string, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			payload, _ := json.Marshal(map[string]any{"title": fmt.Sprintf("并发写入-%d", i)})
			req, err := http.NewRequest("POST", owner.base+"/api/v1/todos", bytes.NewReader(payload))
			if err != nil {
				statuses <- -1
				return
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-CSRF-Token", owner.csrf)
			req.Header.Set("Idempotency-Key", fmt.Sprintf("conc-write-%d", i))
			resp, err := owner.hc.Do(req)
			if err != nil {
				statuses <- -1
				bodies <- err.Error()
				return
			}
			defer resp.Body.Close()
			raw, _ := io.ReadAll(resp.Body)
			statuses <- resp.StatusCode
			if resp.StatusCode != 201 {
				bodies <- fmt.Sprintf("status=%d body=%s", resp.StatusCode, string(raw))
			}
		}(i)
	}
	wg.Wait()
	close(statuses)
	close(bodies)
	for st := range statuses {
		if st != 201 {
			t.Fatalf("concurrent write returned status=%d", st)
		}
	}
	for b := range bodies {
		t.Logf("non-201 detail: %s", b)
	}
}
