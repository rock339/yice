package store

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"
)

func occurrenceSnapshot(t *testing.T, st *Store, ownerID string) []string {
	t.Helper()
	rows, err := st.DB.Query(`SELECT occurrence_key||'|'||type||'|'||anchor_kind||'|'||time_shape||'|'||
		COALESCE(start_date,'')||'|'||COALESCE(end_date,'')||'|'||COALESCE(CAST(starts_at AS TEXT),'')||'|'||
		COALESCE(CAST(ends_at AS TEXT),'')||'|'||tz||'|'||state||'|'||source_rev
		FROM yice_occurrences WHERE owner_id=? ORDER BY occurrence_key`, ownerID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestProjectionShortCircuitPolicy(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	u, _ := setupOwner(t, st)
	epoch := func() int64 {
		e, err := st.ProjectionEpoch(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	tag, err := st.CreateTag(ctx, u.ID, &Tag{Name: "标签"})
	if err != nil {
		t.Fatal(err)
	}
	due := addDaysDate(time.Now().UTC().Format("2006-01-02"), 2)

	// --- Todo: title/tags update keeps occurrences untouched; due_date change rebuilds.
	todo, err := st.CreateTodo(ctx, u.ID, &Todo{
		ItemCommon: ItemCommon{Title: "每日待办"},
		Status:     "open", DueDate: &due, DueTZ: "UTC",
		Recurrence: &RecurrenceRule{Freq: "DAILY", Interval: 1, TZ: "UTC"},
	})
	if err != nil {
		t.Fatal(err)
	}
	beforeRows := occurrenceSnapshot(t, st, u.ID)
	beforeEpoch := epoch()
	in := *todo
	in.Title = "改标题"
	in.BodyMD = "改正文"
	in.TagIDs = []string{tag.ID}
	updated, err := st.UpdateTodo(ctx, u.ID, todo.ID, todo.Rev, &in)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Rev != todo.Rev+1 {
		t.Fatalf("item rev should increment: %d -> %d", todo.Rev, updated.Rev)
	}
	if epoch() <= beforeEpoch {
		t.Fatal("projection_epoch should still increment on writes (contract)")
	}
	if afterRows := occurrenceSnapshot(t, st, u.ID); !sameStrings(beforeRows, afterRows) {
		t.Fatal("title/tags update must not rebuild occurrence rows")
	}
	// source_rev returned by query follows current item rev without rewriting rows.
	dueT, _ := time.Parse("2006-01-02", due)
	occs, err := st.QueryOccurrences(ctx, u.ID, dueT.Add(-24*time.Hour).UnixMilli(), dueT.Add(48*time.Hour).UnixMilli(), "UTC", []string{"todo"})
	if err != nil {
		t.Fatal(err)
	}
	var sawSourceRev bool
	for _, o := range occs {
		if o.ItemID == todo.ID && o.StartDate != nil && *o.StartDate == due {
			sawSourceRev = true
			if o.SourceRev != updated.Rev {
				t.Fatalf("occurrence source_rev=%d want current item rev=%d", o.SourceRev, updated.Rev)
			}
		}
	}
	if !sawSourceRev {
		t.Fatal("expected todo occurrence in range")
	}

	in2 := *updated
	newDue := addDaysDate(due, 1)
	in2.DueDate = &newDue
	shifted, err := st.UpdateTodo(ctx, u.ID, todo.ID, updated.Rev, &in2)
	if err != nil {
		t.Fatal(err)
	}
	if afterRows := occurrenceSnapshot(t, st, u.ID); sameStrings(beforeRows, afterRows) {
		t.Fatal("due_date change must rebuild occurrence rows")
	}
	foundNewAnchor := false
	for _, r := range occurrenceSnapshot(t, st, u.ID) {
		if len(r) > len(newDue) && r[:len(newDue)] == newDue {
			foundNewAnchor = true
		}
	}
	if !foundNewAnchor || shifted.Rev != updated.Rev+1 {
		t.Fatal("expected rebuilt occurrences anchored at new due_date")
	}

	// --- Event.
	start := time.Now().UTC().Add(2 * time.Hour).Truncate(time.Second)
	evStart, evEnd := formatMillis(start.UnixMilli()), formatMillis(start.Add(time.Hour).UnixMilli())
	ev, err := st.CreateEvent(ctx, u.ID, &Event{
		ItemCommon: ItemCommon{Title: "会议"}, AllDay: false, TZ: "UTC",
		StartsAt: &evStart, EndsAt: &evEnd,
	})
	if err != nil {
		t.Fatal(err)
	}
	beforeRows = occurrenceSnapshot(t, st, u.ID)
	beforeEpoch = epoch()
	evIn := *ev
	evIn.Title = "改会议标题"
	evIn.Location = "线上"
	evIn.TagIDs = []string{tag.ID}
	evUpd, err := st.UpdateEvent(ctx, u.ID, ev.ID, ev.Rev, &evIn)
	if err != nil {
		t.Fatal(err)
	}
	if epoch() <= beforeEpoch || !sameStrings(beforeRows, occurrenceSnapshot(t, st, u.ID)) {
		t.Fatal("event title/location/tags update must not rebuild occurrences")
	}
	evIn2 := *evUpd
	shiftedStart := formatMillis(start.Add(30 * time.Minute).UnixMilli())
	shiftedEnd := formatMillis(start.Add(90 * time.Minute).UnixMilli())
	evIn2.StartsAt, evIn2.EndsAt = &shiftedStart, &shiftedEnd
	if _, err := st.UpdateEvent(ctx, u.ID, ev.ID, evUpd.Rev, &evIn2); err != nil {
		t.Fatal(err)
	}
	if sameStrings(beforeRows, occurrenceSnapshot(t, st, u.ID)) {
		t.Fatal("event time change must rebuild occurrences")
	}

	// --- Subscription.
	today := time.Now().UTC().Format("2006-01-02")
	sub, err := st.CreateSubscription(ctx, u.ID, &Subscription{
		ItemCommon: ItemCommon{Title: "订阅"}, Status: "active", StartDate: today, TZ: "UTC",
		Terms: []SubscriptionTerm{{EffectiveFrom: today, AmountMinor: 1000, Currency: "CNY", Freq: "MONTHLY", Interval: 1, MonthEndPolicy: "clamp", TZ: "UTC"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	beforeRows = occurrenceSnapshot(t, st, u.ID)
	beforeEpoch = epoch()
	subIn := *sub
	subIn.Terms = nil
	subIn.Title = "改订阅标题"
	subIn.TagIDs = []string{tag.ID}
	subUpd, err := st.UpdateSubscription(ctx, u.ID, sub.ID, sub.Rev, &subIn)
	if err != nil {
		t.Fatal(err)
	}
	if epoch() <= beforeEpoch || !sameStrings(beforeRows, occurrenceSnapshot(t, st, u.ID)) {
		t.Fatal("subscription title/tags update must not rebuild occurrences")
	}
	subIn2 := *subUpd
	subIn2.Terms = nil
	subIn2.StartDate = addDaysDate(today, -1)
	if _, err := st.UpdateSubscription(ctx, u.ID, sub.ID, subUpd.Rev, &subIn2); err != nil {
		t.Fatal(err)
	}
	if sameStrings(beforeRows, occurrenceSnapshot(t, st, u.ID)) {
		t.Fatal("subscription start_date change must rebuild occurrences")
	}

	// --- Diary.
	diary, err := st.CreateDiary(ctx, u.ID, &Diary{ItemCommon: ItemCommon{Title: "日记"}, DiaryDate: today})
	if err != nil {
		t.Fatal(err)
	}
	beforeRows = occurrenceSnapshot(t, st, u.ID)
	beforeEpoch = epoch()
	dIn := *diary
	dIn.Title = "改日记标题"
	dIn.TagIDs = []string{tag.ID}
	dUpd, err := st.UpdateDiary(ctx, u.ID, diary.ID, diary.Rev, &dIn)
	if err != nil {
		t.Fatal(err)
	}
	if epoch() <= beforeEpoch || !sameStrings(beforeRows, occurrenceSnapshot(t, st, u.ID)) {
		t.Fatal("diary title/tags update must not rebuild occurrences")
	}
	dIn2 := *dUpd
	dIn2.DiaryDate = addDaysDate(today, 1)
	if _, err := st.UpdateDiary(ctx, u.ID, diary.ID, dUpd.Rev, &dIn2); err != nil {
		t.Fatal(err)
	}
	if sameStrings(beforeRows, occurrenceSnapshot(t, st, u.ID)) {
		t.Fatal("diary_date change must rebuild occurrences")
	}

	// --- Ledger.
	led, err := st.CreateLedgerEntry(ctx, u.ID, &LedgerEntry{
		ItemCommon: ItemCommon{Title: "午饭"}, OccurredDate: today, Direction: "expense",
		AmountMinor: 3500, Currency: "CNY",
	})
	if err != nil {
		t.Fatal(err)
	}
	beforeRows = occurrenceSnapshot(t, st, u.ID)
	beforeEpoch = epoch()
	lIn := *led
	lIn.Title = "改午饭标题"
	lIn.TagIDs = []string{tag.ID}
	lUpd, err := st.UpdateLedgerEntry(ctx, u.ID, led.ID, led.Rev, &lIn)
	if err != nil {
		t.Fatal(err)
	}
	if epoch() <= beforeEpoch || !sameStrings(beforeRows, occurrenceSnapshot(t, st, u.ID)) {
		t.Fatal("ledger title/tags update must not rebuild occurrences")
	}
	lIn2 := *lUpd
	lIn2.OccurredDate = addDaysDate(today, -1)
	if _, err := st.UpdateLedgerEntry(ctx, u.ID, led.ID, lUpd.Rev, &lIn2); err != nil {
		t.Fatal(err)
	}
	if sameStrings(beforeRows, occurrenceSnapshot(t, st, u.ID)) {
		t.Fatal("ledger occurred_date change must rebuild occurrences")
	}

	// --- Memo: metadata updates never change the projection.
	memo, err := st.CreateMemo(ctx, u.ID, &Memo{ItemCommon: ItemCommon{Title: "备忘", BodyMD: "原正文"}})
	if err != nil {
		t.Fatal(err)
	}
	beforeRows = occurrenceSnapshot(t, st, u.ID)
	beforeEpoch = epoch()
	mIn := *memo
	mIn.Title = "改备忘标题"
	mIn.BodyMD = "新正文"
	mIn.TagIDs = []string{tag.ID}
	if _, err := st.UpdateMemo(ctx, u.ID, memo.ID, memo.Rev, &mIn); err != nil {
		t.Fatal(err)
	}
	if epoch() <= beforeEpoch || !sameStrings(beforeRows, occurrenceSnapshot(t, st, u.ID)) {
		t.Fatal("memo metadata update must not rebuild occurrences")
	}
}

func TestLocationCacheConcurrentAndBounded(t *testing.T) {
	locationCache.Lock()
	locationCache.entries = make(map[string]*time.Location)
	locationCache.Unlock()
	defer func() {
		locationCache.Lock()
		locationCache.entries = make(map[string]*time.Location)
		locationCache.Unlock()
	}()

	// Same zone resolves to the identical cached pointer.
	if a, b := loadLocation("Asia/Shanghai"), loadLocation("Asia/Shanghai"); a == nil || a != b {
		t.Fatalf("expected cached Asia/Shanghai pointer, got %p vs %p", a, b)
	}
	if got := loadLocation("Not/AZone"); got != time.UTC {
		t.Fatalf("invalid zone should fall back to UTC, got %v", got)
	}
	if err := validateTZ("Not/AZone"); err == nil {
		t.Fatal("validateTZ should reject invalid zone")
	}
	if err := validateTZ(""); err == nil {
		t.Fatal("validateTZ should reject empty zone")
	}

	var wg sync.WaitGroup
	for w := 0; w < 16; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				switch (w + i) % 3 {
				case 0:
					if loadLocation("Asia/Shanghai") == nil {
						t.Errorf("nil location")
					}
				case 1:
					if err := validateTZ("Europe/London"); err != nil {
						t.Errorf("validate Europe/London: %v", err)
					}
				default:
					if err := validateTZ(fmt.Sprintf("Bad/Zone-%d", w)); err == nil {
						t.Errorf("expected invalid zone error")
					}
				}
			}
		}(w)
	}
	wg.Wait()
	locationCache.RLock()
	n := len(locationCache.entries)
	locationCache.RUnlock()
	if n > maxCachedLocations {
		t.Fatalf("cache grew beyond bound: %d > %d", n, maxCachedLocations)
	}

	// Fill to the bound and make sure a new valid zone evicts instead of growing.
	locationCache.Lock()
	locationCache.entries = make(map[string]*time.Location)
	for i := 0; i < maxCachedLocations; i++ {
		locationCache.entries[fmt.Sprintf("filler/%d", i)] = time.UTC
	}
	locationCache.Unlock()
	if loc, err := lookupLocation("Europe/Paris"); err != nil || loc == nil {
		t.Fatalf("lookup Europe/Paris: loc=%v err=%v", loc, err)
	}
	locationCache.RLock()
	n = len(locationCache.entries)
	_, hasParis := locationCache.entries["Europe/Paris"]
	locationCache.RUnlock()
	if n > maxCachedLocations || !hasParis {
		t.Fatalf("cache bound/eviction failed: len=%d hasParis=%v", n, hasParis)
	}
}

func mustJSONString(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestBulkHydrationMatchesSingleLoad(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	u, _ := setupOwner(t, st)
	tag, err := st.CreateTag(ctx, u.ID, &Tag{Name: "批量标签"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateList(ctx, u.ID, &List{Name: "清单"}); err != nil {
		t.Fatal(err)
	}
	acc, err := st.CreateAccount(ctx, u.ID, &Account{Name: "现金", Currency: "CNY"})
	if err != nil {
		t.Fatal(err)
	}
	cat, err := st.CreateCategory(ctx, u.ID, &Category{Name: "餐饮", Direction: "expense"})
	if err != nil {
		t.Fatal(err)
	}
	today := time.Now().UTC().Format("2006-01-02")
	due := addDaysDate(today, 2)
	const bulkCount = 405 // crosses bulkInChunkSize (400)
	for i := 0; i < bulkCount; i++ {
		if _, err := st.CreateTodo(ctx, u.ID, &Todo{
			ItemCommon: ItemCommon{Title: fmt.Sprintf("批量测试待办 %d", i), BodyMD: "正文", TagIDs: []string{tag.ID}},
			Status:     "open", DueDate: &due, DueTZ: "UTC",
		}); err != nil {
			t.Fatalf("create bulk todo %d: %v", i, err)
		}
	}
	diary, err := st.CreateDiary(ctx, u.ID, &Diary{ItemCommon: ItemCommon{Title: "日记", TagIDs: []string{tag.ID}}, DiaryDate: today})
	if err != nil {
		t.Fatal(err)
	}
	memo, err := st.CreateMemo(ctx, u.ID, &Memo{ItemCommon: ItemCommon{Title: "备忘", BodyMD: "批量备忘正文", TagIDs: []string{tag.ID}}})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC().Add(2 * time.Hour).Truncate(time.Second)
	evStart, evEnd := formatMillis(start.UnixMilli()), formatMillis(start.Add(time.Hour).UnixMilli())
	ev, err := st.CreateEvent(ctx, u.ID, &Event{
		ItemCommon: ItemCommon{Title: "日程", TagIDs: []string{tag.ID}},
		AllDay:     false, TZ: "UTC", StartsAt: &evStart, EndsAt: &evEnd,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateLedgerEntry(ctx, u.ID, &LedgerEntry{
		ItemCommon:   ItemCommon{Title: "账目", TagIDs: []string{tag.ID}},
		OccurredDate: today, Direction: "expense", AmountMinor: 1234, Currency: "CNY",
		AccountID: &acc.ID, CategoryID: &cat.ID,
	}); err != nil {
		t.Fatal(err)
	}
	sub, err := st.CreateSubscription(ctx, u.ID, &Subscription{
		ItemCommon: ItemCommon{Title: "订阅", TagIDs: []string{tag.ID}},
		Status:     "active", StartDate: today, TZ: "UTC", AccountID: &acc.ID, CategoryID: &cat.ID,
		Terms: []SubscriptionTerm{{EffectiveFrom: today, AmountMinor: 2500, Currency: "CNY", Freq: "MONTHLY", Interval: 1, MonthEndPolicy: "clamp", TZ: "UTC"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateReminder(ctx, u.ID, &Reminder{ItemID: sub.ID, TriggerType: "relative", Anchor: "due", OffsetSec: 0, ChannelsMask: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SkipOccurrence(ctx, u.ID, ev.ID, TypeEvent, today+":"+ev.ID); err != nil {
		t.Fatal(err)
	}
	recTodo, err := st.CreateTodo(ctx, u.ID, &Todo{
		ItemCommon: ItemCommon{Title: "重复待办"}, Status: "open", DueDate: &due, DueTZ: "UTC",
		Recurrence: &RecurrenceRule{Freq: "DAILY", Interval: 1, TZ: "UTC"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CompleteTodo(ctx, u.ID, recTodo.ID, due+":"+recTodo.ID); err != nil {
		t.Fatal(err)
	}

	// Lists: bulk result must JSON-equal per-entity Get* result.
	todos, total, err := st.ListTodos(ctx, u.ID, TodoFilter{Limit: 500})
	if err != nil || len(todos) != bulkCount+1 || total != bulkCount+1 {
		t.Fatalf("ListTodos bulk: len=%d total=%d err=%v", len(todos), total, err)
	}
	for _, got := range todos {
		want, err := st.GetTodo(ctx, u.ID, got.ID)
		if err != nil {
			t.Fatal(err)
		}
		if mustJSONString(t, got) != mustJSONString(t, want) {
			t.Fatalf("ListTodos mismatch for %s:\n got=%s\nwant=%s", got.ID, mustJSONString(t, got), mustJSONString(t, want))
		}
	}
	memos, _, err := st.ListMemos(ctx, u.ID, 100, 0)
	if err != nil || len(memos) != 1 {
		t.Fatalf("ListMemos: %d %v", len(memos), err)
	}
	wantMemo, _ := st.GetMemo(ctx, u.ID, memo.ID)
	if mustJSONString(t, memos[0]) != mustJSONString(t, wantMemo) {
		t.Fatal("ListMemos mismatch")
	}
	diaries, _, err := st.ListDiaries(ctx, u.ID, "", "", 100, 0)
	if err != nil || len(diaries) != 1 {
		t.Fatalf("ListDiaries: %d %v", len(diaries), err)
	}
	wantDiary, _ := st.GetDiary(ctx, u.ID, diary.ID)
	if mustJSONString(t, diaries[0]) != mustJSONString(t, wantDiary) {
		t.Fatal("ListDiaries mismatch")
	}
	events, _, err := st.ListEvents(ctx, u.ID, 100, 0)
	if err != nil || len(events) != 1 {
		t.Fatalf("ListEvents: %d %v", len(events), err)
	}
	wantEvent, _ := st.GetEvent(ctx, u.ID, ev.ID)
	if mustJSONString(t, events[0]) != mustJSONString(t, wantEvent) {
		t.Fatal("ListEvents mismatch")
	}
	ledgers, _, err := st.ListLedgerEntries(ctx, u.ID, LedgerFilter{Limit: 100})
	if err != nil || len(ledgers) != 1 {
		t.Fatalf("ListLedger: %d %v", len(ledgers), err)
	}
	wantLedger, _ := st.GetLedgerEntry(ctx, u.ID, ledgers[0].ID)
	if mustJSONString(t, ledgers[0]) != mustJSONString(t, wantLedger) {
		t.Fatal("ListLedger mismatch")
	}
	subs, _, err := st.ListSubscriptions(ctx, u.ID, "", 100, 0)
	if err != nil || len(subs) != 1 {
		t.Fatalf("ListSubscriptions: %d %v", len(subs), err)
	}
	wantSub, _ := st.GetSubscription(ctx, u.ID, sub.ID)
	if mustJSONString(t, subs[0]) != mustJSONString(t, wantSub) {
		t.Fatal("ListSubscriptions mismatch")
	}

	// Search: batch-loaded Data must match single-entity load.
	res, err := st.Search(ctx, u.ID, SearchQuery{Q: "批量测试", Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if res.Total != bulkCount || len(res.Results) != 100 {
		t.Fatalf("Search bulk total=%d len=%d", res.Total, len(res.Results))
	}
	for _, r := range res.Results {
		single, _, _, err := loadEntityForSync(ctx, st.DB, u.ID, KindItem, r.ID)
		if err != nil {
			t.Fatal(err)
		}
		if mustJSONString(t, r.Data) != mustJSONString(t, single) {
			t.Fatalf("Search Data mismatch for %s", r.ID)
		}
	}

	// SyncPull: batch-hydrated item Data must match single-entity load.
	pull, _, _, _, err := st.SyncPull(ctx, u.ID, 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	if len(pull) == 0 {
		t.Fatal("empty sync pull")
	}
	for _, ch := range pull {
		single, rev, _, err := loadEntityForSync(ctx, st.DB, u.ID, ch.Kind, ch.ID)
		if err != nil {
			t.Fatalf("pull loadEntityForSync %s/%s: %v", ch.Kind, ch.ID, err)
		}
		if ch.Rev != rev {
			t.Fatalf("pull rev mismatch %s/%s: %d vs %d", ch.Kind, ch.ID, ch.Rev, rev)
		}
		if mustJSONString(t, ch.Data) != mustJSONString(t, single) {
			t.Fatalf("pull Data mismatch kind=%s id=%s", ch.Kind, ch.ID)
		}
	}

	// Bootstrap: every entity must match single-entity load.
	boot, err := st.SyncBootstrap(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(boot.Entities) == 0 {
		t.Fatal("empty bootstrap")
	}
	for _, e := range boot.Entities {
		single, rev, _, err := loadEntityForSync(ctx, st.DB, u.ID, e.Kind, e.ID)
		if err != nil {
			t.Fatalf("loadEntityForSync %s/%s: %v", e.Kind, e.ID, err)
		}
		if mustJSONString(t, e.Data) != mustJSONString(t, single) {
			t.Fatalf("Bootstrap mismatch kind=%s id=%s", e.Kind, e.ID)
		}
		if e.Rev != rev {
			t.Fatalf("Bootstrap rev mismatch kind=%s id=%s: %d vs %d", e.Kind, e.ID, e.Rev, rev)
		}
	}
}
