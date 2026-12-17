package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

func openConcurrentTestStore(t *testing.T, maxConns int) *Store {
	t.Helper()
	st, err := openWithConns(filepath.Join(t.TempDir(), "yice.db"), maxConns)
	if err != nil {
		t.Fatalf("open store with %d conns: %v", maxConns, err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestBugCompletionIgnoresBaseRev(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	u, _ := setupOwner(t, st)
	due := "2026-12-20"
	todo, err := st.CreateTodo(ctx, u.ID, &Todo{
		ItemCommon: ItemCommon{Title: "每日重复"},
		Status:     "open",
		DueDate:    &due,
		DueTZ:      "UTC",
		Recurrence: &RecurrenceRule{Freq: "DAILY", Interval: 1, TZ: "UTC"},
	})
	if err != nil {
		t.Fatal(err)
	}
	occKey := due + ":" + todo.ID
	mutationID := todo.ID + ":" + occKey

	// Create completion with base_rev 0 -> applied rev 1.
	res, _, err := st.SyncPush(ctx, u.ID, []Mutation{{
		OpID: "op-complete-1", Kind: KindTodoCompletion, ID: mutationID, Op: "upsert", BaseRev: 0,
	}})
	if err != nil || res[0].Status != "applied" || res[0].Rev != 1 {
		t.Fatalf("expected applied rev=1, got err=%v result=%+v", err, res[0])
	}

	// Stale upsert must conflict and return current version.
	res, _, err = st.SyncPush(ctx, u.ID, []Mutation{{
		OpID: "op-complete-stale", Kind: KindTodoCompletion, ID: mutationID, Op: "upsert", BaseRev: 999,
	}})
	if err != nil || res[0].Status != "conflict" || res[0].Error != "version_conflict" || res[0].Current == nil {
		t.Fatalf("expected conflict with current for stale upsert, got err=%v result=%+v", err, res[0])
	}

	// Stale delete must conflict too.
	res, _, err = st.SyncPush(ctx, u.ID, []Mutation{{
		OpID: "op-uncomplete-stale", Kind: KindTodoCompletion, ID: mutationID, Op: "delete", BaseRev: 12345,
	}})
	if err != nil || res[0].Status != "conflict" || res[0].Error != "version_conflict" || res[0].Current == nil {
		t.Fatalf("expected conflict with current for stale delete, got err=%v result=%+v", err, res[0])
	}

	// Correct base_rev deletes the completion and advances rev to 2.
	res, _, err = st.SyncPush(ctx, u.ID, []Mutation{{
		OpID: "op-uncomplete-ok", Kind: KindTodoCompletion, ID: mutationID, Op: "delete", BaseRev: 1,
	}})
	if err != nil || res[0].Status != "applied" || res[0].Rev != 2 {
		t.Fatalf("expected applied rev=2, got err=%v result=%+v", err, res[0])
	}
}

func TestBugSyncPullLimitOver500(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	u, _ := setupOwner(t, st)
	for _, limit := range []int{501, 600, 1000} {
		if _, _, _, _, err := st.SyncPull(ctx, u.ID, 0, limit); !errors.Is(err, ErrInvalid) {
			t.Fatalf("SyncPull limit=%d: want ErrInvalid, got %v", limit, err)
		}
	}
	if _, _, _, _, err := st.SyncPull(ctx, u.ID, 0, 500); err != nil {
		t.Fatalf("SyncPull limit=500 should be accepted: %v", err)
	}
}

func TestBugConcurrentWriteNoSilent500(t *testing.T) {
	st := openConcurrentTestStore(t, 4)
	ctx := context.Background()
	u, _ := setupOwner(t, st)
	const workers = 4
	const perWorker = 8
	var wg sync.WaitGroup
	errCh := make(chan error, workers*perWorker)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				if _, err := st.CreateMemo(ctx, u.ID, &Memo{ItemCommon: ItemCommon{Title: fmt.Sprintf("并发-%d-%d", w, i)}}); err != nil {
					errCh <- err
				}
			}
		}(w)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent write failed with %d connections: %v", 4, err)
	}
}

func makeSolidPNG(w, h int) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = 0x80
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func TestDetectImageLargeMemory(t *testing.T) {
	// 6000x6000 (36 MP) previously decoded fully (~137 MiB). It must now be
	// rejected from the header/size check before image.Decode runs.
	data := makeSolidPNG(6000, 6000)
	runtime.GC()
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	start := time.Now()
	_, _, _, err := DetectImageMime(data)
	elapsed := time.Since(start)
	runtime.ReadMemStats(&m1)
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected oversized image to be rejected with ErrInvalid, got %v", err)
	}
	if alloc := m1.TotalAlloc - m0.TotalAlloc; alloc > 20<<20 {
		t.Fatalf("oversized image rejection allocated %d bytes; expected early reject without full decode", alloc)
	}
	if elapsed > 100*time.Millisecond {
		t.Fatalf("oversized image rejection took %s; expected early header-only rejection", elapsed)
	}

	ok := makeSolidPNG(64, 64)
	mime, w, h, err := DetectImageMime(ok)
	if err != nil || mime != "image/png" || w != 64 || h != 64 {
		t.Fatalf("small png should still be accepted: mime=%q w=%d h=%d err=%v", mime, w, h, err)
	}
}

func TestBugRestoreLedgerSubProjectionStale(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	u, _ := setupOwner(t, st)
	today := time.Now().UTC().Format("2006-01-02")
	sub, err := st.CreateSubscription(ctx, u.ID, &Subscription{
		ItemCommon: ItemCommon{Title: "订阅"},
		Status:     "active", StartDate: today, TZ: "Asia/Shanghai",
		Terms: []SubscriptionTerm{{EffectiveFrom: today, AmountMinor: 1000, Currency: "CNY", Freq: "MONTHLY", Interval: 1, MonthEndPolicy: "clamp", TZ: "Asia/Shanghai"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	led, err := st.SettleSubscription(ctx, u.ID, sub.ID, today, today, "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	from := time.Now().UTC().Add(-24 * time.Hour).UnixMilli()
	to := time.Now().UTC().Add(72 * time.Hour).UnixMilli()
	stateOf := func() string {
		occs, err := st.QueryOccurrences(ctx, u.ID, from, to, "Asia/Shanghai", []string{"subscription"})
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range occs {
			if o.ItemID == sub.ID && o.StartDate != nil && *o.StartDate == today {
				return o.State
			}
		}
		return "<none>"
	}
	if got := stateOf(); got != "settled" {
		t.Fatalf("after settle state=%s, want settled", got)
	}
	if _, err := st.VoidLedgerEntry(ctx, u.ID, led.ID, 0); err != nil {
		t.Fatal(err)
	}
	if got := stateOf(); got != "unsettled" {
		t.Fatalf("after void state=%s, want unsettled", got)
	}
	if _, err := st.RestoreItem(ctx, u.ID, led.ID); err != nil {
		t.Fatal(err)
	}
	if got := stateOf(); got != "settled" {
		t.Fatalf("after restore state=%s, want settled", got)
	}
}
