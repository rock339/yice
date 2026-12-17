package store

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

// bulkInChunkSize bounds the number of bind variables in each IN (...) query.
const bulkInChunkSize = 400

func forEachIDChunk(ids []string, fn func(placeholders string, args []any) error) error {
	for start := 0; start < len(ids); start += bulkInChunkSize {
		end := start + bulkInChunkSize
		if end > len(ids) {
			end = len(ids)
		}
		ph := make([]string, end-start)
		args := make([]any, end-start)
		for i, id := range ids[start:end] {
			ph[i] = "?"
			args[i] = id
		}
		if err := fn(strings.Join(ph, ","), args); err != nil {
			return err
		}
	}
	return nil
}

type syncRecurrenceException struct {
	ItemID         string  `json:"item_id"`
	OccurrenceKey  string  `json:"occurrence_key"`
	Action         string  `json:"action"`
	OverrideStarts *string `json:"override_starts_at,omitempty"`
	OverrideEnds   *string `json:"override_ends_at,omitempty"`
	OverrideStartD *string `json:"override_start_date,omitempty"`
	OverrideEndD   *string `json:"override_end_date,omitempty"`
	Rev            int64   `json:"rev"`
}

type itemHydration struct {
	tags   map[string][]string
	rules  map[string]*RecurrenceRule
	todos  map[string]*Todo
	diary  map[string]string
	events map[string]*Event
	ledger map[string]*LedgerEntry
	subs   map[string]*Subscription
}

func loadHydration(ctx context.Context, q dbTX, rows []*itemRow) (*itemHydration, error) {
	h := &itemHydration{}
	if len(rows) == 0 {
		return h, nil
	}
	allIDs := make([]string, 0, len(rows))
	var todoIDs, eventIDs, diaryIDs, ledgerIDs, subIDs []string
	for _, r := range rows {
		allIDs = append(allIDs, r.ID)
		switch r.Type {
		case TypeTodo:
			todoIDs = append(todoIDs, r.ID)
		case TypeEvent:
			eventIDs = append(eventIDs, r.ID)
		case TypeDiary:
			diaryIDs = append(diaryIDs, r.ID)
		case TypeLedgerEntry:
			ledgerIDs = append(ledgerIDs, r.ID)
		case TypeSubscription:
			subIDs = append(subIDs, r.ID)
		}
	}

	// Tags for all items.
	var err error
	h.tags, err = loadTagsBulk(ctx, q, allIDs)
	if err != nil {
		return nil, err
	}
	ruleIDs := append(append([]string{}, todoIDs...), eventIDs...)
	if len(ruleIDs) > 0 {
		h.rules, err = loadRulesBulk(ctx, q, ruleIDs)
		if err != nil {
			return nil, err
		}
	}
	if len(todoIDs) > 0 {
		h.todos, err = loadTodoSidesBulk(ctx, q, todoIDs)
		if err != nil {
			return nil, err
		}
	}
	if len(eventIDs) > 0 {
		h.events, err = loadEventSidesBulk(ctx, q, eventIDs)
		if err != nil {
			return nil, err
		}
	}
	if len(diaryIDs) > 0 {
		h.diary, err = loadDiaryDatesBulk(ctx, q, diaryIDs)
		if err != nil {
			return nil, err
		}
	}
	if len(ledgerIDs) > 0 {
		h.ledger, err = loadLedgerSidesBulk(ctx, q, ledgerIDs)
		if err != nil {
			return nil, err
		}
	}
	if len(subIDs) > 0 {
		h.subs, err = loadSubscriptionSidesBulk(ctx, q, subIDs)
		if err != nil {
			return nil, err
		}
	}
	return h, nil
}

func loadTagsBulk(ctx context.Context, q dbTX, ids []string) (map[string][]string, error) {
	out := map[string][]string{}
	err := forEachIDChunk(ids, func(ph string, args []any) error {
		rows, err := q.QueryContext(ctx, `SELECT item_id,tag_id FROM yice_item_tags WHERE item_id IN (`+ph+`) ORDER BY item_id,tag_id`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var itemID, tagID string
			if err := rows.Scan(&itemID, &tagID); err != nil {
				return err
			}
			out[itemID] = append(out[itemID], tagID)
		}
		return rows.Err()
	})
	return out, err
}

func loadRulesBulk(ctx context.Context, q dbTX, ids []string) (map[string]*RecurrenceRule, error) {
	out := map[string]*RecurrenceRule{}
	err := forEachIDChunk(ids, func(ph string, args []any) error {
		rows, err := q.QueryContext(ctx, `SELECT item_id,freq,interval,byday,count,until,tz,invalid_date_policy FROM yice_recurrence_rules WHERE item_id IN (`+ph+`)`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var itemID, freq, byday, tz, policy string
			var interval int
			var count sql.NullInt64
			var until sql.NullString
			if err := rows.Scan(&itemID, &freq, &interval, &byday, &count, &until, &tz, &policy); err != nil {
				return err
			}
			rule := &RecurrenceRule{Freq: freq, Interval: interval, Byday: parseByday(byday), TZ: tz, InvalidDatePolicy: policy}
			if count.Valid {
				n := int(count.Int64)
				rule.Count = &n
			}
			if until.Valid {
				v := until.String
				rule.Until = &v
			}
			out[itemID] = rule
		}
		return rows.Err()
	})
	return out, err
}

