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
	dbBytes, err := os.ReadFile(tmpPath)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(dbBytes)
	checksum := hex.EncodeToString(sum[:])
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
	if err := writeFile("yice.db", strings.NewReader(string(dbBytes))); err != nil {
		zw.Close()
		tmpZip.Close()
		os.Remove(tmpZipPath)
		return nil, err
	}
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
	name := "yice-backup-" + now.Format("20060102-150405") + ".yicebak"
	finalPath := filepath.Join(dir, name)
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
	rc, err := dbFile.Open()
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(rc)
	rc.Close()
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != manifest.Checksum {
		return nil, fmt.Errorf("checksum mismatch")
	}
	// Verify it is a SQLite database.
	if len(data) < 16 || string(data[:15]) != "SQLite format 3" {
		return nil, fmt.Errorf("snapshot is not a SQLite database")
	}
	tmp := dbPath + ".restore.tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return nil, err
	}
	_ = os.Remove(dbPath + "-wal")
	_ = os.Remove(dbPath + "-shm")
	if err := os.Rename(tmp, dbPath); err != nil {
		os.Remove(tmp)
		return nil, err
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
		_, err = io.Copy(out, rc)
		out.Close()
		rc.Close()
		if err != nil {
			return nil, err
		}
	}
	return &manifest, nil
}
