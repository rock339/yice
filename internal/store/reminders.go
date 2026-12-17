package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"yice/internal/auth"
)

const (
	TriggerRelative = "relative"
	TriggerClock    = "clock"

	MaxJobAttempts = 4 // initial attempt + 3 retries (1m/5m/15m)
)

func validateReminder(ctx context.Context, tx dbTX, ownerID string, in *Reminder, isCreate bool) error {
	if in.ItemID == "" {
		return invalidField("item_id", "item_id is required")
	}
	row, err := loadItemRow(ctx, tx, ownerID, in.ItemID, false)
	if err != nil {
		return err
	}
	switch row.Type {
	case TypeTodo, TypeEvent, TypeSubscription:
	default:
		return invalidField("item_id", "reminders are only supported for todo, event and subscription")
	}
	if in.TriggerType == "" {
		in.TriggerType = TriggerRelative
	}
	if in.TriggerType != TriggerRelative && in.TriggerType != TriggerClock {
		return invalidField("trigger_type", "trigger_type must be relative or clock")
	}
	if in.Anchor == "" {
		in.Anchor = "start"
	}
	if in.Anchor != "start" && in.Anchor != "end" && in.Anchor != "due" {
		return invalidField("anchor", "anchor must be start, end or due")
	}
	if in.OffsetSec < 0 || in.OffsetSec > 31536000 {
		return invalidField("offset_sec", "offset_sec out of range")
	}
	if in.TriggerType == TriggerClock {
		if in.TimeOfDay == nil || !validHHMM(*in.TimeOfDay) {
			return invalidField("time_of_day", "clock reminder requires time_of_day HH:MM")
		}
	} else if in.TimeOfDay != nil && *in.TimeOfDay != "" && !validHHMM(*in.TimeOfDay) {
		return invalidField("time_of_day", "time_of_day must be HH:MM")
	}
	if in.ChannelsMask < 0 || in.ChannelsMask > (ChannelMaskSMTP|ChannelMaskBark) {
		return invalidField("channels_mask", "channels_mask must be 0..3")
	}
	if isCreate {
		in.Enabled = true
	}
	return nil
}

func validHHMM(s string) bool {
	if len(s) != 5 || s[2] != ':' {
		return false
	}
	h, errH := strconv.Atoi(s[:2])
	m, errM := strconv.Atoi(s[3:])
	if errH != nil || errM != nil {
		return false
	}
	return h >= 0 && h < 24 && m >= 0 && m < 60
}

func scanReminder(sc interface{ Scan(dest ...any) error }) (*Reminder, error) {
	var r Reminder
	var enabled int
	var tod, deleted sql.NullString
	err := sc.Scan(&r.ID, &r.OwnerID, &r.ItemID, &r.TriggerType, &r.Anchor, &r.OffsetSec, &tod, &r.ChannelsMask, &enabled, &r.CreatedAt, &r.UpdatedAt, &deleted, &r.Rev)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	r.TimeOfDay = scanNull(tod)
	r.Enabled = enabled != 0
	r.DeletedAt = scanNull(deleted)
	return &r, nil
}

const reminderCols = `id,owner_id,item_id,trigger_type,anchor,offset_sec,time_of_day,channels_mask,enabled,created_at,updated_at,deleted_at,rev`

func (s *Store) CreateReminder(ctx context.Context, ownerID string, in *Reminder) (*Reminder, error) {
	var out *Reminder
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		id, err := validateItemID(in.ID)
		if err != nil {
			return err
		}
		in.ID = id
		if err := validateReminder(ctx, tx, ownerID, in, true); err != nil {
			return err
		}
		now := Now()
		if _, err := tx.ExecContext(ctx, `INSERT INTO yice_reminders(id,owner_id,item_id,trigger_type,anchor,offset_sec,time_of_day,channels_mask,enabled,created_at,updated_at,rev)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,1)`,
			id, ownerID, in.ItemID, in.TriggerType, in.Anchor, in.OffsetSec, in.TimeOfDay, in.ChannelsMask, boolInt(in.Enabled), now, now); err != nil {
			return err
		}
		if err := logChangeTx(ctx, tx, ownerID, "reminder", id, 1, "upsert"); err != nil {
			return err
		}
		out, err = scanReminder(tx.QueryRowContext(ctx, `SELECT `+reminderCols+` FROM yice_reminders WHERE id=?`, id))
		return err
	})
	return out, err
}

