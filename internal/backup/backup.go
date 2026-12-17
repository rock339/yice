// Package backup implements v0.4 instance backup bundles.
//
// A bundle is a zip archive containing yice.db (SQLite snapshot produced by
// VACUUM INTO), manifest.json and optional attachments/. The master key is
// intentionally never included; manifest.contains_credentials is true because
// the DB contains password hashes, token hashes and encrypted channel secrets.
package backup

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"yice/internal/store"
	"yice/internal/version"
)

const ProgramVersion = version.Version

type Manifest struct {
	Format              string `json:"format"`
	SchemaVersion       int    `json:"schema_version"`
	ProgramVersion      string `json:"program_version"`
	CreatedAt           string `json:"created_at"`
	Checksum            string `json:"checksum"` // sha256 of yice.db
	ContainsCredentials bool   `json:"contains_credentials"`
	HasAttachments      bool   `json:"has_attachments"`
}

type Bundle struct {
	Path     string   `json:"path"`
	Name     string   `json:"name"`
	Size     int64    `json:"size"`
	ModTime  string   `json:"mod_time"`
	Manifest Manifest `json:"manifest,omitempty"`
}

// Create writes a new backup bundle into dir and prunes old bundles per retention.
func Create(ctx context.Context, st *store.Store, dir string, retention int) (*Bundle, error) {
	if dir == "" {
		dir = st.BackupDir(ctx)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if retention <= 0 {
		retention = 7
	}
	tmpDB, err := os.CreateTemp("", "yice-backup-*.sqlite")
	if err != nil {
		return nil, err
	}
	tmpPath := tmpDB.Name()
	tmpDB.Close()
	_ = os.Remove(tmpPath)
	defer os.Remove(tmpPath)
	if err := st.BackupSQLiteTo(ctx, tmpPath); err != nil {
		return nil, fmt.Errorf("vacuum into: %w", err)
	}
	dbFile, err := os.Open(tmpPath)
	if err != nil {
		return nil, err
	}
	hasher := sha256.New()
	if _, err := io.Copy(hasher, dbFile); err != nil {
		dbFile.Close()
		return nil, err
	}
	checksum := hex.EncodeToString(hasher.Sum(nil))
	if _, err := dbFile.Seek(0, io.SeekStart); err != nil {
		dbFile.Close()
		return nil, err
	}
	now := time.Now().UTC()
	manifest := Manifest{
		Format: "yice.backup.v1", SchemaVersion: store.SchemaVersion, ProgramVersion: ProgramVersion,
		CreatedAt: now.Format(time.RFC3339), Checksum: checksum, ContainsCredentials: true,
	}
	attDir := filepath.Join(st.Dir, "attachments")
	attFiles := []string{}
	if info, err := os.Stat(attDir); err == nil && info.IsDir() {
		_ = filepath.WalkDir(attDir, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			rel, _ := filepath.Rel(attDir, path)
			attFiles = append(attFiles, rel)
			return nil
		})
	}
	manifest.HasAttachments = len(attFiles) > 0

	tmpZip, err := os.CreateTemp(dir, ".yice-backup-*.tmp")
	if err != nil {
		return nil, err
	}
	tmpZipPath := tmpZip.Name()
	zw := zip.NewWriter(tmpZip)
	writeFile := func(name string, r io.Reader) error {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		_, err = io.Copy(w, r)
		return err
	}
	if err := writeFile("yice.db", dbFile); err != nil {
		dbFile.Close()
		zw.Close()
		tmpZip.Close()
		os.Remove(tmpZipPath)
		return nil, err
	}
	dbFile.Close()
	mb, _ := json.MarshalIndent(manifest, "", "  ")
	if err := writeFile("manifest.json", strings.NewReader(string(mb))); err != nil {
		zw.Close()
		tmpZip.Close()
		os.Remove(tmpZipPath)
		return nil, err
	}
	for _, rel := range attFiles {
		f, err := os.Open(filepath.Join(attDir, rel))
		if err != nil {
			continue
		}
		err = writeFile(filepath.ToSlash(filepath.Join("attachments", rel)), f)
		f.Close()
		if err != nil {
			zw.Close()
			tmpZip.Close()
			os.Remove(tmpZipPath)
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		tmpZip.Close()
		os.Remove(tmpZipPath)
		return nil, err
	}
	if err := tmpZip.Close(); err != nil {
		os.Remove(tmpZipPath)
		return nil, err
	}
	baseName := "yice-backup-" + now.Format("20060102-150405")
	name := baseName + ".yicebak"
	finalPath := filepath.Join(dir, name)
	for i := 1; ; i++ {
		if _, err := os.Stat(finalPath); errors.Is(err, os.ErrNotExist) {
			break
		}
		name = fmt.Sprintf("%s-%02d.yicebak", baseName, i)
		finalPath = filepath.Join(dir, name)
	}
	if err := os.Rename(tmpZipPath, finalPath); err != nil {
		os.Remove(tmpZipPath)
		return nil, err
	}
	_ = os.Chmod(finalPath, 0o600)
	// Retention: keep newest N bundles.
	bundles, _ := List(dir)
	if len(bundles) > retention {
		for _, old := range bundles[retention:] {
			_ = os.Remove(old.Path)
		}
	}
	info, _ := os.Stat(finalPath)
	b := &Bundle{Path: finalPath, Name: name, ModTime: now.Format(time.RFC3339), Manifest: manifest}
	if info != nil {
		b.Size = info.Size()
	}
	return b, nil
}

// DailyBackupDue reports whether a daily backup is due at now: true when dir
// has no bundle yet, or when the newest bundle is at least interval old
// (default 24h). Checking this at startup compensates for processes that do
// not stay running across a full ticker interval.
func DailyBackupDue(dir string, now time.Time, interval time.Duration) (bool, error) {
	if interval <= 0 {
		interval = 24 * time.Hour
	}
	bundles, err := List(dir)
	if err != nil {
		return false, err
	}
	if len(bundles) == 0 {
		return true, nil
	}
	var newest time.Time
	for _, b := range bundles {
		t, err := time.Parse(time.RFC3339, b.ModTime)
		if err != nil {
			continue
		}
		if t.After(newest) {
			newest = t
		}
	}
	if newest.IsZero() {
		return true, nil
	}
	return !now.Before(newest.Add(interval)), nil
}

// List returns backup bundles in dir sorted newest first.
func List(dir string) ([]*Bundle, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []*Bundle{}, nil
		}
		return nil, err
	}
	var out []*Bundle
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".yicebak") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, &Bundle{Path: filepath.Join(dir, e.Name()), Name: e.Name(), Size: info.Size(), ModTime: info.ModTime().UTC().Format(time.RFC3339)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out, nil
}

