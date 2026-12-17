package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"yice/internal/auth"
)

const (
	KindItem                = "item"
	KindList                = "list"
	KindAccount             = "account"
	KindCategory            = "category"
	KindTag                 = "tag"
	KindReminder            = "reminder"
	KindRecurrenceException = "recurrence_exception"
	KindTodoCompletion      = "todo_completion"
	KindAttachment          = "attachment"
)

type SyncChange struct {
	Seq       int64  `json:"seq"`
	Kind      string `json:"kind"`
	ID        string `json:"id"`
	Rev       int64  `json:"rev"`
	Op        string `json:"op"`
	ChangedAt string `json:"changed_at"`
	Data      any    `json:"data,omitempty"`
}

func splitEntityID(entityID string) (itemID, occKey string) {
	if len(entityID) > 37 && entityID[36] == ':' {
		return entityID[:36], entityID[37:]
	}
	if i := strings.IndexByte(entityID, ':'); i > 0 {
		return entityID[:i], entityID[i+1:]
	}
	return entityID, ""
}

func loadEntityForSync(ctx context.Context, q dbTX, ownerID, kind, id string) (any, int64, bool, error) {
	switch kind {
	case KindItem:
		row, err := loadItemRow(ctx, q, ownerID, id, true)
		if err != nil {
			return nil, 0, false, err
		}
		var data any
		switch row.Type {
		case TypeTodo:
			data, err = loadTodo(ctx, q, row)
		case TypeMemo:
			data, err = loadMemo(ctx, q, row)
		case TypeDiary:
			data, err = loadDiary(ctx, q, row)
		case TypeEvent:
			data, err = loadEvent(ctx, q, row)
		case TypeLedgerEntry:
			data, err = loadLedger(ctx, q, row)
		case TypeSubscription:
			data, err = loadSubscription(ctx, q, row)
		}
		if err != nil {
			return nil, 0, false, err
		}
		return data, row.Rev, row.DeletedAt != nil, nil
	case KindList:
		var l List
		var arch sql.NullString
		err := q.QueryRowContext(ctx, `SELECT id,owner_id,name,position,archived_at,rev FROM yice_lists WHERE owner_id=? AND id=?`, ownerID, id).
			Scan(&l.ID, &l.OwnerID, &l.Name, &l.Position, &arch, &l.Rev)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, 0, false, ErrNotFound
			}
			return nil, 0, false, err
		}
		l.ArchivedAt = scanNull(arch)
		return &l, l.Rev, false, nil
	case KindAccount:
		var a Account
		var arch sql.NullString
		err := q.QueryRowContext(ctx, `SELECT id,owner_id,name,kind,currency,opening_balance_minor,archived_at,rev FROM yice_accounts WHERE owner_id=? AND id=?`, ownerID, id).
			Scan(&a.ID, &a.OwnerID, &a.Name, &a.Kind, &a.Currency, &a.OpeningBalanceMinor, &arch, &a.Rev)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, 0, false, ErrNotFound
			}
			return nil, 0, false, err
		}
		a.ArchivedAt = scanNull(arch)
		return &a, a.Rev, false, nil
	case KindCategory:
		var c Category
		var parent, arch sql.NullString
		err := q.QueryRowContext(ctx, `SELECT id,owner_id,name,direction,parent_id,archived_at,rev FROM yice_categories WHERE owner_id=? AND id=?`, ownerID, id).
			Scan(&c.ID, &c.OwnerID, &c.Name, &c.Direction, &parent, &arch, &c.Rev)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, 0, false, ErrNotFound
			}
			return nil, 0, false, err
		}
		c.ParentID = scanNull(parent)
		c.ArchivedAt = scanNull(arch)
		return &c, c.Rev, false, nil
	case KindTag:
		var t Tag
		var arch sql.NullString
		err := q.QueryRowContext(ctx, `SELECT id,owner_id,name,archived_at,rev FROM yice_tags WHERE owner_id=? AND id=?`, ownerID, id).
			Scan(&t.ID, &t.OwnerID, &t.Name, &arch, &t.Rev)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, 0, false, ErrNotFound
			}
			return nil, 0, false, err
		}
		t.ArchivedAt = scanNull(arch)
		return &t, t.Rev, false, nil
	case KindReminder:
		r, err := scanReminder(q.QueryRowContext(ctx, `SELECT `+reminderCols+` FROM yice_reminders WHERE owner_id=? AND id=?`, ownerID, id))
		if err != nil {
			return nil, 0, false, err
		}
		return r, r.Rev, r.DeletedAt != nil, nil
	case KindRecurrenceException:
		itemID, occKey := splitEntityID(id)
		var ex struct {
			ItemID         string  `json:"item_id"`
			OccurrenceKey  string  `json:"occurrence_key"`
			Action         string  `json:"action"`
			OverrideStarts *string `json:"override_starts_at,omitempty"`
			OverrideEnds   *string `json:"override_ends_at,omitempty"`
			OverrideStartD *string `json:"override_start_date,omitempty"`
			OverrideEndD   *string `json:"override_end_date,omitempty"`
			Rev            int64   `json:"rev"`
		}
		var os, oe sql.NullInt64
		var osd, oed sql.NullString
		err := q.QueryRowContext(ctx, `SELECT action,override_starts_at,override_ends_at,override_start_date,override_end_date,rev
			FROM yice_recurrence_exceptions WHERE item_id=? AND occurrence_key=?`, itemID, occKey).
			Scan(&ex.Action, &os, &oe, &osd, &oed, &ex.Rev)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, 0, false, ErrNotFound
			}
			return nil, 0, false, err
		}
		ex.ItemID = itemID
		ex.OccurrenceKey = occKey
		if os.Valid {
			s := formatMillis(os.Int64)
			ex.OverrideStarts = &s
		}
		if oe.Valid {
			s := formatMillis(oe.Int64)
			ex.OverrideEnds = &s
		}
		ex.OverrideStartD = scanNull(osd)
		ex.OverrideEndD = scanNull(oed)
		return ex, ex.Rev, false, nil
	case KindTodoCompletion:
		itemID, occKey := splitEntityID(id)
		var completedMs, rev int64
		err := q.QueryRowContext(ctx, `SELECT completed_at,rev FROM yice_todo_completions WHERE item_id=? AND occurrence_key=?`, itemID, occKey).
			Scan(&completedMs, &rev)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, 0, false, ErrNotFound
			}
			return nil, 0, false, err
		}
		return map[string]any{
			"item_id": itemID, "occurrence_key": occKey, "completed_at": formatMillis(completedMs), "rev": rev,
		}, rev, false, nil
	case KindAttachment:
		a, err := scanAttachment(q.QueryRowContext(ctx, `SELECT `+attachmentCols+` FROM yice_attachments WHERE owner_id=? AND id=?`, ownerID, id))
		if err != nil {
			return nil, 0, false, err
		}
		return a, a.Rev, a.DeletedAt != nil, nil
	}
	return nil, 0, false, fmt.Errorf("%w: unknown kind %q", ErrInvalid, kind)
}

