package store

import (
	"context"
	"database/sql"
	"errors"
)

func nullStringMatches(v sql.NullString, p *string) bool {
	if v.Valid {
		return p != nil && v.String == *p
	}
	return p == nil
}

func nullIntMatches(v sql.NullInt64, p *int64) bool {
	if v.Valid {
		return p != nil && v.Int64 == *p
	}
	return p == nil
}

func recurrenceEqual(a, b *RecurrenceRule) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	if a.Freq != b.Freq || a.Interval != b.Interval || a.TZ != b.TZ || a.InvalidDatePolicy != b.InvalidDatePolicy {
		return false
	}
	if (a.Count == nil) != (b.Count == nil) || (a.Count != nil && *a.Count != *b.Count) {
		return false
	}
	if (a.Until == nil) != (b.Until == nil) || (a.Until != nil && *a.Until != *b.Until) {
		return false
	}
	if len(a.Byday) != len(b.Byday) {
		return false
	}
	for i := range a.Byday {
		if a.Byday[i] != b.Byday[i] {
			return false
		}
	}
	return true
}

func stringPtrEqual(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// The helpers below compare only the fields that feed
// buildItemOccurrences/ExpandRule. Title, body, tags, list/account/category
// links, location and priority do not affect occurrence anchors, so updates
// that touch only those fields keep the stored projection rows untouched.
// A missing side-table row is treated as changed so writes self-heal.

func todoProjectionChanged(ctx context.Context, q dbTX, itemID string, in *Todo) (bool, error) {
	var status, dueTZ string
	var dueDate sql.NullString
	var dueAt sql.NullInt64
	err := q.QueryRowContext(ctx, `SELECT status,due_date,due_at,due_tz FROM yice_todos WHERE item_id=?`, itemID).
		Scan(&status, &dueDate, &dueAt, &dueTZ)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	newDueAt, err := parseMillisPtr(in.DueAt)
	if err != nil {
		return true, nil
	}
	if status != in.Status || dueTZ != in.DueTZ || !nullStringMatches(dueDate, in.DueDate) || !nullIntMatches(dueAt, newDueAt) {
		return true, nil
	}
	oldRule, err := loadRule(ctx, q, itemID)
	if err != nil {
		return false, err
	}
	return !recurrenceEqual(oldRule, in.Recurrence), nil
}

func eventProjectionChanged(ctx context.Context, q dbTX, itemID string, in *Event) (bool, error) {
	var startsAt, endsAt sql.NullInt64
	var startDate, endDate sql.NullString
	var allDay int
	var tz string
	err := q.QueryRowContext(ctx, `SELECT starts_at,ends_at,start_date,end_date,all_day,tz FROM yice_events WHERE item_id=?`, itemID).
		Scan(&startsAt, &endsAt, &startDate, &endDate, &allDay, &tz)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	newStarts, err := parseMillisPtr(in.StartsAt)
	if err != nil {
		return true, nil
	}
	newEnds, err := parseMillisPtr(in.EndsAt)
	if err != nil {
		return true, nil
	}
	if allDay != boolInt(in.AllDay) || tz != in.TZ ||
		!nullStringMatches(startDate, in.StartDate) || !nullStringMatches(endDate, in.EndDate) ||
		!nullIntMatches(startsAt, newStarts) || !nullIntMatches(endsAt, newEnds) {
		return true, nil
	}
	oldRule, err := loadRule(ctx, q, itemID)
	if err != nil {
		return false, err
	}
	return !recurrenceEqual(oldRule, in.Recurrence), nil
}

func diaryProjectionChanged(ctx context.Context, q dbTX, itemID, newDate string) (bool, error) {
	var oldDate string
	err := q.QueryRowContext(ctx, `SELECT diary_date FROM yice_diaries WHERE item_id=?`, itemID).Scan(&oldDate)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return oldDate != newDate, nil
}
