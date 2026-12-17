package store

import (
	"context"
	"database/sql"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	// RuntimeTombstoneRetentionDays overrides the tombstone retention in days
	// (default 180, minimum 180; 0 disables cleanup).
	RuntimeTombstoneRetentionDays = "tombstone_retention_days"
	// DefaultTombstoneRetentionDays matches the API contract that tombstones
	// stay available for at least 180 days.
	DefaultTombstoneRetentionDays = 180
	// MinTombstoneRetentionDays is the smallest non-zero retention allowed.
	MinTombstoneRetentionDays = 180

	runtimeChangeLogPurgedThroughSeq = "change_log_purged_through_seq"
)

// TombstoneRetention returns the configured tombstone retention window.
// YICE_TOMBSTONE_RETENTION_DAYS is used unless the runtime setting exists.
// A value <= 0 disables automatic tombstone cleanup.
func (s *Store) TombstoneRetention(ctx context.Context) time.Duration {
	raw := strings.TrimSpace(s.GetRuntime(ctx, RuntimeTombstoneRetentionDays, ""))
	if raw == "" {
		raw = strings.TrimSpace(os.Getenv("YICE_TOMBSTONE_RETENTION_DAYS"))
	}
	if raw == "" {
		return DefaultTombstoneRetentionDays * 24 * time.Hour
	}
	days, err := strconv.Atoi(raw)
	if err != nil {
		return DefaultTombstoneRetentionDays * 24 * time.Hour
	}
	if days <= 0 {
		return 0
	}
	if days < MinTombstoneRetentionDays {
		days = MinTombstoneRetentionDays
	}
	return time.Duration(days) * 24 * time.Hour
}

// TombstonePurgeResult reports rows physically removed by PurgeTombstones.
type TombstonePurgeResult struct {
	Items       int64 `json:"items"`
	Reminders   int64 `json:"reminders"`
	Attachments int64 `json:"attachments"`
	ChangeLog   int64 `json:"change_log"`
}

// PurgeTombstones removes tombstones older than retention together with the
// matching change-log rows, and advances the purged-through sequence watermark
// so stale sync cursors get cursor_expired and resync via bootstrap instead of
// silently missing deletions. A retention <= 0 is a no-op.
func (s *Store) PurgeTombstones(ctx context.Context, retention time.Duration) (TombstonePurgeResult, error) {
	var res TombstonePurgeResult
	if retention <= 0 {
		return res, nil
	}
	cutoff := time.Now().UTC().Add(-retention).Format(time.RFC3339)
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		var maxSeq sql.NullInt64
		if err := tx.QueryRowContext(ctx, `SELECT MAX(seq) FROM yice_change_log WHERE changed_at < ?`, cutoff).Scan(&maxSeq); err != nil {
			return err
		}
		r, err := tx.ExecContext(ctx, `DELETE FROM yice_change_log WHERE changed_at < ?`, cutoff)
		if err != nil {
			return err
		}
		res.ChangeLog, _ = r.RowsAffected()
		if maxSeq.Valid {
			prev := changeLogPurgedThroughSeq(ctx, tx)
			if maxSeq.Int64 > prev {
				if _, err := tx.ExecContext(ctx, `INSERT INTO yice_runtime_settings(key,value,updated_at) VALUES(?,?,?)
					ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`,
					runtimeChangeLogPurgedThroughSeq, strconv.FormatInt(maxSeq.Int64, 10), Now()); err != nil {
					return err
				}
			}
		}
		if r, err := tx.ExecContext(ctx, `DELETE FROM yice_attachments WHERE deleted_at IS NOT NULL AND deleted_at < ?`, cutoff); err != nil {
			return err
		} else {
			res.Attachments, _ = r.RowsAffected()
		}
		if r, err := tx.ExecContext(ctx, `DELETE FROM yice_reminders WHERE deleted_at IS NOT NULL AND deleted_at < ?`, cutoff); err != nil {
			return err
		} else {
			res.Reminders, _ = r.RowsAffected()
		}
		if r, err := tx.ExecContext(ctx, `DELETE FROM yice_items WHERE deleted_at IS NOT NULL AND deleted_at < ?`, cutoff); err != nil {
			return err
		} else {
			res.Items, _ = r.RowsAffected()
		}
		return nil
	})
	if err != nil {
		return TombstonePurgeResult{}, err
	}
	return res, nil
}

func changeLogPurgedThroughSeq(ctx context.Context, q dbTX) int64 {
	var raw string
	if err := q.QueryRowContext(ctx, `SELECT value FROM yice_runtime_settings WHERE key=?`, runtimeChangeLogPurgedThroughSeq).Scan(&raw); err != nil {
		return 0
	}
	n, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}
