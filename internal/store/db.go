package store

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	_ "time/tzdata"

	sqlite "modernc.org/sqlite"
)

var (
	ErrNotFound      = errors.New("not found")
	ErrConflict      = errors.New("conflict")
	ErrForbidden     = errors.New("forbidden")
	ErrInvalid       = errors.New("invalid input")
	ErrUnauthorized  = errors.New("unauthorized")
	ErrSetupRequired = errors.New("setup required")
)

// Store wraps the SQLite database used by yice.
type Store struct {
	DB   *sql.DB
	Path string
	Dir  string
	Key  []byte // 32-byte master key for encrypting channel secrets; never stored in DB/backup
	FTS5 bool

	// initState caches whether an owner is configured: 0 unknown, 1 no, 2 yes.
	initState atomic.Int32
}

// defaultMaxOpenConns allows readers to proceed while a write transaction is
// active (WAL mode); :memory: shared-cache databases stay single-connection.
const defaultMaxOpenConns = 4

// Open opens (and migrates) the SQLite database at path.
func Open(path string) (*Store, error) {
	if path == ":memory:" {
		return openWithConns(path, 1)
	}
	return openWithConns(path, defaultMaxOpenConns)
}

const (
	// RestoreTmpSuffix / RestoreOldSuffix are shared between backup.Restore
	// and Store.Open's crash recovery.
	RestoreTmpSuffix = ".restore.tmp"
	RestoreOldSuffix = ".restore.old"
)

func RestoreTmpPath(dbPath string) string { return dbPath + RestoreTmpSuffix }
func RestoreOldPath(dbPath string) string { return dbPath + RestoreOldSuffix }

// RecoverInterruptedRestore rolls back or cleans up artifacts left by a crash
// during backup restore: db.old + db.old-wal/shm are restored when db is
// missing; otherwise stale old/tmp files are removed once db exists.
func RecoverInterruptedRestore(dbPath string) error {
	if dbPath == "" || dbPath == ":memory:" {
		return nil
	}
	old := RestoreOldPath(dbPath)
	tmp := RestoreTmpPath(dbPath)
	if _, err := os.Stat(dbPath); errors.Is(err, os.ErrNotExist) {
		if _, err2 := os.Stat(old); err2 == nil {
			if err := os.Rename(old, dbPath); err != nil {
				return fmt.Errorf("restore old database: %w", err)
			}
			for _, suffix := range []string{"-wal", "-shm"} {
				if _, err := os.Stat(old + suffix); err == nil {
					_ = os.Rename(old+suffix, dbPath+suffix)
				} else {
					_ = os.Remove(old + suffix)
				}
			}
		}
	} else if err != nil {
		return err
	}
	if _, err := os.Stat(dbPath); err == nil {
		for _, p := range []string{old, old + "-wal", old + "-shm", tmp} {
			_ = os.Remove(p)
		}
	}
	return nil
}

func openWithConns(path string, maxConns int) (*Store, error) {
	if maxConns < 1 {
		maxConns = 1
	}
	if path != ":memory:" {
		if dir := filepath.Dir(path); dir != "." && dir != "" {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return nil, fmt.Errorf("create data dir: %w", err)
			}
		}
		if err := RecoverInterruptedRestore(path); err != nil {
			return nil, fmt.Errorf("recover interrupted restore: %w", err)
		}
	}
	dsn := path
	if path == ":memory:" {
		dsn = "file:yice-mem?mode=memory&cache=shared"
	}
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	dsn += sep + "_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(maxConns)
	db.SetMaxIdleConns(maxConns)
	dir := "."
	if path != ":memory:" {
		dir = filepath.Dir(path)
	}
	s := &Store{DB: db, Path: path, Dir: dir}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	if path != ":memory:" {
		_ = os.Chmod(path, 0o600)
	}
	if err := s.loadOrCreateMasterKey(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.DB.Close() }

// SchemaVersion is the latest sequential migration version understood by this
// binary. Databases with a newer version are rejected instead of silently
// running against an unknown schema.
const SchemaVersion = 3

type migration struct {
	version int
	name    string
	up      func(ctx context.Context, tx *sql.Tx) error
}