// SyncBootstrap returns a consistent snapshot + cursor for a new device.
type BootstrapResult struct {
	Cursor          int64          `json:"cursor"`
	ProjectionEpoch int64          `json:"projection_epoch"`
	Entities        []BootstrapRow `json:"entities"`
}

type BootstrapRow struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Rev  int64  `json:"rev"`
	Data any    `json:"data"`
}

func (s *Store) SyncBootstrap(ctx context.Context, ownerID string) (*BootstrapResult, error) {
	res := &BootstrapResult{Entities: []BootstrapRow{}}
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		res.Entities = res.Entities[:0]
		res.Cursor = 0
		res.ProjectionEpoch = 0
		// Items (non-deleted), with side tables/tags/rules loaded in bulk.
		rows, err := tx.QueryContext(ctx, `SELECT `+itemCols+` FROM yice_items WHERE owner_id=? AND deleted_at IS NULL ORDER BY created_at ASC`, ownerID)
		if err != nil {
			return err
		}
		items, err := collectItemRows(rows)
		if err != nil {
			return err
		}
		itemData, err := loadItemsForSyncBulk(ctx, tx, items)
		if err != nil {
			return err
		}
		for _, r := range items {
			res.Entities = append(res.Entities, BootstrapRow{Kind: KindItem, ID: r.ID, Rev: r.Rev, Data: itemData[r.ID]})
		}

		// Dictionaries (non-archived), scanned directly.
		lrows, err := tx.QueryContext(ctx, `SELECT id,owner_id,name,position,archived_at,rev FROM yice_lists WHERE owner_id=? AND archived_at IS NULL`, ownerID)
		if err != nil {
			return err
		}
		for lrows.Next() {
			var l List
			var archived sql.NullString
			if err := lrows.Scan(&l.ID, &l.OwnerID, &l.Name, &l.Position, &archived, &l.Rev); err != nil {
				lrows.Close()
				return err
			}
			l.ArchivedAt = scanNull(archived)
			res.Entities = append(res.Entities, BootstrapRow{Kind: KindList, ID: l.ID, Rev: l.Rev, Data: &l})
		}
		lrows.Close()
		if err := lrows.Err(); err != nil {
			return err
		}
		arows, err := tx.QueryContext(ctx, `SELECT id,owner_id,name,kind,currency,opening_balance_minor,archived_at,rev FROM yice_accounts WHERE owner_id=? AND archived_at IS NULL`, ownerID)
		if err != nil {
			return err
		}
		for arows.Next() {
			var a Account
			var archived sql.NullString
			if err := arows.Scan(&a.ID, &a.OwnerID, &a.Name, &a.Kind, &a.Currency, &a.OpeningBalanceMinor, &archived, &a.Rev); err != nil {
				arows.Close()
				return err
			}
			a.ArchivedAt = scanNull(archived)
			res.Entities = append(res.Entities, BootstrapRow{Kind: KindAccount, ID: a.ID, Rev: a.Rev, Data: &a})
		}
		arows.Close()
		if err := arows.Err(); err != nil {
			return err
		}
		crows, err := tx.QueryContext(ctx, `SELECT id,owner_id,name,direction,parent_id,archived_at,rev FROM yice_categories WHERE owner_id=? AND archived_at IS NULL`, ownerID)
		if err != nil {
			return err
		}
		for crows.Next() {
			var c Category
			var parent, archived sql.NullString
			if err := crows.Scan(&c.ID, &c.OwnerID, &c.Name, &c.Direction, &parent, &archived, &c.Rev); err != nil {
				crows.Close()
				return err
			}
			c.ParentID = scanNull(parent)
			c.ArchivedAt = scanNull(archived)
			res.Entities = append(res.Entities, BootstrapRow{Kind: KindCategory, ID: c.ID, Rev: c.Rev, Data: &c})
		}
		crows.Close()
		if err := crows.Err(); err != nil {
			return err
		}
		trows, err := tx.QueryContext(ctx, `SELECT id,owner_id,name,archived_at,rev FROM yice_tags WHERE owner_id=? AND archived_at IS NULL`, ownerID)
		if err != nil {
			return err
		}
		for trows.Next() {
			var t Tag
			var archived sql.NullString
			if err := trows.Scan(&t.ID, &t.OwnerID, &t.Name, &archived, &t.Rev); err != nil {
				trows.Close()
				return err
			}
			t.ArchivedAt = scanNull(archived)
			res.Entities = append(res.Entities, BootstrapRow{Kind: KindTag, ID: t.ID, Rev: t.Rev, Data: &t})
		}
		trows.Close()
		if err := trows.Err(); err != nil {
			return err
		}

		// Reminders (non-deleted).
		rr, err := tx.QueryContext(ctx, `SELECT `+reminderCols+` FROM yice_reminders WHERE owner_id=? AND deleted_at IS NULL`, ownerID)
		if err != nil {
			return err
		}
		for rr.Next() {
			r, err := scanReminder(rr)
			if err != nil {
				rr.Close()
				return err
			}
			res.Entities = append(res.Entities, BootstrapRow{Kind: KindReminder, ID: r.ID, Rev: r.Rev, Data: r})
		}
		rr.Close()
		if err := rr.Err(); err != nil {
			return err
		}

		// Exceptions.
		er, err := tx.QueryContext(ctx, `SELECT e.item_id,e.occurrence_key,e.action,e.override_starts_at,e.override_ends_at,e.override_start_date,e.override_end_date,e.rev
			FROM yice_recurrence_exceptions e JOIN yice_items i ON i.id=e.item_id WHERE i.owner_id=? AND i.deleted_at IS NULL`, ownerID)
		if err != nil {
			return err
		}
		for er.Next() {
			var ex syncRecurrenceException
			var os, oe sql.NullInt64
			var osd, oed sql.NullString
			if err := er.Scan(&ex.ItemID, &ex.OccurrenceKey, &ex.Action, &os, &oe, &osd, &oed, &ex.Rev); err != nil {
				er.Close()
				return err
			}
			if os.Valid {
				v := formatMillis(os.Int64)
				ex.OverrideStarts = &v
			}
			if oe.Valid {
				v := formatMillis(oe.Int64)
				ex.OverrideEnds = &v
			}
			ex.OverrideStartD = scanNull(osd)
			ex.OverrideEndD = scanNull(oed)
			res.Entities = append(res.Entities, BootstrapRow{Kind: KindRecurrenceException, ID: ex.ItemID + ":" + ex.OccurrenceKey, Rev: ex.Rev, Data: ex})
		}
		er.Close()
		if err := er.Err(); err != nil {
			return err
		}

		// Completions.
		cr, err := tx.QueryContext(ctx, `SELECT c.item_id,c.occurrence_key,c.completed_at,c.rev FROM yice_todo_completions c JOIN yice_items i ON i.id=c.item_id WHERE i.owner_id=? AND i.deleted_at IS NULL`, ownerID)
		if err != nil {
			return err
		}
		for cr.Next() {
			var itemID, key string
			var completedMs, rev int64
			if err := cr.Scan(&itemID, &key, &completedMs, &rev); err != nil {
				cr.Close()
				return err
			}
			res.Entities = append(res.Entities, BootstrapRow{
				Kind: KindTodoCompletion, ID: itemID + ":" + key, Rev: rev,
				Data: map[string]any{"item_id": itemID, "occurrence_key": key, "completed_at": formatMillis(completedMs), "rev": rev},
			})
		}
		cr.Close()
		if err := cr.Err(); err != nil {
			return err
		}

		// Attachments.
		arr, err := tx.QueryContext(ctx, `SELECT `+attachmentCols+` FROM yice_attachments WHERE owner_id=? AND deleted_at IS NULL`, ownerID)
		if err != nil {
			return err
		}
		for arr.Next() {
			a, err := scanAttachment(arr)
			if err != nil {
				arr.Close()
				return err
			}
			res.Entities = append(res.Entities, BootstrapRow{Kind: KindAttachment, ID: a.ID, Rev: a.Rev, Data: a})
		}
		arr.Close()
		if err := arr.Err(); err != nil {
			return err
		}

		maxSeq, _, err := changeLogState(ctx, tx, ownerID)
		if err != nil {
			return err
		}
		res.Cursor = maxSeq
		return tx.QueryRowContext(ctx, `SELECT projection_epoch FROM yice_instance WHERE id=1`).Scan(&res.ProjectionEpoch)
	})
	return res, err
}

