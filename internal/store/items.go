package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"yice/internal/auth"
)

type dbTX interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type itemRow struct {
	ID        string
	OwnerID   string
	Type      string
	Title     string
	BodyMD    string
	CreatedAt string
	UpdatedAt string
	DeletedAt *string
	Rev       int64
}

const itemCols = `id,owner_id,type,title,body_md,created_at,updated_at,deleted_at,rev`

func scanItemRow(sc interface{ Scan(dest ...any) error }) (*itemRow, error) {
	var it itemRow
	var deleted sql.NullString
	err := sc.Scan(&it.ID, &it.OwnerID, &it.Type, &it.Title, &it.BodyMD, &it.CreatedAt, &it.UpdatedAt, &deleted, &it.Rev)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if deleted.Valid {
		it.DeletedAt = &deleted.String
	}
	return &it, nil
}

func loadItemRow(ctx context.Context, q dbTX, ownerID, id string, includeDeleted bool) (*itemRow, error) {
	query := `SELECT ` + itemCols + ` FROM yice_items WHERE owner_id=? AND id=?`
	if !includeDeleted {
		query += ` AND deleted_at IS NULL`
	}
	return scanItemRow(q.QueryRowContext(ctx, query, ownerID, id))
}

func logChangeTx(ctx context.Context, tx dbTX, ownerID, kind, id string, rev int64, op string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO yice_change_log(owner_id,entity_kind,entity_id,rev,op,changed_at) VALUES(?,?,?,?,?,?)`,
		ownerID, kind, id, rev, op, Now())
	return err
}

func validateItemID(id string) (string, error) {
	if id == "" {
		return auth.NewUUIDv7(), nil
	}
	if !auth.IsUUIDv7(id) {
		return "", invalidField("id", "id must be a UUIDv7")
	}
	return id, nil
}

func validateCommon(title, bodyMD string) error {
	if len([]rune(title)) > 500 {
		return invalidField("title", "title too long")
	}
	if len(bodyMD) > 1<<20 {
		return invalidField("body_md", "body_md too long")
	}
	return nil
}

func loadTagIDs(ctx context.Context, q dbTX, itemID string) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT tag_id FROM yice_item_tags WHERE item_id=? ORDER BY tag_id`, itemID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func saveTagsTx(ctx context.Context, tx dbTX, ownerID, itemID string, tagIDs []string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM yice_item_tags WHERE item_id=?`, itemID); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, raw := range tagIDs {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		if !auth.IsUUIDv7(id) {
			return invalidField("tag_ids", "invalid tag id")
		}
		var owner string
		err := tx.QueryRowContext(ctx, `SELECT owner_id FROM yice_tags WHERE id=?`, id).Scan(&owner)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && owner != ownerID) {
			return invalidField("tag_ids", "tag not found")
		}
		if err != nil {
			return err
		}
		seen[id] = true
		if _, err := tx.ExecContext(ctx, `INSERT INTO yice_item_tags(item_id,tag_id) VALUES(?,?)`, itemID, id); err != nil {
			return err
		}
	}
	return nil
}

func loadRule(ctx context.Context, q dbTX, itemID string) (*RecurrenceRule, error) {
	var r RecurrenceRule
	var byday string
	var count sql.NullInt64
	var until sql.NullString
	err := q.QueryRowContext(ctx, `SELECT freq,interval,byday,count,until,tz,invalid_date_policy FROM yice_recurrence_rules WHERE item_id=?`, itemID).
		Scan(&r.Freq, &r.Interval, &byday, &count, &until, &r.TZ, &r.InvalidDatePolicy)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.Byday = parseByday(byday)
	if count.Valid {
		n := int(count.Int64)
		r.Count = &n
	}
	if until.Valid {
		r.Until = &until.String
	}
	return &r, nil
}

func saveRuleTx(ctx context.Context, tx dbTX, itemID string, r *RecurrenceRule) error {
	if r == nil {
		_, err := tx.ExecContext(ctx, `DELETE FROM yice_recurrence_rules WHERE item_id=?`, itemID)
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO yice_recurrence_rules(item_id,freq,interval,byday,count,until,tz,invalid_date_policy,rev)
		VALUES(?,?,?,?,?,?,?,?,1)
		ON CONFLICT(item_id) DO UPDATE SET freq=excluded.freq, interval=excluded.interval, byday=excluded.byday,
		  count=excluded.count, until=excluded.until, tz=excluded.tz, invalid_date_policy=excluded.invalid_date_policy, rev=yice_recurrence_rules.rev+1`,
		itemID, r.Freq, r.Interval, bydayString(r.Byday), r.Count, r.Until, r.TZ, r.InvalidDatePolicy)
	return err
}

func (it *itemRow) common(tagIDs []string) ItemCommon {
	return ItemCommon{
		ID: it.ID, OwnerID: it.OwnerID, Type: it.Type, Title: it.Title, BodyMD: it.BodyMD,
		TagIDs: tagIDs, CreatedAt: it.CreatedAt, UpdatedAt: it.UpdatedAt, DeletedAt: it.DeletedAt, Rev: it.Rev,
	}
}

// ============================================================
// Todo
// ============================================================

type TodoFilter struct {
	Status string
	ListID string
	Limit  int
	Offset int
}

func validateTodo(ctx context.Context, tx dbTX, ownerID string, in *Todo) error {
	if err := validateCommon(in.Title, in.BodyMD); err != nil {
		return err
	}
	switch in.Status {
	case "":
		in.Status = "open"
	case "open", "done", "canceled":
	default:
		return invalidField("status", "todo status must be open|done|canceled")
	}
	if in.Priority < 0 || in.Priority > 3 {
		return invalidField("priority", "priority must be 0..3")
	}
	if in.DueDate != nil && *in.DueDate != "" {
		if err := validateDate(*in.DueDate); err != nil {
			return withField(err, "due_date")
		}
	} else {
		in.DueDate = nil
	}
	if in.DueAt != nil && *in.DueAt != "" {
		if _, err := parseMillis(*in.DueAt); err != nil {
			return withField(err, "due_at")
		}
	} else {
		in.DueAt = nil
	}
	if in.DueDate != nil && in.DueAt != nil {
		return invalidField("due_date", "due_date and due_at are mutually exclusive")
	}
	if in.DueTZ == "" {
		in.DueTZ = "Asia/Shanghai"
	}
	if err := validateTZ(in.DueTZ); err != nil {
		return withField(err, "due_tz")
	}
	if in.CompletedAt != nil && *in.CompletedAt != "" {
		if _, err := parseMillis(*in.CompletedAt); err != nil {
			return withField(err, "completed_at")
		}
	} else {
		in.CompletedAt = nil
	}
	if in.ListID != nil && *in.ListID != "" {
		if !auth.IsUUIDv7(*in.ListID) {
			return invalidField("list_id", "invalid list_id")
		}
		var owner string
		if err := tx.QueryRowContext(ctx, `SELECT owner_id FROM yice_lists WHERE id=?`, *in.ListID).Scan(&owner); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return invalidField("list_id", "list not found")
			}
			return err
		}
		if owner != ownerID {
			return invalidField("list_id", "list not found")
		}
	} else {
		in.ListID = nil
	}
	rule, err := NormalizeRule(in.Recurrence, in.DueTZ, "skip")
	if err != nil {
		return withField(err, "recurrence")
	}
	if rule != nil && in.DueDate == nil && in.DueAt == nil {
		return invalidField("recurrence", "recurring todo requires due_date or due_at")
	}
	in.Recurrence = rule
	return nil
}

func loadTodo(ctx context.Context, q dbTX, it *itemRow) (*Todo, error) {
	var todo Todo
	todo.ItemCommon = it.common(nil)
	tags, err := loadTagIDs(ctx, q, it.ID)
	if err != nil {
		return nil, err
	}
	todo.TagIDs = tags
	var listID, dueDate sql.NullString
	var dueAt, completedAt sql.NullInt64
	var priority int
	err = q.QueryRowContext(ctx, `SELECT list_id,status,due_date,due_at,due_tz,priority,completed_at FROM yice_todos WHERE item_id=?`, it.ID).
		Scan(&listID, &todo.Status, &dueDate, &dueAt, &todo.DueTZ, &priority, &completedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return &todo, nil
	}
	if err != nil {
		return nil, err
	}
	if listID.Valid {
		todo.ListID = &listID.String
	}
	if dueDate.Valid {
		todo.DueDate = &dueDate.String
	}
	if dueAt.Valid {
		s := formatMillis(dueAt.Int64)
		todo.DueAt = &s
	}
	if completedAt.Valid {
		s := formatMillis(completedAt.Int64)
		todo.CompletedAt = &s
	}
	todo.Priority = priority
	rule, err := loadRule(ctx, q, it.ID)
	if err != nil {
		return nil, err
	}
	todo.Recurrence = rule
	return &todo, nil
}

