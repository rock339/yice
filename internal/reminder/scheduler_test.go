package reminder

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"yice/internal/store"
)

func setup(t *testing.T) (*store.Store, *store.User) {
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

func ptrS(s string) *string { return &s }

func TestSchedulerDeliversRetriesWithBarkAndContentPrivacy(t *testing.T) {
	st, u := setup(t)
	ctx := context.Background()
	var mu sync.Mutex
	calls := 0
	var payloads []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		var p map[string]any
		_ = json.NewDecoder(r.Body).Decode(&p)
		payloads = append(payloads, p)
		w.Header().Set("Content-Type", "application/json")
		if calls == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"code":500,"message":"fail"}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":200,"message":"ok"}`))
	}))
	defer srv.Close()
	dev, err := st.CreateBarkDevice(ctx, u.ID, "iPhone", srv.URL, "device-key", true)
	if err != nil {
		t.Fatal(err)
	}
	_ = dev
	base := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	ev, err := st.CreateEvent(ctx, u.ID, &store.Event{
		ItemCommon: store.ItemCommon{Title: "秘密日程", BodyMD: "机密正文"}, TZ: "UTC",
		StartsAt: ptrS(base.Add(10 * time.Minute).Format(time.RFC3339)),
		EndsAt:   ptrS(base.Add(time.Hour).Format(time.RFC3339)),
	})
	if err != nil {
		t.Fatal(err)
	}
	rem, err := st.CreateReminder(ctx, u.ID, &store.Reminder{
		ItemID: ev.ID, TriggerType: "relative", Anchor: "start", OffsetSec: 0, ChannelsMask: store.ChannelMaskBark, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	now := base.Add(10*time.Minute + time.Second)
	sched := New(st, log.New(io.Discard, "", 0))
	sched.Now = func() time.Time { return now }
	n, err := sched.TickOnce(ctx)
	if err != nil || n != 1 {
		t.Fatalf("tick 1: n=%d err=%v", n, err)
	}
	jobs, err := st.ListReminderJobs(ctx, u.ID, ev.ID, 10)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("jobs: %v %+v", err, jobs)
	}
	j := jobs[0]
	if j.Status != store.JobPending || j.Attempts != 1 || j.LastErrorCode == "" || j.ReminderID != rem.ID {
		t.Fatalf("job after first failure: %+v", j)
	}
	// Default include_content=false: notification must not leak title/body.
	mu.Lock()
	first := payloads[0]
	mu.Unlock()
	if strings.Contains(first["title"].(string), "秘密日程") || strings.Contains(first["body"].(string), "机密正文") || strings.Contains(first["body"].(string), "秘密日程") {
		t.Fatalf("privacy leak with include_content=false: %v", first)
	}
	if first["device_key"] != "device-key" {
		t.Fatalf("wrong device key: %v", first)
	}

	// Retry after 1 minute backoff -> success.
	now = now.Add(2 * time.Minute)
	if n, err := sched.TickOnce(ctx); err != nil || n != 1 {
		t.Fatalf("tick 2: n=%d err=%v", n, err)
	}
	jobs, _ = st.ListReminderJobs(ctx, u.ID, ev.ID, 10)
	j = jobs[0]
	if j.Status != store.JobDone || j.Attempts != 2 || j.FiredAt == nil {
		t.Fatalf("job after retry success: %+v", j)
	}
	dels, err := st.ListReminderDeliveries(ctx, j.ID)
	if err != nil || len(dels) != 2 {
		t.Fatalf("deliveries: %v %+v", err, dels)
	}
	if dels[0].Status != "failed" || dels[1].Status != "sent" || dels[0].AttemptNo != 1 || dels[1].AttemptNo != 2 {
		t.Fatalf("delivery attempts: %+v %+v", dels[0], dels[1])
	}
	if dels[1].TargetID != dev.ID || dels[1].Channel != "bark" {
		t.Fatalf("delivery target: %+v", dels[1])
	}
	// Enable include_content -> second event payload contains title/body.
	settings, _ := st.GetUserSettings(ctx, u.ID)
	settings.IncludeContent = true
	if _, err := st.SaveUserSettings(ctx, settings); err != nil {
		t.Fatal(err)
	}
	ev2, err := st.CreateEvent(ctx, u.ID, &store.Event{
		ItemCommon: store.ItemCommon{Title: "公开日程", BodyMD: "公开正文"}, TZ: "UTC",
		StartsAt: ptrS(now.Add(5 * time.Minute).Format(time.RFC3339)),
		EndsAt:   ptrS(now.Add(25 * time.Minute).Format(time.RFC3339)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateReminder(ctx, u.ID, &store.Reminder{ItemID: ev2.ID, TriggerType: "relative", Anchor: "start", OffsetSec: 0, ChannelsMask: store.ChannelMaskBark}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(6 * time.Minute)
	if n, err := sched.TickOnce(ctx); err != nil || n != 1 {
		t.Fatalf("tick content: n=%d err=%v", n, err)
	}
	mu.Lock()
	last := payloads[len(payloads)-1]
	mu.Unlock()
	if !strings.Contains(last["title"].(string), "公开日程") || !strings.Contains(last["body"].(string), "公开正文") {
		t.Fatalf("include_content=true missing content: %v", last)
	}
}

func TestSchedulerMissedAndQuietHours(t *testing.T) {
	st, u := setup(t)
	ctx := context.Background()
	base := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	// Event starting at base, reminder 3h before => scheduled 3h in past; >2h grace -> missed.
	ev, err := st.CreateEvent(ctx, u.ID, &store.Event{
		ItemCommon: store.ItemCommon{Title: "过期"}, TZ: "UTC",
		StartsAt: ptrS(base.Format(time.RFC3339)), EndsAt: ptrS(base.Add(time.Hour).Format(time.RFC3339)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateReminder(ctx, u.ID, &store.Reminder{ItemID: ev.ID, TriggerType: "relative", Anchor: "start", OffsetSec: 3 * 3600, ChannelsMask: store.ChannelMaskBark}); err != nil {
		t.Fatal(err)
	}
	now := base.Add(time.Hour)
	sched := New(st, log.New(io.Discard, "", 0))
	sched.Now = func() time.Time { return now }
	// First tick materializes the overdue job (MarkMissedJobs runs before materialize).
	if _, err := sched.TickOnce(ctx); err != nil {
		t.Fatal(err)
	}
	// It is currently past scheduled+2h, next tick marks it missed.
	if _, err := sched.TickOnce(ctx); err != nil {
		t.Fatal(err)
	}
	jobs, _ := st.ListReminderJobs(ctx, u.ID, ev.ID, 10)
	if len(jobs) != 1 || jobs[0].Status != store.JobMissed || jobs[0].LastErrorCode != "missed" {
		t.Fatalf("expected missed job: %+v", jobs)
	}

	// Quiet hours: 22:00-08:00 UTC; event 23:00 for 30 min ends before quiet end -> missed.
	settings, _ := st.GetUserSettings(ctx, u.ID)
	settings.Timezone = "UTC"
	settings.QuietHoursEnabled = true
	settings.QuietStartMin = 22 * 60
	settings.QuietEndMin = 8 * 60
	if _, err := st.SaveUserSettings(ctx, settings); err != nil {
		t.Fatal(err)
	}
	qbase := time.Date(2026, 12, 18, 23, 0, 0, 0, time.UTC)
	evShort, err := st.CreateEvent(ctx, u.ID, &store.Event{
		ItemCommon: store.ItemCommon{Title: "夜间短会"}, TZ: "UTC",
		StartsAt: ptrS(qbase.Format(time.RFC3339)), EndsAt: ptrS(qbase.Add(30 * time.Minute).Format(time.RFC3339)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateReminder(ctx, u.ID, &store.Reminder{ItemID: evShort.ID, TriggerType: "relative", Anchor: "start", OffsetSec: 0, ChannelsMask: store.ChannelMaskBark}); err != nil {
		t.Fatal(err)
	}
	evLong, err := st.CreateEvent(ctx, u.ID, &store.Event{
		ItemCommon: store.ItemCommon{Title: "夜间长会"}, TZ: "UTC",
		StartsAt: ptrS(qbase.Format(time.RFC3339)), EndsAt: ptrS(qbase.Add(12 * time.Hour).Format(time.RFC3339)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateReminder(ctx, u.ID, &store.Reminder{ItemID: evLong.ID, TriggerType: "relative", Anchor: "start", OffsetSec: 0, ChannelsMask: store.ChannelMaskBark}); err != nil {
		t.Fatal(err)
	}
	now = qbase.Add(-30 * time.Minute)
	if _, err := sched.TickOnce(ctx); err != nil {
		t.Fatal(err)
	}
	shortJobs, _ := st.ListReminderJobs(ctx, u.ID, evShort.ID, 10)
	if len(shortJobs) != 1 || shortJobs[0].Status != store.JobMissed || shortJobs[0].LastErrorCode != "quiet_hours" {
		t.Fatalf("short event during quiet hours should be missed: %+v", shortJobs)
	}
	longJobs, _ := st.ListReminderJobs(ctx, u.ID, evLong.ID, 10)
	if len(longJobs) != 1 || longJobs[0].Status != store.JobPending {
		t.Fatalf("long event should be delayed: %+v", longJobs)
	}
	wantQuietEnd := time.Date(2026, 12, 19, 8, 0, 0, 0, time.UTC).Format(time.RFC3339)
	if longJobs[0].NextAttemptAt != wantQuietEnd {
		t.Fatalf("quiet delayed next_attempt_at=%s want %s", longJobs[0].NextAttemptAt, wantQuietEnd)
	}
}
