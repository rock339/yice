package backup

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// ErrServiceRunning indicates another yice process holds the instance lock.
var ErrServiceRunning = errors.New("yice service appears to be running")

// InstanceLock is an exclusive advisory lock held by a running yice serve
// process for its lifetime. Restore acquires the same lock non-blocking to
// confirm the service is stopped before replacing the database file.
type InstanceLock struct {
	file *os.File
}

func InstanceLockPath(dbPath string) string {
	return dbPath + ".lock"
}

// AcquireInstanceLock tries to take an exclusive non-blocking lock on the
// instance lock file. It returns ErrServiceRunning if the lock is held.
func AcquireInstanceLock(dbPath string) (*InstanceLock, error) {
	lockPath := InstanceLockPath(dbPath)
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open instance lock: %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if err == syscall.EWOULDBLOCK || err == syscall.EAGAIN {
			return nil, fmt.Errorf("%w (%s)", ErrServiceRunning, lockPath)
		}
		return nil, fmt.Errorf("lock instance: %w", err)
	}
	return &InstanceLock{file: f}, nil
}

func (l *InstanceLock) Close() error {
	if l == nil || l.file == nil {
		return nil
	}
	_ = syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN)
	err := l.file.Close()
	l.file = nil
	return err
}
