package backup

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"yice/internal/store"
)

func TestDailyBackupDueStartupCatchUp(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "backups")
	now := time.Now().UTC()
	if due, err := DailyBackupDue(dir, now, 24*time.Hour); err != nil || !due {
		t.Fatalf("empty dir should be due: due=%v err=%v", due, err)
	}
	st, owner := newOwnerStore(t)
	ctx := context.Background()
	if _, err := st.CreateMemo(ctx, owner, &store.Memo{ItemCommon: store.ItemCommon{Title: "backup due"}}); err != nil {
		t.Fatal(err)
	}
	b, err := Create(ctx, st, dir, 5)
	if err != nil {
		t.Fatal(err)
	}
	if due, err := DailyBackupDue(dir, time.Now().UTC(), 24*time.Hour); err != nil || due {
		t.Fatalf("fresh backup should not be due: due=%v err=%v", due, err)
	}
	old := time.Now().UTC().Add(-25 * time.Hour)
	if err := os.Chtimes(b.Path, old, old); err != nil {
		t.Fatal(err)
	}
	if due, err := DailyBackupDue(dir, time.Now().UTC(), 24*time.Hour); err != nil || !due {
		t.Fatalf("stale backup should be due (startup catch-up): due=%v err=%v", due, err)
	}
}
