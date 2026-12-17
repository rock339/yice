package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPoolReadDuringLongWrite(t *testing.T) {
	st := newTestStore(t) // production Open now uses 4 connections
	ctx := context.Background()
	u, _ := setupOwner(t, st)
	if _, _, err := st.CreateSession(ctx, u.ID, ClientIOS, "pool-read", "UA", "127.0.0.1", 0); err != nil {
		t.Fatal(err)
	}
	rawToken, _, err := st.CreateAPIToken(ctx, u.ID, "pool-read", "write", 30)
	if err != nil {
		t.Fatal(err)
	}
	// Warm the token last_seen_at so auth within the throttle minute performs
	// reads only (no write lock contention).
	if _, _, err := st.AuthenticateAPIToken(ctx, rawToken); err != nil {
		t.Fatal(err)
	}
	for trial := 0; trial < 3; trial++ {
		started := make(chan struct{})
		done := make(chan error, 1)
		go func() {
			done <- st.Tx(ctx, func(tx *sql.Tx) error {
				if _, err := tx.ExecContext(ctx, `UPDATE yice_instance SET projection_epoch=projection_epoch+1 WHERE id=1`); err != nil {
					return err
				}
				close(started)
				time.Sleep(400 * time.Millisecond)
				return nil
			})
		}()
		<-started
		t0 := time.Now()
		if _, _, err := st.ListMemos(ctx, u.ID, 50, 0); err != nil {
			t.Fatal(err)
		}
		dRead := time.Since(t0)
		t1 := time.Now()
		if _, _, err := st.AuthenticateAPIToken(ctx, rawToken); err != nil {
			t.Fatal(err)
		}
		dToken := time.Since(t1)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		t.Logf("trial %d: read=%s auth_token=%s (write tx held 400ms)", trial, dRead, dToken)
		if dRead > 250*time.Millisecond {
			t.Fatalf("reader blocked by long write: %s", dRead)
		}
		if dToken > 250*time.Millisecond {
			t.Fatalf("throttled token auth blocked by long write: %s", dToken)
		}
	}
}