func saveTodoSideTx(ctx context.Context, tx dbTX, id string, in *Todo) error {
	var dueAt, completedAt *int64
	var err error
	if in.DueAt != nil {
		dueAt, err = parseMillisPtr(in.DueAt)
		if err != nil {
			return err
		}
	}
	if in.CompletedAt != nil {
		completedAt, err = parseMillisPtr(in.CompletedAt)
		if err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO yice_todos(item_id,list_id,status,due_date,due_at,due_tz,priority,completed_at)
		VALUES(?,?,?,?,?,?,?,?)
		ON CONFLICT(item_id) DO UPDATE SET list_id=excluded.list_id, status=excluded.status, due_date=excluded.due_date,
		  due_at=excluded.due_at, due_tz=excluded.due_tz, priority=excluded.priority, completed_at=excluded.completed_at`,
		id, in.ListID, in.Status, in.DueDate, dueAt, in.DueTZ, in.Priority, completedAt)
	return err
}

func (s *Store) CreateTodo(ctx context.Context, ownerID string, in *Todo) (*Todo, error) {
	var out *Todo
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		id, err := validateItemID(in.ID)
		if err != nil {
			return err
		}
		in.ID = id
		if err := validateTodo(ctx, tx, ownerID, in); err != nil {
			return err
		}
		now := Now()
		if _, err := tx.ExecContext(ctx, `INSERT INTO yice_items(id,owner_id,type,title,body_md,created_at,updated_at,rev) VALUES(?,?,?,?,?,?,?,1)`,
			id, ownerID, TypeTodo, in.Title, in.BodyMD, now, now); err != nil {
			return err
		}
		if err := saveTodoSideTx(ctx, tx, id, in); err != nil {
			return err
		}
		if err := saveRuleTx(ctx, tx, id, in.Recurrence); err != nil {
			return err
		}
		if err := saveTagsTx(ctx, tx, ownerID, id, in.TagIDs); err != nil {
			return err
		}
		if err := logChangeTx(ctx, tx, ownerID, "item", id, 1, "upsert"); err != nil {
			return err
		}
		if err := refreshItemProjectionTx(ctx, tx, ownerID, id); err != nil {
			return err
		}
		row, err := loadItemRow(ctx, tx, ownerID, id, true)
		if err != nil {
			return err
		}
		out, err = loadTodo(ctx, tx, row)
		return err
	})
	return out, err
}

func (s *Store) GetTodo(ctx context.Context, ownerID, id string) (*Todo, error) {
	row, err := loadItemRow(ctx, s.DB, ownerID, id, false)
	if err != nil {
		return nil, err
	}
	if row.Type != TypeTodo {
		return nil, ErrNotFound
	}
	return loadTodo(ctx, s.DB, row)
}

func (s *Store) UpdateTodo(ctx context.Context, ownerID, id string, baseRev int64, in *Todo) (*Todo, error) {
	var out *Todo
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		row, err := loadItemRow(ctx, tx, ownerID, id, false)
		if err != nil {
			return err
		}
		if row.Type != TypeTodo {
			return ErrNotFound
		}
		if baseRev <= 0 || row.Rev != baseRev {
			return ErrVersionConflict
		}
		if err := validateTodo(ctx, tx, ownerID, in); err != nil {
			return err
		}
		projectionChanged, err := todoProjectionChanged(ctx, tx, id, in)
		if err != nil {
			return err
		}
		newRev := row.Rev + 1
		now := Now()
		if _, err := tx.ExecContext(ctx, `UPDATE yice_items SET title=?,body_md=?,updated_at=?,rev=? WHERE owner_id=? AND id=?`,
			in.Title, in.BodyMD, now, newRev, ownerID, id); err != nil {
			return err
		}
		if err := saveTodoSideTx(ctx, tx, id, in); err != nil {
			return err
		}
		if err := saveRuleTx(ctx, tx, id, in.Recurrence); err != nil {
			return err
		}
		if err := saveTagsTx(ctx, tx, ownerID, id, in.TagIDs); err != nil {
			return err
		}
		if err := logChangeTx(ctx, tx, ownerID, "item", id, newRev, "upsert"); err != nil {
			return err
		}
		if err := cancelJobsForItemTx(ctx, tx, id, "item_updated"); err != nil {
			return err
		}
		if projectionChanged {
			if err := refreshItemProjectionTx(ctx, tx, ownerID, id); err != nil {
				return err
			}
		} else if _, err := bumpProjectionEpochTx(tx); err != nil {
			return err
		}
		row2, err := loadItemRow(ctx, tx, ownerID, id, true)
		if err != nil {
			return err
		}
		out, err = loadTodo(ctx, tx, row2)
		return err
	})
	return out, err
}

func (s *Store) ListTodos(ctx context.Context, ownerID string, f TodoFilter) ([]*Todo, int, error) {
	if f.Limit <= 0 {
		f.Limit = 100
	}
	if f.Limit > 500 {
		f.Limit = 500
	}
	where := `i.owner_id=? AND i.type='todo' AND i.deleted_at IS NULL`
	args := []any{ownerID}
	if f.Status != "" {
		where += ` AND t.status=?`
		args = append(args, f.Status)
	}
	if f.ListID != "" {
		where += ` AND t.list_id=?`
		args = append(args, f.ListID)
	}
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM yice_items i JOIN yice_todos t ON t.item_id=i.id WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+prefixCols("i", itemCols)+` FROM yice_items i JOIN yice_todos t ON t.item_id=i.id WHERE `+where+` ORDER BY i.updated_at DESC, i.id DESC LIMIT ? OFFSET ?`,
		append(args, f.Limit, f.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	rowsList, err := collectItemRows(rows)
	if err != nil {
		return nil, 0, err
	}
	h, err := loadHydration(ctx, s.DB, rowsList)
	if err != nil {
		return nil, 0, err
	}
	out := make([]*Todo, 0, len(rowsList))
	for _, r := range rowsList {
		out = append(out, h.hydrateTodo(r))
	}
	return out, total, nil
}

func prefixCols(alias, cols string) string {
	parts := strings.Split(cols, ",")
	for i, p := range parts {
		parts[i] = alias + "." + strings.TrimSpace(p)
	}
	return strings.Join(parts, ",")
}

func collectItemRows(rows *sql.Rows) ([]*itemRow, error) {
	defer rows.Close()
	var out []*itemRow
	for rows.Next() {
		r, err := scanItemRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ============================================================
// Memo
// ============================================================

func (s *Store) CreateMemo(ctx context.Context, ownerID string, in *Memo) (*Memo, error) {
	var out *Memo
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		id, err := validateItemID(in.ID)
		if err != nil {
			return err
		}
		in.ID = id
		if err := validateCommon(in.Title, in.BodyMD); err != nil {
			return err
		}
		now := Now()
		if _, err := tx.ExecContext(ctx, `INSERT INTO yice_items(id,owner_id,type,title,body_md,created_at,updated_at,rev) VALUES(?,?,?,?,?,?,?,1)`,
			id, ownerID, TypeMemo, in.Title, in.BodyMD, now, now); err != nil {
			return err
		}
		if err := saveTagsTx(ctx, tx, ownerID, id, in.TagIDs); err != nil {
			return err
		}
		if err := logChangeTx(ctx, tx, ownerID, "item", id, 1, "upsert"); err != nil {
			return err
		}
		if err := refreshItemProjectionTx(ctx, tx, ownerID, id); err != nil {
			return err
		}
		row, err := loadItemRow(ctx, tx, ownerID, id, true)
		if err != nil {
			return err
		}
		out, err = loadMemo(ctx, tx, row)
		return err
	})
	return out, err
}

func loadMemo(ctx context.Context, q dbTX, it *itemRow) (*Memo, error) {
	tags, err := loadTagIDs(ctx, q, it.ID)
	if err != nil {
		return nil, err
	}
	return &Memo{ItemCommon: it.common(tags)}, nil
}

func (s *Store) GetMemo(ctx context.Context, ownerID, id string) (*Memo, error) {
	row, err := loadItemRow(ctx, s.DB, ownerID, id, false)
	if err != nil {
		return nil, err
	}
	if row.Type != TypeMemo {
		return nil, ErrNotFound
	}
	return loadMemo(ctx, s.DB, row)
}

func (s *Store) UpdateMemo(ctx context.Context, ownerID, id string, baseRev int64, in *Memo) (*Memo, error) {
	var out *Memo
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		row, err := loadItemRow(ctx, tx, ownerID, id, false)
		if err != nil {
			return err
		}
		if row.Type != TypeMemo {
			return ErrNotFound
		}
		if baseRev <= 0 || row.Rev != baseRev {
			return ErrVersionConflict
		}
		if err := validateCommon(in.Title, in.BodyMD); err != nil {
			return err
		}
		newRev := row.Rev + 1
		now := Now()
		if _, err := tx.ExecContext(ctx, `UPDATE yice_items SET title=?,body_md=?,updated_at=?,rev=? WHERE owner_id=? AND id=?`,
			in.Title, in.BodyMD, now, newRev, ownerID, id); err != nil {
			return err
		}
		if err := saveTagsTx(ctx, tx, ownerID, id, in.TagIDs); err != nil {
			return err
		}
		if err := logChangeTx(ctx, tx, ownerID, "item", id, newRev, "upsert"); err != nil {
			return err
		}
		// Memo occurrence is derived from immutable created_at; metadata updates
		// never change the projection rows.
		if _, err := bumpProjectionEpochTx(tx); err != nil {
			return err
		}
		row2, err := loadItemRow(ctx, tx, ownerID, id, true)
		if err != nil {
			return err
		}
		out, err = loadMemo(ctx, tx, row2)
		return err
	})
	return out, err
}

func (s *Store) ListMemos(ctx context.Context, ownerID string, limit, offset int) ([]*Memo, int, error) {
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM yice_items WHERE owner_id=? AND type='memo' AND deleted_at IS NULL`, ownerID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+itemCols+` FROM yice_items WHERE owner_id=? AND type='memo' AND deleted_at IS NULL ORDER BY updated_at DESC, id DESC LIMIT ? OFFSET ?`, ownerID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	list, err := collectItemRows(rows)
	if err != nil {
		return nil, 0, err
	}
	h, err := loadHydration(ctx, s.DB, list)
	if err != nil {
		return nil, 0, err
	}
	out := make([]*Memo, 0, len(list))
	for _, r := range list {
		out = append(out, h.hydrateMemo(r))
	}
	return out, total, nil
}

// ============================================================
// Diary
// ============================================================

func validateDiary(in *Diary) error {
	if err := validateCommon(in.Title, in.BodyMD); err != nil {
		return err
	}
	if err := validateDate(in.DiaryDate); err != nil {
		return invalidField("diary_date", "diary_date must be YYYY-MM-DD")
	}
	return nil
}

func loadDiary(ctx context.Context, q dbTX, it *itemRow) (*Diary, error) {
	tags, err := loadTagIDs(ctx, q, it.ID)
	if err != nil {
		return nil, err
	}
	d := &Diary{ItemCommon: it.common(tags)}
	if err := q.QueryRowContext(ctx, `SELECT diary_date FROM yice_diaries WHERE item_id=?`, it.ID).Scan(&d.DiaryDate); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	return d, nil
}

func (s *Store) CreateDiary(ctx context.Context, ownerID string, in *Diary) (*Diary, error) {
	var out *Diary
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		if err := validateDiary(in); err != nil {
			return err
		}
		// Revive tombstoned diary on same date per v0.4.
		var existingID string
		err := tx.QueryRowContext(ctx, `SELECT item_id FROM yice_diaries WHERE owner_id=? AND diary_date=?`, ownerID, in.DiaryDate).Scan(&existingID)
		if err == nil {
			row, err := loadItemRow(ctx, tx, ownerID, existingID, true)
			if err != nil {
				return err
			}
			if row.DeletedAt == nil {
				return ErrDiaryDateTaken
			}
			newRev := row.Rev + 1
			now := Now()
			if _, err := tx.ExecContext(ctx, `UPDATE yice_items SET title=?,body_md=?,updated_at=?,deleted_at=NULL,rev=? WHERE owner_id=? AND id=?`,
				in.Title, in.BodyMD, now, newRev, ownerID, existingID); err != nil {
				return err
			}
			if err := saveTagsTx(ctx, tx, ownerID, existingID, in.TagIDs); err != nil {
				return err
			}
			if err := logChangeTx(ctx, tx, ownerID, "item", existingID, newRev, "upsert"); err != nil {
				return err
			}
			if err := refreshItemProjectionTx(ctx, tx, ownerID, existingID); err != nil {
				return err
			}
			row2, err := loadItemRow(ctx, tx, ownerID, existingID, true)
			if err != nil {
				return err
			}
			out, err = loadDiary(ctx, tx, row2)
			return err
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		id, err := validateItemID(in.ID)
		if err != nil {
			return err
		}
		in.ID = id
		now := Now()
		if _, err := tx.ExecContext(ctx, `INSERT INTO yice_items(id,owner_id,type,title,body_md,created_at,updated_at,rev) VALUES(?,?,?,?,?,?,?,1)`,
			id, ownerID, TypeDiary, in.Title, in.BodyMD, now, now); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO yice_diaries(item_id,owner_id,diary_date) VALUES(?,?,?)`, id, ownerID, in.DiaryDate); err != nil {
			return err
		}
		if err := saveTagsTx(ctx, tx, ownerID, id, in.TagIDs); err != nil {
			return err
		}
		if err := logChangeTx(ctx, tx, ownerID, "item", id, 1, "upsert"); err != nil {
			return err
		}
		if err := refreshItemProjectionTx(ctx, tx, ownerID, id); err != nil {
			return err
		}
		row, err := loadItemRow(ctx, tx, ownerID, id, true)
		if err != nil {
			return err
		}
		out, err = loadDiary(ctx, tx, row)
		return err
	})
	return out, err
}

func (s *Store) GetDiary(ctx context.Context, ownerID, id string) (*Diary, error) {
	row, err := loadItemRow(ctx, s.DB, ownerID, id, false)
	if err != nil {
		return nil, err
	}
	if row.Type != TypeDiary {
		return nil, ErrNotFound
	}
	return loadDiary(ctx, s.DB, row)
}

func (s *Store) GetDiaryByDate(ctx context.Context, ownerID, date string) (*Diary, error) {
	var id string
	err := s.DB.QueryRowContext(ctx, `SELECT d.item_id FROM yice_diaries d JOIN yice_items i ON i.id=d.item_id
		WHERE d.owner_id=? AND d.diary_date=? AND i.deleted_at IS NULL`, ownerID, date).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return s.GetDiary(ctx, ownerID, id)
}

func (s *Store) UpdateDiary(ctx context.Context, ownerID, id string, baseRev int64, in *Diary) (*Diary, error) {
	var out *Diary
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		row, err := loadItemRow(ctx, tx, ownerID, id, false)
		if err != nil {
			return err
		}
		if row.Type != TypeDiary {
			return ErrNotFound
		}
		if baseRev <= 0 || row.Rev != baseRev {
			return ErrVersionConflict
		}
		if err := validateDiary(in); err != nil {
			return err
		}
		projectionChanged, err := diaryProjectionChanged(ctx, tx, id, in.DiaryDate)
		if err != nil {
			return err
		}
		var otherID string
		err = tx.QueryRowContext(ctx, `SELECT item_id FROM yice_diaries WHERE owner_id=? AND diary_date=? AND item_id<>?`, ownerID, in.DiaryDate, id).Scan(&otherID)
		if err == nil {
			return ErrDiaryDateTaken
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		newRev := row.Rev + 1
		now := Now()
		if _, err := tx.ExecContext(ctx, `UPDATE yice_items SET title=?,body_md=?,updated_at=?,rev=? WHERE owner_id=? AND id=?`,
			in.Title, in.BodyMD, now, newRev, ownerID, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE yice_diaries SET diary_date=? WHERE item_id=?`, in.DiaryDate, id); err != nil {
			return err
		}
		if err := saveTagsTx(ctx, tx, ownerID, id, in.TagIDs); err != nil {
			return err
		}
		if err := logChangeTx(ctx, tx, ownerID, "item", id, newRev, "upsert"); err != nil {
			return err
		}
		if projectionChanged {
			if err := refreshItemProjectionTx(ctx, tx, ownerID, id); err != nil {
				return err
			}
		} else if _, err := bumpProjectionEpochTx(tx); err != nil {
			return err
		}
		row2, err := loadItemRow(ctx, tx, ownerID, id, true)
		if err != nil {
			return err
		}
		out, err = loadDiary(ctx, tx, row2)
		return err
	})
	return out, err
}