func (s *Store) GetReminder(ctx context.Context, ownerID, id string) (*Reminder, error) {
	// Include soft-deleted reminders so repeated DELETE is idempotent.
	return scanReminder(s.DB.QueryRowContext(ctx, `SELECT `+reminderCols+` FROM yice_reminders WHERE owner_id=? AND id=?`, ownerID, id))
}

func (s *Store) ListReminders(ctx context.Context, ownerID, itemID string, includeDeleted bool) ([]*Reminder, error) {
	q := `SELECT ` + reminderCols + ` FROM yice_reminders WHERE owner_id=?`
	args := []any{ownerID}
	if itemID != "" {
		q += ` AND item_id=?`
		args = append(args, itemID)
	}
	if !includeDeleted {
		q += ` AND deleted_at IS NULL`
	}
	q += ` ORDER BY created_at ASC, id ASC`
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Reminder{}
	for rows.Next() {
		r, err := scanReminder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) UpdateReminder(ctx context.Context, ownerID, id string, baseRev int64, in *Reminder) (*Reminder, error) {
	var out *Reminder
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		existing, err := scanReminder(tx.QueryRowContext(ctx, `SELECT `+reminderCols+` FROM yice_reminders WHERE owner_id=? AND id=? AND deleted_at IS NULL`, ownerID, id))
		if err != nil {
			return err
		}
		if baseRev <= 0 || existing.Rev != baseRev {
			return ErrVersionConflict
		}
		in.ItemID = existing.ItemID
		if err := validateReminder(ctx, tx, ownerID, in, false); err != nil {
			return err
		}
		now := Now()
		newRev := existing.Rev + 1
		if _, err := tx.ExecContext(ctx, `UPDATE yice_reminders SET trigger_type=?,anchor=?,offset_sec=?,time_of_day=?,channels_mask=?,enabled=?,updated_at=?,rev=?
			WHERE owner_id=? AND id=?`, in.TriggerType, in.Anchor, in.OffsetSec, in.TimeOfDay, in.ChannelsMask, boolInt(in.Enabled), now, newRev, ownerID, id); err != nil {
			return err
		}
		if err := logChangeTx(ctx, tx, ownerID, "reminder", id, newRev, "upsert"); err != nil {
			return err
		}
		if err := cancelJobsForReminderTx(ctx, tx, id, "reminder_updated"); err != nil {
			return err
		}
		out, err = scanReminder(tx.QueryRowContext(ctx, `SELECT `+reminderCols+` FROM yice_reminders WHERE id=?`, id))
		return err
	})
	return out, err
}

func (s *Store) DeleteReminder(ctx context.Context, ownerID, id string, baseRev int64) (*Reminder, error) {
	var out *Reminder
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		existing, err := scanReminder(tx.QueryRowContext(ctx, `SELECT `+reminderCols+` FROM yice_reminders WHERE owner_id=? AND id=?`, ownerID, id))
		if err != nil {
			return err
		}
		if existing.DeletedAt != nil {
			out = existing
			return nil
		}
		if baseRev > 0 && existing.Rev != baseRev {
			return ErrVersionConflict
		}
		now := Now()
		newRev := existing.Rev + 1
		if _, err := tx.ExecContext(ctx, `UPDATE yice_reminders SET deleted_at=?, updated_at=?, rev=? WHERE owner_id=? AND id=?`, now, now, newRev, ownerID, id); err != nil {
			return err
		}
		if err := logChangeTx(ctx, tx, ownerID, "reminder", id, newRev, "delete"); err != nil {
			return err
		}
		if err := cancelJobsForReminderTx(ctx, tx, id, "reminder_deleted"); err != nil {
			return err
		}
		existing.DeletedAt = &now
		existing.UpdatedAt = now
		existing.Rev = newRev
		out = existing
		return nil
	})
	return out, err
}

