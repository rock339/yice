package store

import (
	"context"
	"errors"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestSearchHighlightsCorrectAfterCaseFolding(t *testing.T) {
	text := "İİabc"
	hl := findRuneHighlights(text, "abc")
	if len(hl) != 1 || hl[0].Start != 2 || hl[0].End != 5 {
		t.Fatalf("highlights=%+v want start=2 end=5", hl)
	}
	runes := []rune(text)
	if got := string(runes[hl[0].Start:hl[0].End]); got != "abc" {
		t.Fatalf("highlight slice=%q want abc", got)
	}

	text2 := "İİ项目报告"
	hl2 := findRuneHighlights(text2, "项目报告")
	if len(hl2) != 1 || hl2[0].Start != 2 || hl2[0].End != 6 {
		t.Fatalf("highlights=%+v want start=2 end=6", hl2)
	}
	if got := string([]rune(text2)[hl2[0].Start:hl2[0].End]); got != "项目报告" {
		t.Fatalf("highlight slice=%q", got)
	}

	body := strings.Repeat("İ", 100) + "abc" + strings.Repeat("x", 20)
	snip := snippetAround(body, "abc", 80)
	if !strings.Contains(snip, "abc") {
		t.Fatalf("snippet missed match after byte-length-changing case fold: %q", snip)
	}
}

func TestBulkOccurrencesMatchSinglePath(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	u, _ := setupOwner(t, st)
	today := time.Now().UTC().Format("2006-01-02")
	due := addDaysDate(today, 0)
	start := time.Now().UTC().Truncate(time.Second)
	sa, ea := formatMillis(start.UnixMilli()), formatMillis(start.Add(time.Hour).UnixMilli())
	todo, err := st.CreateTodo(ctx, u.ID, &Todo{
		ItemCommon: ItemCommon{Title: "每日待办"}, Status: "open", DueDate: &due, DueTZ: "Asia/Shanghai",
		Recurrence: &RecurrenceRule{Freq: "DAILY", Interval: 1, TZ: "Asia/Shanghai"},
	})
	if err != nil {
		t.Fatal(err)
	}
	ev, err := st.CreateEvent(ctx, u.ID, &Event{
		ItemCommon: ItemCommon{Title: "会议"}, AllDay: false, TZ: "Asia/Shanghai",
		StartsAt: &sa, EndsAt: &ea,
		Recurrence: &RecurrenceRule{Freq: "WEEKLY", Interval: 1, TZ: "Asia/Shanghai"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateDiary(ctx, u.ID, &Diary{ItemCommon: ItemCommon{Title: "日记"}, DiaryDate: today}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateLedgerEntry(ctx, u.ID, &LedgerEntry{
		ItemCommon: ItemCommon{Title: "午饭"}, OccurredDate: today, Direction: "expense", AmountMinor: 1000, Currency: "CNY",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateMemo(ctx, u.ID, &Memo{ItemCommon: ItemCommon{Title: "备忘"}}); err != nil {
		t.Fatal(err)
	}
	sub, err := st.CreateSubscription(ctx, u.ID, &Subscription{
		ItemCommon: ItemCommon{Title: "订阅"}, Status: "active", StartDate: today, TZ: "Asia/Shanghai",
		Terms: []SubscriptionTerm{{EffectiveFrom: today, AmountMinor: 1000, Currency: "CNY", Freq: "MONTHLY", Interval: 1, MonthEndPolicy: "clamp", TZ: "Asia/Shanghai"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SettleSubscription(ctx, u.ID, sub.ID, today, today, "", nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SkipOccurrence(ctx, u.ID, ev.ID, TypeEvent, todoBaseKey(t, ev, today)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CompleteTodo(ctx, u.ID, todo.ID, due+":"+todo.ID); err != nil {
		t.Fatal(err)
	}

	from := time.Now().UTC().AddDate(0, 0, -1)
	to := time.Now().UTC().AddDate(0, 0, 60)
	win := ExpandWindow{
		FromDate: from.Format("2006-01-02"), ToDate: to.Format("2006-01-02"),
		FromMs: from.UnixMilli(), ToMs: to.UnixMilli(),
	}
	rows, err := st.DB.Query(`SELECT `+itemCols+` FROM yice_items WHERE owner_id=? AND deleted_at IS NULL`, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	items, err := collectItemRows(rows)
	if err != nil {
		t.Fatal(err)
	}
	var single []string
	for _, r := range items {
		occs, err := buildItemOccurrences(ctx, st.DB, r, win)
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range occs {
			single = append(single, mustJSONString(t, o))
		}
	}
	bulkOccs, err := buildItemsOccurrencesBulk(ctx, st.DB, items, win)
	if err != nil {
		t.Fatal(err)
	}
	var bulk []string
	for _, o := range bulkOccs {
		bulk = append(bulk, mustJSONString(t, o))
	}
	sort.Strings(single)
	sort.Strings(bulk)
	if len(single) != len(bulk) {
		t.Fatalf("bulk occurrence count=%d want %d", len(bulk), len(single))
	}
	for i := range single {
		if single[i] != bulk[i] {
			t.Fatalf("bulk occurrence mismatch at %d:\n got=%s\nwant=%s", i, bulk[i], single[i])
		}
	}

	// Out-of-window QueryOccurrences filters requested types in SQL and returns
	// the same entities as the on-the-fly path for a far-future window.
	farFrom := time.Now().UTC().AddDate(3, 0, 0)
	farTo := farFrom.AddDate(0, 0, 30)
	occs, err := st.QueryOccurrences(ctx, u.ID, farFrom.UnixMilli(), farTo.UnixMilli(), "Asia/Shanghai", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(occs) == 0 {
		t.Fatal("expected far-future recurring occurrences")
	}
	foundTodo, foundEvent, foundSub := false, false, false
	for _, o := range occs {
		if o.Type == TypeMemo || o.Type == TypeDiary || o.Type == TypeLedgerEntry {
			t.Fatalf("default layers included unrequested type %s", o.Type)
		}
		switch o.Type {
		case TypeTodo:
			foundTodo = true
		case TypeEvent:
			foundEvent = true
		case TypeSubscription:
			foundSub = true
		}
	}
	if !foundTodo || !foundEvent || !foundSub {
		t.Fatalf("missing types in far window: todo=%v event=%v sub=%v", foundTodo, foundEvent, foundSub)
	}
}

func todoBaseKey(t *testing.T, ev *Event, date string) string {
	t.Helper()
	// No recurrence overrides needed: skip today's event occurrence by walking
	// the stored occurrence key shape for a non-recurring event fallback.
	start, err := parseMillis(*ev.StartsAt)
	if err != nil {
		t.Fatal(err)
	}
	loc := loadLocation(ev.TZ)
	return time.UnixMilli(start).In(loc).Format("2006-01-02T15:04:05") + ":" + ev.ID
}

func TestPurgeTombstonesRetentionWatermarkAndCursor(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	u, _ := setupOwner(t, st)
	due := addDaysDate(time.Now().UTC().Format("2006-01-02"), 2)
	oldTodo, err := st.CreateTodo(ctx, u.ID, &Todo{ItemCommon: ItemCommon{Title: "旧墓碑"}, Status: "open", DueDate: &due, DueTZ: "UTC"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DeleteItem(ctx, u.ID, oldTodo.ID, TypeTodo, oldTodo.Rev); err != nil {
		t.Fatal(err)
	}
	keepTodo, err := st.CreateTodo(ctx, u.ID, &Todo{ItemCommon: ItemCommon{Title: "保留待办"}, Status: "open", DueDate: &due, DueTZ: "UTC"})
	if err != nil {
		t.Fatal(err)
	}
	rem, err := st.CreateReminder(ctx, u.ID, &Reminder{ItemID: keepTodo.ID, TriggerType: "relative", Anchor: "due", OffsetSec: 0, ChannelsMask: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DeleteReminder(ctx, u.ID, rem.ID, rem.Rev); err != nil {
		t.Fatal(err)
	}
	attParent, err := st.CreateMemo(ctx, u.ID, &Memo{ItemCommon: ItemCommon{Title: "附件父项"}})
	if err != nil {
		t.Fatal(err)
	}
	att, err := st.CreateAttachment(ctx, u.ID, attParent.ID, "a.png", makeSolidPNG(2, 2))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DeleteAttachment(ctx, u.ID, att.ID, att.Rev); err != nil {
		t.Fatal(err)
	}
	old := time.Now().UTC().Add(-400 * 24 * time.Hour).Format(time.RFC3339)
	if _, err := st.DB.Exec(`UPDATE yice_items SET deleted_at=? WHERE id=?`, old, oldTodo.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`UPDATE yice_reminders SET deleted_at=? WHERE id=?`, old, rem.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`UPDATE yice_attachments SET deleted_at=? WHERE id=?`, old, att.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`UPDATE yice_change_log SET changed_at=?`, old); err != nil {
		t.Fatal(err)
	}
	var oldMax int64
	if err := st.DB.QueryRow(`SELECT COALESCE(MAX(seq),0) FROM yice_change_log`).Scan(&oldMax); err != nil {
		t.Fatal(err)
	}
	// A recent tombstone must survive cleanup.
	recentTodo, err := st.CreateTodo(ctx, u.ID, &Todo{ItemCommon: ItemCommon{Title: "近期墓碑"}, Status: "open", DueDate: &due, DueTZ: "UTC"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DeleteItem(ctx, u.ID, recentTodo.ID, TypeTodo, recentTodo.Rev); err != nil {
		t.Fatal(err)
	}

	res, err := st.PurgeTombstones(ctx, 180*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if res.Items != 1 || res.Reminders != 1 || res.Attachments != 1 || res.ChangeLog == 0 {
		t.Fatalf("purge result=%+v", res)
	}
	for _, q := range []struct {
		query string
		args  []any
	}{
		{`SELECT COUNT(*) FROM yice_items WHERE id=?`, []any{oldTodo.ID}},
		{`SELECT COUNT(*) FROM yice_reminders WHERE id=?`, []any{rem.ID}},
		{`SELECT COUNT(*) FROM yice_attachments WHERE id=?`, []any{att.ID}},
	} {
		var n int
		if err := st.DB.QueryRow(q.query, q.args...).Scan(&n); err != nil || n != 0 {
			t.Fatalf("tombstone not purged: %s n=%d err=%v", q.query, n, err)
		}
	}
	var recentCount int
	if err := st.DB.QueryRow(`SELECT COUNT(*) FROM yice_items WHERE id=?`, recentTodo.ID).Scan(&recentCount); err != nil || recentCount != 1 {
		t.Fatalf("recent tombstone should remain: %d %v", recentCount, err)
	}
	if got := changeLogPurgedThroughSeq(ctx, st.DB); got != oldMax {
		t.Fatalf("watermark=%d want %d", got, oldMax)
	}

	// Cursors before the purged watermark expire and must resync via bootstrap.
	if _, _, _, _, err := st.SyncPull(ctx, u.ID, 1, 200); !errors.Is(err, ErrCursorExpired) {
		t.Fatalf("stale cursor should expire, got %v", err)
	}
	if _, _, _, _, err := st.SyncPull(ctx, u.ID, oldMax, 200); err != nil {
		t.Fatalf("cursor at watermark should succeed: %v", err)
	}
	boot, err := st.SyncBootstrap(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if boot.Cursor < oldMax {
		t.Fatalf("bootstrap cursor=%d want >= watermark %d", boot.Cursor, oldMax)
	}
	if _, _, _, _, err := st.SyncPull(ctx, u.ID, boot.Cursor, 200); err != nil {
		t.Fatalf("pull from bootstrap cursor should succeed: %v", err)
	}
}

func TestTombstoneRetentionConfig(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	t.Setenv("YICE_TOMBSTONE_RETENTION_DAYS", "")
	if got := st.TombstoneRetention(ctx); got != 180*24*time.Hour {
		t.Fatalf("default retention=%s", got)
	}
	t.Setenv("YICE_TOMBSTONE_RETENTION_DAYS", "30")
	if got := st.TombstoneRetention(ctx); got != 180*24*time.Hour {
		t.Fatalf("below-min retention should clamp to 180d, got %s", got)
	}
	t.Setenv("YICE_TOMBSTONE_RETENTION_DAYS", "365")
	if got := st.TombstoneRetention(ctx); got != 365*24*time.Hour {
		t.Fatalf("env retention=%s", got)
	}
	t.Setenv("YICE_TOMBSTONE_RETENTION_DAYS", "0")
	if got := st.TombstoneRetention(ctx); got != 0 {
		t.Fatalf("0 should disable cleanup, got %s", got)
	}
	if err := st.SetRuntime(ctx, map[string]string{RuntimeTombstoneRetentionDays: "400"}); err != nil {
		t.Fatal(err)
	}
	if got := st.TombstoneRetention(ctx); got != 400*24*time.Hour {
		t.Fatalf("runtime retention should override env, got %s", got)
	}
}