func (s *Store) ListDiaries(ctx context.Context, ownerID, from, to string, limit, offset int) ([]*Diary, int, error) {
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	where := `i.owner_id=? AND i.type='diary' AND i.deleted_at IS NULL`
	args := []any{ownerID}
	if from != "" {
		where += ` AND d.diary_date>=?`
		args = append(args, from)
	}
	if to != "" {
		where += ` AND d.diary_date<=?`
		args = append(args, to)
	}
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM yice_items i JOIN yice_diaries d ON d.item_id=i.id WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+prefixCols("i", itemCols)+` FROM yice_items i JOIN yice_diaries d ON d.item_id=i.id WHERE `+where+` ORDER BY d.diary_date DESC, i.id DESC LIMIT ? OFFSET ?`,
		append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	list, err := collectItemRows(rows)
	if err != nil {
		return nil, 0, err
	}
	h, err := loadHydration(ctx, s.DB, list)
	if err != nil {
		return nil, 0, err
	}
	out := make([]*Diary, 0, len(list))
	for _, r := range list {
		out = append(out, h.hydrateDiary(r))
	}
	return out, total, nil
}

// ============================================================
// Event
// ============================================================

func validateEvent(in *Event) error {
	if err := validateCommon(in.Title, in.BodyMD); err != nil {
		return err
	}
	if in.TZ == "" {
		in.TZ = "Asia/Shanghai"
	}
	if err := validateTZ(in.TZ); err != nil {
		return withField(err, "tz")
	}
	if len(in.Location) > 300 {
		return invalidField("location", "location too long")
	}
	if in.AllDay {
		if in.StartDate == nil || *in.StartDate == "" {
			return invalidField("start_date", "all-day event requires start_date")
		}
		if err := validateDate(*in.StartDate); err != nil {
			return withField(err, "start_date")
		}
		if in.EndDate == nil || *in.EndDate == "" {
			e := addDaysDate(*in.StartDate, 1)
			in.EndDate = &e
		}
		if err := validateDate(*in.EndDate); err != nil {
			return withField(err, "end_date")
		}
		if *in.EndDate <= *in.StartDate {
			return invalidField("end_date", "end_date must be after start_date (half-open)")
		}
		in.StartsAt = nil
		in.EndsAt = nil
	} else {
		if in.StartDate != nil || in.EndDate != nil {
			return invalidField("starts_at", "timed event must use starts_at/ends_at")
		}
		if in.StartsAt == nil || in.EndsAt == nil {
			return invalidField("starts_at", "timed event requires starts_at and ends_at")
		}
		sm, err := parseMillis(*in.StartsAt)
		if err != nil {
			return withField(err, "starts_at")
		}
		em, err := parseMillis(*in.EndsAt)
		if err != nil {
			return withField(err, "ends_at")
		}
		if em <= sm {
			return invalidField("ends_at", "ends_at must be after starts_at")
		}
	}
	rule, err := NormalizeRule(in.Recurrence, in.TZ, "skip")
	if err != nil {
		return withField(err, "recurrence")
	}
	in.Recurrence = rule
	return nil
}

func loadEvent(ctx context.Context, q dbTX, it *itemRow) (*Event, error) {
	tags, err := loadTagIDs(ctx, q, it.ID)
	if err != nil {
		return nil, err
	}
	ev := &Event{ItemCommon: it.common(tags)}
	var startsAt, endsAt sql.NullInt64
	var startDate, endDate sql.NullString
	var allDay int
	err = q.QueryRowContext(ctx, `SELECT starts_at,ends_at,start_date,end_date,all_day,tz,location FROM yice_events WHERE item_id=?`, it.ID).
		Scan(&startsAt, &endsAt, &startDate, &endDate, &allDay, &ev.TZ, &ev.Location)
	if errors.Is(err, sql.ErrNoRows) {
		return ev, nil
	}
	if err != nil {
		return nil, err
	}
	if startsAt.Valid {
		s := formatMillis(startsAt.Int64)
		ev.StartsAt = &s
	}
	if endsAt.Valid {
		s := formatMillis(endsAt.Int64)
		ev.EndsAt = &s
	}
	if startDate.Valid {
		ev.StartDate = &startDate.String
	}
	if endDate.Valid {
		ev.EndDate = &endDate.String
	}
	ev.AllDay = allDay != 0
	rule, err := loadRule(ctx, q, it.ID)
	if err != nil {
		return nil, err
	}
	ev.Recurrence = rule
	return ev, nil
}