func cancelJobsForReminderTx(ctx context.Context, tx dbTX, reminderID, reason string) error {
	_, err := tx.ExecContext(ctx, `UPDATE yice_reminder_jobs SET status='canceled', last_error_code=?, updated_at=?
		WHERE reminder_id=? AND status='pending'`, reason, Now(), reminderID)
	return err
}

func cancelJobsForItemTx(ctx context.Context, tx dbTX, itemID, reason string) error {
	_, err := tx.ExecContext(ctx, `UPDATE yice_reminder_jobs SET status='canceled', last_error_code=?, updated_at=?
		WHERE item_id=? AND status='pending'`, reason, Now(), itemID)
	return err
}

func cancelJobsForItemOccurrenceTx(ctx context.Context, tx dbTX, itemID, occKey, reason string) error {
	if occKey != "" && !strings.HasSuffix(occKey, ":"+itemID) {
		occKey = occKey + ":" + itemID
	}
	_, err := tx.ExecContext(ctx, `UPDATE yice_reminder_jobs SET status='canceled', last_error_code=?, updated_at=?
		WHERE item_id=? AND occurrence_key=? AND status='pending'`, reason, Now(), itemID, occKey)
	return err
}

// ---- Reminder scheduler state ----

func scanJob(sc interface{ Scan(dest ...any) error }) (*ReminderJob, error) {
	var j ReminderJob
	var fired sql.NullInt64
	err := sc.Scan(&j.ID, &j.OwnerID, &j.ReminderID, &j.ItemID, &j.OccurrenceKey, &j.scheduledAtMs, &j.Timezone,
		&j.Status, &j.Attempts, &j.nextAttemptAtMs, &fired, &j.LastErrorCode, &j.CreatedAt, &j.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	j.ScheduledAt = formatMillis(j.scheduledAtMs)
	j.NextAttemptAt = formatMillis(j.nextAttemptAtMs)
	if fired.Valid {
		v := fired.Int64
		j.firedAtMs = &v
		s := formatMillis(v)
		j.FiredAt = &s
	}
	return &j, nil
}

const jobCols = `id,owner_id,reminder_id,item_id,occurrence_key,scheduled_at,timezone,status,attempts,next_attempt_at,fired_at,last_error_code,created_at,updated_at`

func hhmmToMin(s string) (int, bool) {
	var h, m int
	if _, err := fmt.Sscanf(s, "%02d:%02d", &h, &m); err != nil {
		return 0, false
	}
	return h*60 + m, true
}

func inQuietRange(minute, start, end int) bool {
	if start == end {
		return false
	}
	if start < end {
		return minute >= start && minute < end
	}
	return minute >= start || minute < end
}

// quietAdjust delays scheduledMs to quiet end, or reports missed for events
// that are already over by the time quiet hours end.
func quietAdjust(scheduledMs int64, itemType string, occEndMs int64, settings *UserSettings) (int64, bool) {
	if settings == nil || !settings.QuietHoursEnabled {
		return scheduledMs, false
	}
	loc := loadLocation(settings.Timezone)
	t := time.UnixMilli(scheduledMs).In(loc)
	minute := t.Hour()*60 + t.Minute()
	if !inQuietRange(minute, settings.QuietStartMin, settings.QuietEndMin) {
		return scheduledMs, false
	}
	// Compute next quiet end.
	y, m, d := t.Date()
	endH, endM := settings.QuietEndMin/60, settings.QuietEndMin%60
	quietEnd := time.Date(y, m, d, endH, endM, 0, 0, loc)
	if !quietEnd.After(t) {
		quietEnd = quietEnd.AddDate(0, 0, 1)
	}
	endMs := quietEnd.UTC().UnixMilli()
	if itemType == TypeEvent && occEndMs > 0 && occEndMs <= endMs {
		return scheduledMs, true
	}
	return endMs, false
}

func occurrenceAnchor(occ *Occurrence, anchor string) (startMs, endMs int64) {
	loc := loadLocation(occ.TZ)
	if occ.TimeShape == TimeShapeDate {
		if occ.StartDate != nil {
			startMs, _ = dateAtLocalMidnight(*occ.StartDate, loc.String())
		}
		if occ.EndDate != nil {
			endMs, _ = dateAtLocalMidnight(*occ.EndDate, loc.String())
		} else {
			endMs = startMs
		}
		return
	}
	if occ.startsAtMs != nil {
		startMs = *occ.startsAtMs
	}
	if occ.endsAtMs != nil {
		endMs = *occ.endsAtMs
	} else {
		endMs = startMs
	}
	return
}

func reminderScheduleForOccurrence(rem *Reminder, occ *Occurrence, settings *UserSettings) (scheduledMs int64, missed bool, ok bool) {
	startMs, endMs := occurrenceAnchor(occ, rem.Anchor)
	loc := loadLocation(occ.TZ)
	if rem.TriggerType == TriggerClock {
		if rem.TimeOfDay == nil {
			return 0, false, false
		}
		minute, ok := hhmmToMin(*rem.TimeOfDay)
		if !ok {
			return 0, false, false
		}
		dateStr := ""
		if occ.TimeShape == TimeShapeDate && occ.StartDate != nil {
			dateStr = *occ.StartDate
		} else if occ.startsAtMs != nil {
			dateStr = time.UnixMilli(*occ.startsAtMs).In(loc).Format("2006-01-02")
		}
		d, err := time.Parse("2006-01-02", dateStr)
		if err != nil {
			return 0, false, false
		}
		hh, mm := minute/60, minute%60
		t := time.Date(d.Year(), d.Month(), d.Day(), hh, mm, 0, 0, loc)
		scheduledMs = t.UTC().UnixMilli()
	} else {
		anchorMs := startMs
		switch rem.Anchor {
		case "end":
			anchorMs = endMs
		case "due":
			anchorMs = startMs
		default:
			anchorMs = startMs
		}
		scheduledMs = anchorMs - rem.OffsetSec*1000
	}
	adj, quietMissed := quietAdjust(scheduledMs, occ.Type, endMs, settings)
	return adj, quietMissed, true
}

// MaterializeReminderJobs generates jobs for the rolling 30-day window.
// It is idempotent: existing non-canceled jobs are kept.
func (s *Store) MaterializeReminderJobs(ctx context.Context, nowMs int64) (int, error) {
	created := 0
	now := time.UnixMilli(nowMs).UTC()
	today := now.Format("2006-01-02")
	win := ExpandWindow{
		FromDate: today,
		ToDate:   now.AddDate(0, 0, 31).Format("2006-01-02"),
		FromMs:   nowMs - 2*3600*1000,
		ToMs:     now.AddDate(0, 0, 30).UnixMilli(),
	}
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		created = 0
		rows, err := tx.QueryContext(ctx, `SELECT r.id FROM yice_reminders r JOIN yice_items i ON i.id=r.item_id
			WHERE r.enabled=1 AND r.deleted_at IS NULL AND i.deleted_at IS NULL`)
		if err != nil {
			return err
		}
		var ids []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, id := range ids {
			rem, err := scanReminder(tx.QueryRowContext(ctx, `SELECT `+reminderCols+` FROM yice_reminders WHERE id=?`, id))
			if err != nil {
				return err
			}
			row, err := loadItemRow(ctx, tx, rem.OwnerID, rem.ItemID, false)
			if err != nil {
				if errors.Is(err, ErrNotFound) {
					if err := cancelJobsForReminderTx(ctx, tx, id, "item_deleted"); err != nil {
						return err
					}
					continue
				}
				return err
			}
			settings, err := s.getUserSettingsQuery(ctx, tx, rem.OwnerID)
			if err != nil {
				return err
			}
			occs, err := buildItemOccurrences(ctx, tx, row, win)
			if err != nil {
				return err
			}
			for _, occ := range occs {
				// Skip occurrences already completed/settled/skipped/canceled.
				if occ.State == "done" || occ.State == "settled" || occ.State == "skipped" || occ.State == "canceled" {
					if err := cancelJobsForItemOccurrenceTx(ctx, tx, row.ID, occ.OccurrenceKey, "occurrence_state_"+occ.State); err != nil {
						return err
					}
					continue
				}
				scheduledMs, quietMissed, ok := reminderScheduleForOccurrence(rem, occ, settings)
				if !ok {
					continue
				}
				status := JobPending
				errCode := ""
				if quietMissed {
					status = JobMissed
					errCode = "quiet_hours"
				}
				nextAttempt := scheduledMs
				if status == JobPending && scheduledMs < nowMs {
					nextAttempt = nowMs
				}
				jobID := auth.NewUUIDv7()
				nowS := Now()
				res, err := tx.ExecContext(ctx, `INSERT INTO yice_reminder_jobs(id,owner_id,reminder_id,item_id,occurrence_key,scheduled_at,timezone,status,attempts,next_attempt_at,fired_at,last_error_code,created_at,updated_at)
					VALUES(?,?,?,?,?,?,?,?,0,?,NULL,?,?,?)
					ON CONFLICT(reminder_id, occurrence_key) DO UPDATE SET
					  scheduled_at=excluded.scheduled_at, timezone=excluded.timezone, status=excluded.status,
					  attempts=0, next_attempt_at=excluded.next_attempt_at, last_error_code=excluded.last_error_code, updated_at=excluded.updated_at
					WHERE yice_reminder_jobs.status='canceled'`,
					jobID, rem.OwnerID, rem.ID, rem.ItemID, occ.OccurrenceKey, scheduledMs, occ.TZ, status, nextAttempt, errCode, nowS, nowS)
				if err != nil {
					return err
				}
				if n, _ := res.RowsAffected(); n > 0 {
					created++
				}
			}
		}
		return nil
	})
	return created, err
}

