package store

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

type keyPathFixture struct {
	st      *Store
	ownerID string
	rows200 []*itemRow
}

func newKeyPathFixture(b *testing.B) *keyPathFixture {
	b.Helper()
	dir := b.TempDir()
	st, err := Open(filepath.Join(dir, "yice.db"))
	if err != nil {
		b.Fatalf("open store: %v", err)
	}
	b.Cleanup(func() { st.Close() })
	ctx := context.Background()
	raw, _, err := st.EnsureSetupToken(ctx, time.Hour)
	if err != nil {
		b.Fatal(err)
	}
	u, err := st.SetupOwner(ctx, raw, "owner", "owner@example.com", "password12345")
	if err != nil {
		b.Fatal(err)
	}
	tag, err := st.CreateTag(ctx, u.ID, &Tag{Name: "性能"})
	if err != nil {
		b.Fatal(err)
	}
	list, err := st.CreateList(ctx, u.ID, &List{Name: "收件箱"})
	if err != nil {
		b.Fatal(err)
	}
	acc, err := st.CreateAccount(ctx, u.ID, &Account{Name: "现金", Currency: "CNY"})
	if err != nil {
		b.Fatal(err)
	}
	cat, err := st.CreateCategory(ctx, u.ID, &Category{Name: "餐饮", Direction: "expense"})
	if err != nil {
		b.Fatal(err)
	}
	today := time.Now().UTC().Format("2006-01-02")
	due := addDaysDate(today, 3)
	for i := 0; i < 200; i++ {
		body := fmt.Sprintf("项目报告正文 %d", i)
		if _, err := st.CreateTodo(ctx, u.ID, &Todo{
			ItemCommon: ItemCommon{Title: fmt.Sprintf("待办 %d 项目报告", i), BodyMD: body, TagIDs: []string{tag.ID}},
			ListID:     &list.ID, Status: "open", DueDate: &due, DueTZ: "UTC",
		}); err != nil {
			b.Fatalf("seed todo %d: %v", i, err)
		}
	}
	for i := 0; i < 200; i++ {
		if _, err := st.CreateMemo(ctx, u.ID, &Memo{
			ItemCommon: ItemCommon{Title: fmt.Sprintf("备忘 报 %d", i), BodyMD: fmt.Sprintf("项目报告记录 %d", i), TagIDs: []string{tag.ID}},
		}); err != nil {
			b.Fatalf("seed memo %d: %v", i, err)
		}
	}
	startBase := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)
	for i := 0; i < 100; i++ {
		s := startBase.Add(time.Duration(i) * time.Hour)
		sa, ea := formatMillis(s.UnixMilli()), formatMillis(s.Add(time.Hour).UnixMilli())
		if _, err := st.CreateEvent(ctx, u.ID, &Event{
			ItemCommon: ItemCommon{Title: fmt.Sprintf("日程 %d", i), BodyMD: "项目报告会议", TagIDs: []string{tag.ID}},
			AllDay:     false, TZ: "UTC", StartsAt: &sa, EndsAt: &ea,
		}); err != nil {
			b.Fatalf("seed event %d: %v", i, err)
		}
	}
	for i := 0; i < 100; i++ {
		if _, err := st.CreateLedgerEntry(ctx, u.ID, &LedgerEntry{
			ItemCommon:   ItemCommon{Title: fmt.Sprintf("账目 %d", i), BodyMD: "项目报告开销", TagIDs: []string{tag.ID}},
			OccurredDate: today, Direction: "expense", AmountMinor: int64(1000 + i), Currency: "CNY",
			AccountID: &acc.ID, CategoryID: &cat.ID,
		}); err != nil {
			b.Fatalf("seed ledger %d: %v", i, err)
		}
	}
	for i := 0; i < 50; i++ {
		if _, err := st.CreateSubscription(ctx, u.ID, &Subscription{
			ItemCommon: ItemCommon{Title: fmt.Sprintf("订阅 %d", i), BodyMD: "项目报告服务", TagIDs: []string{tag.ID}},
			Status:     "active", StartDate: today, TZ: "Asia/Shanghai",
			AccountID: &acc.ID, CategoryID: &cat.ID,
			Terms: []SubscriptionTerm{{
				EffectiveFrom: today, AmountMinor: 2500, Currency: "CNY",
				Freq: "MONTHLY", Interval: 1, MonthEndPolicy: "clamp", TZ: "Asia/Shanghai",
			}},
		}); err != nil {
			b.Fatalf("seed subscription %d: %v", i, err)
		}
	}
	if _, err := st.CreateTodo(ctx, u.ID, &Todo{
		ItemCommon: ItemCommon{Title: "每日重复待办", BodyMD: "项目报告", TagIDs: []string{tag.ID}},
		Status:     "open", DueDate: &due, DueTZ: "UTC",
		Recurrence: &RecurrenceRule{Freq: "DAILY", Interval: 1, TZ: "UTC"},
	}); err != nil {
		b.Fatalf("seed recurring todo: %v", err)
	}
	rows, err := st.DB.Query(`SELECT `+itemCols+` FROM yice_items WHERE owner_id=? AND type='todo' AND deleted_at IS NULL ORDER BY updated_at DESC LIMIT 200`, u.ID)
	if err != nil {
		b.Fatal(err)
	}
	list200, err := collectItemRows(rows)
	if err != nil {
		b.Fatal(err)
	}
	return &keyPathFixture{st: st, ownerID: u.ID, rows200: list200}
}

func BenchmarkKeyPaths(b *testing.B) {
	fx := newKeyPathFixture(b)
	ctx := context.Background()
	st, ownerID := fx.st, fx.ownerID
	now := time.Now().UTC()
	fromIn := now.AddDate(0, 0, -7).UnixMilli()
	toIn := now.AddDate(0, 0, 23).UnixMilli()
	fromOut := now.AddDate(3, 0, 0).UnixMilli()
	toOut := now.AddDate(3, 0, 0).AddDate(0, 0, 30).UnixMilli()

	b.Run("ListTodos200", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if _, _, err := st.ListTodos(ctx, ownerID, TodoFilter{Limit: 200}); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("ListMemos200", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if _, _, err := st.ListMemos(ctx, ownerID, 200, 0); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("ListEvents100", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if _, _, err := st.ListEvents(ctx, ownerID, 100, 0); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("ListLedger100", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if _, _, err := st.ListLedgerEntries(ctx, ownerID, LedgerFilter{Limit: 100}); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("ListSubscriptions50", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if _, _, err := st.ListSubscriptions(ctx, ownerID, "", 50, 0); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("SearchFTS20", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if _, err := st.Search(ctx, ownerID, SearchQuery{Q: "项目报告", Limit: 20}); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("SearchLIKE20", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if _, err := st.Search(ctx, ownerID, SearchQuery{Q: "报", Limit: 20}); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("SyncPull200", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if _, _, _, _, err := st.SyncPull(ctx, ownerID, 0, 200); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("SyncBootstrap", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if _, err := st.SyncBootstrap(ctx, ownerID); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("QueryOccurrencesInWindow", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if _, err := st.QueryOccurrences(ctx, ownerID, fromIn, toIn, "Asia/Shanghai", nil); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("QueryOccurrencesOutOfWindow", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if _, err := st.QueryOccurrences(ctx, ownerID, fromOut, toOut, "Asia/Shanghai", nil); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("BulkHydration200Rows", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if _, err := loadItemsForSyncBulk(ctx, st.DB, fx.rows200); err != nil {
				b.Fatal(err)
			}
		}
	})
}