func loadTodoSidesBulk(ctx context.Context, q dbTX, ids []string) (map[string]*Todo, error) {
	out := map[string]*Todo{}
	err := forEachIDChunk(ids, func(ph string, args []any) error {
		rows, err := q.QueryContext(ctx, `SELECT item_id,list_id,status,due_date,due_at,due_tz,priority,completed_at FROM yice_todos WHERE item_id IN (`+ph+`)`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			var td Todo
			var listID, dueDate sql.NullString
			var dueAt, completedAt sql.NullInt64
			if err := rows.Scan(&id, &listID, &td.Status, &dueDate, &dueAt, &td.DueTZ, &td.Priority, &completedAt); err != nil {
				return err
			}
			td.ListID = scanNull(listID)
			td.DueDate = scanNull(dueDate)
			if dueAt.Valid {
				v := formatMillis(dueAt.Int64)
				td.DueAt = &v
			}
			if completedAt.Valid {
				v := formatMillis(completedAt.Int64)
				td.CompletedAt = &v
			}
			out[id] = &td
		}
		return rows.Err()
	})
	return out, err
}

func loadEventSidesBulk(ctx context.Context, q dbTX, ids []string) (map[string]*Event, error) {
	out := map[string]*Event{}
	err := forEachIDChunk(ids, func(ph string, args []any) error {
		rows, err := q.QueryContext(ctx, `SELECT item_id,starts_at,ends_at,start_date,end_date,all_day,tz,location FROM yice_events WHERE item_id IN (`+ph+`)`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			var startsAt, endsAt sql.NullInt64
			var startDate, endDate sql.NullString
			var allDay int
			var ev Event
			if err := rows.Scan(&id, &startsAt, &endsAt, &startDate, &endDate, &allDay, &ev.TZ, &ev.Location); err != nil {
				return err
			}
			if startsAt.Valid {
				v := formatMillis(startsAt.Int64)
				ev.StartsAt = &v
			}
			if endsAt.Valid {
				v := formatMillis(endsAt.Int64)
				ev.EndsAt = &v
			}
			ev.StartDate = scanNull(startDate)
			ev.EndDate = scanNull(endDate)
			ev.AllDay = allDay != 0
			out[id] = &ev
		}
		return rows.Err()
	})
	return out, err
}

func loadDiaryDatesBulk(ctx context.Context, q dbTX, ids []string) (map[string]string, error) {
	out := map[string]string{}
	err := forEachIDChunk(ids, func(ph string, args []any) error {
		rows, err := q.QueryContext(ctx, `SELECT item_id,diary_date FROM yice_diaries WHERE item_id IN (`+ph+`)`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, date string
			if err := rows.Scan(&id, &date); err != nil {
				return err
			}
			out[id] = date
		}
		return rows.Err()
	})
	return out, err
}

func loadLedgerSidesBulk(ctx context.Context, q dbTX, ids []string) (map[string]*LedgerEntry, error) {
	out := map[string]*LedgerEntry{}
	err := forEachIDChunk(ids, func(ph string, args []any) error {
		rows, err := q.QueryContext(ctx, `SELECT item_id,occurred_date,direction,amount_minor,currency,account_id,to_account_id,category_id,subscription_id,period_key,voided_at FROM yice_ledger_entries WHERE item_id IN (`+ph+`)`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			var le LedgerEntry
			var acc, toAcc, cat, sub, period, voided sql.NullString
			if err := rows.Scan(&id, &le.OccurredDate, &le.Direction, &le.AmountMinor, &le.Currency, &acc, &toAcc, &cat, &sub, &period, &voided); err != nil {
				return err
			}
			le.AccountID = scanNull(acc)
			le.ToAccountID = scanNull(toAcc)
			le.CategoryID = scanNull(cat)
			le.SubscriptionID = scanNull(sub)
			le.PeriodKey = scanNull(period)
			le.VoidedAt = scanNull(voided)
			out[id] = &le
		}
		return rows.Err()
	})
	return out, err
}