var migrations = []migration{
	{version: 1, name: "initial_schema", up: func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, schemaSQL)
		return err
	}},
	{version: 2, name: "idempotency_status", up: func(ctx context.Context, tx *sql.Tx) error {
		has, err := tableHasColumn(ctx, tx, "yice_idempotency", "status")
		if err != nil {
			return err
		}
		if has {
			return nil
		}
		_, err = tx.ExecContext(ctx, `ALTER TABLE yice_idempotency ADD COLUMN status TEXT NOT NULL DEFAULT 'completed'`)
		return err
	}},
	{version: 3, name: "projection_query_indexes", up: func(ctx context.Context, tx *sql.Tx) error {
		for _, stmt := range []string{
			`CREATE INDEX IF NOT EXISTS idx_occ_owner_item ON yice_occurrences(owner_id, item_id)`,
			`CREATE INDEX IF NOT EXISTS idx_items_owner_type_updated ON yice_items(owner_id, type, deleted_at, updated_at)`,
			`CREATE INDEX IF NOT EXISTS idx_attachments_owner ON yice_attachments(owner_id, deleted_at, created_at)`,
			`CREATE INDEX IF NOT EXISTS idx_reminders_owner_enabled ON yice_reminders(owner_id, enabled, deleted_at)`,
		} {
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				return err
			}
		}
		return nil
	}},
}

type rowsQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func tableHasColumn(ctx context.Context, q rowsQuerier, table, column string) (bool, error) {
	rows, err := q.QueryContext(ctx, `PRAGMA table_info(`+table+`)`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid, notNull, pk int
		var name, colType string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

func (s *Store) migrate() error {
	ctx := context.Background()
	if _, err := s.DB.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS yice_schema_migrations (
		version INTEGER PRIMARY KEY,
		applied_at TEXT NOT NULL
	)`); err != nil {
		return fmt.Errorf("migrate: create version table: %w", err)
	}
	applied := map[int]bool{}
	rows, err := s.DB.QueryContext(ctx, `SELECT version FROM yice_schema_migrations ORDER BY version`)
	if err != nil {
		return fmt.Errorf("migrate: read versions: %w", err)
	}
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			rows.Close()
			return fmt.Errorf("migrate: scan versions: %w", err)
		}
		applied[v] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("migrate: read versions: %w", err)
	}
	for v := range applied {
		if v > SchemaVersion {
			return fmt.Errorf("migrate: database schema version %d is newer than supported version %d", v, SchemaVersion)
		}
	}
	for _, m := range migrations {
		if applied[m.version] {
			continue
		}
		tx, err := s.DB.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("migrate v%d (%s): begin: %w", m.version, m.name, err)
		}
		if err := m.up(ctx, tx); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("migrate v%d (%s): %w", m.version, m.name, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO yice_schema_migrations(version, applied_at) VALUES(?, ?)`, m.version, Now()); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("migrate v%d (%s): record version: %w", m.version, m.name, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("migrate v%d (%s): commit: %w", m.version, m.name, err)
		}
	}
	// Best-effort FTS5 trigram index; fall back to LIKE when unavailable.
	if _, err := s.DB.Exec(`CREATE VIRTUAL TABLE IF NOT EXISTS yice_items_fts USING fts5(title, body_md, tokenize='trigram')`); err == nil {
		s.FTS5 = true
		_, _ = s.DB.Exec(`CREATE TRIGGER IF NOT EXISTS yice_items_fts_ai AFTER INSERT ON yice_items BEGIN
			INSERT INTO yice_items_fts(rowid,title,body_md) VALUES(new.rowid,new.title,new.body_md); END`)
		_, _ = s.DB.Exec(`CREATE TRIGGER IF NOT EXISTS yice_items_fts_au AFTER UPDATE ON yice_items BEGIN
			DELETE FROM yice_items_fts WHERE rowid=old.rowid;
			INSERT INTO yice_items_fts(rowid,title,body_md) VALUES(new.rowid,new.title,new.body_md); END`)
		_, _ = s.DB.Exec(`CREATE TRIGGER IF NOT EXISTS yice_items_fts_ad AFTER DELETE ON yice_items BEGIN
			DELETE FROM yice_items_fts WHERE rowid=old.rowid; END`)
		_, _ = s.DB.Exec(`INSERT INTO yice_items_fts(rowid,title,body_md)
			SELECT rowid,title,body_md FROM yice_items WHERE rowid NOT IN (SELECT rowid FROM yice_items_fts)`)
	}
	if _, err := s.DB.Exec(`INSERT OR IGNORE INTO yice_instance(id, projection_epoch) VALUES(1, 0)`); err != nil {
		return err
	}
	if _, err := s.DB.Exec(`INSERT OR IGNORE INTO yice_smtp_settings(id, updated_at) VALUES(1, ?)`, Now()); err != nil {
		return err
	}
	return nil
}

