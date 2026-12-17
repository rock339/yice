package backup

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRestoreRefusesWhenServiceLockHeldOrWALPresent(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "yice.db")
	bundle := filepath.Join(dir, "missing.yicebak")

	lock, err := AcquireInstanceLock(dbPath)
	if err != nil {
		t.Fatalf("acquire lock: %v", err)
	}
	if _, err := RestoreWithOptions(bundle, dbPath, RestoreOptions{}); !errors.Is(err, ErrServiceRunning) {
		t.Fatalf("restore while lock held: want ErrServiceRunning, got %v", err)
	}
	if _, err := RestoreWithOptions(bundle, dbPath, RestoreOptions{Force: true}); errors.Is(err, ErrServiceRunning) {
		t.Fatalf("force restore should bypass lock check, got %v", err)
	}
	if err := lock.Close(); err != nil {
		t.Fatalf("close lock: %v", err)
	}

	if err := os.WriteFile(dbPath+"-wal", []byte("wal"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreWithOptions(bundle, dbPath, RestoreOptions{}); !errors.Is(err, ErrServiceRunning) {
		t.Fatalf("restore with stale wal: want ErrServiceRunning, got %v", err)
	}
	if _, err := RestoreWithOptions(bundle, dbPath, RestoreOptions{Force: true}); errors.Is(err, ErrServiceRunning) {
		t.Fatalf("force restore should bypass wal check, got %v", err)
	}
}