func saveEventSideTx(ctx context.Context, tx dbTX, id string, in *Event) error {
	var startsAt, endsAt *int64
	var err error
	if in.StartsAt != nil {
		startsAt, err = parseMillisPtr(in.StartsAt)
		if err != nil {
			return err
		}
	}
	if in.EndsAt != nil {
		endsAt, err = parseMillisPtr(in.EndsAt)
		if err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO yice_events(item_id,starts_at,ends_at,start_date,end_date,all_day,tz,location)
		VALUES(?,?,?,?,?,?,?,?)
		ON CONFLICT(item_id) DO UPDATE SET starts_at=excluded.starts_at, ends_at=excluded.ends_at, start_date=excluded.start_date,
		  end_date=excluded.end_date, all_day=excluded.all_day, tz=excluded.tz, location=excluded.location`,
		id, startsAt, endsAt, in.StartDate, in.EndDate, boolInt(in.AllDay), in.TZ, in.Location)
	return err
}

func (s *Store) CreateEvent(ctx context.Context, ownerID string, in *Event) (*Event, error) {
	var out *Event
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		id, err := validateItemID(in.ID)
		if err != nil {
			return err
		}
		in.ID = id
		if err := validateEvent(in); err != nil {
			return err
		}
		now := Now()
		if _, err := tx.ExecContext(ctx, `INSERT INTO yice_items(id,owner_id,type,title,body_md,created_at,updated_at,rev) VALUES(?,?,?,?,?,?,?,1)`,
			id, ownerID, TypeEvent, in.Title, in.BodyMD, now, now); err != nil {
			return err
		}
		if err := saveEventSideTx(ctx, tx, id, in); err != nil {
			return err
		}
		if err := saveRuleTx(ctx, tx, id, in.Recurrence); err != nil {
			return err
		}
		if err := saveTagsTx(ctx, tx, ownerID, id, in.TagIDs); err != nil {
			return err
		}
		if err := logChangeTx(ctx, tx, ownerID, "item", id, 1, "upsert"); err != nil {
			return err
		}
		if err := refreshItemProjectionTx(ctx, tx, ownerID, id); err != nil {
			return err
		}
		row, err := loadItemRow(ctx, tx, ownerID, id, true)
		if err != nil {
			return err
		}
		out, err = loadEvent(ctx, tx, row)
		return err
	})
	return out, err
}

func (s *Store) GetEvent(ctx context.Context, ownerID, id string) (*Event, error) {
	row, err := loadItemRow(ctx, s.DB, ownerID, id, false)
	if err != nil {
		return nil, err
	}
	if row.Type != TypeEvent {
		return nil, ErrNotFound
	}
	return loadEvent(ctx, s.DB, row)
}

func (s *Store) UpdateEvent(ctx context.Context, ownerID, id string, baseRev int64, in *Event) (*Event, error) {
	var out *Event
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		row, err := loadItemRow(ctx, tx, ownerID, id, false)
		if err != nil {
			return err
		}
		if row.Type != TypeEvent {
			return ErrNotFound
		}
		if baseRev <= 0 || row.Rev != baseRev {
			return ErrVersionConflict
		}
		if err := validateEvent(in); err != nil {
			return err
		}
		projectionChanged, err := eventProjectionChanged(ctx, tx, id, in)
		if err != nil {
			return err
		}
		newRev := row.Rev + 1
		now := Now()
		if _, err := tx.ExecContext(ctx, `UPDATE yice_items SET title=?,body_md=?,updated_at=?,rev=? WHERE owner_id=? AND id=?`,
			in.Title, in.BodyMD, now, newRev, ownerID, id); err != nil {
			return err
		}
		if err := saveEventSideTx(ctx, tx, id, in); err != nil {
			return err
		}
		if err := saveRuleTx(ctx, tx, id, in.Recurrence); err != nil {
			return err
		}
		if err := saveTagsTx(ctx, tx, ownerID, id, in.TagIDs); err != nil {
			return err
		}
		if err := logChangeTx(ctx, tx, ownerID, "item", id, newRev, "upsert"); err != nil {
			return err
		}
		if err := cancelJobsForItemTx(ctx, tx, id, "item_updated"); err != nil {
			return err
		}
		if projectionChanged {
			if err := refreshItemProjectionTx(ctx, tx, ownerID, id); err != nil {
				return err
			}
		} else if _, err := bumpProjectionEpochTx(tx); err != nil {
			return err
		}
		row2, err := loadItemRow(ctx, tx, ownerID, id, true)
		if err != nil {
			return err
		}
		out, err = loadEvent(ctx, tx, row2)
		return err
	})
	return out, err
}

func (s *Store) ListEvents(ctx context.Context, ownerID string, limit, offset int) ([]*Event, int, error) {
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM yice_items WHERE owner_id=? AND type='event' AND deleted_at IS NULL`, ownerID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+itemCols+` FROM yice_items WHERE owner_id=? AND type='event' AND deleted_at IS NULL ORDER BY updated_at DESC, id DESC LIMIT ? OFFSET ?`, ownerID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	list, err := collectItemRows(rows)
	if err != nil {
		return nil, 0, err
	}
	h, err := loadHydration(ctx, s.DB, list)
	if err != nil {
		return nil, 0, err
	}
	out := make([]*Event, 0, len(list))
	for _, r := range list {
		out = append(out, h.hydrateEvent(r))
	}
	return out, total, nil
}

// ============================================================
// Ledger entry
// ============================================================

func validateLedger(in *LedgerEntry) error {
	if err := validateCommon(in.Title, in.BodyMD); err != nil {
		return err
	}
	if err := validateDate(in.OccurredDate); err != nil {
		return invalidField("occurred_date", "occurred_date must be YYYY-MM-DD")
	}
	if in.Direction != "expense" && in.Direction != "income" {
		return invalidField("direction", "direction must be expense or income")
	}
	if in.AmountMinor < 0 {
		return invalidField("amount_minor", "amount_minor must be >= 0")
	}
	if in.AmountMinor > MaxAmountMinor {
		return invalidField("amount_minor", "amount_minor too large (max %d)", MaxAmountMinor)
	}
	in.Currency = strings.ToUpper(strings.TrimSpace(in.Currency))
	if in.Currency == "" {
		in.Currency = "CNY"
	}
	if len(in.Currency) != 3 {
		return invalidField("currency", "currency must be 3-letter ISO 4217")
	}
	return nil
}

func loadLedger(ctx context.Context, q dbTX, it *itemRow) (*LedgerEntry, error) {
	tags, err := loadTagIDs(ctx, q, it.ID)
	if err != nil {
		return nil, err
	}
	e := &LedgerEntry{ItemCommon: it.common(tags)}
	var acc, toAcc, cat, sub, period, voided sql.NullString
	err = q.QueryRowContext(ctx, `SELECT occurred_date,direction,amount_minor,currency,account_id,to_account_id,category_id,subscription_id,period_key,voided_at
		FROM yice_ledger_entries WHERE item_id=?`, it.ID).
		Scan(&e.OccurredDate, &e.Direction, &e.AmountMinor, &e.Currency, &acc, &toAcc, &cat, &sub, &period, &voided)
	if errors.Is(err, sql.ErrNoRows) {
		return e, nil
	}
	if err != nil {
		return nil, err
	}
	e.AccountID = scanNull(acc)
	e.ToAccountID = scanNull(toAcc)
	e.CategoryID = scanNull(cat)
	e.SubscriptionID = scanNull(sub)
	e.PeriodKey = scanNull(period)
	e.VoidedAt = scanNull(voided)
	return e, nil
}

func saveLedgerSideTx(ctx context.Context, tx dbTX, id string, in *LedgerEntry) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO yice_ledger_entries(item_id,occurred_date,direction,amount_minor,currency,account_id,to_account_id,category_id,subscription_id,period_key,voided_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(item_id) DO UPDATE SET occurred_date=excluded.occurred_date, direction=excluded.direction, amount_minor=excluded.amount_minor,
		  currency=excluded.currency, account_id=excluded.account_id, to_account_id=excluded.to_account_id, category_id=excluded.category_id,
		  subscription_id=excluded.subscription_id, period_key=excluded.period_key, voided_at=excluded.voided_at`,
		id, in.OccurredDate, in.Direction, in.AmountMinor, in.Currency, in.AccountID, in.ToAccountID, in.CategoryID, in.SubscriptionID, in.PeriodKey, in.VoidedAt)
	return err
}

func (s *Store) CreateLedgerEntry(ctx context.Context, ownerID string, in *LedgerEntry) (*LedgerEntry, error) {
	var out *LedgerEntry
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		id, err := validateItemID(in.ID)
		if err != nil {
			return err
		}
		in.ID = id
		in.VoidedAt = nil
		if err := validateLedger(in); err != nil {
			return err
		}
		now := Now()
		if _, err := tx.ExecContext(ctx, `INSERT INTO yice_items(id,owner_id,type,title,body_md,created_at,updated_at,rev) VALUES(?,?,?,?,?,?,?,1)`,
			id, ownerID, TypeLedgerEntry, in.Title, in.BodyMD, now, now); err != nil {
			return err
		}
		if err := saveLedgerSideTx(ctx, tx, id, in); err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "unique") {
				return ErrOccurrenceSettled
			}
			return err
		}
		if err := saveTagsTx(ctx, tx, ownerID, id, in.TagIDs); err != nil {
			return err
		}
		if err := logChangeTx(ctx, tx, ownerID, "item", id, 1, "upsert"); err != nil {
			return err
		}
		if err := refreshItemProjectionTx(ctx, tx, ownerID, id); err != nil {
			return err
		}
		row, err := loadItemRow(ctx, tx, ownerID, id, true)
		if err != nil {
			return err
		}
		out, err = loadLedger(ctx, tx, row)
		return err
	})
	return out, err
}

func (s *Store) GetLedgerEntry(ctx context.Context, ownerID, id string) (*LedgerEntry, error) {
	row, err := loadItemRow(ctx, s.DB, ownerID, id, false)
	if err != nil {
		return nil, err
	}
	if row.Type != TypeLedgerEntry {
		return nil, ErrNotFound
	}
	return loadLedger(ctx, s.DB, row)
}

func (s *Store) UpdateLedgerEntry(ctx context.Context, ownerID, id string, baseRev int64, in *LedgerEntry) (*LedgerEntry, error) {
	var out *LedgerEntry
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		row, err := loadItemRow(ctx, tx, ownerID, id, false)
		if err != nil {
			return err
		}
		if row.Type != TypeLedgerEntry {
			return ErrNotFound
		}
		if baseRev <= 0 || row.Rev != baseRev {
			return ErrVersionConflict
		}
		existing, err := loadLedger(ctx, tx, row)
		if err != nil {
			return err
		}
		if existing.VoidedAt != nil {
			return fmt.Errorf("%w: voided entry cannot be edited", ErrConflict)
		}
		in.VoidedAt = nil
		if err := validateLedger(in); err != nil {
			return err
		}
		projectionChanged := existing.OccurredDate != in.OccurredDate
		newRev := row.Rev + 1
		now := Now()
		if _, err := tx.ExecContext(ctx, `UPDATE yice_items SET title=?,body_md=?,updated_at=?,rev=? WHERE owner_id=? AND id=?`,
			in.Title, in.BodyMD, now, newRev, ownerID, id); err != nil {
			return err
		}
		if err := saveLedgerSideTx(ctx, tx, id, in); err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "unique") {
				return ErrOccurrenceSettled
			}
			return err
		}
		if err := saveTagsTx(ctx, tx, ownerID, id, in.TagIDs); err != nil {
			return err
		}
		if err := logChangeTx(ctx, tx, ownerID, "item", id, newRev, "upsert"); err != nil {
			return err
		}
		if projectionChanged {
			if err := refreshItemProjectionTx(ctx, tx, ownerID, id); err != nil {
				return err
			}
		} else if _, err := bumpProjectionEpochTx(tx); err != nil {
			return err
		}
		row2, err := loadItemRow(ctx, tx, ownerID, id, true)
		if err != nil {
			return err
		}
		out, err = loadLedger(ctx, tx, row2)
		return err
	})
	return out, err
}

func (s *Store) VoidLedgerEntry(ctx context.Context, ownerID, id string, baseRev int64) (*LedgerEntry, error) {
	var out *LedgerEntry
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		row, err := loadItemRow(ctx, tx, ownerID, id, false)
		if err != nil {
			return err
		}
		if row.Type != TypeLedgerEntry {
			return ErrNotFound
		}
		existing, err := loadLedger(ctx, tx, row)
		if err != nil {
			return err
		}
		if existing.VoidedAt != nil {
			out = existing
			return nil
		}
		if baseRev > 0 && row.Rev != baseRev {
			return ErrVersionConflict
		}
		now := Now()
		newRev := row.Rev + 1
		if _, err := tx.ExecContext(ctx, `UPDATE yice_ledger_entries SET voided_at=? WHERE item_id=?`, now, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE yice_items SET updated_at=?, rev=? WHERE owner_id=? AND id=?`, now, newRev, ownerID, id); err != nil {
			return err
		}
		if err := logChangeTx(ctx, tx, ownerID, "item", id, newRev, "upsert"); err != nil {
			return err
		}
		if err := refreshItemProjectionTx(ctx, tx, ownerID, id); err != nil {
			return err
		}
		if err := refreshSubscriptionForLedgerTx(ctx, tx, ownerID, existing.SubscriptionID); err != nil {
			return err
		}
		row2, err := loadItemRow(ctx, tx, ownerID, id, true)
		if err != nil {
			return err
		}
		out, err = loadLedger(ctx, tx, row2)
		return err
	})
	return out, err
}