// loadOrCreateMasterKey reads YICE_SECRET_KEY (base64/hex/passphrase) or uses
// <data-dir>/secret.key (0600). The key never enters the database or backup.
func (s *Store) loadOrCreateMasterKey() error {
	if env := strings.TrimSpace(os.Getenv("YICE_SECRET_KEY")); env != "" {
		key, err := parseMasterKey(env)
		if err != nil {
			return fmt.Errorf("YICE_SECRET_KEY: %w", err)
		}
		s.Key = key
		return nil
	}
	if s.Path == ":memory:" {
		s.Key = randomKey()
		return nil
	}
	keyPath := filepath.Join(s.Dir, "secret.key")
	if b, err := os.ReadFile(keyPath); err == nil {
		key, err := parseMasterKey(strings.TrimSpace(string(b)))
		if err != nil {
			return fmt.Errorf("secret.key: %w", err)
		}
		s.Key = key
		return nil
	}
	key := randomKey()
	encoded := base64.RawStdEncoding.EncodeToString(key)
	if err := os.WriteFile(keyPath, []byte(encoded+"\n"), 0o600); err != nil {
		return fmt.Errorf("write secret.key: %w", err)
	}
	s.Key = key
	return nil
}

func randomKey() []byte {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic("crypto/rand unavailable: " + err.Error())
	}
	return b
}

func parseMasterKey(raw string) ([]byte, error) {
	if b, err := base64.StdEncoding.DecodeString(raw); err == nil && len(b) == 32 {
		return b, nil
	}
	if b, err := base64.RawStdEncoding.DecodeString(raw); err == nil && len(b) == 32 {
		return b, nil
	}
	if b, err := hex.DecodeString(raw); err == nil && len(b) == 32 {
		return b, nil
	}
	// Derive a 32-byte key from an arbitrary passphrase with SHA-256.
	return sha256Bytes([]byte(raw)), nil
}

