package api_test

import (
	"testing"
	"time"

	"yice/internal/auth"
)

func TestClientAllDayEventEndDateShapeAccepted(t *testing.T) {
	env := newTestEnv(t)
	owner := env.setupOwner(t)
	id := auth.NewUUIDv7()
	now := time.Now().UTC().Format(time.RFC3339)
	create := map[string]any{
		"id": id, "type": "event", "title": "三天全天日程", "body_md": "",
		"created_at": now, "updated_at": now, "rev": 0,
		"all_day": true, "start_date": "2026-12-17", "end_date": "2026-12-20", "tz": "Asia/Shanghai",
	}
	st, res := owner.json("POST", "/api/v1/sync/push", map[string]any{"mutations": []map[string]any{{
		"op_id": auth.NewUUIDv7(), "kind": "item", "id": id, "op": "upsert", "base_rev": 0, "data": create,
	}}}, idemHeaders("client-allday-event"))
	if st != 200 || res["results"].([]any)[0].(map[string]any)["status"] != "applied" {
		t.Fatalf("create all-day event: %d %v", st, res)
	}
	st, got := owner.json("GET", "/api/v1/events/"+id, nil)
	if st != 200 || got["start_date"] != "2026-12-17" || got["end_date"] != "2026-12-20" || got["all_day"] != true {
		t.Fatalf("all-day event end_date shape not preserved: %d %v", st, got)
	}
	// Update roundtrip with the same half-open shape (client maps inclusive UI end back to exclusive).
	rev := int64(got["rev"].(float64))
	update := map[string]any{
		"id": id, "type": "event", "title": "改名", "body_md": "",
		"created_at": now, "updated_at": now, "rev": rev,
		"all_day": true, "start_date": "2026-12-17", "end_date": "2026-12-20", "tz": "Asia/Shanghai",
	}
	st, res = owner.json("POST", "/api/v1/sync/push", map[string]any{"mutations": []map[string]any{{
		"op_id": auth.NewUUIDv7(), "kind": "item", "id": id, "op": "upsert", "base_rev": rev, "data": update,
	}}}, idemHeaders("client-allday-event-update"))
	if st != 200 || res["results"].([]any)[0].(map[string]any)["status"] != "applied" {
		t.Fatalf("update all-day event: %d %v", st, res)
	}
	st, got = owner.json("GET", "/api/v1/events/"+id, nil)
	if st != 200 || got["end_date"] != "2026-12-20" {
		t.Fatalf("updated all-day event end_date=%v", got["end_date"])
	}
}

func TestClientTodoCanceledStatusAccepted(t *testing.T) {
	env := newTestEnv(t)
	owner := env.setupOwner(t)
	id := auth.NewUUIDv7()
	now := time.Now().UTC().Format(time.RFC3339)
	create := map[string]any{
		"id": id, "type": "todo", "title": "取消待办", "body_md": "",
		"created_at": now, "updated_at": now, "rev": 0,
		"status": "canceled", "due_tz": "Asia/Shanghai",
	}
	st, res := owner.json("POST", "/api/v1/sync/push", map[string]any{"mutations": []map[string]any{{
		"op_id": auth.NewUUIDv7(), "kind": "item", "id": id, "op": "upsert", "base_rev": 0, "data": create,
	}}}, idemHeaders("client-todo-canceled"))
	if st != 200 || res["results"].([]any)[0].(map[string]any)["status"] != "applied" {
		t.Fatalf("create canceled todo: %d %v", st, res)
	}
	st, got := owner.json("GET", "/api/v1/todos/"+id, nil)
	if st != 200 || got["status"] != "canceled" {
		t.Fatalf("canceled todo not persisted: %d %v", st, got)
	}
}

func TestClientDayKeyInvalidDateRejectedConsistently(t *testing.T) {
	env := newTestEnv(t)
	owner := env.setupOwner(t)
	now := time.Now().UTC().Format(time.RFC3339)
	id := auth.NewUUIDv7()
	body := map[string]any{"mutations": []map[string]any{{
		"op_id": auth.NewUUIDv7(), "kind": "item", "id": id, "op": "upsert", "base_rev": 0,
		"data": map[string]any{
			"id": id, "type": "todo", "title": "非法日期", "body_md": "",
			"created_at": now, "updated_at": now, "rev": 0,
			"status": "open", "due_date": "2026-02-31", "due_tz": "Asia/Shanghai",
		},
	}}}
	st, res := owner.json("POST", "/api/v1/sync/push", body, idemHeaders("client-bad-daykey"))
	if st != 200 {
		t.Fatalf("push status=%d body=%v", st, res)
	}
	result := res["results"].([]any)[0].(map[string]any)
	if result["status"] != "rejected" {
		t.Fatalf("server should reject 2026-02-31 consistently with client DayKey validation: %v", result)
	}
}