// MarkMissedJobs marks pending jobs that exceeded the grace window as missed.
// Instant reminders: 2h past scheduled_at. Date reminders: past local day end.
func (s *Store) MarkMissedJobs(ctx context.Context, nowMs int64) (int64, error) {
	var marked int64
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		marked = 0
		rows, err := tx.QueryContext(ctx, `SELECT j.id,j.occurrence_key,j.scheduled_at,j.timezone,COALESCE(o.time_shape,'instant')
			FROM yice_reminder_jobs j LEFT JOIN yice_occurrences o ON o.occurrence_key=j.occurrence_key
			WHERE j.status='pending' AND j.next_attempt_at <= ?`, nowMs)
		if err != nil {
			return err
		}
		type cand struct {
			id, key, tz, shape string
			sched              int64
		}
		var cands []cand
		for rows.Next() {
			var c cand
			if err := rows.Scan(&c.id, &c.key, &c.sched, &c.tz, &c.shape); err != nil {
				rows.Close()
				return err
			}
			cands = append(cands, c)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, c := range cands {
			deadline := c.sched + 2*3600*1000
			if c.shape == TimeShapeDate {
				loc := loadLocation(c.tz)
				t := time.UnixMilli(c.sched).In(loc)
				y, m, d := t.Date()
				endOfDay := time.Date(y, m, d+1, 0, 0, 0, 0, loc).UTC().UnixMilli()
				deadline = endOfDay
			}
			if nowMs > deadline {
				if _, err := tx.ExecContext(ctx, `UPDATE yice_reminder_jobs SET status='missed', last_error_code='missed', updated_at=? WHERE id=? AND status='pending'`, Now(), c.id); err != nil {
					return err
				}
				marked++
			}
		}
		return nil
	})
	return marked, err
}