func (s *Store) EncryptSecret(plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	block, err := aes.NewCipher(s.Key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	ct := gcm.Seal(nonce, nonce, []byte(plain), nil)
	return "enc:v1:" + base64.RawStdEncoding.EncodeToString(ct), nil
}

func (s *Store) DecryptSecret(encoded string) (string, error) {
	if encoded == "" {
		return "", nil
	}
	if !strings.HasPrefix(encoded, "enc:v1:") {
		return "", errors.New("unsupported secret encoding")
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(encoded, "enc:v1:"))
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(s.Key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", errors.New("corrupt secret")
	}
	nonce, ct := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, ct, nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// Now returns the canonical lifecycle timestamp (UTC RFC3339 seconds).
func Now() string { return time.Now().UTC().Format(time.RFC3339) }

// NowMs returns current UTC time in milliseconds.
func NowMs() int64 { return time.Now().UTC().UnixMilli() }

// IsBusyError reports whether err is a SQLite lock/busy error that can be
// retried safely.
func IsBusyError(err error) bool {
	return isSQLiteBusy(err)
}

func sqliteBaseCode(err error) (int, bool) {
	if err == nil {
		return 0, false
	}
	var se *sqlite.Error
	if errors.As(err, &se) {
		return se.Code() & 0xFF, true
	}
	return 0, false
}

func isSQLiteBusy(err error) bool {
	if code, ok := sqliteBaseCode(err); ok && (code == 5 || code == 6) {
		return true // SQLITE_BUSY, SQLITE_LOCKED (including extended codes)
	}
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "sqlite_busy") || strings.Contains(msg, "database is locked") || strings.Contains(msg, "database table is locked")
}

// IsConstraintError reports whether err is a SQLite constraint violation
// (UNIQUE/CHECK/NOT NULL/FOREIGN KEY) that should not be surfaced as a 500.
func IsConstraintError(err error) bool {
	if err == nil {
		return false
	}
	if code, ok := sqliteBaseCode(err); ok && code == 19 {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "constraint failed") || strings.Contains(msg, "constraint violation")
}

// IsStorageError reports whether err is a persistent SQLite storage failure
// (readonly, I/O, full disk, corrupt database) rather than a transient lock.
func IsStorageError(err error) bool {
	if err == nil {
		return false
	}
	if code, ok := sqliteBaseCode(err); ok {
		switch code {
		case 8, 10, 11, 13, 14, 26: // READONLY, IOERR, CORRUPT, FULL, CANTOPEN, NOTADB
			return true
		}
	}
	msg := strings.ToLower(err.Error())
	for _, s := range []string{"readonly database", "disk i/o error", "database disk image is malformed", "database or disk is full", "unable to open database"} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

// ValidationError is a field-level input validation failure. It unwraps to
// ErrInvalid so existing errors.Is checks keep working while API handlers can
// expose a stable code plus details.field.
type ValidationError struct {
	Field  string
	Reason string
}

func (e *ValidationError) Error() string { return e.Reason }
func (e *ValidationError) Unwrap() error { return ErrInvalid }

func invalidField(field, format string, args ...any) error {
	return &ValidationError{Field: field, Reason: fmt.Sprintf(format, args...)}
}

func withField(err error, field string) error {
	if err == nil {
		return nil
	}
	var ve *ValidationError
	if errors.As(err, &ve) {
		cp := *ve
		cp.Field = field
		return &cp
	}
	if errors.Is(err, ErrInvalid) {
		msg := strings.TrimPrefix(err.Error(), ErrInvalid.Error()+": ")
		return &ValidationError{Field: field, Reason: msg}
	}
	return err
}

func prefixField(err error, prefix string) error {
	if err == nil {
		return nil
	}
	var ve *ValidationError
	if errors.As(err, &ve) {
		cp := *ve
		cp.Field = prefix + cp.Field
		return &cp
	}
	return err
}

// Tx runs fn inside a transaction, rolling back on error or panic. SQLite
// busy/locked errors are retried a bounded number of times so transient write
// contention never surfaces as an opaque failure.
func (s *Store) Tx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	const maxAttempts = 6
	var err error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		err = s.txOnce(ctx, fn)
		if err == nil || !isSQLiteBusy(err) || ctx.Err() != nil || attempt == maxAttempts {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(time.Duration(attempt*20) * time.Millisecond):
		}
	}
	return err
}

func (s *Store) txOnce(ctx context.Context, fn func(tx *sql.Tx) error) (err error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	done := false
	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback()
			panic(p)
		}
		if !done {
			_ = tx.Rollback()
		}
	}()
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	done = true
	return nil
}

// execRetry runs a single autocommit write with the same bounded busy retry
// used by Tx, so pooled connections never surface transient SQLITE_BUSY.
func (s *Store) execRetry(ctx context.Context, query string, args ...any) (sql.Result, error) {
	const maxAttempts = 6
	var err error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		res, e := s.DB.ExecContext(ctx, query, args...)
		if e == nil {
			return res, nil
		}
		err = e
		if !isSQLiteBusy(e) || ctx.Err() != nil || attempt == maxAttempts {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(time.Duration(attempt*20) * time.Millisecond):
		}
	}
	return nil, err
}

func normalizeTimestamp(s string) (string, error) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return "", fmt.Errorf("%w: invalid timestamp %q", ErrInvalid, s)
	}
	return t.UTC().Format(time.RFC3339), nil
}

func parseTimestamp(s string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: invalid timestamp %q", ErrInvalid, s)
	}
	return t.UTC(), nil
}

func parseMillis(s string) (int64, error) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return 0, invalidField("timestamp", "invalid instant %q", s)
	}
	return t.UTC().UnixMilli(), nil
}

func formatMillis(ms int64) string {
	return time.UnixMilli(ms).UTC().Format(time.RFC3339)
}

func parseMillisPtr(s *string) (*int64, error) {
	if s == nil || *s == "" {
		return nil, nil
	}
	ms, err := parseMillis(*s)
	if err != nil {
		return nil, err
	}
	return &ms, nil
}

func formatMillisPtr(ms *int64) *string {
	if ms == nil {
		return nil
	}
	s := formatMillis(*ms)
	return &s
}

func validateDate(s string) error {
	if _, err := time.Parse("2006-01-02", s); err != nil {
		return invalidField("date", "invalid date %q (want YYYY-MM-DD)", s)
	}
	return nil
}