type LedgerFilter struct {
	From, To      string
	Direction     string
	AccountID     string
	CategoryID    string
	IncludeVoid   bool
	Limit, Offset int
}

func (s *Store) ListLedgerEntries(ctx context.Context, ownerID string, f LedgerFilter) ([]*LedgerEntry, int, error) {
	if f.Limit <= 0 {
		f.Limit = 100
	}
	if f.Limit > 500 {
		f.Limit = 500
	}
	where := `i.owner_id=? AND i.type='ledger_entry' AND i.deleted_at IS NULL`
	args := []any{ownerID}
	if !f.IncludeVoid {
		where += ` AND l.voided_at IS NULL`
	}
	if f.From != "" {
		where += ` AND l.occurred_date>=?`
		args = append(args, f.From)
	}
	if f.To != "" {
		where += ` AND l.occurred_date<=?`
		args = append(args, f.To)
	}
	if f.Direction != "" {
		where += ` AND l.direction=?`
		args = append(args, f.Direction)
	}
	if f.AccountID != "" {
		where += ` AND l.account_id=?`
		args = append(args, f.AccountID)
	}
	if f.CategoryID != "" {
		where += ` AND l.category_id=?`
		args = append(args, f.CategoryID)
	}
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM yice_items i JOIN yice_ledger_entries l ON l.item_id=i.id WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+prefixCols("i", itemCols)+` FROM yice_items i JOIN yice_ledger_entries l ON l.item_id=i.id WHERE `+where+` ORDER BY l.occurred_date DESC, i.created_at DESC, i.id DESC LIMIT ? OFFSET ?`,
		append(args, f.Limit, f.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	list, err := collectItemRows(rows)
	if err != nil {
		return nil, 0, err
	}
	h, err := loadHydration(ctx, s.DB, list)
	if err != nil {
		return nil, 0, err
	}
	out := make([]*LedgerEntry, 0, len(list))
	for _, r := range list {
		out = append(out, h.hydrateLedger(r))
	}
	return out, total, nil
}

// ============================================================
// Subscription
// ============================================================

func validateTerm(t *SubscriptionTerm) error {
	if err := validateDate(t.EffectiveFrom); err != nil {
		return invalidField("effective_from", "effective_from must be YYYY-MM-DD")
	}
	if t.AmountMinor < 0 {
		return invalidField("amount_minor", "amount_minor must be >= 0")
	}
	if t.AmountMinor > MaxAmountMinor {
		return invalidField("amount_minor", "amount_minor too large (max %d)", MaxAmountMinor)
	}
	t.Currency = strings.ToUpper(strings.TrimSpace(t.Currency))
	if t.Currency == "" {
		t.Currency = "CNY"
	}
	if len(t.Currency) != 3 {
		return invalidField("currency", "currency must be 3-letter ISO 4217")
	}
	t.Freq = strings.ToUpper(strings.TrimSpace(t.Freq))
	switch t.Freq {
	case "DAILY", "WEEKLY", "MONTHLY", "YEARLY":
	default:
		return fmt.Errorf("%w: freq must be DAILY|WEEKLY|MONTHLY|YEARLY", ErrUnsupportedRecurrence)
	}
	if t.Interval == 0 {
		t.Interval = 1
	}
	if t.Interval < 1 || t.Interval > 1000 {
		return fmt.Errorf("%w: interval out of range", ErrUnsupportedRecurrence)
	}
	if t.BillingDay != nil && (*t.BillingDay < 1 || *t.BillingDay > 31) {
		return invalidField("billing_day", "billing_day must be 1..31")
	}
	if t.MonthEndPolicy == "" {
		t.MonthEndPolicy = "clamp"
	}
	if t.MonthEndPolicy != "clamp" && t.MonthEndPolicy != "skip" {
		return invalidField("month_end_policy", "month_end_policy must be clamp or skip")
	}
	if t.TZ == "" {
		t.TZ = "Asia/Shanghai"
	}
	if err := validateTZ(t.TZ); err != nil {
		return withField(err, "tz")
	}
	return nil
}

func validateSubscription(ctx context.Context, tx dbTX, ownerID string, in *Subscription, requireTerm bool) error {
	if err := validateCommon(in.Title, in.BodyMD); err != nil {
		return err
	}
	if in.Status == "" {
		in.Status = "active"
	}
	switch in.Status {
	case "active", "paused", "ended":
	default:
		return invalidField("status", "status must be active|paused|ended")
	}
	if err := validateDate(in.StartDate); err != nil {
		return invalidField("start_date", "start_date must be YYYY-MM-DD")
	}
	if in.EndDate != nil && *in.EndDate != "" {
		if err := validateDate(*in.EndDate); err != nil {
			return withField(err, "end_date")
		}
		if *in.EndDate < in.StartDate {
			return invalidField("end_date", "end_date before start_date")
		}
	} else {
		in.EndDate = nil
	}
	if in.TZ == "" {
		in.TZ = "Asia/Shanghai"
	}
	if err := validateTZ(in.TZ); err != nil {
		return withField(err, "tz")
	}
	seen := map[string]bool{}
	for i := range in.Terms {
		if err := validateTerm(&in.Terms[i]); err != nil {
			return prefixField(err, fmt.Sprintf("terms[%d].", i))
		}
		if in.Terms[i].TZ == "Asia/Shanghai" && in.TZ != "Asia/Shanghai" {
			in.Terms[i].TZ = in.TZ
		}
		if in.Terms[i].ID == "" {
			in.Terms[i].ID = auth.NewUUIDv7()
		}
		if seen[in.Terms[i].EffectiveFrom] {
			return invalidField("terms", "duplicate effective_from")
		}
		seen[in.Terms[i].EffectiveFrom] = true
	}
	if requireTerm && len(in.Terms) == 0 {
		return invalidField("terms", "initial subscription term is required")
	}
	_ = ctx
	_ = ownerID
	return nil
}

func loadTerms(ctx context.Context, q dbTX, subID string) ([]SubscriptionTerm, error) {
	rows, err := q.QueryContext(ctx, `SELECT id,subscription_id,effective_from,amount_minor,currency,freq,interval,billing_day,month_end_policy,tz,rev
		FROM yice_subscription_terms WHERE subscription_id=? ORDER BY effective_from ASC, id ASC`, subID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SubscriptionTerm{}
	for rows.Next() {
		var t SubscriptionTerm
		var billing sql.NullInt64
		if err := rows.Scan(&t.ID, &t.SubscriptionID, &t.EffectiveFrom, &t.AmountMinor, &t.Currency, &t.Freq, &t.Interval, &billing, &t.MonthEndPolicy, &t.TZ, &t.Rev); err != nil {
			return nil, err
		}
		if billing.Valid {
			n := int(billing.Int64)
			t.BillingDay = &n
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func currentTerm(terms []SubscriptionTerm, date string) *SubscriptionTerm {
	if len(terms) == 0 {
		return nil
	}
	var chosen *SubscriptionTerm
	for i := range terms {
		if terms[i].EffectiveFrom <= date {
			chosen = &terms[i]
		}
	}
	if chosen == nil {
		chosen = &terms[0]
	}
	cp := *chosen
	return &cp
}

func loadSubscription(ctx context.Context, q dbTX, it *itemRow) (*Subscription, error) {
	tags, err := loadTagIDs(ctx, q, it.ID)
	if err != nil {
		return nil, err
	}
	sub := &Subscription{ItemCommon: it.common(tags)}
	var endDate, acc, cat sql.NullString
	err = q.QueryRowContext(ctx, `SELECT status,start_date,end_date,tz,account_id,category_id FROM yice_subscriptions WHERE item_id=?`, it.ID).
		Scan(&sub.Status, &sub.StartDate, &endDate, &sub.TZ, &acc, &cat)
	if errors.Is(err, sql.ErrNoRows) {
		return sub, nil
	}
	if err != nil {
		return nil, err
	}
	sub.EndDate = scanNull(endDate)
	sub.AccountID = scanNull(acc)
	sub.CategoryID = scanNull(cat)
	terms, err := loadTerms(ctx, q, it.ID)
	if err != nil {
		return nil, err
	}
	sub.Terms = terms
	sub.CurrentTerm = currentTerm(terms, time.Now().UTC().Format("2006-01-02"))
	return sub, nil
}

func saveSubscriptionSideTx(ctx context.Context, tx dbTX, id string, in *Subscription) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO yice_subscriptions(item_id,status,start_date,end_date,tz,account_id,category_id)
		VALUES(?,?,?,?,?,?,?)
		ON CONFLICT(item_id) DO UPDATE SET status=excluded.status, start_date=excluded.start_date, end_date=excluded.end_date,
		  tz=excluded.tz, account_id=excluded.account_id, category_id=excluded.category_id`,
		id, in.Status, in.StartDate, in.EndDate, in.TZ, in.AccountID, in.CategoryID)
	return err
}

func insertTermsTx(ctx context.Context, tx dbTX, subID string, terms []SubscriptionTerm) error {
	for i := range terms {
		t := &terms[i]
		if _, err := tx.ExecContext(ctx, `INSERT INTO yice_subscription_terms(id,subscription_id,effective_from,amount_minor,currency,freq,interval,billing_day,month_end_policy,tz,rev)
			VALUES(?,?,?,?,?,?,?,?,?,?,1)`,
			t.ID, subID, t.EffectiveFrom, t.AmountMinor, t.Currency, t.Freq, t.Interval, t.BillingDay, t.MonthEndPolicy, t.TZ); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) CreateSubscription(ctx context.Context, ownerID string, in *Subscription) (*Subscription, error) {
	var out *Subscription
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		id, err := validateItemID(in.ID)
		if err != nil {
			return err
		}
		in.ID = id
		if err := validateSubscription(ctx, tx, ownerID, in, true); err != nil {
			return err
		}
		now := Now()
		if _, err := tx.ExecContext(ctx, `INSERT INTO yice_items(id,owner_id,type,title,body_md,created_at,updated_at,rev) VALUES(?,?,?,?,?,?,?,1)`,
			id, ownerID, TypeSubscription, in.Title, in.BodyMD, now, now); err != nil {
			return err
		}
		if err := saveSubscriptionSideTx(ctx, tx, id, in); err != nil {
			return err
		}
		if err := insertTermsTx(ctx, tx, id, in.Terms); err != nil {
			return err
		}
		if err := saveTagsTx(ctx, tx, ownerID, id, in.TagIDs); err != nil {
			return err
		}
		if err := logChangeTx(ctx, tx, ownerID, "item", id, 1, "upsert"); err != nil {
			return err
		}
		if err := refreshItemProjectionTx(ctx, tx, ownerID, id); err != nil {
			return err
		}
		row, err := loadItemRow(ctx, tx, ownerID, id, true)
		if err != nil {
			return err
		}
		out, err = loadSubscription(ctx, tx, row)
		return err
	})
	return out, err
}

func (s *Store) GetSubscription(ctx context.Context, ownerID, id string) (*Subscription, error) {
	row, err := loadItemRow(ctx, s.DB, ownerID, id, false)
	if err != nil {
		return nil, err
	}
	if row.Type != TypeSubscription {
		return nil, ErrNotFound
	}
	return loadSubscription(ctx, s.DB, row)
}

func (s *Store) UpdateSubscription(ctx context.Context, ownerID, id string, baseRev int64, in *Subscription) (*Subscription, error) {
	var out *Subscription
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		row, err := loadItemRow(ctx, tx, ownerID, id, false)
		if err != nil {
			return err
		}
		if row.Type != TypeSubscription {
			return ErrNotFound
		}
		if baseRev <= 0 || row.Rev != baseRev {
			return ErrVersionConflict
		}
		existing, err := loadSubscription(ctx, tx, row)
		if err != nil {
			return err
		}
		if len(in.Terms) > 0 {
			return invalidField("terms", "terms are versioned; use POST /subscriptions/{id}/terms")
		}
		in.Terms = nil
		if err := validateSubscription(ctx, tx, ownerID, in, false); err != nil {
			return err
		}
		projectionChanged := existing.Status != in.Status || existing.StartDate != in.StartDate ||
			existing.TZ != in.TZ || !stringPtrEqual(existing.EndDate, in.EndDate)
		newRev := row.Rev + 1
		now := Now()
		if _, err := tx.ExecContext(ctx, `UPDATE yice_items SET title=?,body_md=?,updated_at=?,rev=? WHERE owner_id=? AND id=?`,
			in.Title, in.BodyMD, now, newRev, ownerID, id); err != nil {
			return err
		}
		if err := saveSubscriptionSideTx(ctx, tx, id, in); err != nil {
			return err
		}
		if err := saveTagsTx(ctx, tx, ownerID, id, in.TagIDs); err != nil {
			return err
		}
		if err := logChangeTx(ctx, tx, ownerID, "item", id, newRev, "upsert"); err != nil {
			return err
		}
		if err := cancelJobsForItemTx(ctx, tx, id, "item_updated"); err != nil {
			return err
		}
		if projectionChanged {
			if err := refreshItemProjectionTx(ctx, tx, ownerID, id); err != nil {
				return err
			}
		} else if _, err := bumpProjectionEpochTx(tx); err != nil {
			return err
		}
		row2, err := loadItemRow(ctx, tx, ownerID, id, true)
		if err != nil {
			return err
		}
		out, err = loadSubscription(ctx, tx, row2)
		return err
	})
	return out, err
}

func (s *Store) AddSubscriptionTerm(ctx context.Context, ownerID, subID string, in *SubscriptionTerm) (*Subscription, error) {
	var out *Subscription
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		row, err := loadItemRow(ctx, tx, ownerID, subID, false)
		if err != nil {
			return err
		}
		if row.Type != TypeSubscription {
			return ErrNotFound
		}
		if in.EffectiveFrom == "" {
			in.EffectiveFrom = time.Now().UTC().Format("2006-01-02")
		}
		if in.ID == "" {
			in.ID = auth.NewUUIDv7()
		} else if !auth.IsUUIDv7(in.ID) {
			return invalidField("id", "id must be UUIDv7")
		}
		if err := validateTerm(in); err != nil {
			return err
		}
		newRev := row.Rev + 1
		now := Now()
		if _, err := tx.ExecContext(ctx, `INSERT INTO yice_subscription_terms(id,subscription_id,effective_from,amount_minor,currency,freq,interval,billing_day,month_end_policy,tz,rev)
			VALUES(?,?,?,?,?,?,?,?,?,?,1)`,
			in.ID, subID, in.EffectiveFrom, in.AmountMinor, in.Currency, in.Freq, in.Interval, in.BillingDay, in.MonthEndPolicy, in.TZ); err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "unique") {
				return fmt.Errorf("%w: term for effective_from already exists", ErrConflict)
			}
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE yice_items SET updated_at=?, rev=? WHERE owner_id=? AND id=?`, now, newRev, ownerID, subID); err != nil {
			return err
		}
		if err := logChangeTx(ctx, tx, ownerID, "item", subID, newRev, "upsert"); err != nil {
			return err
		}
		if err := cancelJobsForItemTx(ctx, tx, subID, "terms_changed"); err != nil {
			return err
		}
		if err := refreshItemProjectionTx(ctx, tx, ownerID, subID); err != nil {
			return err
		}
		row2, err := loadItemRow(ctx, tx, ownerID, subID, true)
		if err != nil {
			return err
		}
		out, err = loadSubscription(ctx, tx, row2)
		return err
	})
	return out, err
}

func (s *Store) ListSubscriptions(ctx context.Context, ownerID, status string, limit, offset int) ([]*Subscription, int, error) {
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	where := `i.owner_id=? AND i.type='subscription' AND i.deleted_at IS NULL`
	args := []any{ownerID}
	if status != "" {
		where += ` AND s.status=?`
		args = append(args, status)
	}
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM yice_items i JOIN yice_subscriptions s ON s.item_id=i.id WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+prefixCols("i", itemCols)+` FROM yice_items i JOIN yice_subscriptions s ON s.item_id=i.id WHERE `+where+` ORDER BY s.start_date ASC, i.id ASC LIMIT ? OFFSET ?`,
		append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	list, err := collectItemRows(rows)
	if err != nil {
		return nil, 0, err
	}
	h, err := loadHydration(ctx, s.DB, list)
	if err != nil {
		return nil, 0, err
	}
	out := make([]*Subscription, 0, len(list))
	for _, r := range list {
		out = append(out, h.hydrateSubscription(r))
	}
	return out, total, nil
}

func effectiveTerm(terms []SubscriptionTerm, date string) *SubscriptionTerm {
	return currentTerm(terms, date)
}

// SettleSubscription creates a linked ledger entry for period_key. The unique
// partial index guarantees one non-voided settlement per period.
func (s *Store) SettleSubscription(ctx context.Context, ownerID, subID, periodKey, occurredDate, note string, accountID, categoryID *string) (*LedgerEntry, error) {
	if err := validateDate(periodKey); err != nil {
		return nil, invalidField("period_key", "period_key must be YYYY-MM-DD")
	}
	if occurredDate == "" {
		occurredDate = periodKey
	}
	var out *LedgerEntry
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		row, err := loadItemRow(ctx, tx, ownerID, subID, false)
		if err != nil {
			return err
		}
		if row.Type != TypeSubscription {
			return ErrNotFound
		}
		sub, err := loadSubscription(ctx, tx, row)
		if err != nil {
			return err
		}
		term := effectiveTerm(sub.Terms, periodKey)
		if term == nil {
			return invalidField("period_key", "no term effective at %s", periodKey)
		}
		var existing string
		err = tx.QueryRowContext(ctx, `SELECT item_id FROM yice_ledger_entries WHERE subscription_id=? AND period_key=? AND voided_at IS NULL`, subID, periodKey).Scan(&existing)
		if err == nil {
			return ErrOccurrenceSettled
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if accountID == nil {
			accountID = sub.AccountID
		}
		if categoryID == nil {
			categoryID = sub.CategoryID
		}
		title := sub.Title
		if title == "" {
			title = "订阅"
		}
		body := note
		id := auth.NewUUIDv7()
		now := Now()
		entry := &LedgerEntry{
			ItemCommon:   ItemCommon{ID: id, OwnerID: ownerID, Type: TypeLedgerEntry, Title: title, BodyMD: body, TagIDs: []string{}, CreatedAt: now, UpdatedAt: now, Rev: 1},
			OccurredDate: occurredDate, Direction: "expense", AmountMinor: term.AmountMinor, Currency: term.Currency,
			AccountID: accountID, CategoryID: categoryID, SubscriptionID: &subID, PeriodKey: &periodKey,
		}
		if err := validateLedger(entry); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO yice_items(id,owner_id,type,title,body_md,created_at,updated_at,rev) VALUES(?,?,?,?,?,?,?,1)`,
			id, ownerID, TypeLedgerEntry, entry.Title, entry.BodyMD, now, now); err != nil {
			return err
		}
		if err := saveLedgerSideTx(ctx, tx, id, entry); err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "unique") {
				return ErrOccurrenceSettled
			}
			return err
		}
		if err := logChangeTx(ctx, tx, ownerID, "item", id, 1, "upsert"); err != nil {
			return err
		}
		if err := refreshItemProjectionTx(ctx, tx, ownerID, id); err != nil {
			return err
		}
		if err := refreshItemProjectionTx(ctx, tx, ownerID, subID); err != nil {
			return err
		}
		if err := cancelJobsForItemOccurrenceTx(ctx, tx, subID, periodKey, "settled"); err != nil {
			return err
		}
		lrow, err := loadItemRow(ctx, tx, ownerID, id, true)
		if err != nil {
			return err
		}
		out, err = loadLedger(ctx, tx, lrow)
		return err
	})
	return out, err
}

func (s *Store) RefreshSubscriptionTimer(ctx context.Context, ownerID string) error {
	return nil
}

// refreshSubscriptionForLedgerTx refreshes a subscription's occurrence state
// after a settlement is voided or restored.
func refreshSubscriptionForLedgerTx(ctx context.Context, tx *sql.Tx, ownerID string, subID *string) error {
	if subID == nil || *subID == "" {
		return nil
	}
	return refreshItemProjectionTx(ctx, tx, ownerID, *subID)
}

// GetItemCommon returns the common row (including tombstones) for any item type.
func (s *Store) GetItemCommon(ctx context.Context, ownerID, id string) (*ItemCommon, error) {
	row, err := loadItemRow(ctx, s.DB, ownerID, id, true)
	if err != nil {
		return nil, err
	}
	tags, err := loadTagIDs(ctx, s.DB, id)
	if err != nil {
		return nil, err
	}
	c := row.common(tags)
	return &c, nil
}

// DeleteItem soft-deletes an item of any non-ledger type, preserving tombstones.
func (s *Store) DeleteItem(ctx context.Context, ownerID, id, expectedType string, baseRev int64) (*ItemCommon, error) {
	var out *ItemCommon
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		row, err := loadItemRow(ctx, tx, ownerID, id, true)
		if err != nil {
			return err
		}
		if row.Type != expectedType {
			return ErrNotFound
		}
		if row.DeletedAt != nil {
			tags, err := loadTagIDs(ctx, tx, id)
			if err != nil {
				return err
			}
			c := row.common(tags)
			out = &c
			return nil
		}
		if baseRev <= 0 || row.Rev != baseRev {
			return ErrVersionConflict
		}
		now := Now()
		newRev := row.Rev + 1
		if _, err := tx.ExecContext(ctx, `UPDATE yice_items SET deleted_at=?, updated_at=?, rev=? WHERE owner_id=? AND id=?`, now, now, newRev, ownerID, id); err != nil {
			return err
		}
		if err := logChangeTx(ctx, tx, ownerID, "item", id, newRev, "delete"); err != nil {
			return err
		}
		if err := cancelJobsForItemTx(ctx, tx, id, "item_deleted"); err != nil {
			return err
		}
		if err := refreshItemProjectionTx(ctx, tx, ownerID, id); err != nil {
			return err
		}
		tags, err := loadTagIDs(ctx, tx, id)
		if err != nil {
			return err
		}
		row2, err := loadItemRow(ctx, tx, ownerID, id, true)
		if err != nil {
			return err
		}
		c := row2.common(tags)
		out = &c
		return nil
	})
	return out, err
}

// RestoreItem clears deleted_at or ledger voided_at (single-step undo).
func (s *Store) RestoreItem(ctx context.Context, ownerID, id string) (*ItemCommon, error) {
	var out *ItemCommon
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		row, err := loadItemRow(ctx, tx, ownerID, id, true)
		if err != nil {
			return err
		}
		now := Now()
		newRev := row.Rev + 1
		var subID *string
		if row.Type == TypeLedgerEntry {
			existing, err := loadLedger(ctx, tx, row)
			if err != nil {
				return err
			}
			subID = existing.SubscriptionID
			if _, err := tx.ExecContext(ctx, `UPDATE yice_ledger_entries SET voided_at=NULL WHERE item_id=?`, id); err != nil {
				if isUniqueConstraintErr(err) {
					return fmt.Errorf("%w: another active settlement exists for this subscription period", ErrOccurrenceSettled)
				}
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE yice_items SET deleted_at=NULL, updated_at=?, rev=? WHERE owner_id=? AND id=?`, now, newRev, ownerID, id); err != nil {
			return err
		}
		if err := logChangeTx(ctx, tx, ownerID, "item", id, newRev, "upsert"); err != nil {
			return err
		}
		if err := refreshItemProjectionTx(ctx, tx, ownerID, id); err != nil {
			return err
		}
		if row.Type == TypeLedgerEntry {
			if err := refreshSubscriptionForLedgerTx(ctx, tx, ownerID, subID); err != nil {
				return err
			}
		}
		tags, err := loadTagIDs(ctx, tx, id)
		if err != nil {
			return err
		}
		row2, err := loadItemRow(ctx, tx, ownerID, id, true)
		if err != nil {
			return err
		}
		c := row2.common(tags)
		out = &c
		return nil
	})
	return out, err
}