func TestSessionLastSeenThrottleAndSliding(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	u, _ := setupOwner(t, st)
	raw, sess, err := st.CreateSession(ctx, u.ID, ClientIOS, "throttle", "UA", "127.0.0.1", 0)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	oldSeen := now.Add(-30 * time.Second).Format(time.RFC3339)
	oldExp := now.Add(time.Hour).Format(time.RFC3339)
	if _, err := st.DB.Exec(`UPDATE yice_sessions SET last_seen_at=?, expires_at=? WHERE id=?`, oldSeen, oldExp, sess.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.AuthenticateSession(ctx, raw); err != nil {
		t.Fatal(err)
	}
	var gotSeen, gotExp string
	if err := st.DB.QueryRow(`SELECT last_seen_at,expires_at FROM yice_sessions WHERE id=?`, sess.ID).Scan(&gotSeen, &gotExp); err != nil {
		t.Fatal(err)
	}
	if gotSeen != oldSeen || gotExp != oldExp {
		t.Fatalf("within-minute auth should not write: seen %s->%s exp %s->%s", oldSeen, gotSeen, oldExp, gotExp)
	}

	// After more than a minute, sliding expiry must still extend.
	twoMinOld := now.Add(-2 * time.Minute).Format(time.RFC3339)
	if _, err := st.DB.Exec(`UPDATE yice_sessions SET last_seen_at=?, expires_at=? WHERE id=?`, twoMinOld, oldExp, sess.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.AuthenticateSession(ctx, raw); err != nil {
		t.Fatal(err)
	}
	if err := st.DB.QueryRow(`SELECT last_seen_at,expires_at FROM yice_sessions WHERE id=?`, sess.ID).Scan(&gotSeen, &gotExp); err != nil {
		t.Fatal(err)
	}
	exp, _ := time.Parse(time.RFC3339, gotExp)
	if gotSeen == twoMinOld || !exp.After(now.Add(time.Hour)) {
		t.Fatalf("stale session should slide: seen=%s exp=%s", gotSeen, gotExp)
	}

	// Absolute cap remains enforced (native sessions: 90 days from creation).
	created := now.Add(-89 * 24 * time.Hour).Format(time.RFC3339)
	capExp := now.Add(24 * time.Hour).Format(time.RFC3339)
	if _, err := st.DB.Exec(`UPDATE yice_sessions SET created_at=?, last_seen_at=?, expires_at=? WHERE id=?`, created, twoMinOld, capExp, sess.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.AuthenticateSession(ctx, raw); err != nil {
		t.Fatal(err)
	}
	if err := st.DB.QueryRow(`SELECT expires_at FROM yice_sessions WHERE id=?`, sess.ID).Scan(&gotExp); err != nil {
		t.Fatal(err)
	}
	exp, _ = time.Parse(time.RFC3339, gotExp)
	createdT, _ := time.Parse(time.RFC3339, created)
	if absCap := createdT.Add(NativeSessionMax); exp.Sub(absCap).Abs() > 2*time.Second {
		t.Fatalf("absolute cap not enforced: expires=%s cap=%s", gotExp, absCap.Format(time.RFC3339))
	}
}

func TestAPITokenLastSeenThrottle(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	u, _ := setupOwner(t, st)
	raw, tok, err := st.CreateAPIToken(ctx, u.ID, "api", "read", 30)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.AuthenticateAPIToken(ctx, raw); err != nil {
		t.Fatal(err)
	}
	var first string
	if err := st.DB.QueryRow(`SELECT last_seen_at FROM yice_api_tokens WHERE id=?`, tok.ID).Scan(&first); err != nil || first == "" {
		t.Fatalf("first auth should set last_seen_at: %q err=%v", first, err)
	}
	thirty := time.Now().UTC().Add(-30 * time.Second).Format(time.RFC3339)
	if _, err := st.DB.Exec(`UPDATE yice_api_tokens SET last_seen_at=? WHERE id=?`, thirty, tok.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.AuthenticateAPIToken(ctx, raw); err != nil {
		t.Fatal(err)
	}
	var got string
	_ = st.DB.QueryRow(`SELECT last_seen_at FROM yice_api_tokens WHERE id=?`, tok.ID).Scan(&got)
	if got != thirty {
		t.Fatalf("within-minute token auth wrote last_seen_at: %s -> %s", thirty, got)
	}
	two := time.Now().UTC().Add(-2 * time.Minute).Format(time.RFC3339)
	if _, err := st.DB.Exec(`UPDATE yice_api_tokens SET last_seen_at=? WHERE id=?`, two, tok.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.AuthenticateAPIToken(ctx, raw); err != nil {
		t.Fatal(err)
	}
	_ = st.DB.QueryRow(`SELECT last_seen_at FROM yice_api_tokens WHERE id=?`, tok.ID).Scan(&got)
	if got == two {
		t.Fatal("stale token last_seen_at should be refreshed")
	}
}

func TestPoolConcurrentMixedWritesNoFailure(t *testing.T) {
	st := newTestStore(t) // pool of 4
	ctx := context.Background()
	u, _ := setupOwner(t, st)
	rawTok, _, err := st.CreateAPIToken(ctx, u.ID, "mixed", "write", 30)
	if err != nil {
		t.Fatal(err)
	}
	const workers = 8
	const iters = 6
	var wg sync.WaitGroup
	errCh := make(chan error, workers*iters*4)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				if _, err := st.CreateMemo(ctx, u.ID, &Memo{ItemCommon: ItemCommon{Title: fmt.Sprintf("pool-%d-%d", w, i)}}); err != nil {
					errCh <- fmt.Errorf("memo: %w", err)
				}
				if err := st.AddAudit(ctx, AuditLog{ActorType: "user", ActorID: u.ID, Action: "pool.probe", Result: "success"}); err != nil {
					errCh <- fmt.Errorf("audit: %w", err)
				}
				if _, _, err := st.AuthenticateAPIToken(ctx, rawTok); err != nil {
					errCh <- fmt.Errorf("auth: %w", err)
				}
				if _, _, err := st.ListTodos(ctx, u.ID, TodoFilter{Limit: 10}); err != nil {
					errCh <- fmt.Errorf("list: %w", err)
				}
			}
		}(w)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("pooled mixed workload failed: %v", err)
	}
}

func TestProjectionIndexesExist(t *testing.T) {
	st := newTestStore(t)
	want := []string{"idx_occ_owner_item", "idx_items_owner_type_updated", "idx_attachments_owner", "idx_reminders_owner_enabled"}
	for _, idx := range want {
		var name string
		err := st.DB.QueryRow(`SELECT name FROM sqlite_master WHERE type='index' AND name=?`, idx).Scan(&name)
		if err != nil || name != idx {
			t.Fatalf("index %s missing: %v", idx, err)
		}
	}
}

func TestClaimReminderJobsConcurrentNoDuplicates(t *testing.T) {
	st := newTestStore(t) // pool 4
	ctx := context.Background()
	u, _ := setupOwner(t, st)
	now := time.Now().UTC()
	nowMs := now.UnixMilli()
	const jobs = 8
	for i := 0; i < jobs; i++ {
		due := formatMillis(now.Add(-5 * time.Minute).UnixMilli())
		todo, err := st.CreateTodo(ctx, u.ID, &Todo{ItemCommon: ItemCommon{Title: fmt.Sprintf("并发提醒 %d", i)}, Status: "open", DueAt: &due, DueTZ: "UTC"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.CreateReminder(ctx, u.ID, &Reminder{ItemID: todo.ID, TriggerType: "relative", Anchor: "due", OffsetSec: 0, ChannelsMask: 1}); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := st.MaterializeReminderJobs(ctx, nowMs); err != nil || n != jobs {
		t.Fatalf("materialize n=%d err=%v", n, err)
	}
	start := make(chan struct{})
	results := make([][]*ClaimedReminderJob, 2)
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			results[i], errs[i] = st.ClaimReminderJobs(ctx, nowMs, 5*time.Minute, 20)
		}(i)
	}
	close(start)
	wg.Wait()
	seen := map[string]bool{}
	for i := 0; i < 2; i++ {
		if errs[i] != nil {
			t.Fatalf("claim %d err=%v", i, errs[i])
		}
		for _, job := range results[i] {
			if seen[job.Job.ID] {
				t.Fatalf("job %s claimed twice concurrently", job.Job.ID)
			}
			seen[job.Job.ID] = true
		}
	}
	if len(seen) != jobs {
		t.Fatalf("claimed %d unique jobs, want %d", len(seen), jobs)
	}
}

func TestReminderLeaseExpiryRedelivery(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	u, _ := setupOwner(t, st)
	now := time.Now().UTC()
	nowMs := now.UnixMilli()
	due := formatMillis(now.Add(-5 * time.Minute).UnixMilli())
	todo, err := st.CreateTodo(ctx, u.ID, &Todo{ItemCommon: ItemCommon{Title: "租约提醒"}, Status: "open", DueAt: &due, DueTZ: "UTC"})
	if err != nil {
		t.Fatal(err)
	}
	rem, err := st.CreateReminder(ctx, u.ID, &Reminder{ItemID: todo.ID, TriggerType: "relative", Anchor: "due", OffsetSec: 0, ChannelsMask: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.MaterializeReminderJobs(ctx, nowMs); err != nil {
		t.Fatal(err)
	}
	var jobID string
	if err := st.DB.QueryRow(`SELECT id FROM yice_reminder_jobs WHERE reminder_id=?`, rem.ID).Scan(&jobID); err != nil {
		t.Fatal(err)
	}
	lease := 5 * time.Minute
	first, err := st.ClaimReminderJobs(ctx, nowMs, lease, 20)
	if err != nil || len(first) != 1 || first[0].Job.ID != jobID || first[0].Job.Attempts != 1 {
		t.Fatalf("first claim: err=%v n=%d job=%+v", err, len(first), first)
	}
	// While lease is active, another claim gets nothing.
	if again, err := st.ClaimReminderJobs(ctx, nowMs+int64(time.Minute/time.Millisecond), lease, 20); err != nil || len(again) != 0 {
		t.Fatalf("active lease reused: err=%v n=%d", err, len(again))
	}
	// After lease expiry the job is reclaimed with attempts incremented.
	reclaimed, err := st.ClaimReminderJobs(ctx, nowMs+int64(6*time.Minute/time.Millisecond), lease, 20)
	if err != nil || len(reclaimed) != 1 || reclaimed[0].Job.Attempts != 2 {
		t.Fatalf("expired lease not redelivered: err=%v n=%d job=%+v", err, len(reclaimed), reclaimed)
	}
	// Exhausted attempts on an expired lease transitions to failed/lease_expired.
	expiredAt := nowMs + int64(12*time.Minute/time.Millisecond)
	if _, err := st.DB.Exec(`UPDATE yice_reminder_jobs SET status='sending', attempts=?, next_attempt_at=? WHERE id=?`, MaxJobAttempts, nowMs, jobID); err != nil {
		t.Fatal(err)
	}
	if none, err := st.ClaimReminderJobs(ctx, expiredAt, lease, 20); err != nil || len(none) != 0 {
		t.Fatalf("exhausted lease should not redeliver: err=%v n=%d", err, len(none))
	}
	var status, code string
	if err := st.DB.QueryRow(`SELECT status,last_error_code FROM yice_reminder_jobs WHERE id=?`, jobID).Scan(&status, &code); err != nil {
		t.Fatal(err)
	}
	if status != JobFailed || code != "lease_expired" {
		t.Fatalf("exhausted lease status=%s code=%s", status, code)
	}
}

func TestDSTDailyTimedExpansion(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	// 2026-03-08 02:00 America/New_York springs forward to 03:00.
	base := time.Date(2026, 3, 7, 9, 0, 0, 0, loc)
	win := ExpandWindow{
		FromDate: "2026-03-07", ToDate: "2026-03-11",
		FromMs: time.Date(2026, 3, 7, 0, 0, 0, 0, loc).UnixMilli(),
		ToMs:   time.Date(2026, 3, 11, 0, 0, 0, 0, loc).UnixMilli(),
	}
	rule := &RecurrenceRule{Freq: "DAILY", Interval: 1, TZ: "America/New_York", InvalidDatePolicy: "skip"}
	gens := ExpandRule(rule, "", base.UnixMilli(), false, 0, 3600_000, "America/New_York", win)
	if len(gens) != 4 {
		t.Fatalf("want 4 daily occurrences, got %d: %+v", len(gens), gens)
	}
	wantDates := []string{"2026-03-07", "2026-03-08", "2026-03-09", "2026-03-10"}
	for i, g := range gens {
		if g.Date != wantDates[i] {
			t.Fatalf("occurrence %d date=%s want %s", i, g.Date, wantDates[i])
		}
		local := time.UnixMilli(g.StartsAtMs).In(loc)
		if local.Hour() != 9 || local.Minute() != 0 {
			t.Fatalf("occurrence %d local time=%s, want 09:00", i, local.Format(time.RFC3339))
		}
	}
	// Crossing spring-forward keeps wall clock 09:00, so elapsed UTC is 23h.
	if d := time.Duration(gens[1].StartsAtMs-gens[0].StartsAtMs) * time.Millisecond; d != 23*time.Hour {
		t.Fatalf("spring-forward day delta=%s want 23h", d)
	}
	if d := time.Duration(gens[2].StartsAtMs-gens[1].StartsAtMs) * time.Millisecond; d != 24*time.Hour {
		t.Fatalf("normal day delta=%s want 24h", d)
	}

	// All-day daily expansion across DST must keep consecutive local dates.
	winAll := ExpandWindow{FromDate: "2026-03-07", ToDate: "2026-03-11"}
	allDay := ExpandRule(rule, "2026-03-07", 0, true, 0, 0, "America/New_York", winAll)
	if len(allDay) != 4 {
		t.Fatalf("all-day DST occurrences=%d", len(allDay))
	}
	for i, g := range allDay {
		if g.StartDate != wantDates[i] {
			t.Fatalf("all-day %d start=%s want %s", i, g.StartDate, wantDates[i])
		}
	}
}

func TestPaginationCaps(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	u, _ := setupOwner(t, st)
	for i := 0; i < 105; i++ {
		if _, err := st.CreateMemo(ctx, u.ID, &Memo{ItemCommon: ItemCommon{Title: fmt.Sprintf("分页测试 %d", i)}}); err != nil {
			t.Fatal(err)
		}
	}
	res, err := st.Search(ctx, u.ID, SearchQuery{Q: "分页测试", Limit: 999})
	if err != nil {
		t.Fatal(err)
	}
	if res.Limit != 100 || len(res.Results) > 100 {
		t.Fatalf("search limit cap violated: limit=%d n=%d", res.Limit, len(res.Results))
	}
	// Session listing clamps to 500 instead of silently resetting to 200.
	for i := 0; i < 505; i++ {
		if _, _, err := st.CreateSession(ctx, u.ID, ClientWeb, fmt.Sprintf("dev-%d", i), "UA", "127.0.0.1", 0); err != nil {
			t.Fatalf("create session %d: %v", i, err)
		}
	}
	sessions, err := st.ListSessions(ctx, u.ID, SessionFilter{Limit: 999})
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 500 {
		t.Fatalf("ListSessions limit cap len=%d want 500", len(sessions))
	}
	// Negative offsets are harmless (clamped by search).
	res, err = st.Search(ctx, u.ID, SearchQuery{Q: "分页测试", Limit: 5, Offset: -10})
	if err != nil || res.Offset != 0 {
		t.Fatalf("search negative offset: offset=%d err=%v", res.Offset, err)
	}
}

func TestBulkEmptySetsAndChunkBoundaries(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	u, _ := setupOwner(t, st)
	if out, total, err := st.ListTodos(ctx, u.ID, TodoFilter{Limit: 100}); err != nil || len(out) != 0 || total != 0 {
		t.Fatalf("empty todos: n=%d total=%d err=%v", len(out), total, err)
	}
	if out, total, err := st.ListMemos(ctx, u.ID, 100, 0); err != nil || len(out) != 0 || total != 0 {
		t.Fatalf("empty memos: n=%d total=%d err=%v", len(out), total, err)
	}
	if out, total, err := st.ListDiaries(ctx, u.ID, "", "", 100, 0); err != nil || len(out) != 0 || total != 0 {
		t.Fatalf("empty diaries: n=%d total=%d err=%v", len(out), total, err)
	}
	if out, total, err := st.ListEvents(ctx, u.ID, 100, 0); err != nil || len(out) != 0 || total != 0 {
		t.Fatalf("empty events: n=%d total=%d err=%v", len(out), total, err)
	}
	if out, total, err := st.ListLedgerEntries(ctx, u.ID, LedgerFilter{Limit: 100}); err != nil || len(out) != 0 || total != 0 {
		t.Fatalf("empty ledger: n=%d total=%d err=%v", len(out), total, err)
	}
	if out, total, err := st.ListSubscriptions(ctx, u.ID, "", 100, 0); err != nil || len(out) != 0 || total != 0 {
		t.Fatalf("empty subs: n=%d total=%d err=%v", len(out), total, err)
	}
	if res, err := st.Search(ctx, u.ID, SearchQuery{Q: "不存在", Limit: 20}); err != nil || res.Total != 0 || len(res.Results) != 0 {
		t.Fatalf("empty search: %+v err=%v", res, err)
	}
	if boot, err := st.SyncBootstrap(ctx, u.ID); err != nil || len(boot.Entities) != 0 {
		t.Fatalf("empty bootstrap: n=%d err=%v", len(boot.Entities), err)
	}
	if ch, next, more, _, err := st.SyncPull(ctx, u.ID, 0, 200); err != nil || len(ch) != 0 || next != 0 || more {
		t.Fatalf("empty pull: n=%d next=%d more=%v err=%v", len(ch), next, more, err)
	}
	// Chunk helper must not invoke callback for an empty ID set.
	called := false
	if err := forEachIDChunk(nil, func(string, []any) error { called = true; return nil }); err != nil || called {
		t.Fatalf("empty chunk called=%v err=%v", called, err)
	}
	// Exactly 400 IDs = one chunk; 401 = two chunks.
	countChunks := func(n int) int {
		ids := make([]string, n)
		for i := range ids {
			ids[i] = fmt.Sprintf("id-%d", i)
		}
		chunks := 0
		_ = forEachIDChunk(ids, func(ph string, args []any) error {
			if len(args) == 0 || strings.Count(ph, "?") != len(args) {
				t.Fatalf("bad placeholders/args: %q %d", ph, len(args))
			}
			chunks++
			return nil
		})
		return chunks
	}
	if got := countChunks(400); got != 1 {
		t.Fatalf("400 ids chunks=%d", got)
	}
	if got := countChunks(401); got != 2 {
		t.Fatalf("401 ids chunks=%d", got)
	}
}

func TestSyncCursorAndIdempotencyBoundaries(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	u, _ := setupOwner(t, st)
	if _, err := st.CreateMemo(ctx, u.ID, &Memo{ItemCommon: ItemCommon{Title: "cursor"}}); err != nil {
		t.Fatal(err)
	}
	maxSeq, err := st.maxChangeSeq(ctx, u.ID)
	if err != nil || maxSeq == 0 {
		t.Fatalf("maxSeq=%d err=%v", maxSeq, err)
	}
	ch, next, more, _, err := st.SyncPull(ctx, u.ID, maxSeq, 200)
	if err != nil || len(ch) != 0 || next != maxSeq || more {
		t.Fatalf("pull at max cursor: n=%d next=%d more=%v err=%v", len(ch), next, more, err)
	}
	if _, _, _, _, err := st.SyncPull(ctx, u.ID, maxSeq+1, 200); !errors.Is(err, ErrCursorExpired) {
		t.Fatalf("cursor > maxSeq: want cursor_expired, got %v", err)
	}
	if _, _, _, _, err := st.SyncPull(ctx, u.ID, -1, 200); !errors.Is(err, ErrInvalid) {
		t.Fatalf("negative cursor: want invalid, got %v", err)
	}

	// Idempotency state transitions.
	claim, err := st.ClaimIdempotency(ctx, u.ID, "k1", "POST /x", "hash-a", time.Minute)
	if err != nil || !claim.Acquired {
		t.Fatalf("claim1: %+v err=%v", claim, err)
	}
	claim2, err := st.ClaimIdempotency(ctx, u.ID, "k1", "POST /x", "hash-a", time.Minute)
	if err != nil || !claim2.Processing {
		t.Fatalf("claim2 should be processing: %+v err=%v", claim2, err)
	}
	mismatch, err := st.ClaimIdempotency(ctx, u.ID, "k1", "POST /x", "hash-b", time.Minute)
	if err != nil || !mismatch.RequestHashMismatch {
		t.Fatalf("mismatched hash: %+v err=%v", mismatch, err)
	}
	if err := st.CompleteIdempotency(ctx, u.ID, "k1", "POST /x", "wrong-hash", 200, []byte(`{}`), time.Hour); !errors.Is(err, ErrConflict) {
		t.Fatalf("complete with wrong hash: %v", err)
	}
	if err := st.CompleteIdempotency(ctx, u.ID, "k1", "POST /x", "hash-a", 200, []byte(`{"ok":true}`), time.Hour); err != nil {
		t.Fatal(err)
	}
	replay, err := st.GetIdempotency(ctx, u.ID, "k1", "POST /x")
	if err != nil || replay.Body != `{"ok":true}` || replay.State != "completed" {
		t.Fatalf("replay: %+v err=%v", replay, err)
	}
	claim3, err := st.ClaimIdempotency(ctx, u.ID, "k1", "POST /x", "hash-a", time.Minute)
	if err != nil || claim3.Acquired || claim3.Existing == nil || claim3.Existing.Body != `{"ok":true}` {
		t.Fatalf("completed replay claim: %+v err=%v", claim3, err)
	}
	// Route isolation: same key different route is a separate claim.
	other, err := st.ClaimIdempotency(ctx, u.ID, "k1", "POST /y", "hash-a", time.Minute)
	if err != nil || !other.Acquired {
		t.Fatalf("route isolation: %+v err=%v", other, err)
	}
	// Expired processing claim can be reclaimed.
	expired := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)
	if _, err := st.DB.Exec(`UPDATE yice_idempotency SET expires_at=? WHERE owner_id=? AND key='k1' AND route='POST /y'`, expired, u.ID); err != nil {
		t.Fatal(err)
	}
	reclaim, err := st.ClaimIdempotency(ctx, u.ID, "k1", "POST /y", "hash-new", time.Minute)
	if err != nil || !reclaim.Acquired {
		t.Fatalf("expired claim should be reclaimed: %+v err=%v", reclaim, err)
	}
}

func TestRecoverInterruptedRestoreArtifacts(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "yice.db")
	oldPath := RestoreOldPath(dbPath)
	tmpPath := RestoreTmpPath(dbPath)

	// Crash state A: old db moved aside (with WAL sidecar) before tmp installed.
	if err := os.WriteFile(oldPath, []byte("old-main"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldPath+"-wal", []byte("old-wal"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tmpPath, []byte("new-main"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RecoverInterruptedRestore(dbPath); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(dbPath); err != nil || string(b) != "old-main" {
		t.Fatalf("old db not restored: %q err=%v", b, err)
	}
	if b, err := os.ReadFile(dbPath + "-wal"); err != nil || string(b) != "old-wal" {
		t.Fatalf("old wal not restored: %q err=%v", b, err)
	}
	if _, err := os.Stat(tmpPath); !os.IsNotExist(err) {
		t.Fatalf("tmp should be removed: %v", err)
	}

	// Crash state B: new db installed, stale old/tmp leftovers cleaned up.
	if err := os.WriteFile(oldPath, []byte("old-main"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tmpPath, []byte("tmp"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RecoverInterruptedRestore(dbPath); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(dbPath); err != nil || string(b) != "old-main" {
		t.Fatalf("installed db changed: %q err=%v", b, err)
	}
	for _, p := range []string{oldPath, oldPath + "-wal", oldPath + "-shm", tmpPath} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("leftover %s not cleaned: %v", p, err)
		}
	}
}

func TestAttachmentDecodeSemaphoreCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// Fill the decode semaphore so a canceled caller must fail immediately.
	for i := 0; i < cap(attachmentDecodeSem); i++ {
		attachmentDecodeSem <- struct{}{}
	}
	defer func() {
		for i := 0; i < cap(attachmentDecodeSem); i++ {
			<-attachmentDecodeSem
		}
	}()
	start := time.Now()
	_, _, _, err := detectImageMimeBounded(ctx, []byte("not-an-image"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("canceled decode wait took %s", time.Since(start))
	}
}
