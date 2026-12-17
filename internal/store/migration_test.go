package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrationUpgradesLegacyDatabase(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "legacy.db")

	// Simulate a database created by the old migrate(): baseline schema without
	// yice_idempotency.status plus a hard-written version 1 row and user data.
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(schemaSQL); err != nil {
		t.Fatalf("legacy schema: %v", err)
	}
	if _, err := raw.Exec(`INSERT INTO yice_schema_migrations(version, applied_at) VALUES(1, '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO yice_idempotency(owner_id,key,route,request_hash,response_status,response_body,expires_at)
		VALUES('owner-1','legacy-key','POST /api/v1/memos','hash',201,'{}','2030-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO yice_instance(id, projection_epoch) VALUES(1, 7)`); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	st, err := Open(path)
	if err != nil {
		t.Fatalf("open legacy db: %v", err)
	}
	ctx := context.Background()
	has, err := tableHasColumn(ctx, st.DB, "yice_idempotency", "status")
	if err != nil || !has {
		t.Fatalf("status column after migration: has=%v err=%v", has, err)
	}
	var status string
	if err := st.DB.QueryRow(`SELECT status FROM yice_idempotency WHERE key='legacy-key'`).Scan(&status); err != nil {
		t.Fatalf("legacy idempotency row: %v", err)
	}
	if status != "completed" {
		t.Fatalf("legacy idempotency status=%q want completed", status)
	}
	var epoch int64
	if err := st.DB.QueryRow(`SELECT projection_epoch FROM yice_instance WHERE id=1`).Scan(&epoch); err != nil || epoch != 7 {
		t.Fatalf("legacy instance data lost: epoch=%d err=%v", epoch, err)
	}
	var applied []int
	rows, err := st.DB.Query(`SELECT version FROM yice_schema_migrations ORDER BY version`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			t.Fatal(err)
		}
		applied = append(applied, v)
	}
	rows.Close()
	if len(applied) != len(migrations) || applied[len(applied)-1] != SchemaVersion {
		t.Fatalf("applied versions=%v, want sequential up to %d", applied, SchemaVersion)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	// Re-open must be a no-op and must not re-apply migrations.
	st2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen migrated db: %v", err)
	}
	defer st2.Close()
	var count int
	if err := st2.DB.QueryRow(`SELECT COUNT(*) FROM yice_schema_migrations`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != len(migrations) {
		t.Fatalf("migration rows after reopen=%d want %d", count, len(migrations))
	}

	// A database written by a newer binary must be rejected instead of guessed at.
	if _, err := st2.DB.Exec(`INSERT INTO yice_schema_migrations(version, applied_at) VALUES(?, '2030-01-01T00:00:00Z')`, SchemaVersion+1); err != nil {
		t.Fatal(err)
	}
	st2.Close()
	if _, err := Open(path); err == nil || !strings.Contains(err.Error(), "newer than supported") {
		t.Fatalf("expected newer-schema rejection, got %v", err)
	}
}