// SyncPull returns incremental changes after cursor. Cursor advances only on
// the client after applying the page.
func (s *Store) SyncPull(ctx context.Context, ownerID string, cursor int64, limit int) ([]SyncChange, int64, bool, int64, error) {
	if cursor < 0 {
		return nil, cursor, false, 0, fmt.Errorf("%w: cursor must be >= 0", ErrInvalid)
	}
	if limit <= 0 {
		limit = 200
	}
	if limit > 500 {
		return nil, cursor, false, 0, fmt.Errorf("%w: limit must be between 1 and 500", ErrInvalid)
	}
	maxSeq, purgedThrough, err := changeLogState(ctx, s.DB, ownerID)
	if err != nil {
		return nil, cursor, false, 0, err
	}
	if cursor < purgedThrough || cursor > maxSeq {
		return nil, cursor, false, 0, ErrCursorExpired
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT seq,entity_kind,entity_id,rev,op,changed_at FROM yice_change_log
		WHERE owner_id=? AND seq>? ORDER BY seq ASC LIMIT ?`, ownerID, cursor, limit+1)
	if err != nil {
		return nil, cursor, false, 0, err
	}
	var raw []SyncChange
	for rows.Next() {
		var c SyncChange
		if err := rows.Scan(&c.Seq, &c.Kind, &c.ID, &c.Rev, &c.Op, &c.ChangedAt); err != nil {
			rows.Close()
			return nil, cursor, false, 0, err
		}
		raw = append(raw, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, cursor, false, 0, err
	}
	hasMore := false
	if len(raw) > limit {
		hasMore = true
		raw = raw[:limit]
	}
	next := cursor
	// Batch-hydrate item entities in this page (chunked IN queries); other
	// entity kinds fall back to single loads (typically a small minority).
	seenItems := map[string]bool{}
	var itemIDs []string
	for _, c := range raw {
		if c.Kind == KindItem && !seenItems[c.ID] {
			seenItems[c.ID] = true
			itemIDs = append(itemIDs, c.ID)
		}
	}
	itemRows := map[string]*itemRow{}
	itemData := map[string]any{}
	if len(itemIDs) > 0 {
		var err error
		itemRows, err = loadItemRowsByIDs(ctx, s.DB, ownerID, itemIDs)
		if err != nil {
			return nil, cursor, false, 0, err
		}
		rows := make([]*itemRow, 0, len(itemRows))
		for _, r := range itemRows {
			rows = append(rows, r)
		}
		itemData, err = loadItemsForSyncBulk(ctx, s.DB, rows)
		if err != nil {
			return nil, cursor, false, 0, err
		}
	}
	out := make([]SyncChange, 0, len(raw))
	for _, c := range raw {
		next = c.Seq
		if c.Kind == KindItem {
			if row := itemRows[c.ID]; row != nil {
				c.Data = itemData[c.ID]
				c.Rev = row.Rev
			}
			out = append(out, c)
			continue
		}
		if c.Op != "delete" {
			data, rev, _, err := loadEntityForSync(ctx, s.DB, ownerID, c.Kind, c.ID)
			if err == nil {
				c.Data = data
			}
			if err == nil && rev > 0 {
				c.Rev = rev
			}
		} else {
			data, rev, _, err := loadEntityForSync(ctx, s.DB, ownerID, c.Kind, c.ID)
			if err == nil {
				c.Data = data
				if rev > 0 {
					c.Rev = rev
				}
			} else {
				// Tombstone payload for removed child entities.
				if c.Kind == KindRecurrenceException || c.Kind == KindTodoCompletion {
					itemID, occKey := splitEntityID(c.ID)
					c.Data = map[string]any{
						"item_id": itemID, "occurrence_key": occKey, "deleted": true, "rev": c.Rev,
					}
				}
			}
		}
		out = append(out, c)
	}
	epoch, err := s.ProjectionEpoch(ctx)
	if err != nil {
		return nil, cursor, false, 0, err
	}
	return out, next, hasMore, epoch, nil
}

// changeLogState returns the effective max cursor (max live seq and purge
// watermark) plus the purged-through watermark in one round trip.
func changeLogState(ctx context.Context, q dbTX, ownerID string) (maxSeq, purged int64, err error) {
	err = q.QueryRowContext(ctx, `SELECT
		COALESCE((SELECT MAX(seq) FROM yice_change_log WHERE owner_id=?),0),
		COALESCE((SELECT CAST(value AS INTEGER) FROM yice_runtime_settings WHERE key=?),0)`,
		ownerID, runtimeChangeLogPurgedThroughSeq).Scan(&maxSeq, &purged)
	if err != nil {
		return 0, 0, err
	}
	if purged < 0 {
		purged = 0
	}
	if purged > maxSeq {
		maxSeq = purged
	}
	return maxSeq, purged, nil
}

func (s *Store) maxChangeSeq(ctx context.Context, ownerID string) (int64, error) {
	maxSeq, _, err := changeLogState(ctx, s.DB, ownerID)
	return maxSeq, err
}

type Mutation struct {
	OpID    string          `json:"op_id"`
	Kind    string          `json:"kind"`
	ID      string          `json:"id"`
	Op      string          `json:"op"`
	BaseRev int64           `json:"base_rev"`
	Data    json.RawMessage `json:"data"`
}

type PushResult struct {
	OpID    string `json:"op_id"`
	Status  string `json:"status"` // applied | conflict | rejected
	Rev     int64  `json:"rev,omitempty"`
	Error   string `json:"error,omitempty"`
	Current any    `json:"current,omitempty"`
}

func mutationHash(m Mutation) string {
	b, _ := json.Marshal(m)
	return sha256Hex(b)
}

// SyncPush applies mutations one by one, returning per-mutation results and
// cached results for repeated op_ids.
func (s *Store) SyncPush(ctx context.Context, ownerID string, mutations []Mutation) ([]PushResult, int64, error) {
	results := make([]PushResult, 0, len(mutations))
	for _, m := range mutations {
		if m.OpID == "" {
			results = append(results, PushResult{OpID: m.OpID, Status: "rejected", Error: "op_id_required"})
			continue
		}
		hash := mutationHash(m)
		route := "sync:op"
		key := "op:" + m.OpID
		if rec, err := s.GetIdempotency(ctx, ownerID, key, route); err == nil {
			if rec.RequestHash == hash {
				var cached PushResult
				if json.Unmarshal([]byte(rec.Body), &cached) == nil {
					results = append(results, cached)
					continue
				}
			}
			results = append(results, PushResult{OpID: m.OpID, Status: "rejected", Error: "op_id_reused"})
			continue
		}
		res := s.applyMutation(ctx, ownerID, m)
		if b, err := json.Marshal(res); err == nil {
			_ = s.PutIdempotency(ctx, ownerID, key, route, hash, 200, b, 30*24*time.Hour)
		}
		results = append(results, res)
	}
	epoch, err := s.ProjectionEpoch(ctx)
	if err != nil {
		return results, 0, err
	}
	return results, epoch, nil
}

func (s *Store) conflictResult(ctx context.Context, ownerID string, m Mutation, current any) PushResult {
	return PushResult{OpID: m.OpID, Status: "conflict", Error: "version_conflict", Current: current}
}

func (s *Store) applyMutation(ctx context.Context, ownerID string, m Mutation) PushResult {
	switch m.Op {
	case "upsert":
	default:
		if m.Op != "delete" {
			return PushResult{OpID: m.OpID, Status: "rejected", Error: "invalid_op"}
		}
	}
	switch m.Kind {
	case KindItem:
		return s.applyItemMutation(ctx, ownerID, m)
	case KindList, KindAccount, KindCategory, KindTag:
		return s.applyDictMutation(ctx, ownerID, m)
	case KindReminder:
		return s.applyReminderMutation(ctx, ownerID, m)
	case KindRecurrenceException:
		return s.applyExceptionMutation(ctx, ownerID, m)
	case KindTodoCompletion:
		return s.applyCompletionMutation(ctx, ownerID, m)
	case KindAttachment:
		return PushResult{OpID: m.OpID, Status: "rejected", Error: "attachment_upload_via_api"}
	default:
		return PushResult{OpID: m.OpID, Status: "rejected", Error: "unknown_kind"}
	}
}

func (s *Store) applyItemMutation(ctx context.Context, ownerID string, m Mutation) PushResult {
	if m.ID == "" {
		return PushResult{OpID: m.OpID, Status: "rejected", Error: "id_required"}
	}
	existingRow, err := loadItemRow(ctx, s.DB, ownerID, m.ID, true)
	exists := err == nil
	if err != nil && !errors.Is(err, ErrNotFound) {
		return PushResult{OpID: m.OpID, Status: "rejected", Error: "internal_error"}
	}
	if m.Op == "delete" {
		if !exists {
			return PushResult{OpID: m.OpID, Status: "rejected", Error: "not_found"}
		}
		if m.BaseRev > 0 && existingRow.Rev != m.BaseRev {
			cur, _, _, _ := loadEntityForSync(ctx, s.DB, ownerID, KindItem, m.ID)
			return s.conflictResult(ctx, ownerID, m, cur)
		}
		if existingRow.Type == TypeLedgerEntry {
			out, err := s.VoidLedgerEntry(ctx, ownerID, m.ID, m.BaseRev)
			if err != nil {
				return s.mutationErr(ctx, ownerID, m, err)
			}
			return PushResult{OpID: m.OpID, Status: "applied", Rev: out.Rev}
		}
		out, err := s.DeleteItem(ctx, ownerID, m.ID, existingRow.Type, m.BaseRev)
		if err != nil {
			return s.mutationErr(ctx, ownerID, m, err)
		}
		return PushResult{OpID: m.OpID, Status: "applied", Rev: out.Rev}
	}
	// upsert
	data := m.Data
	if len(data) == 0 {
		return PushResult{OpID: m.OpID, Status: "rejected", Error: "data_required"}
	}
	var probe struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(data, &probe) != nil || probe.Type == "" {
		if exists {
			probe.Type = existingRow.Type
		}
	}
	if !IsValidType(probe.Type) {
		return PushResult{OpID: m.OpID, Status: "rejected", Error: "invalid_type"}
	}
	if exists {
		if m.BaseRev <= 0 || existingRow.Rev != m.BaseRev {
			cur, _, _, _ := loadEntityForSync(ctx, s.DB, ownerID, KindItem, m.ID)
			return s.conflictResult(ctx, ownerID, m, cur)
		}
		if existingRow.DeletedAt != nil {
			cur, _, _, _ := loadEntityForSync(ctx, s.DB, ownerID, KindItem, m.ID)
			return s.conflictResult(ctx, ownerID, m, cur)
		}
		if existingRow.Type != probe.Type {
			return PushResult{OpID: m.OpID, Status: "rejected", Error: "type_mismatch"}
		}
	} else if m.BaseRev != 0 {
		return PushResult{OpID: m.OpID, Status: "rejected", Error: "base_rev_must_be_0"}
	}
	var rev int64
	switch probe.Type {
	case TypeTodo:
		var in Todo
		if err := json.Unmarshal(data, &in); err != nil {
			return PushResult{OpID: m.OpID, Status: "rejected", Error: "invalid_data"}
		}
		in.ID = m.ID
		if exists {
			out, err := s.UpdateTodo(ctx, ownerID, m.ID, m.BaseRev, &in)
			if err != nil {
				return s.mutationErr(ctx, ownerID, m, err)
			}
			rev = out.Rev
		} else {
			out, err := s.CreateTodo(ctx, ownerID, &in)
			if err != nil {
				return s.mutationErr(ctx, ownerID, m, err)
			}
			rev = out.Rev
		}
	case TypeMemo:
		var in Memo
		if err := json.Unmarshal(data, &in); err != nil {
			return PushResult{OpID: m.OpID, Status: "rejected", Error: "invalid_data"}
		}
		in.ID = m.ID
		if exists {
			out, err := s.UpdateMemo(ctx, ownerID, m.ID, m.BaseRev, &in)
			if err != nil {
				return s.mutationErr(ctx, ownerID, m, err)
			}
			rev = out.Rev
		} else {
			out, err := s.CreateMemo(ctx, ownerID, &in)
			if err != nil {
				return s.mutationErr(ctx, ownerID, m, err)
			}
			rev = out.Rev
		}
	case TypeDiary:
		var in Diary
		if err := json.Unmarshal(data, &in); err != nil {
			return PushResult{OpID: m.OpID, Status: "rejected", Error: "invalid_data"}
		}
		in.ID = m.ID
		if exists {
			out, err := s.UpdateDiary(ctx, ownerID, m.ID, m.BaseRev, &in)
			if err != nil {
				return s.mutationErr(ctx, ownerID, m, err)
			}
			rev = out.Rev
		} else {
			out, err := s.CreateDiary(ctx, ownerID, &in)
			if err != nil {
				return s.mutationErr(ctx, ownerID, m, err)
			}
			rev = out.Rev
		}
	case TypeEvent:
		var in Event
		if err := json.Unmarshal(data, &in); err != nil {
			return PushResult{OpID: m.OpID, Status: "rejected", Error: "invalid_data"}
		}
		in.ID = m.ID
		if exists {
			out, err := s.UpdateEvent(ctx, ownerID, m.ID, m.BaseRev, &in)
			if err != nil {
				return s.mutationErr(ctx, ownerID, m, err)
			}
			rev = out.Rev
		} else {
			out, err := s.CreateEvent(ctx, ownerID, &in)
			if err != nil {
				return s.mutationErr(ctx, ownerID, m, err)
			}
			rev = out.Rev
		}
	case TypeLedgerEntry:
		var in LedgerEntry
		if err := json.Unmarshal(data, &in); err != nil {
			return PushResult{OpID: m.OpID, Status: "rejected", Error: "invalid_data"}
		}
		in.ID = m.ID
		if exists {
			out, err := s.UpdateLedgerEntry(ctx, ownerID, m.ID, m.BaseRev, &in)
			if err != nil {
				return s.mutationErr(ctx, ownerID, m, err)
			}
			rev = out.Rev
		} else {
			out, err := s.CreateLedgerEntry(ctx, ownerID, &in)
			if err != nil {
				return s.mutationErr(ctx, ownerID, m, err)
			}
			rev = out.Rev
		}
	case TypeSubscription:
		var in Subscription
		if err := json.Unmarshal(data, &in); err != nil {
			return PushResult{OpID: m.OpID, Status: "rejected", Error: "invalid_data"}
		}
		in.ID = m.ID
		if exists {
			out, err := s.UpdateSubscription(ctx, ownerID, m.ID, m.BaseRev, &in)
			if err != nil {
				return s.mutationErr(ctx, ownerID, m, err)
			}
			rev = out.Rev
		} else {
			out, err := s.CreateSubscription(ctx, ownerID, &in)
			if err != nil {
				return s.mutationErr(ctx, ownerID, m, err)
			}
			rev = out.Rev
		}
	}
	return PushResult{OpID: m.OpID, Status: "applied", Rev: rev}
}

func (s *Store) mutationErr(ctx context.Context, ownerID string, m Mutation, err error) PushResult {
	switch {
	case errors.Is(err, ErrVersionConflict):
		cur, _, _, _ := loadEntityForSync(ctx, s.DB, ownerID, m.Kind, m.ID)
		return PushResult{OpID: m.OpID, Status: "conflict", Error: "version_conflict", Current: cur}
	case errors.Is(err, ErrUnsupportedRecurrence):
		return PushResult{OpID: m.OpID, Status: "rejected", Error: "unsupported_recurrence"}
	case errors.Is(err, ErrDiaryDateTaken):
		return PushResult{OpID: m.OpID, Status: "conflict", Error: "diary_date_taken"}
	case errors.Is(err, ErrOccurrenceSettled):
		return PushResult{OpID: m.OpID, Status: "rejected", Error: "occurrence_already_settled"}
	default:
		return PushResult{OpID: m.OpID, Status: "rejected", Error: err.Error()}
	}
}

func (s *Store) applyDictMutation(ctx context.Context, ownerID string, m Mutation) PushResult {
	if m.ID == "" {
		return PushResult{OpID: m.OpID, Status: "rejected", Error: "id_required"}
	}
	var exists bool
	var rev int64
	switch m.Kind {
	case KindList:
		if _, err := s.GetList(ctx, ownerID, m.ID); err == nil {
			exists = true
		}
	case KindAccount:
		if _, err := s.GetAccount(ctx, ownerID, m.ID); err == nil {
			exists = true
		}
	case KindCategory:
		if _, err := s.GetCategory(ctx, ownerID, m.ID); err == nil {
			exists = true
		}
	case KindTag:
		if _, err := s.GetTag(ctx, ownerID, m.ID); err == nil {
			exists = true
		}
	}
	_ = rev
	if m.Op == "delete" {
		if !exists {
			return PushResult{OpID: m.OpID, Status: "rejected", Error: "not_found"}
		}
		var outRev int64
		var err error
		switch m.Kind {
		case KindList:
			var l *List
			l, err = s.ArchiveList(ctx, ownerID, m.ID, m.BaseRev)
			if l != nil {
				outRev = l.Rev
			}
		case KindAccount:
			var a *Account
			a, err = s.ArchiveAccount(ctx, ownerID, m.ID, m.BaseRev)
			if a != nil {
				outRev = a.Rev
			}
		case KindCategory:
			var c *Category
			c, err = s.ArchiveCategory(ctx, ownerID, m.ID, m.BaseRev)
			if c != nil {
				outRev = c.Rev
			}
		case KindTag:
			var t *Tag
			t, err = s.ArchiveTag(ctx, ownerID, m.ID, m.BaseRev)
			if t != nil {
				outRev = t.Rev
			}
		}
		if err != nil {
			return s.mutationErr(ctx, ownerID, m, err)
		}
		return PushResult{OpID: m.OpID, Status: "applied", Rev: outRev}
	}
	if exists {
		// Check rev.
		switch m.Kind {
		case KindList:
			l, _ := s.GetList(ctx, ownerID, m.ID)
			rev = l.Rev
		case KindAccount:
			a, _ := s.GetAccount(ctx, ownerID, m.ID)
			rev = a.Rev
		case KindCategory:
			c, _ := s.GetCategory(ctx, ownerID, m.ID)
			rev = c.Rev
		case KindTag:
			t, _ := s.GetTag(ctx, ownerID, m.ID)
			rev = t.Rev
		}
		if m.BaseRev <= 0 || rev != m.BaseRev {
			cur, _, _, _ := loadEntityForSync(ctx, s.DB, ownerID, m.Kind, m.ID)
			return s.conflictResult(ctx, ownerID, m, cur)
		}
	} else if m.BaseRev != 0 {
		return PushResult{OpID: m.OpID, Status: "rejected", Error: "base_rev_must_be_0"}
	}
	var outRev int64
	var err error
	switch m.Kind {
	case KindList:
		var in List
		if e := json.Unmarshal(m.Data, &in); e != nil {
			return PushResult{OpID: m.OpID, Status: "rejected", Error: "invalid_data"}
		}
		in.ID = m.ID
		var l *List
		if exists {
			l, err = s.UpdateList(ctx, ownerID, m.ID, m.BaseRev, &in)
		} else {
			l, err = s.CreateList(ctx, ownerID, &in)
		}
		if l != nil {
			outRev = l.Rev
		}
	case KindAccount:
		var in Account
		if e := json.Unmarshal(m.Data, &in); e != nil {
			return PushResult{OpID: m.OpID, Status: "rejected", Error: "invalid_data"}
		}
		in.ID = m.ID
		var a *Account
		if exists {
			a, err = s.UpdateAccount(ctx, ownerID, m.ID, m.BaseRev, &in)
		} else {
			a, err = s.CreateAccount(ctx, ownerID, &in)
		}
		if a != nil {
			outRev = a.Rev
		}
	case KindCategory:
		var in Category
		if e := json.Unmarshal(m.Data, &in); e != nil {
			return PushResult{OpID: m.OpID, Status: "rejected", Error: "invalid_data"}
		}
		in.ID = m.ID
		var c *Category
		if exists {
			c, err = s.UpdateCategory(ctx, ownerID, m.ID, m.BaseRev, &in)
		} else {
			c, err = s.CreateCategory(ctx, ownerID, &in)
		}
		if c != nil {
			outRev = c.Rev
		}
	case KindTag:
		var in Tag
		if e := json.Unmarshal(m.Data, &in); e != nil {
			return PushResult{OpID: m.OpID, Status: "rejected", Error: "invalid_data"}
		}
		in.ID = m.ID
		var t *Tag
		if exists {
			t, err = s.UpdateTag(ctx, ownerID, m.ID, m.BaseRev, &in)
		} else {
			t, err = s.CreateTag(ctx, ownerID, &in)
		}
		if t != nil {
			outRev = t.Rev
		}
	}
	if err != nil {
		return s.mutationErr(ctx, ownerID, m, err)
	}
	return PushResult{OpID: m.OpID, Status: "applied", Rev: outRev}
}

func (s *Store) applyReminderMutation(ctx context.Context, ownerID string, m Mutation) PushResult {
	if m.ID == "" {
		return PushResult{OpID: m.OpID, Status: "rejected", Error: "id_required"}
	}
	existing, err := s.GetReminder(ctx, ownerID, m.ID)
	exists := err == nil
	if err != nil && !errors.Is(err, ErrNotFound) {
		return PushResult{OpID: m.OpID, Status: "rejected", Error: "internal_error"}
	}
	if m.Op == "delete" {
		if !exists {
			return PushResult{OpID: m.OpID, Status: "rejected", Error: "not_found"}
		}
		if m.BaseRev > 0 && existing.Rev != m.BaseRev {
			cur, _, _, _ := loadEntityForSync(ctx, s.DB, ownerID, KindReminder, m.ID)
			return s.conflictResult(ctx, ownerID, m, cur)
		}
		out, err := s.DeleteReminder(ctx, ownerID, m.ID, m.BaseRev)
		if err != nil {
			return s.mutationErr(ctx, ownerID, m, err)
		}
		return PushResult{OpID: m.OpID, Status: "applied", Rev: out.Rev}
	}
	var in Reminder
	if err := json.Unmarshal(m.Data, &in); err != nil {
		return PushResult{OpID: m.OpID, Status: "rejected", Error: "invalid_data"}
	}
	in.ID = m.ID
	if exists {
		if m.BaseRev <= 0 || existing.Rev != m.BaseRev {
			cur, _, _, _ := loadEntityForSync(ctx, s.DB, ownerID, KindReminder, m.ID)
			return s.conflictResult(ctx, ownerID, m, cur)
		}
		in.Enabled = existing.Enabled
		if b, ok := rawBoolField(m.Data, "enabled"); ok {
			in.Enabled = b
		}
		out, err := s.UpdateReminder(ctx, ownerID, m.ID, m.BaseRev, &in)
		if err != nil {
			return s.mutationErr(ctx, ownerID, m, err)
		}
		return PushResult{OpID: m.OpID, Status: "applied", Rev: out.Rev}
	}
	if m.BaseRev != 0 {
		return PushResult{OpID: m.OpID, Status: "rejected", Error: "base_rev_must_be_0"}
	}
	out, err := s.CreateReminder(ctx, ownerID, &in)
	if err != nil {
		return s.mutationErr(ctx, ownerID, m, err)
	}
	return PushResult{OpID: m.OpID, Status: "applied", Rev: out.Rev}
}

func rawBoolField(data json.RawMessage, key string) (bool, bool) {
	var m map[string]json.RawMessage
	if json.Unmarshal(data, &m) != nil {
		return false, false
	}
	raw, ok := m[key]
	if !ok {
		return false, false
	}
	var b bool
	if json.Unmarshal(raw, &b) != nil {
		return false, false
	}
	return b, true
}

func (s *Store) applyExceptionMutation(ctx context.Context, ownerID string, m Mutation) PushResult {
	itemID, occKey := splitEntityID(m.ID)
	if itemID == "" || occKey == "" {
		return PushResult{OpID: m.OpID, Status: "rejected", Error: "invalid_id"}
	}
	row, err := loadItemRow(ctx, s.DB, ownerID, itemID, false)
	if err != nil {
		return PushResult{OpID: m.OpID, Status: "rejected", Error: "not_found"}
	}
	if m.Op == "delete" {
		if _, err := s.DeleteOccurrenceException(ctx, ownerID, itemID, row.Type, occKey); err != nil {
			if errors.Is(err, ErrNotFound) {
				return PushResult{OpID: m.OpID, Status: "applied", Rev: m.BaseRev + 1}
			}
			return s.mutationErr(ctx, ownerID, m, err)
		}
		return PushResult{OpID: m.OpID, Status: "applied", Rev: m.BaseRev + 1}
	}
	var in struct {
		Action    string  `json:"action"`
		StartsAt  *string `json:"override_starts_at"`
		EndsAt    *string `json:"override_ends_at"`
		StartDate *string `json:"override_start_date"`
		EndDate   *string `json:"override_end_date"`
	}
	if err := json.Unmarshal(m.Data, &in); err != nil {
		return PushResult{OpID: m.OpID, Status: "rejected", Error: "invalid_data"}
	}
	if in.Action == "skip" {
		if _, err := s.SkipOccurrence(ctx, ownerID, itemID, row.Type, occKey); err != nil {
			return s.mutationErr(ctx, ownerID, m, err)
		}
	} else if in.Action == "override" {
		if row.Type != TypeEvent {
			return PushResult{OpID: m.OpID, Status: "rejected", Error: "override_requires_event"}
		}
		if _, err := s.OverrideEventOccurrence(ctx, ownerID, itemID, occKey, in.StartsAt, in.EndsAt, in.StartDate, in.EndDate); err != nil {
			return s.mutationErr(ctx, ownerID, m, err)
		}
	} else {
		return PushResult{OpID: m.OpID, Status: "rejected", Error: "invalid_action"}
	}
	data, rev, _, _ := loadEntityForSync(ctx, s.DB, ownerID, KindRecurrenceException, m.ID)
	return PushResult{OpID: m.OpID, Status: "applied", Rev: rev, Current: data}
}

func (s *Store) applyCompletionMutation(ctx context.Context, ownerID string, m Mutation) PushResult {
	itemID, occKey := splitEntityID(m.ID)
	if itemID == "" || occKey == "" {
		return PushResult{OpID: m.OpID, Status: "rejected", Error: "invalid_id"}
	}
	if _, err := loadItemRow(ctx, s.DB, ownerID, itemID, false); err != nil {
		return PushResult{OpID: m.OpID, Status: "rejected", Error: "not_found"}
	}
	var existingRev int64
	exists := true
	err := s.DB.QueryRowContext(ctx, `SELECT rev FROM yice_todo_completions WHERE item_id=? AND occurrence_key=?`, itemID, occKey).Scan(&existingRev)
	if errors.Is(err, sql.ErrNoRows) {
		exists = false
	} else if err != nil {
		return PushResult{OpID: m.OpID, Status: "rejected", Error: "internal_error"}
	}
	if m.Op == "delete" {
		if exists {
			if m.BaseRev <= 0 || existingRev != m.BaseRev {
				cur, _, _, _ := loadEntityForSync(ctx, s.DB, ownerID, KindTodoCompletion, m.ID)
				return s.conflictResult(ctx, ownerID, m, cur)
			}
			if _, err := s.UncompleteTodo(ctx, ownerID, itemID, occKey); err != nil {
				return s.mutationErr(ctx, ownerID, m, err)
			}
			return PushResult{OpID: m.OpID, Status: "applied", Rev: existingRev + 1}
		}
		if m.BaseRev != 0 {
			cur, _, _, _ := loadEntityForSync(ctx, s.DB, ownerID, KindTodoCompletion, m.ID)
			return s.conflictResult(ctx, ownerID, m, cur)
		}
		return PushResult{OpID: m.OpID, Status: "applied"}
	}
	if exists {
		if m.BaseRev <= 0 || existingRev != m.BaseRev {
			cur, _, _, _ := loadEntityForSync(ctx, s.DB, ownerID, KindTodoCompletion, m.ID)
			return s.conflictResult(ctx, ownerID, m, cur)
		}
	} else if m.BaseRev != 0 {
		return PushResult{OpID: m.OpID, Status: "rejected", Error: "base_rev_must_be_0"}
	}
	if _, err := s.CompleteTodo(ctx, ownerID, itemID, occKey); err != nil {
		return s.mutationErr(ctx, ownerID, m, err)
	}
	data, rev, _, _ := loadEntityForSync(ctx, s.DB, ownerID, KindTodoCompletion, m.ID)
	return PushResult{OpID: m.OpID, Status: "applied", Rev: rev, Current: data}
}

var _ = auth.NewUUIDv7