// ============================================================
// Todo per-occurrence completion and event/subscription exceptions
// ============================================================

func (s *Store) CompleteTodo(ctx context.Context, ownerID, id, occurrenceKey string) (*Todo, error) {
	var out *Todo
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		row, err := loadItemRow(ctx, tx, ownerID, id, false)
		if err != nil {
			return err
		}
		if row.Type != TypeTodo {
			return ErrNotFound
		}
		todo, err := loadTodo(ctx, tx, row)
		if err != nil {
			return err
		}
		nowMs := NowMs()
		nowS := formatMillis(nowMs)
		if todo.Recurrence == nil {
			if baseKey, ok := todoBaseOccurrenceKey(todo); ok && occurrenceKey != "" && occurrenceKey != baseKey {
				return invalidField("occurrence_key", "unknown occurrence_key")
			}
			if _, err := tx.ExecContext(ctx, `UPDATE yice_todos SET status='done', completed_at=? WHERE item_id=?`, nowMs, id); err != nil {
				return err
			}
			newRev := row.Rev + 1
			if _, err := tx.ExecContext(ctx, `UPDATE yice_items SET updated_at=?, rev=? WHERE owner_id=? AND id=?`, nowS, newRev, ownerID, id); err != nil {
				return err
			}
			if err := logChangeTx(ctx, tx, ownerID, "item", id, newRev, "upsert"); err != nil {
				return err
			}
			if key, ok := todoBaseOccurrenceKey(todo); ok {
				if err := cancelJobsForItemOccurrenceTx(ctx, tx, id, key, "todo_completed"); err != nil {
					return err
				}
			}
		} else {
			if occurrenceKey == "" {
				return invalidField("occurrence_key", "occurrence_key is required for recurring todo")
			}
			var oldRev int
			var oldCompleted sql.NullInt64
			err := tx.QueryRowContext(ctx, `SELECT rev,completed_at FROM yice_todo_completions WHERE item_id=? AND occurrence_key=?`, id, occurrenceKey).Scan(&oldRev, &oldCompleted)
			if err == nil && oldCompleted.Valid {
				// already completed, idempotent
			} else {
				rev := 1
				if err == nil {
					rev = oldRev + 1
				}
				if _, err := tx.ExecContext(ctx, `INSERT INTO yice_todo_completions(item_id,occurrence_key,completed_at,rev) VALUES(?,?,?,?)
					ON CONFLICT(item_id,occurrence_key) DO UPDATE SET completed_at=excluded.completed_at, rev=excluded.rev`,
					id, occurrenceKey, nowMs, rev); err != nil {
					return err
				}
				if err := logChangeTx(ctx, tx, ownerID, "todo_completion", id+":"+occurrenceKey, int64(rev), "upsert"); err != nil {
					return err
				}
				if err := cancelJobsForItemOccurrenceTx(ctx, tx, id, occurrenceKey, "todo_completed"); err != nil {
					return err
				}
			}
		}
		if err := refreshItemProjectionTx(ctx, tx, ownerID, id); err != nil {
			return err
		}
		row2, err := loadItemRow(ctx, tx, ownerID, id, true)
		if err != nil {
			return err
		}
		out, err = loadTodo(ctx, tx, row2)
		return err
	})
	return out, err
}