// RestoreOptions controls restore safety checks.
type RestoreOptions struct {
	// Force allows restore even when the service lock cannot be acquired or
	// stale WAL/SHM files remain. Caller must ensure no process is using the DB.
	Force bool
}

// Restore validates a bundle, replaces dbPath atomically and restores
// attachments. The caller must open the DB afterwards to revoke sessions/tokens
// and write the restore audit event.
func Restore(bundlePath, dbPath string) (*Manifest, error) {
	return RestoreWithOptions(bundlePath, dbPath, RestoreOptions{})
}

// RestoreWithOptions performs a hard service-stopped check before replacing the
// database: it must acquire the exclusive instance lock held by yice serve.
func RestoreWithOptions(bundlePath, dbPath string, opts RestoreOptions) (*Manifest, error) {
	var lock *InstanceLock
	if !opts.Force {
		var err error
		lock, err = AcquireInstanceLock(dbPath)
		if err != nil {
			if errors.Is(err, ErrServiceRunning) {
				return nil, fmt.Errorf("%w: stop the service before restoring, or pass --force to override", err)
			}
			return nil, err
		}
		defer lock.Close()
		for _, suffix := range []string{"-wal", "-shm"} {
			if _, err := os.Stat(dbPath + suffix); err == nil {
				return nil, fmt.Errorf("%w: existing %s file found; cannot confirm the service is stopped (use --force to override)", ErrServiceRunning, dbPath+suffix)
			}
		}
	} else {
		// Best effort: if no other process holds the lock, still hold it during restore.
		if l, err := AcquireInstanceLock(dbPath); err == nil {
			lock = l
			defer lock.Close()
		}
	}
	if err := store.RecoverInterruptedRestore(dbPath); err != nil {
		return nil, err
	}
	zr, err := zip.OpenReader(bundlePath)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	var manifest Manifest
	var dbFile *zip.File
	foundManifest := false
	for _, f := range zr.File {
		switch f.Name {
		case "manifest.json":
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			if err := json.NewDecoder(rc).Decode(&manifest); err != nil {
				rc.Close()
				return nil, fmt.Errorf("invalid manifest: %w", err)
			}
			rc.Close()
			foundManifest = true
		case "yice.db":
			dbFile = f
		}
	}
	if !foundManifest || dbFile == nil {
		return nil, fmt.Errorf("bundle missing manifest.json or yice.db")
	}
	const maxRestoreDBBytes = 2 << 30 // 2 GiB safety cap for restore snapshots
	rc, err := dbFile.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	tmp := store.RestoreTmpPath(dbPath)
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	hasher := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(f, hasher), io.LimitReader(rc, maxRestoreDBBytes+1))
	if syncErr := f.Sync(); copyErr == nil {
		copyErr = syncErr
	}
	if closeErr := f.Close(); copyErr == nil {
		copyErr = closeErr
	}
	if copyErr != nil {
		os.Remove(tmp)
		return nil, copyErr
	}
	if n > maxRestoreDBBytes {
		os.Remove(tmp)
		return nil, fmt.Errorf("backup snapshot exceeds %d bytes", int64(maxRestoreDBBytes))
	}
	if hex.EncodeToString(hasher.Sum(nil)) != manifest.Checksum {
		os.Remove(tmp)
		return nil, fmt.Errorf("checksum mismatch")
	}
	// Verify it is a SQLite database by reading only the header.
	hdr := make([]byte, 16)
	hf, err := os.Open(tmp)
	if err != nil {
		os.Remove(tmp)
		return nil, err
	}
	_, err = io.ReadFull(hf, hdr)
	hf.Close()
	if err != nil || len(hdr) < 16 || string(hdr[:15]) != "SQLite format 3" {
		os.Remove(tmp)
		return nil, fmt.Errorf("snapshot is not a SQLite database")
	}
	// Crash-safe swap: move old db + WAL/SHM aside, then atomically install tmp.
	// A crash at any point is repaired by store.RecoverInterruptedRestore.
	oldPath := store.RestoreOldPath(dbPath)
	movedOld := false
	if _, err := os.Stat(dbPath); err == nil {
		if err := os.Rename(dbPath, oldPath); err != nil {
			os.Remove(tmp)
			return nil, err
		}
		movedOld = true
		for _, suffix := range []string{"-wal", "-shm"} {
			if _, err := os.Stat(dbPath + suffix); err == nil {
				_ = os.Rename(dbPath+suffix, oldPath+suffix)
			}
		}
	}
	if err := os.Rename(tmp, dbPath); err != nil {
		if movedOld {
			_ = os.Rename(oldPath, dbPath)
			for _, suffix := range []string{"-wal", "-shm"} {
				if _, e := os.Stat(oldPath + suffix); e == nil {
					_ = os.Rename(oldPath+suffix, dbPath+suffix)
				}
			}
		}
		os.Remove(tmp)
		return nil, err
	}
	for _, p := range []string{oldPath, oldPath + "-wal", oldPath + "-shm"} {
		_ = os.Remove(p)
	}
	// Restore attachments if present.
	attBase := filepath.Join(filepath.Dir(dbPath), "attachments")
	for _, f := range zr.File {
		if !strings.HasPrefix(f.Name, "attachments/") || strings.HasSuffix(f.Name, "/") {
			continue
		}
		rel := strings.TrimPrefix(f.Name, "attachments/")
		clean := filepath.Clean(rel)
		if strings.HasPrefix(clean, "..") || filepath.IsAbs(clean) {
			continue
		}
		dst := filepath.Join(attBase, clean)
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return nil, err
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		out, err := os.Create(dst)
		if err != nil {
			rc.Close()
			return nil, err
		}
		n, err = io.Copy(out, io.LimitReader(rc, store.MaxAttachmentBytes+1))
		out.Close()
		rc.Close()
		if err != nil {
			return nil, err
		}
		if n > store.MaxAttachmentBytes {
			_ = os.Remove(dst)
			return nil, fmt.Errorf("attachment %s exceeds %d bytes", rel, store.MaxAttachmentBytes)
		}
	}
	return &manifest, nil
}