// ClaimedReminderJob bundles a job with reminder, item info and owner settings.
type ClaimedReminderJob struct {
	Job        ReminderJob
	Reminder   Reminder
	ItemTitle  string
	ItemBodyMD string
	ItemType   string
	User       *User
	Settings   *UserSettings
	SentKeys   map[string]bool // "channel|target" already sent in previous attempts
}

// ClaimReminderJobs leases due pending jobs (status sending) for delivery.
func (s *Store) ClaimReminderJobs(ctx context.Context, nowMs int64, lease time.Duration, limit int) ([]*ClaimedReminderJob, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	if lease <= 0 {
		lease = 5 * time.Minute
	}
	nowS := Now()
	leaseMs := nowMs + lease.Milliseconds()
	var out []*ClaimedReminderJob
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		out = nil
		// Recover sending leases that expired.
		rows, err := tx.QueryContext(ctx, `SELECT id,attempts FROM yice_reminder_jobs WHERE status='sending' AND next_attempt_at <= ?`, nowMs)
		if err != nil {
			return err
		}
		type rec struct {
			id       string
			attempts int
		}
		var recs []rec
		for rows.Next() {
			var r rec
			if err := rows.Scan(&r.id, &r.attempts); err != nil {
				rows.Close()
				return err
			}
			recs = append(recs, r)
		}
		rows.Close()
		for _, r := range recs {
			if r.attempts >= MaxJobAttempts {
				if _, err := tx.ExecContext(ctx, `UPDATE yice_reminder_jobs SET status='failed', last_error_code='lease_expired', updated_at=? WHERE id=? AND status='sending'`, nowS, r.id); err != nil {
					return err
				}
			} else {
				if _, err := tx.ExecContext(ctx, `UPDATE yice_reminder_jobs SET status='pending', next_attempt_at=?, updated_at=? WHERE id=? AND status='sending'`, nowMs, nowS, r.id); err != nil {
					return err
				}
			}
		}
		// Find due pending jobs.
		qrows, err := tx.QueryContext(ctx, `SELECT id FROM yice_reminder_jobs
			WHERE status='pending' AND next_attempt_at <= ? AND attempts < ?
			ORDER BY next_attempt_at ASC, id ASC LIMIT ?`, nowMs, MaxJobAttempts, limit)
		if err != nil {
			return err
		}
		var ids []string
		for qrows.Next() {
			var id string
			if err := qrows.Scan(&id); err != nil {
				qrows.Close()
				return err
			}
			ids = append(ids, id)
		}
		qrows.Close()
		for _, id := range ids {
			res, err := tx.ExecContext(ctx, `UPDATE yice_reminder_jobs SET status='sending', attempts=attempts+1, next_attempt_at=?, updated_at=? WHERE id=? AND status='pending'`,
				leaseMs, nowS, id)
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err != nil || n == 0 {
				// Another claimer won this job; never return a duplicate lease.
				continue
			}
			job, err := scanJob(tx.QueryRowContext(ctx, `SELECT `+jobCols+` FROM yice_reminder_jobs WHERE id=?`, id))
			if err != nil {
				return err
			}
			rem, err := scanReminder(tx.QueryRowContext(ctx, `SELECT `+reminderCols+` FROM yice_reminders WHERE id=?`, job.ReminderID))
			if err != nil {
				if errors.Is(err, ErrNotFound) {
					_, _ = tx.ExecContext(ctx, `UPDATE yice_reminder_jobs SET status='canceled', last_error_code='reminder_missing', updated_at=? WHERE id=?`, nowS, id)
					continue
				}
				return err
			}
			row, err := loadItemRow(ctx, tx, job.OwnerID, job.ItemID, true)
			if err != nil || row.DeletedAt != nil {
				_, _ = tx.ExecContext(ctx, `UPDATE yice_reminder_jobs SET status='canceled', last_error_code='item_deleted', updated_at=? WHERE id=?`, nowS, id)
				continue
			}
			user, err := scanUser(tx.QueryRowContext(ctx, `SELECT `+userCols+` FROM yice_users WHERE id=?`, job.OwnerID))
			if err != nil {
				return err
			}
			settings, err := s.getUserSettingsQuery(ctx, tx, job.OwnerID)
			if err != nil {
				return err
			}
			sent := map[string]bool{}
			drows, err := tx.QueryContext(ctx, `SELECT channel,target_id FROM yice_reminder_deliveries WHERE job_id=? AND status='sent'`, job.ID)
			if err != nil {
				return err
			}
			for drows.Next() {
				var ch, target string
				if err := drows.Scan(&ch, &target); err != nil {
					drows.Close()
					return err
				}
				sent[ch+"|"+target] = true
			}
			drows.Close()
			out = append(out, &ClaimedReminderJob{
				Job: *job, Reminder: *rem, ItemTitle: row.Title, ItemBodyMD: row.BodyMD, ItemType: row.Type,
				User: user, Settings: settings, SentKeys: sent,
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// RecordDelivery inserts a per-attempt delivery result.
func (s *Store) RecordDelivery(ctx context.Context, job *ReminderJob, channel, targetID string, attemptNo int, ok bool, providerMsgID, errorCode string, attemptedAtMs int64) error {
	status := "failed"
	if ok {
		status = "sent"
		errorCode = ""
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO yice_reminder_deliveries(id,job_id,channel,target_id,attempt_no,attempted_at,status,provider_message_id,error_code)
		VALUES(?,?,?,?,?,?,?,?,?)`,
		auth.NewUUIDv7(), job.ID, channel, targetID, attemptNo, attemptedAtMs, status, providerMsgID, errorCode)
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "unique") {
		return nil
	}
	return err
}

// FinishJobAttempt updates job state after one dispatch attempt.
func (s *Store) FinishJobAttempt(ctx context.Context, jobID string, anySent bool, errCode string, nowMs int64) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		var attempts int
		var fired sql.NullInt64
		if err := tx.QueryRowContext(ctx, `SELECT attempts,fired_at FROM yice_reminder_jobs WHERE id=?`, jobID).Scan(&attempts, &fired); err != nil {
			return err
		}
		firedMs := fired
		if anySent && !firedMs.Valid {
			firedMs = sql.NullInt64{Int64: nowMs, Valid: true}
		}
		nowS := Now()
		if errCode == "" {
			_, err := tx.ExecContext(ctx, `UPDATE yice_reminder_jobs SET status='done', fired_at=?, last_error_code='', updated_at=? WHERE id=?`, firedMs, nowS, jobID)
			return err
		}
		finalStatus := JobFailed
		if anySent {
			finalStatus = JobPartial
		}
		if attempts >= MaxJobAttempts {
			_, err := tx.ExecContext(ctx, `UPDATE yice_reminder_jobs SET status=?, fired_at=?, last_error_code=?, updated_at=? WHERE id=?`, finalStatus, firedMs, errCode, nowS, jobID)
			return err
		}
		var backoff time.Duration
		switch attempts {
		case 1:
			backoff = time.Minute
		case 2:
			backoff = 5 * time.Minute
		default:
			backoff = 15 * time.Minute
		}
		next := nowMs + backoff.Milliseconds()
		_, err := tx.ExecContext(ctx, `UPDATE yice_reminder_jobs SET status='pending', fired_at=?, last_error_code=?, next_attempt_at=?, updated_at=? WHERE id=?`, firedMs, errCode, next, nowS, jobID)
		return err
	})
}

func (s *Store) ListReminderJobs(ctx context.Context, ownerID, itemID string, limit int) ([]*ReminderJob, error) {
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	q := `SELECT ` + jobCols + ` FROM yice_reminder_jobs WHERE owner_id=?`
	args := []any{ownerID}
	if itemID != "" {
		q += ` AND item_id=?`
		args = append(args, itemID)
	}
	q += ` ORDER BY scheduled_at DESC, id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*ReminderJob{}
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

func scanDelivery(sc interface{ Scan(dest ...any) error }) (*ReminderDelivery, error) {
	var d ReminderDelivery
	err := sc.Scan(&d.ID, &d.JobID, &d.Channel, &d.TargetID, &d.AttemptNo, &d.attemptedAtMs, &d.Status, &d.ProviderMessageID, &d.ErrorCode)
	if err != nil {
		return nil, err
	}
	d.AttemptedAt = formatMillis(d.attemptedAtMs)
	return &d, nil
}

func (s *Store) ListReminderDeliveries(ctx context.Context, jobID string) ([]*ReminderDelivery, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id,job_id,channel,target_id,attempt_no,attempted_at,status,provider_message_id,error_code
		FROM yice_reminder_deliveries WHERE job_id=? ORDER BY attempted_at ASC, id ASC`, jobID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*ReminderDelivery{}
	for rows.Next() {
		d, err := scanDelivery(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) ReminderStats(ctx context.Context) (failed, missed, pending int, err error) {
	err = s.DB.QueryRowContext(ctx, `SELECT
		COALESCE(SUM(CASE WHEN status IN ('failed','partial') THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN status='missed' THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN status IN ('pending','sending') THEN 1 ELSE 0 END),0)
		FROM yice_reminder_jobs`).Scan(&failed, &missed, &pending)
	return
}