func todoBaseOccurrenceKey(t *Todo) (string, bool) {
	if t.DueDate != nil && *t.DueDate != "" {
		return *t.DueDate + ":" + t.ID, true
	}
	if t.DueAt != nil && *t.DueAt != "" {
		ms, err := parseMillis(*t.DueAt)
		if err != nil {
			return "", false
		}
		loc := loadLocation(t.DueTZ)
		return time.UnixMilli(ms).In(loc).Format("2006-01-02T15:04:05") + ":" + t.ID, true
	}
	return "single:" + t.ID, true
}

func (s *Store) UncompleteTodo(ctx context.Context, ownerID, id, occurrenceKey string) (*Todo, error) {
	var out *Todo
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		row, err := loadItemRow(ctx, tx, ownerID, id, false)
		if err != nil {
			return err
		}
		if row.Type != TypeTodo {
			return ErrNotFound
		}
		todo, err := loadTodo(ctx, tx, row)
		if err != nil {
			return err
		}
		now := Now()
		if todo.Recurrence == nil {
			if _, err := tx.ExecContext(ctx, `UPDATE yice_todos SET status='open', completed_at=NULL WHERE item_id=?`, id); err != nil {
				return err
			}
			newRev := row.Rev + 1
			if _, err := tx.ExecContext(ctx, `UPDATE yice_items SET updated_at=?, rev=? WHERE owner_id=? AND id=?`, now, newRev, ownerID, id); err != nil {
				return err
			}
			if err := logChangeTx(ctx, tx, ownerID, "item", id, newRev, "upsert"); err != nil {
				return err
			}
		} else {
			if occurrenceKey == "" {
				return invalidField("occurrence_key", "occurrence_key is required")
			}
			var oldRev int
			err := tx.QueryRowContext(ctx, `SELECT rev FROM yice_todo_completions WHERE item_id=? AND occurrence_key=?`, id, occurrenceKey).Scan(&oldRev)
			if errors.Is(err, sql.ErrNoRows) {
				// already incomplete
			} else if err != nil {
				return err
			} else {
				if _, err := tx.ExecContext(ctx, `DELETE FROM yice_todo_completions WHERE item_id=? AND occurrence_key=?`, id, occurrenceKey); err != nil {
					return err
				}
				if err := logChangeTx(ctx, tx, ownerID, "todo_completion", id+":"+occurrenceKey, int64(oldRev+1), "delete"); err != nil {
					return err
				}
			}
		}
		if err := refreshItemProjectionTx(ctx, tx, ownerID, id); err != nil {
			return err
		}
		row2, err := loadItemRow(ctx, tx, ownerID, id, true)
		if err != nil {
			return err
		}
		out, err = loadTodo(ctx, tx, row2)
		return err
	})
	return out, err
}