func TestClientPushBatchLimitBoundaryAccepted(t *testing.T) {
	env := newTestEnv(t)
	owner := env.setupOwner(t)
	now := time.Now().UTC().Format(time.RFC3339)
	muts := make([]map[string]any, 0, 501)
	for i := 0; i < 501; i++ {
		id := auth.NewUUIDv7()
		muts = append(muts, map[string]any{
			"op_id": auth.NewUUIDv7(), "kind": "item", "id": id, "op": "upsert", "base_rev": 0,
			"data": map[string]any{
				"id": id, "type": "memo", "title": "批量", "body_md": "",
				"created_at": now, "updated_at": now, "rev": 0,
			},
		})
	}
	// 501 exceeds the documented batch limit.
	st, res := owner.json("POST", "/api/v1/sync/push", map[string]any{"mutations": muts}, idemHeaders("client-batch-501"))
	if st != 400 {
		t.Fatalf("501 mutations should be rejected with 400, got %d %v", st, res)
	}
	// 500 (client chunk size) must be accepted and applied.
	st, res = owner.json("POST", "/api/v1/sync/push", map[string]any{"mutations": muts[:500]}, idemHeaders("client-batch-500"))
	if st != 200 {
		t.Fatalf("500 mutations should be accepted, got %d %v", st, res)
	}
	results := res["results"].([]any)
	if len(results) != 500 {
		t.Fatalf("results=%d want 500", len(results))
	}
	applied := 0
	for _, r := range results {
		if r.(map[string]any)["status"] == "applied" {
			applied++
		}
	}
	if applied != 500 {
		t.Fatalf("applied=%d want 500", applied)
	}
}

func TestClientSubscriptionUpdatePreservesStartDate(t *testing.T) {
	env := newTestEnv(t)
	owner := env.setupOwner(t)
	id := auth.NewUUIDv7()
	start := "2026-01-01"
	now := time.Now().UTC().Format(time.RFC3339)
	create := map[string]any{
		"id": id, "type": "subscription", "title": "会员", "body_md": "",
		"created_at": now, "updated_at": now, "rev": 0,
		"status": "active", "start_date": start, "tz": "Asia/Shanghai",
		"terms": []map[string]any{{
			"id": auth.NewUUIDv7(), "subscription_id": id, "effective_from": start,
			"amount_minor": 2500, "currency": "CNY", "freq": "MONTHLY", "interval": 1,
			"billing_day": 1, "month_end_policy": "clamp", "tz": "Asia/Shanghai",
		}},
	}
	st, res := owner.json("POST", "/api/v1/sync/push", map[string]any{"mutations": []map[string]any{{
		"op_id": auth.NewUUIDv7(), "kind": "item", "id": id, "op": "upsert", "base_rev": 0, "data": create,
	}}}, idemHeaders("client-sub-start-create"))
	if st != 200 || res["results"].([]any)[0].(map[string]any)["status"] != "applied" {
		t.Fatalf("create: %d %v", st, res)
	}
	rev := int64(res["results"].([]any)[0].(map[string]any)["rev"].(float64))
	// Swift toEntry fix keeps timelineDate=start_date, so update sends the original start_date.
	update := map[string]any{
		"id": id, "type": "subscription", "title": "会员改", "body_md": "",
		"created_at": now, "updated_at": now, "rev": rev,
		"status": "active", "start_date": start, "tz": "Asia/Shanghai",
	}
	st, res = owner.json("POST", "/api/v1/sync/push", map[string]any{"mutations": []map[string]any{{
		"op_id": auth.NewUUIDv7(), "kind": "item", "id": id, "op": "upsert", "base_rev": rev, "data": update,
	}}}, idemHeaders("client-sub-start-update"))
	if st != 200 || res["results"].([]any)[0].(map[string]any)["status"] != "applied" {
		t.Fatalf("update: %d %v", st, res)
	}
	st, got := owner.json("GET", "/api/v1/subscriptions/"+id, nil)
	if st != 200 || got["start_date"] != start || got["title"] != "会员改" {
		t.Fatalf("start_date not preserved: %d %v", st, got)
	}
}