func loadSubscriptionSidesBulk(ctx context.Context, q dbTX, ids []string) (map[string]*Subscription, error) {
	out := map[string]*Subscription{}
	err := forEachIDChunk(ids, func(ph string, args []any) error {
		rows, err := q.QueryContext(ctx, `SELECT item_id,status,start_date,end_date,tz,account_id,category_id FROM yice_subscriptions WHERE item_id IN (`+ph+`)`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			var sub Subscription
			var endDate, acc, cat sql.NullString
			if err := rows.Scan(&id, &sub.Status, &sub.StartDate, &endDate, &sub.TZ, &acc, &cat); err != nil {
				return err
			}
			sub.EndDate = scanNull(endDate)
			sub.AccountID = scanNull(acc)
			sub.CategoryID = scanNull(cat)
			out[id] = &sub
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return out, nil
	}
	subIDs := make([]string, 0, len(out))
	for id, sub := range out {
		subIDs = append(subIDs, id)
		sub.Terms = []SubscriptionTerm{}
	}
	err = forEachIDChunk(subIDs, func(ph string, args []any) error {
		rows, err := q.QueryContext(ctx, `SELECT id,subscription_id,effective_from,amount_minor,currency,freq,interval,billing_day,month_end_policy,tz,rev
			FROM yice_subscription_terms WHERE subscription_id IN (`+ph+`) ORDER BY subscription_id, effective_from ASC, id ASC`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var t SubscriptionTerm
			var billing sql.NullInt64
			if err := rows.Scan(&t.ID, &t.SubscriptionID, &t.EffectiveFrom, &t.AmountMinor, &t.Currency, &t.Freq, &t.Interval, &billing, &t.MonthEndPolicy, &t.TZ, &t.Rev); err != nil {
				return err
			}
			if billing.Valid {
				n := int(billing.Int64)
				t.BillingDay = &n
			}
			if sub := out[t.SubscriptionID]; sub != nil {
				sub.Terms = append(sub.Terms, t)
			}
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	today := time.Now().UTC().Format("2006-01-02")
	for _, sub := range out {
		sub.CurrentTerm = currentTerm(sub.Terms, today)
	}
	return out, nil
}

func (h *itemHydration) tagsFor(id string) []string {
	if tags, ok := h.tags[id]; ok && tags != nil {
		return tags
	}
	return []string{}
}

func (h *itemHydration) hydrateTodo(row *itemRow) *Todo {
	td := &Todo{}
	if side := h.todos[row.ID]; side != nil {
		*td = *side
		td.Recurrence = h.rules[row.ID]
	}
	td.ItemCommon = row.common(h.tagsFor(row.ID))
	return td
}

func (h *itemHydration) hydrateMemo(row *itemRow) *Memo {
	return &Memo{ItemCommon: row.common(h.tagsFor(row.ID))}
}

func (h *itemHydration) hydrateDiary(row *itemRow) *Diary {
	return &Diary{ItemCommon: row.common(h.tagsFor(row.ID)), DiaryDate: h.diary[row.ID]}
}

func (h *itemHydration) hydrateEvent(row *itemRow) *Event {
	ev := &Event{}
	if side := h.events[row.ID]; side != nil {
		*ev = *side
		ev.Recurrence = h.rules[row.ID]
	}
	ev.ItemCommon = row.common(h.tagsFor(row.ID))
	return ev
}

func (h *itemHydration) hydrateLedger(row *itemRow) *LedgerEntry {
	le := &LedgerEntry{}
	if side := h.ledger[row.ID]; side != nil {
		*le = *side
	}
	le.ItemCommon = row.common(h.tagsFor(row.ID))
	return le
}

func (h *itemHydration) hydrateSubscription(row *itemRow) *Subscription {
	sub := &Subscription{}
	if side := h.subs[row.ID]; side != nil {
		*sub = *side
	}
	sub.ItemCommon = row.common(h.tagsFor(row.ID))
	return sub
}

// loadItemRowsByIDs loads item rows (including tombstones) by ID in chunks.
func loadItemRowsByIDs(ctx context.Context, q dbTX, ownerID string, ids []string) (map[string]*itemRow, error) {
	out := map[string]*itemRow{}
	err := forEachIDChunk(ids, func(ph string, args []any) error {
		rows, err := q.QueryContext(ctx, `SELECT `+itemCols+` FROM yice_items WHERE owner_id=? AND id IN (`+ph+`)`,
			append([]any{ownerID}, args...)...)
		if err != nil {
			return err
		}
		list, err := collectItemRows(rows)
		if err != nil {
			return err
		}
		for _, r := range list {
			out[r.ID] = r
		}
		return nil
	})
	return out, err
}

// loadItemsForSyncBulk builds the same typed entities as loadEntityForSync
// (KindItem) for a batch of item rows using shared side-table queries.
func loadItemsForSyncBulk(ctx context.Context, q dbTX, rows []*itemRow) (map[string]any, error) {
	h, err := loadHydration(ctx, q, rows)
	if err != nil {
		return nil, err
	}
	out := make(map[string]any, len(rows))
	for _, r := range rows {
		var data any
		switch r.Type {
		case TypeTodo:
			data = h.hydrateTodo(r)
		case TypeMemo:
			data = h.hydrateMemo(r)
		case TypeDiary:
			data = h.hydrateDiary(r)
		case TypeEvent:
			data = h.hydrateEvent(r)
		case TypeLedgerEntry:
			data = h.hydrateLedger(r)
		case TypeSubscription:
			data = h.hydrateSubscription(r)
		default:
			continue
		}
		out[r.ID] = data
	}
	return out, nil
}
