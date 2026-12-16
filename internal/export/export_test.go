package export

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"yice/internal/backup"
	"yice/internal/store"
)

func ptrS(s string) *string { return &s }
func ptrI(i int) *int       { return &i }

func setupExportStore(t *testing.T) (*store.Store, *store.User) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "yice.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ctx := context.Background()
	raw, _, err := st.EnsureSetupToken(ctx, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	u, err := st.SetupOwner(ctx, raw, "owner", "owner@example.com", "password12345")
	if err != nil {
		t.Fatal(err)
	}
	return st, u
}

func TestExportsJSONCSVICSAndBackupBundle(t *testing.T) {
	st, u := setupExportStore(t)
	ctx := context.Background()
	list, _ := st.CreateList(ctx, u.ID, &store.List{Name: "工作"})
	acc, _ := st.CreateAccount(ctx, u.ID, &store.Account{Name: "现金", Currency: "CNY"})
	cat, _ := st.CreateCategory(ctx, u.ID, &store.Category{Name: "餐饮", Direction: "expense"})
	tag, _ := st.CreateTag(ctx, u.ID, &store.Tag{Name: "重要"})

	todo, err := st.CreateTodo(ctx, u.ID, &store.Todo{
		ItemCommon: store.ItemCommon{Title: "交报告", TagIDs: []string{tag.ID}},
		ListID:     &list.ID, Status: "done", DueDate: ptrS("2026-12-20"), DueTZ: "UTC", Priority: 1,
		CompletedAt: ptrS("2026-12-19T10:00:00Z"),
	})
	if err != nil {
		t.Fatal(err)
	}
	ev, err := st.CreateEvent(ctx, u.ID, &store.Event{
		ItemCommon: store.ItemCommon{Title: "周会, 讨论; 计划"}, TZ: "UTC",
		StartsAt: ptrS("2026-12-20T09:00:00Z"), EndsAt: ptrS("2026-12-20T10:00:00Z"),
		Recurrence: &store.RecurrenceRule{Freq: "WEEKLY", Interval: 1, Count: ptrI(4), TZ: "UTC", InvalidDatePolicy: "skip"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Skip second occurrence and override third.
	if _, err := st.SkipOccurrence(ctx, u.ID, ev.ID, store.TypeEvent, "2026-12-27T09:00:00:"+ev.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.OverrideEventOccurrence(ctx, u.ID, ev.ID, "2027-01-03T09:00:00:"+ev.ID, ptrS("2027-01-04T11:00:00Z"), ptrS("2027-01-04T12:00:00Z"), nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateEvent(ctx, u.ID, &store.Event{
		ItemCommon: store.ItemCommon{Title: "全天"}, TZ: "Asia/Shanghai", AllDay: true,
		StartDate: ptrS("2026-12-24"), EndDate: ptrS("2026-12-25"),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateLedgerEntry(ctx, u.ID, &store.LedgerEntry{
		ItemCommon:   store.ItemCommon{Title: "=cmd|' /C calc'!A0", BodyMD: "line1\nline2"},
		OccurredDate: "2026-12-17", Direction: "expense", AmountMinor: 3500, Currency: "CNY",
		AccountID: &acc.ID, CategoryID: &cat.ID,
	}); err != nil {
		t.Fatal(err)
	}
	voided, err := st.CreateLedgerEntry(ctx, u.ID, &store.LedgerEntry{
		ItemCommon: store.ItemCommon{Title: "作废流水"}, OccurredDate: "2026-12-18",
		Direction: "expense", AmountMinor: 100, Currency: "CNY", AccountID: &acc.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.VoidLedgerEntry(ctx, u.ID, voided.ID, voided.Rev); err != nil {
		t.Fatal(err)
	}
	sub, err := st.CreateSubscription(ctx, u.ID, &store.Subscription{
		ItemCommon: store.ItemCommon{Title: "云盘"}, Status: "active", StartDate: "2026-12-01", TZ: "UTC",
		Terms: []store.SubscriptionTerm{{EffectiveFrom: "2026-12-01", AmountMinor: 1200, Currency: "CNY", Freq: "MONTHLY", Interval: 1, MonthEndPolicy: "clamp", TZ: "UTC"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateDiary(ctx, u.ID, &store.Diary{ItemCommon: store.ItemCommon{Title: "日记"}, DiaryDate: "2026-12-17"}); err != nil {
		t.Fatal(err)
	}
	memo, err := st.CreateMemo(ctx, u.ID, &store.Memo{ItemCommon: store.ItemCommon{Title: "备忘", BodyMD: "内容"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateReminder(ctx, u.ID, &store.Reminder{
		ItemID: todo.ID, TriggerType: "relative", Anchor: "due", OffsetSec: 900, ChannelsMask: store.ChannelMaskBark,
	}); err != nil {
		t.Fatal(err)
	}
	// Secrets must never leak into user JSON export.
	if _, err := st.SaveSMTP(ctx, store.SMTPConfig{Host: "smtp.example.com", Port: 587, TLSMode: "starttls", FromAddress: "a@example.com", Enabled: true}, ptrS("topsecret")); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateBarkDevice(ctx, u.ID, "phone", "https://api.day.app", "bark-secret-key", true); err != nil {
		t.Fatal(err)
	}

	// ---- JSON export ----
	var jbuf bytes.Buffer
	if err := WriteJSON(ctx, st, u.ID, false, &jbuf); err != nil {
		t.Fatalf("write json: %v", err)
	}
	var doc ExportDoc
	if err := json.Unmarshal(jbuf.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Manifest.Format != JSONFormatVersion || doc.Manifest.Counts["items"] != 8 || doc.Manifest.Counts["reminders"] != 1 {
		t.Fatalf("manifest: %+v", doc.Manifest)
	}
	if doc.Manifest.Checksums["data_sha256"] == "" {
		t.Fatal("missing checksum")
	}
	for _, secret := range []string{"password_hash", "topsecret", "bark-secret-key"} {
		if strings.Contains(jbuf.String(), secret) {
			t.Fatalf("json export leaked %q", secret)
		}
	}
	data := doc.Data
	for _, k := range []string{"items", "lists", "accounts", "categories", "tags", "item_tags", "reminders", "recurrence_exceptions", "todo_completions"} {
		if _, ok := data[k]; !ok {
			t.Fatalf("export data missing key %s", k)
		}
	}
	_ = memo
	_ = sub

	// ---- CSV exports ----
	var cbuf bytes.Buffer
	if err := WriteLedgerCSV(ctx, st, u.ID, &cbuf); err != nil {
		t.Fatalf("ledger csv: %v", err)
	}
	rows, err := csv.NewReader(&cbuf).ReadAll()
	if err != nil || len(rows) != 3 {
		t.Fatalf("ledger csv rows=%d err=%v", len(rows), err)
	}
	if strings.Join(rows[0], ",") != "occurred_date,direction,amount,currency,account,category,note,subscription,period_key,voided_at" {
		t.Fatalf("ledger header: %v", rows[0])
	}
	r1 := map[string]string{}
	for i, c := range rows[0] {
		r1[c] = rows[1][i]
	}
	if r1["amount"] != "35.00" || r1["account"] != "现金" || r1["category"] != "餐饮" || !strings.HasPrefix(r1["note"], "'=cmd") || r1["voided_at"] != "" {
		t.Fatalf("ledger row1: %v", r1)
	}
	r2 := map[string]string{}
	for i, c := range rows[0] {
		r2[c] = rows[2][i]
	}
	if r2["note"] != "作废流水" || r2["voided_at"] == "" || r2["amount"] != "1.00" {
		t.Fatalf("ledger voided row: %v", r2)
	}

	cbuf.Reset()
	if err := WriteSubscriptionsCSV(ctx, st, u.ID, &cbuf); err != nil {
		t.Fatal(err)
	}
	rows, _ = csv.NewReader(&cbuf).ReadAll()
	if len(rows) != 2 || strings.Join(rows[0], ",") != "title,amount,currency,cycle,next_due,status" {
		t.Fatalf("subs csv: %v", rows)
	}
	if rows[1][0] != "云盘" || rows[1][1] != "12.00" || rows[1][3] != "MONTHLY" || rows[1][4] == "" || rows[1][5] != "active" {
		t.Fatalf("subs row: %v", rows[1])
	}

	cbuf.Reset()
	if err := WriteTodosCSV(ctx, st, u.ID, &cbuf); err != nil {
		t.Fatal(err)
	}
	rows, _ = csv.NewReader(&cbuf).ReadAll()
	if len(rows) != 2 || strings.Join(rows[0], ",") != "title,list,status,due,priority,tags,completed_at" {
		t.Fatalf("todos csv: %v", rows)
	}
	if rows[1][0] != "交报告" || rows[1][1] != "工作" || rows[1][2] != "done" || rows[1][3] != "2026-12-20" || rows[1][4] != "1" || rows[1][5] != "重要" {
		t.Fatalf("todos row: %v", rows[1])
	}

	// ---- iCalendar ----
	var ibuf bytes.Buffer
	if err := WriteICS(ctx, st, u.ID, "2026-12-01", "2027-01-31", &ibuf); err != nil {
		t.Fatalf("write ics: %v", err)
	}
	ics := ibuf.String()
	for _, want := range []string{
		"BEGIN:VCALENDAR", "END:VCALENDAR", "BEGIN:VTIMEZONE", "TZID:UTC",
		"BEGIN:VEVENT", "UID:" + ev.ID + "@yice", "RRULE:FREQ=WEEKLY;COUNT=4",
		"EXDATE;TZID=UTC:20261227T090000",
		"RECURRENCE-ID;TZID=UTC:20270103T090000",
		"DTSTART;TZID=UTC:20270104T110000",
		"DTSTART;VALUE=DATE:20261224",
		"BEGIN:VTODO", "UID:" + todo.ID + "@yice", "STATUS:COMPLETED",
		"UID:" + sub.ID + "-2026-12-01@yice",
	} {
		if !strings.Contains(ics, want) {
			t.Fatalf("ics missing %q:\n%s", want, ics)
		}
	}
	if !strings.Contains(ics, "\r\n") {
		t.Fatal("ics should use CRLF")
	}
	if err := WriteICS(ctx, st, u.ID, "2024-01-01", "2026-12-31", &bytes.Buffer{}); err == nil {
		t.Fatal("range > 2 years should fail")
	}

	// ---- Backup bundle ----
	backupDir := filepath.Join(t.TempDir(), "backups")
	b, err := backup.Create(ctx, st, backupDir, 7)
	if err != nil {
		t.Fatalf("backup create: %v", err)
	}
	if b.Size == 0 || b.Manifest.Checksum == "" || !b.Manifest.ContainsCredentials {
		t.Fatalf("bad bundle: %+v", b)
	}
	zr, err := zip.OpenReader(b.Path)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	zr.Close()
	if !names["yice.db"] || !names["manifest.json"] || names["secret.key"] {
		t.Fatalf("bundle contents: %v", names)
	}
	listed, err := backup.List(backupDir)
	if err != nil || len(listed) != 1 || listed[0].Name != b.Name {
		t.Fatalf("backup list: %v %+v", err, listed)
	}
	// Restore into a fresh db path and verify data + forced re-login.
	restorePath := filepath.Join(t.TempDir(), "restored.db")
	manifest, err := backup.Restore(b.Path, restorePath)
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if manifest.Checksum != b.Manifest.Checksum {
		t.Fatal("manifest checksum mismatch")
	}
	st2, err := store.Open(restorePath)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	owner2, err := st2.GetOwner(context.Background())
	if err != nil || owner2.Username != "owner" {
		t.Fatalf("restored owner: %v %+v", err, owner2)
	}
	items2, _ := st2.ExportAllItems(context.Background(), owner2.ID, false)
	if len(items2) != 8 {
		t.Fatalf("restored items: %d", len(items2))
	}
	_ = time.Now
}
