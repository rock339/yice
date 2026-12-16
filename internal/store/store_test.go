package store

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"yice/internal/auth"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "yice.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func setupOwner(t *testing.T, st *Store) (*User, string) {
	t.Helper()
	ctx := context.Background()
	raw, created, err := st.EnsureSetupToken(ctx, time.Hour)
	if err != nil || !created {
		t.Fatalf("ensure setup token: created=%v err=%v", created, err)
	}
	u, err := st.SetupOwner(ctx, raw, "owner", "owner@example.com", "password12345")
	if err != nil {
		t.Fatalf("setup owner: %v", err)
	}
	return u, raw
}

func ptrS(s string) *string { return &s }
func ptrI(i int) *int       { return &i }

func TestSetupSingleOwnerAndAccountLifecycle(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	u, raw := setupOwner(t, st)
	if u.Username != "owner" || u.Role != "owner" || u.Email == nil || *u.Email != "owner@example.com" {
		t.Fatalf("bad owner: %+v", u)
	}
	if ok, _ := st.IsInitialized(ctx); !ok {
		t.Fatal("should be initialized")
	}
	if _, err := st.CreateSetupToken(ctx, time.Hour); !errors.Is(err, ErrConflict) {
		t.Fatalf("setup token after init: %v", err)
	}
	if _, err := st.SetupOwner(ctx, raw, "other", "", "password12345"); !errors.Is(err, ErrConflict) {
		t.Fatalf("second setup should conflict: %v", err)
	}
	// Login by username or email.
	for _, login := range []string{"owner", "owner@example.com", "OWNER@example.com"} {
		if _, err := st.Authenticate(ctx, login, "password12345"); err != nil {
			t.Fatalf("authenticate %s: %v", login, err)
		}
	}
	// Lockout after repeated failures.
	for i := 0; i < 5; i++ {
		if _, err := st.Authenticate(ctx, "owner", "wrongpassword"); !errors.Is(err, ErrUnauthorized) {
			t.Fatalf("failure %d: %v", i, err)
		}
	}
	if _, err := st.Authenticate(ctx, "owner", "password12345"); !errors.Is(err, ErrAccountLocked) {
		t.Fatalf("expected locked, got %v", err)
	}
	if _, err := st.DB.ExecContext(ctx, `UPDATE yice_users SET locked_until=NULL WHERE id=?`, u.ID); err != nil {
		t.Fatal(err)
	}
	// Sessions: web 12h/24h, native 30d/90d.
	rawWeb, web, err := st.CreateSession(ctx, u.ID, ClientWeb, "Chrome", "UA", "127.0.0.1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if web.ClientKind != ClientWeb || web.CSRFToken == "" {
		t.Fatalf("bad web session: %+v", web)
	}
	rawNative, native, err := st.CreateSession(ctx, u.ID, ClientIOS, "iPhone", "UA", "127.0.0.1", 0)
	if err != nil {
		t.Fatal(err)
	}
	created, _ := time.Parse(time.RFC3339, native.CreatedAt)
	expires, _ := time.Parse(time.RFC3339, native.ExpiresAt)
	if d := expires.Sub(created); d < 29*24*time.Hour || d > 31*24*time.Hour {
		t.Fatalf("native expiry window: %v", d)
	}
	sess, gotU, err := st.AuthenticateSession(ctx, rawNative)
	if err != nil || sess.ID != native.ID || gotU.ID != u.ID {
		t.Fatalf("auth session: %v", err)
	}
	if _, _, err := st.AuthenticateSession(ctx, rawWeb); err != nil {
		t.Fatalf("auth web: %v", err)
	}
	// Revoke behavior.
	if _, err := st.RevokeSession(ctx, web.ID, u.ID, "test"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.AuthenticateSession(ctx, rawWeb); !errors.Is(err, ErrSessionRevoked) {
		t.Fatalf("expected session_revoked, got %v", err)
	}
	// API tokens: default 90 days, scopes validated.
	rawPat, pat, err := st.CreateAPIToken(ctx, u.ID, "cli", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if pat.Scopes != "write" || pat.ExpiresAt == nil {
		t.Fatalf("bad token: %+v", pat)
	}
	if exp, _ := time.Parse(time.RFC3339, *pat.ExpiresAt); exp.Sub(time.Now()) < 88*24*time.Hour {
		t.Fatalf("default expiry not 90d: %v", exp)
	}
	if _, _, err := st.CreateAPIToken(ctx, u.ID, "bad", "admin", 1); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected scope validation, got %v", err)
	}
	if _, err := st.RevokeAPIToken(ctx, pat.ID, u.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.AuthenticateAPIToken(ctx, rawPat); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("revoked token should fail, got %v", err)
	}

	// Change password rotates current session token, revokes others & recovery tokens.
	rawOther, _, _ := st.CreateSession(ctx, u.ID, ClientMacOS, "Mac", "UA", "127.0.0.1", 0)
	rawRec, _, _ := st.CreateRecoveryToken(ctx, u.ID, time.Minute)
	rotated, err := st.ChangePassword(ctx, u.ID, "password12345", "newpassword123", native.ID)
	if err != nil {
		t.Fatalf("change password: %v", err)
	}
	if rotated == "" || rotated == rawNative {
		t.Fatal("session token should be rotated")
	}
	if _, _, err := st.AuthenticateSession(ctx, rawNative); err == nil {
		t.Fatal("old native token should fail")
	}
	if _, _, err := st.AuthenticateSession(ctx, rotated); err != nil {
		t.Fatalf("rotated token should work: %v", err)
	}
	if _, _, err := st.AuthenticateSession(ctx, rawOther); !errors.Is(err, ErrSessionRevoked) {
		t.Fatalf("other session should be revoked: %v", err)
	}
	if _, err := st.ResetPasswordWithToken(ctx, rawRec, "anotherpass123"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("unused recovery token should be invalidated by password change, got %v", err)
	}
	// Reset with recovery token revokes all sessions + tokens.
	rawPat2, _, _ := st.CreateAPIToken(ctx, u.ID, "cli2", "read", 30)
	rec2, _, err := st.CreateRecoveryToken(ctx, u.ID, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ResetPasswordWithToken(ctx, rec2, "resetpassword123"); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if _, _, err := st.AuthenticateSession(ctx, rotated); !errors.Is(err, ErrSessionRevoked) {
		t.Fatalf("session should be revoked after reset: %v", err)
	}
	if _, _, err := st.AuthenticateAPIToken(ctx, rawPat2); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("token should be revoked after reset: %v", err)
	}
	// Disable: correct password -> account_disabled; wrong password -> unauthorized.
	if _, err := st.SetOwnerDisabled(ctx, u.ID, true, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Authenticate(ctx, "owner", "resetpassword123"); !errors.Is(err, ErrAccountDisabled) {
		t.Fatalf("expected account_disabled, got %v", err)
	}
	if _, err := st.SetOwnerDisabled(ctx, u.ID, false, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Authenticate(ctx, "owner", "resetpassword123"); err != nil {
		t.Fatalf("re-enabled login: %v", err)
	}
	// Delete account clears everything and returns to setup state.
	_, _ = st.CreateMemo(ctx, u.ID, &Memo{ItemCommon: ItemCommon{Title: "x"}})
	newRaw, err := st.DeleteOwnerAccount(ctx, u.ID)
	if err != nil {
		t.Fatalf("delete owner: %v", err)
	}
	if newRaw == "" {
		t.Fatal("expected new setup token")
	}
	if ok, _ := st.IsInitialized(ctx); ok {
		t.Fatal("should be uninitialized after delete")
	}
	all, _ := st.ExportAllItems(ctx, u.ID, true)
	if len(all) != 0 {
		t.Fatalf("items not cleared: %d", len(all))
	}
	logs, _ := st.ListAudit(ctx, AuditFilter{Limit: 10})
	if len(logs) != 1 || logs[0].Action != "account_deleted" {
		t.Fatalf("expected single account_deleted audit, got %+v", logs)
	}
}

func TestTypedResourcesDiaryLedgerSubscription(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	u, _ := setupOwner(t, st)

	// Dictionaries.
	list, err := st.CreateList(ctx, u.ID, &List{Name: "工作"})
	if err != nil {
		t.Fatal(err)
	}
	acc, err := st.CreateAccount(ctx, u.ID, &Account{Name: "现金", Kind: "cash", Currency: "CNY"})
	if err != nil {
		t.Fatal(err)
	}
	cat, err := st.CreateCategory(ctx, u.ID, &Category{Name: "餐饮", Direction: "expense"})
	if err != nil {
		t.Fatal(err)
	}
	tag, err := st.CreateTag(ctx, u.ID, &Tag{Name: "重要"})
	if err != nil {
		t.Fatal(err)
	}

	// Todo fields + If-Match conflict.
	todo, err := st.CreateTodo(ctx, u.ID, &Todo{
		ItemCommon: ItemCommon{Title: "交房租", TagIDs: []string{tag.ID}},
		ListID:     &list.ID, Status: "open", DueDate: ptrS("2026-12-20"), DueTZ: "Asia/Shanghai",
		Priority: 2,
	})
	if err != nil {
		t.Fatalf("create todo: %v", err)
	}
	if todo.Rev != 1 || todo.ListID == nil || *todo.ListID != list.ID || len(todo.TagIDs) != 1 {
		t.Fatalf("todo: %+v", todo)
	}
	if _, err := st.UpdateTodo(ctx, u.ID, todo.ID, 99, &Todo{ItemCommon: ItemCommon{Title: "x"}}); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("expected version conflict, got %v", err)
	}
	updated, err := st.UpdateTodo(ctx, u.ID, todo.ID, 1, &Todo{ItemCommon: ItemCommon{Title: "交房租!", TagIDs: []string{tag.ID}}, ListID: &list.ID, Status: "open", DueDate: ptrS("2026-12-21"), DueTZ: "Asia/Shanghai", Priority: 3})
	if err != nil || updated.Rev != 2 {
		t.Fatalf("update todo: %v %+v", err, updated)
	}
	if _, err := st.CreateTodo(ctx, u.ID, &Todo{ItemCommon: ItemCommon{Title: "bad"}, DueDate: ptrS("2026-12-20"), DueAt: ptrS("2026-12-20T00:00:00Z")}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("due date + due_at should be invalid: %v", err)
	}
	// Validation: UUIDv7 required when id supplied.
	if _, err := st.CreateMemo(ctx, u.ID, &Memo{ItemCommon: ItemCommon{ID: "not-a-uuid", Title: "x"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad id should be invalid: %v", err)
	}

	// Diary unique + tombstone revive.
	d1, err := st.CreateDiary(ctx, u.ID, &Diary{ItemCommon: ItemCommon{Title: "第一天"}, DiaryDate: "2026-12-17"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateDiary(ctx, u.ID, &Diary{ItemCommon: ItemCommon{Title: "重复"}, DiaryDate: "2026-12-17"}); !errors.Is(err, ErrDiaryDateTaken) {
		t.Fatalf("expected diary_date_taken, got %v", err)
	}
	if _, err := st.DeleteItem(ctx, u.ID, d1.ID, TypeDiary, d1.Rev); err != nil {
		t.Fatal(err)
	}
	revived, err := st.CreateDiary(ctx, u.ID, &Diary{ItemCommon: ItemCommon{Title: "复活"}, DiaryDate: "2026-12-17"})
	if err != nil {
		t.Fatalf("revive diary: %v", err)
	}
	if revived.ID != d1.ID || revived.DeletedAt != nil || revived.Title != "复活" {
		t.Fatalf("diary should revive original item: %+v", revived)
	}

	// Event all-day half-open & timed validation.
	ev, err := st.CreateEvent(ctx, u.ID, &Event{ItemCommon: ItemCommon{Title: "全天"}, AllDay: true, StartDate: ptrS("2026-12-24"), TZ: "Asia/Shanghai"})
	if err != nil {
		t.Fatal(err)
	}
	if ev.EndDate == nil || *ev.EndDate != "2026-12-25" {
		t.Fatalf("all-day default end_date: %+v", ev.EndDate)
	}
	if _, err := st.CreateEvent(ctx, u.ID, &Event{ItemCommon: ItemCommon{Title: "坏"}, StartsAt: ptrS("2026-12-24T10:00:00Z"), EndsAt: ptrS("2026-12-24T09:00:00Z")}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("timed event order validation: %v", err)
	}
	if _, err := st.CreateEvent(ctx, u.ID, &Event{ItemCommon: ItemCommon{Title: "坏规则"}, AllDay: true, StartDate: ptrS("2026-12-24"), Recurrence: &RecurrenceRule{Freq: "MONTHLY", Byday: BydayList{"MO"}}}); !errors.Is(err, ErrUnsupportedRecurrence) {
		t.Fatalf("expected unsupported_recurrence, got %v", err)
	}

	// Ledger: void, unique settlement.
	led, err := st.CreateLedgerEntry(ctx, u.ID, &LedgerEntry{ItemCommon: ItemCommon{Title: "午饭"}, OccurredDate: "2026-12-17", Direction: "expense", AmountMinor: 3500, Currency: "CNY", AccountID: &acc.ID, CategoryID: &cat.ID})
	if err != nil {
		t.Fatal(err)
	}
	voided, err := st.VoidLedgerEntry(ctx, u.ID, led.ID, led.Rev)
	if err != nil || voided.VoidedAt == nil {
		t.Fatalf("void ledger: %v %+v", err, voided)
	}
	if _, err := st.UpdateLedgerEntry(ctx, u.ID, led.ID, voided.Rev, &LedgerEntry{ItemCommon: ItemCommon{Title: "改"}, OccurredDate: "2026-12-17", Direction: "expense", AmountMinor: 1, Currency: "CNY"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("voided entry edit should conflict: %v", err)
	}

	// Subscription with versioned terms.
	sub, err := st.CreateSubscription(ctx, u.ID, &Subscription{
		ItemCommon: ItemCommon{Title: "云盘"}, Status: "active", StartDate: "2026-01-01", TZ: "Asia/Shanghai",
		AccountID: &acc.ID, CategoryID: &cat.ID,
		Terms: []SubscriptionTerm{{EffectiveFrom: "2026-01-01", AmountMinor: 1200, Currency: "CNY", Freq: "MONTHLY", Interval: 1, MonthEndPolicy: "clamp", TZ: "Asia/Shanghai"}},
	})
	if err != nil {
		t.Fatalf("create subscription: %v", err)
	}
	if len(sub.Terms) != 1 || sub.CurrentTerm == nil || sub.CurrentTerm.AmountMinor != 1200 {
		t.Fatalf("terms: %+v", sub.Terms)
	}
	// Add new term effective later; history untouched.
	sub2, err := st.AddSubscriptionTerm(ctx, u.ID, sub.ID, &SubscriptionTerm{EffectiveFrom: "2026-12-01", AmountMinor: 1500, Currency: "CNY", Freq: "MONTHLY", Interval: 1, MonthEndPolicy: "clamp", TZ: "Asia/Shanghai"})
	if err != nil {
		t.Fatalf("add term: %v", err)
	}
	if len(sub2.Terms) != 2 || sub2.Terms[0].AmountMinor != 1200 || sub2.Terms[1].AmountMinor != 1500 {
		t.Fatalf("term history rewritten: %+v", sub2.Terms)
	}
	// Settle once; second settle conflicts; void frees it.
	entry, err := st.SettleSubscription(ctx, u.ID, sub.ID, "2026-12-01", "", "note", nil, nil)
	if err != nil {
		t.Fatalf("settle: %v", err)
	}
	if entry.AmountMinor != 1500 || entry.SubscriptionID == nil || *entry.SubscriptionID != sub.ID || *entry.PeriodKey != "2026-12-01" {
		t.Fatalf("settle fields: %+v", entry)
	}
	if _, err := st.SettleSubscription(ctx, u.ID, sub.ID, "2026-12-01", "", "", nil, nil); !errors.Is(err, ErrOccurrenceSettled) {
		t.Fatalf("double settle should fail: %v", err)
	}
	if _, err := st.VoidLedgerEntry(ctx, u.ID, entry.ID, entry.Rev); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SettleSubscription(ctx, u.ID, sub.ID, "2026-12-01", "", "again", nil, nil); err != nil {
		t.Fatalf("settle after voiding previous entry should work: %v", err)
	}

	// Memo + archive dictionaries.
	m, err := st.CreateMemo(ctx, u.ID, &Memo{ItemCommon: ItemCommon{Title: "灵感", BodyMD: "内容"}})
	if err != nil || m.Type != TypeMemo {
		t.Fatalf("memo: %v %+v", err, m)
	}
	arch, err := st.ArchiveTag(ctx, u.ID, tag.ID, 1)
	if err != nil || arch.ArchivedAt == nil || arch.Rev != 2 {
		t.Fatalf("archive tag: %v %+v", err, arch)
	}
}

func TestOccurrencesProjectionSemantics(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	u, _ := setupOwner(t, st)

	ev, err := st.CreateEvent(ctx, u.ID, &Event{
		ItemCommon: ItemCommon{Title: "站会"}, TZ: "UTC",
		StartsAt: ptrS("2026-01-05T09:00:00Z"), EndsAt: ptrS("2026-01-05T09:30:00Z"),
		Recurrence: &RecurrenceRule{Freq: "WEEKLY", Interval: 1, Byday: BydayList{"MO", "WE"}, Count: ptrI(3), TZ: "UTC", InvalidDatePolicy: "skip"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Skip second occurrence (Jan 7), override third (Jan 12).
	key2 := "2026-01-07T09:00:00:" + ev.ID
	key3 := "2026-01-12T09:00:00:" + ev.ID
	if _, err := st.SkipOccurrence(ctx, u.ID, ev.ID, TypeEvent, key2); err != nil {
		t.Fatalf("skip: %v", err)
	}
	if _, err := st.OverrideEventOccurrence(ctx, u.ID, ev.ID, key3, ptrS("2026-01-13T10:00:00Z"), ptrS("2026-01-13T11:00:00Z"), nil, nil); err != nil {
		t.Fatalf("override: %v", err)
	}
	todo, err := st.CreateTodo(ctx, u.ID, &Todo{
		ItemCommon: ItemCommon{Title: "每日站会记录"}, DueAt: ptrS("2026-01-05T09:00:00Z"), DueTZ: "UTC",
		Recurrence: &RecurrenceRule{Freq: "DAILY", Interval: 1, Count: ptrI(2), TZ: "UTC", InvalidDatePolicy: "skip"},
	})
	if err != nil {
		t.Fatal(err)
	}
	ep, _ := st.ProjectionEpoch(ctx)
	// Complete first occurrence of recurring todo.
	if _, err := st.CompleteTodo(ctx, u.ID, todo.ID, "2026-01-05T09:00:00:"+todo.ID); err != nil {
		t.Fatalf("complete: %v", err)
	}
	ep2, _ := st.ProjectionEpoch(ctx)
	if ep2 <= ep {
		t.Fatalf("projection_epoch should increment: %d -> %d", ep, ep2)
	}
	// Subscription monthly terms with clamp.
	sub, err := st.CreateSubscription(ctx, u.ID, &Subscription{
		ItemCommon: ItemCommon{Title: "会员"}, StartDate: "2026-01-31", TZ: "UTC", Status: "active",
		Terms: []SubscriptionTerm{{EffectiveFrom: "2026-01-31", AmountMinor: 1000, Currency: "CNY", Freq: "MONTHLY", Interval: 1, MonthEndPolicy: "clamp", TZ: "UTC"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateDiary(ctx, u.ID, &Diary{ItemCommon: ItemCommon{Title: "日记"}, DiaryDate: "2026-01-07"}); err != nil {
		t.Fatal(err)
	}
	led, _ := st.CreateLedgerEntry(ctx, u.ID, &LedgerEntry{ItemCommon: ItemCommon{Title: "咖啡"}, OccurredDate: "2026-01-08", Direction: "expense", AmountMinor: 2000, Currency: "CNY"})
	if _, err := st.VoidLedgerEntry(ctx, u.ID, led.ID, led.Rev); err != nil {
		t.Fatal(err)
	}

	// Schema check: no title/body/reminder state columns in yice_occurrences.
	rows, err := st.DB.Query(`PRAGMA table_info(yice_occurrences)`)
	if err != nil {
		t.Fatal(err)
	}
	cols := map[string]bool{}
	for rows.Next() {
		var cid, notnull, pk int
		var name, ctype string
		var dflt any
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			t.Fatal(err)
		}
		cols[name] = true
	}
	rows.Close()
	for _, forbidden := range []string{"title", "body_md", "reminder_id", "fired_at", "reminder_status", "reminded_at"} {
		if cols[forbidden] {
			t.Fatalf("yice_occurrences must not contain %s", forbidden)
		}
	}
	for _, required := range []string{"occurrence_key", "owner_id", "item_id", "type", "anchor_kind", "time_shape", "start_date", "end_date", "starts_at", "ends_at", "tz", "state", "source_rev"} {
		if !cols[required] {
			t.Fatalf("yice_occurrences missing column %s", required)
		}
	}

	// Query Jan 2026 (within rolling window relative to now? now is 2026-12; yes within 1y-2y).
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	occs, err := st.QueryOccurrences(ctx, u.ID, from.UnixMilli(), to.UnixMilli(), "UTC", []string{"event", "todo", "subscription", "occurred"})
	if err != nil {
		t.Fatalf("query occurrences: %v", err)
	}
	// Event: Jan5 + Jan12 overridden to Jan13 (Jan7 skipped) = 2.
	// Todo: Jan5 (done) + Jan6 (open) = 2. Subscription clamp: Jan31, Feb28 (Feb out of range) = 1.
	// Occurred layer: diary Jan7; ledger voided excluded; memo created now not in Jan.
	var eventCount, todoCount, subCount, diaryCount, ledgerCount int
	for _, o := range occs {
		switch o.Type {
		case TypeEvent:
			eventCount++
			if o.OccurrenceKey == key3 {
				if o.TimeShape != TimeShapeInstant || o.StartsAt == nil || *o.StartsAt != "2026-01-13T10:00:00Z" {
					t.Fatalf("override not applied: %+v", o)
				}
			}
		case TypeTodo:
			todoCount++
			if o.OccurrenceKey == "2026-01-05T09:00:00:"+todo.ID && o.State != "done" {
				t.Fatalf("completed todo occurrence state: %+v", o)
			}
			if o.OccurrenceKey == "2026-01-06T09:00:00:"+todo.ID && o.State != "open" {
				t.Fatalf("open todo occurrence state: %+v", o)
			}
		case TypeSubscription:
			subCount++
			if o.StartDate == nil || *o.StartDate != "2026-01-31" || o.State != "unsettled" || o.AnchorKind != AnchorDerived {
				t.Fatalf("subscription occurrence: %+v", o)
			}
		case TypeDiary:
			diaryCount++
			if o.TimeShape != TimeShapeDate || o.StartDate == nil || *o.StartDate != "2026-01-07" {
				t.Fatalf("diary occurrence: %+v", o)
			}
		case TypeLedgerEntry:
			ledgerCount++
		}
	}
	if eventCount != 2 || todoCount != 2 || subCount != 1 || diaryCount != 1 || ledgerCount != 0 {
		t.Fatalf("counts event=%d todo=%d sub=%d diary=%d ledger=%d", eventCount, todoCount, subCount, diaryCount, ledgerCount)
	}
	// Default layers exclude occurred.
	occsDefault, err := st.QueryOccurrences(ctx, u.ID, from.UnixMilli(), to.UnixMilli(), "UTC", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range occsDefault {
		if o.Type == TypeDiary || o.Type == TypeMemo || o.Type == TypeLedgerEntry {
			t.Fatalf("occurred layer should be off by default: %+v", o)
		}
	}
	// Range > 1 year rejected.
	if _, err := st.QueryOccurrences(ctx, u.ID, from.UnixMilli(), from.AddDate(2, 0, 0).UnixMilli(), "UTC", nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected range error, got %v", err)
	}
	// Settle subscription occurrence changes state to settled.
	if _, err := st.SettleSubscription(ctx, u.ID, sub.ID, "2026-01-31", "", "", nil, nil); err != nil {
		t.Fatal(err)
	}
	occs2, _ := st.QueryOccurrences(ctx, u.ID, from.UnixMilli(), to.UnixMilli(), "UTC", []string{"subscription"})
	if len(occs2) != 1 || occs2[0].State != "settled" {
		t.Fatalf("settled projection: %+v", occs2)
	}
	_ = ep2
}

func TestSyncProtocolStore(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	u, _ := setupOwner(t, st)
	// Ensure change log starts empty.
	changes, cur, hasMore, _, err := st.SyncPull(ctx, u.ID, 0, 100)
	if err != nil || len(changes) != 0 || cur != 0 || hasMore {
		t.Fatalf("initial pull: %v changes=%d cur=%d", err, len(changes), cur)
	}
	// Push create todo + memo with op_ids.
	id1 := auth.NewUUIDv7()
	id2 := auth.NewUUIDv7()
	res, epoch2, err := st.SyncPush(ctx, u.ID, []Mutation{
		{OpID: "op-1", Kind: KindItem, ID: id1, Op: "upsert", BaseRev: 0, Data: json.RawMessage(`{"type":"todo","title":"同步待办","due_date":"2026-12-20","due_tz":"UTC"}`)},
		{OpID: "op-2", Kind: KindItem, ID: id2, Op: "upsert", BaseRev: 0, Data: json.RawMessage(`{"type":"memo","title":"同步备忘","body_md":"hello"}`)},
	})
	if err != nil || len(res) != 2 || res[0].Status != "applied" || res[1].Status != "applied" {
		t.Fatalf("push create: %v %+v", err, res)
	}
	if res[0].Rev != 1 || res[1].Rev != 1 {
		t.Fatalf("revs: %+v", res)
	}
	if epoch2 == 0 {
		t.Fatal("epoch should be present")
	}
	// Replaying same op_ids returns identical results (op_id persisted).
	res2, _, err := st.SyncPush(ctx, u.ID, []Mutation{
		{OpID: "op-1", Kind: KindItem, ID: id1, Op: "upsert", BaseRev: 0, Data: json.RawMessage(`{"type":"todo","title":"同步待办","due_date":"2026-12-20","due_tz":"UTC"}`)},
	})
	if err != nil || res2[0].Status != "applied" || res2[0].Rev != 1 {
		t.Fatalf("op_id replay: %v %+v", err, res2)
	}
	// Same op_id with different body rejected.
	res3, _, _ := st.SyncPush(ctx, u.ID, []Mutation{
		{OpID: "op-1", Kind: KindItem, ID: id1, Op: "upsert", BaseRev: 0, Data: json.RawMessage(`{"type":"memo","title":"不同"}`)},
	})
	if res3[0].Status != "rejected" || res3[0].Error != "op_id_reused" {
		t.Fatalf("op_id reuse: %+v", res3[0])
	}
	// Pull incremental cursor.
	ch, next, hasMore, _, err := st.SyncPull(ctx, u.ID, 0, 1)
	if err != nil || len(ch) != 1 || !hasMore || next != ch[0].Seq {
		t.Fatalf("pull page: %v len=%d next=%d hasMore=%v", err, len(ch), next, hasMore)
	}
	ch2, next2, hasMore2, _, err := st.SyncPull(ctx, u.ID, next, 10)
	if err != nil || len(ch2) != 1 || hasMore2 || next2 <= next {
		t.Fatalf("pull page2: %v len=%d", err, len(ch2))
	}
	if ch[0].Kind != KindItem || ch[0].Data == nil {
		t.Fatalf("change payload missing: %+v", ch[0])
	}
	// Stale base_rev conflicts and returns current.
	resStale, _, _ := st.SyncPush(ctx, u.ID, []Mutation{
		{OpID: "op-3", Kind: KindItem, ID: id1, Op: "upsert", BaseRev: 0, Data: json.RawMessage(`{"type":"todo","title":"覆盖","due_date":"2026-12-20","due_tz":"UTC"}`)},
	})
	if resStale[0].Status != "conflict" || resStale[0].Error != "version_conflict" || resStale[0].Current == nil {
		t.Fatalf("expected conflict with current: %+v", resStale[0])
	}
	// Update with correct base_rev, then delete (tombstone).
	resUpd, _, _ := st.SyncPush(ctx, u.ID, []Mutation{
		{OpID: "op-4", Kind: KindItem, ID: id1, Op: "upsert", BaseRev: 1, Data: json.RawMessage(`{"type":"todo","title":"改过","due_date":"2026-12-20","due_tz":"UTC"}`)},
	})
	if resUpd[0].Status != "applied" || resUpd[0].Rev != 2 {
		t.Fatalf("update: %+v", resUpd[0])
	}
	resDel, _, _ := st.SyncPush(ctx, u.ID, []Mutation{
		{OpID: "op-5", Kind: KindItem, ID: id1, Op: "delete", BaseRev: 2},
	})
	if resDel[0].Status != "applied" || resDel[0].Rev != 3 {
		t.Fatalf("delete: %+v", resDel[0])
	}
	// Repeated delete is idempotent (returns current tombstone).
	resDel2, _, _ := st.SyncPush(ctx, u.ID, []Mutation{
		{OpID: "op-6", Kind: KindItem, ID: id1, Op: "delete", BaseRev: 3},
	})
	if resDel2[0].Status != "applied" || resDel2[0].Rev != 3 {
		t.Fatalf("repeat delete: %+v", resDel2[0])
	}
	// Pull returns delete tombstone.
	delta, _, _, _, err := st.SyncPull(ctx, u.ID, next2, 100)
	if err != nil {
		t.Fatal(err)
	}
	var sawDelete bool
	for _, c := range delta {
		if c.Kind == KindItem && c.ID == id1 && c.Op == "delete" {
			sawDelete = true
		}
	}
	if !sawDelete {
		t.Fatalf("tombstone missing in pull: %+v", delta)
	}
	// Bootstrap snapshot contains live memo, not deleted todo.
	boot, err := st.SyncBootstrap(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if boot.Cursor == 0 {
		t.Fatal("bootstrap cursor")
	}
	foundMemo, foundTodo := false, false
	for _, e := range boot.Entities {
		if e.Kind == KindItem && e.ID == id2 {
			foundMemo = true
		}
		if e.Kind == KindItem && e.ID == id1 {
			foundTodo = true
		}
	}
	if !foundMemo || foundTodo {
		t.Fatalf("bootstrap entities: memo=%v todo=%v", foundMemo, foundTodo)
	}
	// Cursor beyond max is expired.
	if _, _, _, _, err := st.SyncPull(ctx, u.ID, 999999, 10); !errors.Is(err, ErrCursorExpired) {
		t.Fatalf("expected cursor_expired, got %v", err)
	}
	// Dictionaries + reminder enter change log and bootstrap.
	list, err := st.CreateList(ctx, u.ID, &List{Name: "清单"})
	if err != nil {
		t.Fatal(err)
	}
	boot2, _ := st.SyncBootstrap(ctx, u.ID)
	var foundList bool
	for _, e := range boot2.Entities {
		if e.Kind == KindList && e.ID == list.ID {
			foundList = true
		}
	}
	if !foundList {
		t.Fatal("list missing from bootstrap")
	}
}