const maxCachedLocations = 256

var locationCache = struct {
	sync.RWMutex
	entries map[string]*time.Location
}{entries: make(map[string]*time.Location)}

// lookupLocation validates and resolves an IANA timezone using a bounded,
// concurrency-safe cache (time.LoadLocation costs ~129µs per call here).
func lookupLocation(tz string) (*time.Location, error) {
	locationCache.RLock()
	loc, ok := locationCache.entries[tz]
	locationCache.RUnlock()
	if ok {
		return loc, nil
	}
	loaded, err := time.LoadLocation(tz)
	if err != nil {
		return nil, invalidField("tz", "invalid timezone %q", tz)
	}
	locationCache.Lock()
	if _, exists := locationCache.entries[tz]; !exists {
		if len(locationCache.entries) >= maxCachedLocations {
			for k := range locationCache.entries {
				delete(locationCache.entries, k)
				break
			}
		}
		locationCache.entries[tz] = loaded
	}
	locationCache.Unlock()
	return loaded, nil
}

func loadLocation(tz string) *time.Location {
	if tz == "" {
		return time.UTC
	}
	if loc, err := lookupLocation(tz); err == nil {
		return loc
	}
	return time.UTC
}

func validateTZ(tz string) error {
	if tz == "" {
		return invalidField("tz", "timezone is required")
	}
	_, err := lookupLocation(tz)
	return err
}

// dateAtLocalMidnight converts a local date in tz to UTC milliseconds.
func dateAtLocalMidnight(date, tz string) (int64, error) {
	if err := validateDate(date); err != nil {
		return 0, err
	}
	loc := loadLocation(tz)
	t, err := time.ParseInLocation("2006-01-02", date, loc)
	if err != nil {
		return 0, err
	}
	return t.UTC().UnixMilli(), nil
}

func addDaysDate(date string, days int) string {
	t, _ := time.Parse("2006-01-02", date)
	return t.AddDate(0, 0, days).Format("2006-01-02")
}

func addMonthsDate(date string, months int, policy string) (string, bool) {
	t, _ := time.Parse("2006-01-02", date)
	y, m, d := t.Date()
	target := time.Date(y, m+time.Month(months), 1, 0, 0, 0, 0, time.UTC)
	last := target.AddDate(0, 1, -1)
	// target now holds the first day of the target month
	first := time.Date(y, m+time.Month(months), 1, 0, 0, 0, 0, time.UTC)
	if d > last.Day() {
		if policy == "skip" {
			return "", false
		}
		d = last.Day()
	}
	return time.Date(first.Year(), first.Month(), d, 0, 0, 0, 0, time.UTC).Format("2006-01-02"), true
}

func addYearsDate(date string, years int, policy string) (string, bool) {
	t, _ := time.Parse("2006-01-02", date)
	y, m, d := t.Date()
	ty := y + years
	last := time.Date(ty, m+1, 0, 0, 0, 0, 0, time.UTC) // day 0 of next month = last day of month m
	if d > last.Day() {
		if policy == "skip" {
			return "", false
		}
		d = last.Day()
	}
	return time.Date(ty, m, d, 0, 0, 0, 0, time.UTC).Format("2006-01-02"), true
}

func sha256Bytes(b []byte) []byte {
	return sha256Sum(b)
}

// ExportAllItems returns every non-deleted item for an owner with typed payloads.
func (s *Store) ExportAllItems(ctx context.Context, ownerID string, includeDeleted bool) ([]any, error) {
	q := `SELECT ` + itemCols + ` FROM yice_items WHERE owner_id=?`
	if !includeDeleted {
		q += ` AND deleted_at IS NULL`
	}
	q += ` ORDER BY created_at ASC, id ASC`
	rows, err := s.DB.QueryContext(ctx, q, ownerID)
	if err != nil {
		return nil, err
	}
	items, err := collectItemRows(rows)
	if err != nil {
		return nil, err
	}
	bulk, err := loadItemsForSyncBulk(ctx, s.DB, items)
	if err != nil {
		return nil, err
	}
	out := make([]any, 0, len(items))
	for _, r := range items {
		if data, ok := bulk[r.ID]; ok {
			out = append(out, data)
		}
	}
	return out, nil
}