func upsertExceptionTx(ctx context.Context, tx *sql.Tx, ownerID, itemID, occurrenceKey, action string, oStarts, oEnds, oStartDate, oEndDate *string) (int64, error) {
	var oldRev int
	var existingAction string
	err := tx.QueryRowContext(ctx, `SELECT rev,action FROM yice_recurrence_exceptions WHERE item_id=? AND occurrence_key=?`, itemID, occurrenceKey).Scan(&oldRev, &existingAction)
	rev := 1
	if err == nil {
		rev = oldRev + 1
	} else if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	var startsMs, endsMs *int64
	var err2 error
	if oStarts != nil {
		startsMs, err2 = parseMillisPtr(oStarts)
		if err2 != nil {
			return 0, err2
		}
	}
	if oEnds != nil {
		endsMs, err2 = parseMillisPtr(oEnds)
		if err2 != nil {
			return 0, err2
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO yice_recurrence_exceptions(item_id,occurrence_key,action,override_starts_at,override_ends_at,override_start_date,override_end_date,rev)
		VALUES(?,?,?,?,?,?,?,?)
		ON CONFLICT(item_id,occurrence_key) DO UPDATE SET action=excluded.action, override_starts_at=excluded.override_starts_at,
		  override_ends_at=excluded.override_ends_at, override_start_date=excluded.override_start_date, override_end_date=excluded.override_end_date, rev=excluded.rev`,
		itemID, occurrenceKey, action, startsMs, endsMs, oStartDate, oEndDate, rev); err != nil {
		return 0, err
	}
	if err := logChangeTx(ctx, tx, ownerID, "recurrence_exception", itemID+":"+occurrenceKey, int64(rev), "upsert"); err != nil {
		return 0, err
	}
	return int64(rev), nil
}

func (s *Store) SkipOccurrence(ctx context.Context, ownerID, itemID, expectedType, occurrenceKey string) (*ItemCommon, error) {
	if !strings.HasSuffix(occurrenceKey, ":"+itemID) {
		return nil, invalidField("occurrence_key", "occurrence_key does not belong to item")
	}
	var out *ItemCommon
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		row, err := loadItemRow(ctx, tx, ownerID, itemID, false)
		if err != nil {
			return err
		}
		if row.Type != expectedType {
			return ErrNotFound
		}
		if _, err := upsertExceptionTx(ctx, tx, ownerID, itemID, occurrenceKey, "skip", nil, nil, nil, nil); err != nil {
			return err
		}
		if err := cancelJobsForItemOccurrenceTx(ctx, tx, itemID, occurrenceKey, "occurrence_skipped"); err != nil {
			return err
		}
		if err := refreshItemProjectionTx(ctx, tx, ownerID, itemID); err != nil {
			return err
		}
		tags, err := loadTagIDs(ctx, tx, itemID)
		if err != nil {
			return err
		}
		row2, err := loadItemRow(ctx, tx, ownerID, itemID, true)
		if err != nil {
			return err
		}
		c := row2.common(tags)
		out = &c
		return nil
	})
	return out, err
}

func (s *Store) OverrideEventOccurrence(ctx context.Context, ownerID, itemID, occurrenceKey string, startsAt, endsAt, startDate, endDate *string) (*Event, error) {
	if !strings.HasSuffix(occurrenceKey, ":"+itemID) {
		return nil, invalidField("occurrence_key", "occurrence_key does not belong to item")
	}
	var out *Event
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		row, err := loadItemRow(ctx, tx, ownerID, itemID, false)
		if err != nil {
			return err
		}
		if row.Type != TypeEvent {
			return ErrNotFound
		}
		ev, err := loadEvent(ctx, tx, row)
		if err != nil {
			return err
		}
		if ev.AllDay {
			if startDate == nil || endDate == nil {
				return invalidField("start_date", "all-day override requires start_date and end_date")
			}
			if err := validateDate(*startDate); err != nil {
				return withField(err, "start_date")
			}
			if err := validateDate(*endDate); err != nil {
				return withField(err, "end_date")
			}
			if *endDate <= *startDate {
				return invalidField("end_date", "override end_date must be after start_date")
			}
			startsAt, endsAt = nil, nil
		} else {
			if startsAt == nil || endsAt == nil {
				return invalidField("starts_at", "timed override requires starts_at and ends_at")
			}
			sm, err := parseMillis(*startsAt)
			if err != nil {
				return withField(err, "starts_at")
			}
			em, err := parseMillis(*endsAt)
			if err != nil {
				return withField(err, "ends_at")
			}
			if em <= sm {
				return invalidField("ends_at", "override ends_at must be after starts_at")
			}
			startDate, endDate = nil, nil
		}
		if _, err := upsertExceptionTx(ctx, tx, ownerID, itemID, occurrenceKey, "override", startsAt, endsAt, startDate, endDate); err != nil {
			return err
		}
		if err := cancelJobsForItemOccurrenceTx(ctx, tx, itemID, occurrenceKey, "occurrence_overridden"); err != nil {
			return err
		}
		if err := refreshItemProjectionTx(ctx, tx, ownerID, itemID); err != nil {
			return err
		}
		row2, err := loadItemRow(ctx, tx, ownerID, itemID, true)
		if err != nil {
			return err
		}
		out, err = loadEvent(ctx, tx, row2)
		return err
	})
	return out, err
}

func (s *Store) DeleteOccurrenceException(ctx context.Context, ownerID, itemID, expectedType, occurrenceKey string) (*ItemCommon, error) {
	var out *ItemCommon
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		row, err := loadItemRow(ctx, tx, ownerID, itemID, false)
		if err != nil {
			return err
		}
		if row.Type != expectedType {
			return ErrNotFound
		}
		var oldRev int
		err = tx.QueryRowContext(ctx, `SELECT rev FROM yice_recurrence_exceptions WHERE item_id=? AND occurrence_key=?`, itemID, occurrenceKey).Scan(&oldRev)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM yice_recurrence_exceptions WHERE item_id=? AND occurrence_key=?`, itemID, occurrenceKey); err != nil {
			return err
		}
		if err := logChangeTx(ctx, tx, ownerID, "recurrence_exception", itemID+":"+occurrenceKey, int64(oldRev+1), "delete"); err != nil {
			return err
		}
		if err := refreshItemProjectionTx(ctx, tx, ownerID, itemID); err != nil {
			return err
		}
		tags, err := loadTagIDs(ctx, tx, itemID)
		if err != nil {
			return err
		}
		row2, err := loadItemRow(ctx, tx, ownerID, itemID, true)
		if err != nil {
			return err
		}
		c := row2.common(tags)
		out = &c
		return nil
	})
	return out, err
}

var _ = fmt.Sprintf
var _ = time.Now
