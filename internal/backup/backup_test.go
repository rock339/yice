package backup

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"yice/internal/store"
)

func newOwnerStore(t *testing.T) (*store.Store, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "yice.db"))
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
	return st, u.ID
}

func TestBackupUniqueNamesAndRestoreRoundTrip(t *testing.T) {
	st, owner := newOwnerStore(t)
	ctx := context.Background()
	if _, err := st.CreateMemo(ctx, owner, &store.Memo{ItemCommon: store.ItemCommon{Title: "备份内容"}}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "backups")
	b1, err := Create(ctx, st, dir, 5)
	if err != nil {
		t.Fatal(err)
	}
	b2, err := Create(ctx, st, dir, 5)
	if err != nil {
		t.Fatal(err)
	}
	if b1.Name == b2.Name || b1.Path == b2.Path {
		t.Fatalf("same-second backups collided: %s %s", b1.Name, b2.Name)
	}
	bundles, err := List(dir)
	if err != nil || len(bundles) != 2 {
		t.Fatalf("list backups: n=%d err=%v", len(bundles), err)
	}
	if b1.Manifest.SchemaVersion != store.SchemaVersion || b1.Manifest.ProgramVersion == "" {
		t.Fatalf("manifest metadata: %+v", b1.Manifest)
	}

	restoreDir := t.TempDir()
	dbPath := filepath.Join(restoreDir, "yice.db")
	manifest, err := RestoreWithOptions(b2.Path, dbPath, RestoreOptions{Force: true})
	if err != nil {
		t.Fatal(err)
	}
	if manifest.Checksum != b2.Manifest.Checksum {
		t.Fatalf("restored manifest checksum mismatch")
	}
	restored, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	memos, total, err := restored.ListMemos(context.Background(), owner, 50, 0)
	if err != nil || total != 1 || len(memos) != 1 || memos[0].Title != "备份内容" {
		t.Fatalf("restored data mismatch: total=%d memos=%v err=%v", total, memos, err)
	}
}

func tamperBundle(t *testing.T, src, dst string) {
	t.Helper()
	zr, err := zip.OpenReader(src)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	out, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(out)
	for _, f := range zr.File {
		w, err := zw.Create(f.Name)
		if err != nil {
			t.Fatal(err)
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		if f.Name == "yice.db" {
			raw, _ := io.ReadAll(rc)
			raw = append(raw, 'X')
			_, _ = w.Write(raw)
		} else {
			_, _ = io.Copy(w, rc)
		}
		rc.Close()
	}
	zw.Close()
	out.Close()
}

func TestRestoreChecksumFailureKeepsTargetIntact(t *testing.T) {
	st, owner := newOwnerStore(t)
	ctx := context.Background()
	if _, err := st.CreateMemo(ctx, owner, &store.Memo{ItemCommon: store.ItemCommon{Title: "x"}}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "backups")
	b, err := Create(ctx, st, dir, 5)
	if err != nil {
		t.Fatal(err)
	}
	corrupt := filepath.Join(t.TempDir(), "corrupt.yicebak")
	tamperBundle(t, b.Path, corrupt)

	targetDir := t.TempDir()
	dbPath := filepath.Join(targetDir, "yice.db")
	original := []byte("ORIGINAL-DB-CONTENT")
	if err := os.WriteFile(dbPath, original, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreWithOptions(corrupt, dbPath, RestoreOptions{Force: true}); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("expected checksum mismatch, got %v", err)
	}
	got, err := os.ReadFile(dbPath)
	if err != nil || !bytes.Equal(got, original) {
		t.Fatalf("target db was modified on failed restore: %q err=%v", got, err)
	}
	for _, p := range []string{store.RestoreTmpPath(dbPath), store.RestoreOldPath(dbPath)} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("restore leftover %s present: %v", p, err)
		}
	}
	// A stale tmp left by an earlier crash must not interfere with a later restore.
	if err := os.WriteFile(store.RestoreTmpPath(dbPath), []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreWithOptions(b.Path, dbPath, RestoreOptions{Force: true}); err != nil {
		t.Fatalf("restore after stale tmp: %v", err)
	}
	restored, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	if _, total, err := restored.ListMemos(context.Background(), owner, 10, 0); err != nil || total != 1 {
		t.Fatalf("restored memo total=%d err=%v", total, err)
	}
}
