package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"
)

func occurrenceKey(localKey, itemID string) string {
	return localKey + ":" + itemID
}

type exceptionRow struct {
	Action         string
	OverrideStarts *int64
	OverrideEnds   *int64
	OverrideStartD *string
	OverrideEndD   *string
}

func loadExceptions(ctx context.Context, q dbTX, itemID string) (map[string]exceptionRow, error) {
	rows, err := q.QueryContext(ctx, `SELECT occurrence_key,action,override_starts_at,override_ends_at,override_start_date,override_end_date FROM yice_recurrence_exceptions WHERE item_id=?`, itemID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]exceptionRow{}
	for rows.Next() {
		var key, action string
		var os, oe sql.NullInt64
		var osd, oed sql.NullString
		if err := rows.Scan(&key, &action, &os, &oe, &osd, &oed); err != nil {
			return nil, err
		}
		ex := exceptionRow{Action: action}
		if os.Valid {
			v := os.Int64
			ex.OverrideStarts = &v
		}
		if oe.Valid {
			v := oe.Int64
			ex.OverrideEnds = &v
		}
		ex.OverrideStartD = scanNull(osd)
		ex.OverrideEndD = scanNull(oed)
		out[key] = ex
	}
	return out, rows.Err()
}

func loadCompletions(ctx context.Context, q dbTX, itemID string) (map[string]bool, error) {
	rows, err := q.QueryContext(ctx, `SELECT occurrence_key FROM yice_todo_completions WHERE item_id=?`, itemID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out[k] = true
	}
	return out, rows.Err()
}

func ownerTimezone(ctx context.Context, q dbTX, ownerID string) string {
	var tz string
	err := q.QueryRowContext(ctx, `SELECT timezone FROM yice_user_settings WHERE owner_id=?`, ownerID).Scan(&tz)
	if err != nil || tz == "" {
		return "Asia/Shanghai"
	}
	return tz
}

// expandSubscriptionDates expands versioned terms into due dates within win.
type subDate struct {
	Date string
	Term SubscriptionTerm
}

func expandSubscriptionDates(sub *Subscription, terms []SubscriptionTerm, win ExpandWindow) []subDate {
	if len(terms) == 0 {
		return nil
	}
	sorted := append([]SubscriptionTerm{}, terms...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].EffectiveFrom < sorted[j].EffectiveFrom })
	today := time.Now().UTC().Format("2006-01-02")
	// Effective limit for paused (stop at today) / ended (stop at end_date or today).
	hardStop := ""
	if sub.Status == "paused" {
		hardStop = today
	} else if sub.EndDate != nil && *sub.EndDate != "" {
		hardStop = *sub.EndDate
	} else if sub.Status == "ended" {
		hardStop = today
	}
	if sub.EndDate != nil && *sub.EndDate != "" {
		if hardStop == "" || *sub.EndDate < hardStop {
			hardStop = *sub.EndDate
		}
	}
	intersect := func(a, b string) string {
		if a == "" {
			return b
		}
		if b == "" {
			return a
		}
		if a < b {
			return a
		}
		return b
	}
	_ = intersect

	var out []subDate
	for i := range sorted {
		term := sorted[i]
		segStart := sub.StartDate
		if term.EffectiveFrom > segStart {
			segStart = term.EffectiveFrom
		}
		segEnd := "" // exclusive
		if i+1 < len(sorted) {
			segEnd = sorted[i+1].EffectiveFrom
		}
		if segEnd != "" && hardStop != "" && segEnd > hardStop {
			segEnd = hardStop
		}
		if segEnd == "" && hardStop != "" {
			segEnd = addDaysDate(hardStop, 1) // inclusive hardStop -> exclusive
		}
		if segStart < win.FromDate {
			// still need to iterate from segStart for COUNT-less schedules; anchor remains segStart
		}
		if segEnd != "" && segEnd <= sub.StartDate {
			continue
		}
		generateTermDates(&term, sub.StartDate, segStart, segEnd, win, &out)
	}
	// Deduplicate by date (keep latest term effective on that date).
	byDate := map[string]subDate{}
	for _, d := range out {
		byDate[d.Date] = d
	}
	dates := make([]string, 0, len(byDate))
	for d := range byDate {
		dates = append(dates, d)
	}
	sort.Strings(dates)
	res := make([]subDate, 0, len(dates))
	for _, d := range dates {
		if d >= win.FromDate && d < win.ToDate {
			res = append(res, byDate[d])
		}
	}
	return res
}

func generateTermDates(term *SubscriptionTerm, subStart, segStart, segEnd string, win ExpandWindow, out *[]subDate) {
	loc := loadLocation(term.TZ)
	_ = loc
	policy := term.MonthEndPolicy
	if policy == "" {
		policy = "clamp"
	}
	interval := term.Interval
	if interval < 1 {
		interval = 1
	}
	limit := func(date string) bool {
		if date < win.FromDate {
			return true
		}
		if date >= win.ToDate {
			return false
		}
		if segEnd != "" && date >= segEnd {
			return false
		}
		*out = append(*out, subDate{Date: date, Term: *term})
		return true
	}
	switch term.Freq {
	case "DAILY":
		base, _ := time.Parse("2006-01-02", segStart)
		for k := 0; k < 200000; k++ {
			d := base.AddDate(0, 0, k*interval).Format("2006-01-02")
			if !limit(d) {
				break
			}
		}
	case "WEEKLY":
		base, _ := time.Parse("2006-01-02", segStart)
		for k := 0; k < 200000; k++ {
			d := base.AddDate(0, 0, k*interval*7).Format("2006-01-02")
			if !limit(d) {
				break
			}
		}
	case "MONTHLY":
		base, _ := time.Parse("2006-01-02", segStart)
		y, m, startDay := base.Date()
		billingDay := startDay
		if term.BillingDay != nil {
			billingDay = *term.BillingDay
		}
		for k := 0; k < 200000; k++ {
			totalM := (int(m) - 1) + k*interval
			yy := y + totalM/12
			mm := time.Month(totalM%12 + 1)
			last := time.Date(yy, mm+1, 0, 0, 0, 0, 0, time.UTC).Day()
			dd := billingDay
			if dd > last {
				if policy == "skip" {
					continue
				}
				dd = last
			}
			d := time.Date(yy, mm, dd, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
			if d < segStart {
				continue
			}
			if !limit(d) {
				break
			}
		}
	case "YEARLY":
		base, _ := time.Parse("2006-01-02", segStart)
		y, m, startDay := base.Date()
		day := startDay
		if term.BillingDay != nil {
			day = *term.BillingDay
		}
		for k := 0; k < 200000; k++ {
			yy := y + k*interval
			last := time.Date(yy, m+1, 0, 0, 0, 0, 0, time.UTC).Day()
			dd := day
			if dd > last {
				if policy == "skip" {
					continue
				}
				dd = last
			}
			d := time.Date(yy, m, dd, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
			if d < segStart {
				continue
			}
			if !limit(d) {
				break
			}
		}
	}
}

func baseOccurrence(row *itemRow) Occurrence {
	return Occurrence{OwnerID: row.OwnerID, ItemID: row.ID, Type: row.Type, SourceRev: row.Rev, Title: row.Title}
}

func todoOccurrencesFromData(row *itemRow, td *Todo, rule *RecurrenceRule, exceptions map[string]exceptionRow, completions map[string]bool, win ExpandWindow) []*Occurrence {
	if row == nil || row.DeletedAt != nil || td == nil {
		return nil
	}
	var baseDate string
	var baseMs int64
	allDay := false
	if td.DueDate != nil && *td.DueDate != "" {
		baseDate = *td.DueDate
		allDay = true
	} else if td.DueAt != nil && *td.DueAt != "" {
		ms, err := parseMillis(*td.DueAt)
		if err != nil {
			return nil
		}
		baseMs = ms
	} else {
		return nil
	}
	dueTZ := td.DueTZ
	base := baseOccurrence(row)
	gens := ExpandRule(rule, baseDate, baseMs, allDay, 0, 0, dueTZ, win)
	var out []*Occurrence
	for _, g := range gens {
		key := occurrenceKey(g.LocalKey, row.ID)
		if ex, ok := exceptions[key]; ok && ex.Action == "skip" {
			continue
		}
		occ := base
		occ.OccurrenceKey = key
		occ.AnchorKind = AnchorDue
		occ.TimeShape = g.TimeShape
		occ.TZ = dueTZ
		if g.TimeShape == TimeShapeDate {
			sd, ed := g.StartDate, g.EndDate
			occ.StartDate, occ.EndDate = &sd, &ed
		} else {
			sm, em := g.StartsAtMs, g.EndsAtMs
			occ.startsAtMs = &sm
			if g.HasEnd {
				occ.endsAtMs = &em
			}
		}
		if ex, ok := exceptions[key]; ok && ex.Action == "override" {
			applyOverride(&occ, ex)
		}
		state := td.Status
		if completions[key] {
			state = "done"
		}
		if state == "" {
			state = "open"
		}
		occ.State = state
		out = append(out, &occ)
	}
	return out
}

func eventOccurrencesFromData(row *itemRow, ev *Event, rule *RecurrenceRule, exceptions map[string]exceptionRow, win ExpandWindow) []*Occurrence {
	if row == nil || row.DeletedAt != nil || ev == nil {
		return nil
	}
	tz := ev.TZ
	var gens []GeneratedOccurrence
	if ev.AllDay {
		if ev.StartDate == nil {
			return nil
		}
		sd := *ev.StartDate
		ed := sd
		if ev.EndDate != nil {
			ed = *ev.EndDate
		}
		durDays := 1
		if t1, e1 := time.Parse("2006-01-02", sd); e1 == nil {
			if t2, e2 := time.Parse("2006-01-02", ed); e2 == nil {
				if d := int(t2.Sub(t1).Hours() / 24); d > 0 {
					durDays = d
				}
			}
		}
		gens = ExpandRule(rule, sd, 0, true, durDays, 0, tz, win)
	} else {
		if ev.StartsAt == nil || ev.EndsAt == nil {
			return nil
		}
		sm, err := parseMillis(*ev.StartsAt)
		if err != nil {
			return nil
		}
		em, err := parseMillis(*ev.EndsAt)
		if err != nil {
			return nil
		}
		gens = ExpandRule(rule, "", sm, false, 0, em-sm, tz, win)
	}
	base := baseOccurrence(row)
	var out []*Occurrence
	for _, g := range gens {
		key := occurrenceKey(g.LocalKey, row.ID)
		if ex, ok := exceptions[key]; ok && ex.Action == "skip" {
			continue
		}
		occ := base
		occ.OccurrenceKey = key
		occ.AnchorKind = AnchorPlan
		occ.TimeShape = g.TimeShape
		occ.TZ = tz
		if g.TimeShape == TimeShapeDate {
			sd, ed := g.StartDate, g.EndDate
			occ.StartDate, occ.EndDate = &sd, &ed
		} else {
			sm, em := g.StartsAtMs, g.EndsAtMs
			occ.startsAtMs = &sm
			if g.HasEnd {
				occ.endsAtMs = &em
			}
		}
		if ex, ok := exceptions[key]; ok && ex.Action == "override" {
			applyOverride(&occ, ex)
		}
		occ.State = OccurrenceStateNormal
		out = append(out, &occ)
	}
	return out
}

func diaryOccurrencesFromData(row *itemRow, diaryDate, ownerTZ string, win ExpandWindow) []*Occurrence {
	if row == nil || row.DeletedAt != nil || diaryDate == "" {
		return nil
	}
	if diaryDate < win.FromDate || diaryDate >= win.ToDate {
		return nil
	}
	sd, ed := diaryDate, addDaysDate(diaryDate, 1)
	occ := baseOccurrence(row)
	occ.OccurrenceKey = occurrenceKey(diaryDate, row.ID)
	occ.AnchorKind = AnchorOccurred
	occ.TimeShape = TimeShapeDate
	occ.StartDate, occ.EndDate = &sd, &ed
	occ.TZ = ownerTZ
	occ.State = OccurrenceStateNormal
	return []*Occurrence{&occ}
}

func ledgerOccurrencesFromData(row *itemRow, le *LedgerEntry, ownerTZ string, win ExpandWindow) []*Occurrence {
	if row == nil || row.DeletedAt != nil || le == nil || le.VoidedAt != nil {
		return nil
	}
	if le.OccurredDate < win.FromDate || le.OccurredDate >= win.ToDate {
		return nil
	}
	sd, ed := le.OccurredDate, addDaysDate(le.OccurredDate, 1)
	occ := baseOccurrence(row)
	occ.OccurrenceKey = occurrenceKey(le.OccurredDate, row.ID)
	occ.AnchorKind = AnchorOccurred
	occ.TimeShape = TimeShapeDate
	occ.StartDate, occ.EndDate = &sd, &ed
	occ.TZ = ownerTZ
	occ.State = OccurrenceStateNormal
	return []*Occurrence{&occ}
}

func memoOccurrencesFromData(row *itemRow, ownerTZ string, win ExpandWindow) []*Occurrence {
	if row == nil || row.DeletedAt != nil {
		return nil
	}
	ms, err := parseMillis(row.CreatedAt)
	if err != nil {
		return nil
	}
	if ms < win.FromMs || ms >= win.ToMs {
		return nil
	}
	local := time.UnixMilli(ms).In(loadLocation(ownerTZ))
	occ := baseOccurrence(row)
	occ.OccurrenceKey = occurrenceKey(local.Format("2006-01-02T15:04:05"), row.ID)
	occ.AnchorKind = AnchorOccurred
	occ.TimeShape = TimeShapeInstant
	occ.startsAtMs = &ms
	occ.TZ = ownerTZ
	occ.State = OccurrenceStateNormal
	return []*Occurrence{&occ}
}

func subscriptionOccurrencesFromData(row *itemRow, sub *Subscription, exceptions map[string]exceptionRow, settled map[string]bool, win ExpandWindow) []*Occurrence {
	if row == nil || row.DeletedAt != nil || sub == nil {
		return nil
	}
	base := baseOccurrence(row)
	dates := expandSubscriptionDates(sub, sub.Terms, win)
	var out []*Occurrence
	for _, d := range dates {
		key := occurrenceKey(d.Date, row.ID)
		occ := base
		occ.OccurrenceKey = key
		occ.AnchorKind = AnchorDerived
		occ.TimeShape = TimeShapeDate
		sd, ed := d.Date, addDaysDate(d.Date, 1)
		occ.StartDate, occ.EndDate = &sd, &ed
		occ.TZ = sub.TZ
		if ex, ok := exceptions[key]; ok && ex.Action == "skip" {
			occ.State = "skipped"
			out = append(out, &occ)
			continue
		}
		if settled[d.Date] {
			occ.State = "settled"
		} else {
			occ.State = "unsettled"
		}
		out = append(out, &occ)
	}
	return out
}

// buildItemOccurrences derives occurrences from source tables for one item.
func buildItemOccurrences(ctx context.Context, q dbTX, row *itemRow, win ExpandWindow) ([]*Occurrence, error) {
	if row == nil || row.DeletedAt != nil {
		return nil, nil
	}
	var out []*Occurrence

	switch row.Type {
	case TypeTodo:
		var dueDate sql.NullString
		var dueAt sql.NullInt64
		var td Todo
		err := q.QueryRowContext(ctx, `SELECT status,due_date,due_at,due_tz FROM yice_todos WHERE item_id=?`, row.ID).
			Scan(&td.Status, &dueDate, &dueAt, &td.DueTZ)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		td.DueDate = scanNull(dueDate)
		if dueAt.Valid {
			v := formatMillis(dueAt.Int64)
			td.DueAt = &v
		}
		rule, err := loadRule(ctx, q, row.ID)
		if err != nil {
			return nil, err
		}
		exceptions, err := loadExceptions(ctx, q, row.ID)
		if err != nil {
			return nil, err
		}
		completions, err := loadCompletions(ctx, q, row.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, todoOccurrencesFromData(row, &td, rule, exceptions, completions, win)...)
	case TypeEvent:
		var startsAt, endsAt sql.NullInt64
		var startDate, endDate sql.NullString
		var allDayInt int
		var loc string
		var ev Event
		err := q.QueryRowContext(ctx, `SELECT starts_at,ends_at,start_date,end_date,all_day,tz,location FROM yice_events WHERE item_id=?`, row.ID).
			Scan(&startsAt, &endsAt, &startDate, &endDate, &allDayInt, &ev.TZ, &loc)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		ev.AllDay = allDayInt != 0
		ev.StartDate, ev.EndDate = scanNull(startDate), scanNull(endDate)
		if startsAt.Valid {
			v := formatMillis(startsAt.Int64)
			ev.StartsAt = &v
		}
		if endsAt.Valid {
			v := formatMillis(endsAt.Int64)
			ev.EndsAt = &v
		}
		rule, err := loadRule(ctx, q, row.ID)
		if err != nil {
			return nil, err
		}
		exceptions, err := loadExceptions(ctx, q, row.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, eventOccurrencesFromData(row, &ev, rule, exceptions, win)...)
	case TypeDiary:
		var diaryDate string
		if err := q.QueryRowContext(ctx, `SELECT diary_date FROM yice_diaries WHERE item_id=?`, row.ID).Scan(&diaryDate); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, nil
			}
			return nil, err
		}
		out = append(out, diaryOccurrencesFromData(row, diaryDate, ownerTimezone(ctx, q, row.OwnerID), win)...)
	case TypeLedgerEntry:
		var occurredDate string
		var voided sql.NullString
		if err := q.QueryRowContext(ctx, `SELECT occurred_date,voided_at FROM yice_ledger_entries WHERE item_id=?`, row.ID).Scan(&occurredDate, &voided); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, nil
			}
			return nil, err
		}
		le := &LedgerEntry{OccurredDate: occurredDate, VoidedAt: scanNull(voided)}
		out = append(out, ledgerOccurrencesFromData(row, le, ownerTimezone(ctx, q, row.OwnerID), win)...)
	case TypeMemo:
		out = append(out, memoOccurrencesFromData(row, ownerTimezone(ctx, q, row.OwnerID), win)...)
	case TypeSubscription:
		rowSub, err := loadItemRow(ctx, q, row.OwnerID, row.ID, true)
		if err != nil {
			return nil, err
		}
		sub, err := loadSubscription(ctx, q, rowSub)
		if err != nil {
			return nil, err
		}
		exceptions, err := loadExceptions(ctx, q, row.ID)
		if err != nil {
			return nil, err
		}
		// Load settled period keys.
		settled := map[string]bool{}
		srows, err := q.QueryContext(ctx, `SELECT period_key FROM yice_ledger_entries WHERE subscription_id=? AND period_key IS NOT NULL AND voided_at IS NULL`, row.ID)
		if err != nil {
			return nil, err
		}
		for srows.Next() {
			var k string
			if err := srows.Scan(&k); err != nil {
				srows.Close()
				return nil, err
			}
			settled[k] = true
		}
		srows.Close()
		out = append(out, subscriptionOccurrencesFromData(row, sub, exceptions, settled, win)...)
	}
	return out, nil
}

func loadExceptionsBulk(ctx context.Context, q dbTX, ids []string) (map[string]map[string]exceptionRow, error) {
	out := map[string]map[string]exceptionRow{}
	err := forEachIDChunk(ids, func(ph string, args []any) error {
		rows, err := q.QueryContext(ctx, `SELECT item_id,occurrence_key,action,override_starts_at,override_ends_at,override_start_date,override_end_date
			FROM yice_recurrence_exceptions WHERE item_id IN (`+ph+`)`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var itemID, key, action string
			var os, oe sql.NullInt64
			var osd, oed sql.NullString
			if err := rows.Scan(&itemID, &key, &action, &os, &oe, &osd, &oed); err != nil {
				return err
			}
			ex := exceptionRow{Action: action}
			if os.Valid {
				v := os.Int64
				ex.OverrideStarts = &v
			}
			if oe.Valid {
				v := oe.Int64
				ex.OverrideEnds = &v
			}
			ex.OverrideStartD = scanNull(osd)
			ex.OverrideEndD = scanNull(oed)
			if out[itemID] == nil {
				out[itemID] = map[string]exceptionRow{}
			}
			out[itemID][key] = ex
		}
		return rows.Err()
	})
	return out, err
}

func loadCompletionsBulk(ctx context.Context, q dbTX, ids []string) (map[string]map[string]bool, error) {
	out := map[string]map[string]bool{}
	err := forEachIDChunk(ids, func(ph string, args []any) error {
		rows, err := q.QueryContext(ctx, `SELECT item_id,occurrence_key FROM yice_todo_completions WHERE item_id IN (`+ph+`)`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var itemID, key string
			if err := rows.Scan(&itemID, &key); err != nil {
				return err
			}
			if out[itemID] == nil {
				out[itemID] = map[string]bool{}
			}
			out[itemID][key] = true
		}
		return rows.Err()
	})
	return out, err
}

func loadSettledPeriodsBulk(ctx context.Context, q dbTX, subIDs []string) (map[string]map[string]bool, error) {
	out := map[string]map[string]bool{}
	err := forEachIDChunk(subIDs, func(ph string, args []any) error {
		rows, err := q.QueryContext(ctx, `SELECT subscription_id,period_key FROM yice_ledger_entries
			WHERE subscription_id IN (`+ph+`) AND period_key IS NOT NULL AND voided_at IS NULL`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var subID, key string
			if err := rows.Scan(&subID, &key); err != nil {
				return err
			}
			if out[subID] == nil {
				out[subID] = map[string]bool{}
			}
			out[subID][key] = true
		}
		return rows.Err()
	})
	return out, err
}

// buildItemsOccurrencesBulk expands occurrences for a batch of items using
// shared bulk side-table queries instead of per-item SELECTs.
func buildItemsOccurrencesBulk(ctx context.Context, q dbTX, rows []*itemRow, win ExpandWindow) ([]*Occurrence, error) {
	if len(rows) == 0 {
		return nil, nil
	}
	var todoIDs, eventIDs, diaryIDs, ledgerIDs, subIDs, ruleIDs, exceptionIDs []string
	for _, r := range rows {
		if r == nil || r.DeletedAt != nil {
			continue
		}
		switch r.Type {
		case TypeTodo:
			todoIDs = append(todoIDs, r.ID)
			ruleIDs = append(ruleIDs, r.ID)
			exceptionIDs = append(exceptionIDs, r.ID)
		case TypeEvent:
			eventIDs = append(eventIDs, r.ID)
			ruleIDs = append(ruleIDs, r.ID)
			exceptionIDs = append(exceptionIDs, r.ID)
		case TypeDiary:
			diaryIDs = append(diaryIDs, r.ID)
		case TypeLedgerEntry:
			ledgerIDs = append(ledgerIDs, r.ID)
		case TypeSubscription:
			subIDs = append(subIDs, r.ID)
			exceptionIDs = append(exceptionIDs, r.ID)
		}
	}
	rules := map[string]*RecurrenceRule{}
	if len(ruleIDs) > 0 {
		var err error
		rules, err = loadRulesBulk(ctx, q, ruleIDs)
		if err != nil {
			return nil, err
		}
	}
	todos := map[string]*Todo{}
	if len(todoIDs) > 0 {
		var err error
		todos, err = loadTodoSidesBulk(ctx, q, todoIDs)
		if err != nil {
			return nil, err
		}
	}
	events := map[string]*Event{}
	if len(eventIDs) > 0 {
		var err error
		events, err = loadEventSidesBulk(ctx, q, eventIDs)
		if err != nil {
			return nil, err
		}
	}
	diaries := map[string]string{}
	if len(diaryIDs) > 0 {
		var err error
		diaries, err = loadDiaryDatesBulk(ctx, q, diaryIDs)
		if err != nil {
			return nil, err
		}
	}
	ledgers := map[string]*LedgerEntry{}
	if len(ledgerIDs) > 0 {
		var err error
		ledgers, err = loadLedgerSidesBulk(ctx, q, ledgerIDs)
		if err != nil {
			return nil, err
		}
	}
	subs := map[string]*Subscription{}
	if len(subIDs) > 0 {
		var err error
		subs, err = loadSubscriptionSidesBulk(ctx, q, subIDs)
		if err != nil {
			return nil, err
		}
	}
	exceptions := map[string]map[string]exceptionRow{}
	if len(exceptionIDs) > 0 {
		var err error
		exceptions, err = loadExceptionsBulk(ctx, q, exceptionIDs)
		if err != nil {
			return nil, err
		}
	}
	completions := map[string]map[string]bool{}
	if len(todoIDs) > 0 {
		var err error
		completions, err = loadCompletionsBulk(ctx, q, todoIDs)
		if err != nil {
			return nil, err
		}
	}
	settled := map[string]map[string]bool{}
	if len(subIDs) > 0 {
		var err error
		settled, err = loadSettledPeriodsBulk(ctx, q, subIDs)
		if err != nil {
			return nil, err
		}
	}
	tzCache := map[string]string{}
	tzFor := func(ownerID string) string {
		if tz, ok := tzCache[ownerID]; ok {
			return tz
		}
		tz := ownerTimezone(ctx, q, ownerID)
		tzCache[ownerID] = tz
		return tz
	}
	var out []*Occurrence
	for _, r := range rows {
		if r == nil || r.DeletedAt != nil {
			continue
		}
		switch r.Type {
		case TypeTodo:
			out = append(out, todoOccurrencesFromData(r, todos[r.ID], rules[r.ID], exceptions[r.ID], completions[r.ID], win)...)
		case TypeEvent:
			out = append(out, eventOccurrencesFromData(r, events[r.ID], rules[r.ID], exceptions[r.ID], win)...)
		case TypeDiary:
			if date, ok := diaries[r.ID]; ok {
				out = append(out, diaryOccurrencesFromData(r, date, tzFor(r.OwnerID), win)...)
			}
		case TypeLedgerEntry:
			out = append(out, ledgerOccurrencesFromData(r, ledgers[r.ID], tzFor(r.OwnerID), win)...)
		case TypeMemo:
			out = append(out, memoOccurrencesFromData(r, tzFor(r.OwnerID), win)...)
		case TypeSubscription:
			out = append(out, subscriptionOccurrencesFromData(r, subs[r.ID], exceptions[r.ID], settled[r.ID], win)...)
		}
	}
	return out, nil
}

func applyOverride(occ *Occurrence, ex exceptionRow) {
	if ex.OverrideStarts != nil && ex.OverrideEnds != nil {
		occ.TimeShape = TimeShapeInstant
		occ.StartDate, occ.EndDate = nil, nil
		sm := *ex.OverrideStarts
		occ.startsAtMs = &sm
		em := *ex.OverrideEnds
		occ.endsAtMs = &em
	} else if ex.OverrideStartD != nil && ex.OverrideEndD != nil {
		occ.TimeShape = TimeShapeDate
		occ.startsAtMs, occ.endsAtMs = nil, nil
		sd := *ex.OverrideStartD
		ed := *ex.OverrideEndD
		occ.StartDate, occ.EndDate = &sd, &ed
	}
}

func rollingWindow() ExpandWindow {
	now := time.Now().UTC()
	return ExpandWindow{
		FromDate: now.AddDate(-1, 0, 0).Format("2006-01-02"),
		ToDate:   now.AddDate(2, 0, 0).Format("2006-01-02"),
		FromMs:   now.AddDate(-1, 0, 0).UnixMilli(),
		ToMs:     now.AddDate(2, 0, 0).UnixMilli(),
	}
}

// refreshItemProjectionTx recomputes this item's occurrences in the rolling
// window [now-1y, now+2y] and increments projection_epoch.
func refreshItemProjectionTx(ctx context.Context, tx *sql.Tx, ownerID, itemID string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM yice_occurrences WHERE owner_id=? AND item_id=?`, ownerID, itemID); err != nil {
		return err
	}
	row, err := loadItemRow(ctx, tx, ownerID, itemID, true)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			_, err2 := bumpProjectionEpochTx(tx)
			return err2
		}
		return err
	}
	if row.DeletedAt == nil {
		occs, err := buildItemOccurrences(ctx, tx, row, rollingWindow())
		if err != nil {
			return err
		}
		for _, o := range occs {
			if err := insertOccurrenceTx(ctx, tx, o); err != nil {
				return err
			}
		}
	}
	_, err = bumpProjectionEpochTx(tx)
	return err
}

func insertOccurrenceTx(ctx context.Context, tx dbTX, o *Occurrence) error {
	var starts, ends *int64
	if o.TimeShape == TimeShapeInstant {
		starts = o.startsAtMs
		ends = o.endsAtMs
	}
	_, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO yice_occurrences(occurrence_key,owner_id,item_id,type,anchor_kind,time_shape,start_date,end_date,starts_at,ends_at,tz,state,source_rev)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		o.OccurrenceKey, o.OwnerID, o.ItemID, o.Type, o.AnchorKind, o.TimeShape, o.StartDate, o.EndDate,
		starts, ends, o.TZ, o.State, o.SourceRev)
	return err
}

const occCols = `o.occurrence_key,o.owner_id,o.item_id,o.type,o.anchor_kind,o.time_shape,o.start_date,o.end_date,o.starts_at,o.ends_at,o.tz,o.state,i.rev,COALESCE(i.title,'')`

func scanOccurrence(sc interface{ Scan(dest ...any) error }) (*Occurrence, error) {
	var o Occurrence
	var sd, ed sql.NullString
	var st, en sql.NullInt64
	err := sc.Scan(&o.OccurrenceKey, &o.OwnerID, &o.ItemID, &o.Type, &o.AnchorKind, &o.TimeShape, &sd, &ed, &st, &en, &o.TZ, &o.State, &o.SourceRev, &o.Title)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	o.StartDate = scanNull(sd)
	o.EndDate = scanNull(ed)
	if st.Valid {
		v := st.Int64
		o.startsAtMs = &v
		s := formatMillis(v)
		o.StartsAt = &s
	}
	if en.Valid {
		v := en.Int64
		o.endsAtMs = &v
		s := formatMillis(v)
		o.EndsAt = &s
	}
	return &o, nil
}

// QueryOccurrences returns the unified calendar/timeline projection.
// layers: event, todo, subscription (default on), occurred (default off).
func (s *Store) QueryOccurrences(ctx context.Context, ownerID string, fromMs, toMs int64, viewerTZ string, layers []string) ([]*Occurrence, error) {
	if fromMs >= toMs {
		return nil, invalidField("from", "from must be before to")
	}
	if toMs-fromMs > 366*24*time.Hour.Milliseconds() {
		return nil, invalidField("to", "query range must not exceed 1 year")
	}
	if viewerTZ == "" {
		viewerTZ = ownerTimezone(ctx, s.DB, ownerID)
	}
	if err := validateTZ(viewerTZ); err != nil {
		return nil, err
	}
	loc := loadLocation(viewerTZ)
	fromDate := time.UnixMilli(fromMs).In(loc).Format("2006-01-02")
	toDate := time.UnixMilli(toMs - 1).In(loc).Format("2006-01-02")

	layerSet := map[string]bool{}
	for _, l := range layers {
		switch strings.ToLower(strings.TrimSpace(l)) {
		case "event", "todo", "subscription", "occurred":
			layerSet[strings.ToLower(strings.TrimSpace(l))] = true
		case "":
		default:
			return nil, invalidField("layers", "unknown layer %q", l)
		}
	}
	if len(layerSet) == 0 {
		layerSet["event"] = true
		layerSet["todo"] = true
		layerSet["subscription"] = true
	}
	typeSet := map[string]bool{}
	if layerSet["event"] {
		typeSet[TypeEvent] = true
	}
	if layerSet["todo"] {
		typeSet[TypeTodo] = true
	}
	if layerSet["subscription"] {
		typeSet[TypeSubscription] = true
	}
	if layerSet["occurred"] {
		typeSet[TypeMemo] = true
		typeSet[TypeDiary] = true
		typeSet[TypeLedgerEntry] = true
	}
	typeList := make([]string, 0, len(typeSet))
	for t := range typeSet {
		typeList = append(typeList, t)
	}
	sort.Strings(typeList)

	now := time.Now().UTC()
	rollingFrom := now.AddDate(-1, 0, 0).UnixMilli()
	rollingTo := now.AddDate(2, 0, 0).UnixMilli()
	var out []*Occurrence
	if fromMs >= rollingFrom && toMs <= rollingTo {
		// Query stored read model.
		ph := make([]string, len(typeList))
		args := []any{ownerID}
		for i, t := range typeList {
			ph[i] = "?"
			args = append(args, t)
		}
		baseQ := `SELECT ` + occCols + ` FROM yice_occurrences o JOIN yice_items i ON i.id=o.item_id WHERE o.owner_id=? AND o.type IN (` + strings.Join(ph, ",") + `)`
		// Instant shape rows.
		iq := baseQ + ` AND o.time_shape='instant' AND o.starts_at >= ? AND o.starts_at < ? ORDER BY o.starts_at ASC, o.item_id ASC`
		iargs := append(append([]any{}, args...), fromMs, toMs)
		irows, err := s.DB.QueryContext(ctx, iq, iargs...)
		if err != nil {
			return nil, err
		}
		for irows.Next() {
			o, err := scanOccurrence(irows)
			if err != nil {
				irows.Close()
				return nil, err
			}
			out = append(out, o)
		}
		irows.Close()
		if err := irows.Err(); err != nil {
			return nil, err
		}
		// Date shape rows (local date semantics, no timezone drift).
		dq := baseQ + ` AND o.time_shape='date' AND o.start_date >= ? AND o.start_date <= ? ORDER BY o.start_date ASC, o.item_id ASC`
		dargs := append(append([]any{}, args...), fromDate, toDate)
		drows, err := s.DB.QueryContext(ctx, dq, dargs...)
		if err != nil {
			return nil, err
		}
		for drows.Next() {
			o, err := scanOccurrence(drows)
			if err != nil {
				drows.Close()
				return nil, err
			}
			out = append(out, o)
		}
		drows.Close()
		if err := drows.Err(); err != nil {
			return nil, err
		}
	} else {
		// Out-of-window range: expand on the fly without persisting, only
		// loading the requested item types and hydrating side tables in bulk.
		win := ExpandWindow{FromDate: fromDate, ToDate: addDaysDate(toDate, 1), FromMs: fromMs, ToMs: toMs}
		ph := make([]string, len(typeList))
		args := []any{ownerID}
		for i, t := range typeList {
			ph[i] = "?"
			args = append(args, t)
		}
		rows, err := s.DB.QueryContext(ctx, `SELECT `+prefixCols("i", itemCols)+` FROM yice_items i
			WHERE i.owner_id=? AND i.deleted_at IS NULL AND i.type IN (`+strings.Join(ph, ",")+`)`, args...)
		if err != nil {
			return nil, err
		}
		items, err := collectItemRows(rows)
		if err != nil {
			return nil, err
		}
		occs, err := buildItemsOccurrencesBulk(ctx, s.DB, items, win)
		if err != nil {
			return nil, err
		}
		out = append(out, occs...)
	}

	// Format instant pointers for JSON and sort in Go by viewer timezone.
	for _, o := range out {
		if o.startsAtMs != nil {
			s := formatMillis(*o.startsAtMs)
			o.StartsAt = &s
		}
		if o.endsAtMs != nil {
			s := formatMillis(*o.endsAtMs)
			o.EndsAt = &s
		}
	}
	priority := func(anchor string) int {
		switch anchor {
		case AnchorPlan:
			return 0
		case AnchorDue:
			return 1
		case AnchorDerived:
			return 2
		case AnchorOccurred:
			return 3
		}
		return 4
	}
	localDate := func(o *Occurrence) string {
		if o.TimeShape == TimeShapeDate && o.StartDate != nil {
			return *o.StartDate
		}
		if o.startsAtMs != nil {
			return time.UnixMilli(*o.startsAtMs).In(loc).Format("2006-01-02")
		}
		if o.StartDate != nil {
			return *o.StartDate
		}
		return ""
	}
	sort.SliceStable(out, func(i, j int) bool {
		di, dj := localDate(out[i]), localDate(out[j])
		if di != dj {
			return di < dj
		}
		fi := out[i].TimeShape == TimeShapeDate
		fj := out[j].TimeShape == TimeShapeDate
		if fi != fj {
			return fi
		}
		if !fi && out[i].startsAtMs != nil && out[j].startsAtMs != nil && *out[i].startsAtMs != *out[j].startsAtMs {
			return *out[i].startsAtMs < *out[j].startsAtMs
		}
		pi, pj := priority(out[i].AnchorKind), priority(out[j].AnchorKind)
		if pi != pj {
			return pi < pj
		}
		if out[i].ItemID != out[j].ItemID {
			return out[i].ItemID < out[j].ItemID
		}
		return out[i].OccurrenceKey < out[j].OccurrenceKey
	})
	if out == nil {
		out = []*Occurrence{}
	}
	return out, nil
}

// NextSubscriptionDueDate returns the next due date (>= today) for a subscription.
func NextSubscriptionDueDate(sub *Subscription) string {
	if sub == nil || sub.Status == "ended" {
		return ""
	}
	today := time.Now().UTC().Format("2006-01-02")
	win := ExpandWindow{
		FromDate: today,
		ToDate:   time.Now().UTC().AddDate(2, 0, 0).Format("2006-01-02"),
		FromMs:   time.Now().UTC().UnixMilli(),
		ToMs:     time.Now().UTC().AddDate(2, 0, 0).UnixMilli(),
	}
	dates := expandSubscriptionDates(sub, sub.Terms, win)
	if len(dates) > 0 {
		return dates[0].Date
	}
	return ""
}

// RecurrenceExceptionRow is an exported exception view.
type RecurrenceExceptionRow struct {
	ItemID         string  `json:"item_id"`
	OccurrenceKey  string  `json:"occurrence_key"`
	Action         string  `json:"action"`
	OverrideStarts *string `json:"override_starts_at,omitempty"`
	OverrideEnds   *string `json:"override_ends_at,omitempty"`
	OverrideStartD *string `json:"override_start_date,omitempty"`
	OverrideEndD   *string `json:"override_end_date,omitempty"`
	Rev            int64   `json:"rev"`
}

func (s *Store) ListRecurrenceExceptions(ctx context.Context, ownerID, itemID string) ([]RecurrenceExceptionRow, error) {
	q := `SELECT e.item_id,e.occurrence_key,e.action,e.override_starts_at,e.override_ends_at,e.override_start_date,e.override_end_date,e.rev
		FROM yice_recurrence_exceptions e JOIN yice_items i ON i.id=e.item_id WHERE i.owner_id=?`
	args := []any{ownerID}
	if itemID != "" {
		q += ` AND e.item_id=?`
		args = append(args, itemID)
	}
	q += ` ORDER BY e.item_id,e.occurrence_key`
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RecurrenceExceptionRow{}
	for rows.Next() {
		var r RecurrenceExceptionRow
		var os, oe sql.NullInt64
		var osd, oed sql.NullString
		if err := rows.Scan(&r.ItemID, &r.OccurrenceKey, &r.Action, &os, &oe, &osd, &oed, &r.Rev); err != nil {
			return nil, err
		}
		if os.Valid {
			s := formatMillis(os.Int64)
			r.OverrideStarts = &s
		}
		if oe.Valid {
			s := formatMillis(oe.Int64)
			r.OverrideEnds = &s
		}
		r.OverrideStartD = scanNull(osd)
		r.OverrideEndD = scanNull(oed)
		out = append(out, r)
	}
	return out, rows.Err()
}

// SubscriptionOccurrencesForExport expands subscription due dates in [fromDate, toExclusive).
func (s *Store) SubscriptionOccurrencesForExport(ctx context.Context, ownerID, subID, fromDate, toExclusive string) ([]string, error) {
	sub, err := s.GetSubscription(ctx, ownerID, subID)
	if err != nil {
		return nil, err
	}
	fromMs, _ := dateAtLocalMidnight(fromDate, "UTC")
	toMs, _ := dateAtLocalMidnight(toExclusive, "UTC")
	win := ExpandWindow{FromDate: fromDate, ToDate: toExclusive, FromMs: fromMs, ToMs: toMs}
	dates := expandSubscriptionDates(sub, sub.Terms, win)
	out := make([]string, 0, len(dates))
	for _, d := range dates {
		out = append(out, d.Date)
	}
	return out, nil
}

// ListTodoCompletions returns completion rows for export.
func (s *Store) ListTodoCompletions(ctx context.Context, ownerID, itemID string) ([]map[string]any, error) {
	q := `SELECT c.item_id,c.occurrence_key,c.completed_at,c.rev FROM yice_todo_completions c JOIN yice_items i ON i.id=c.item_id WHERE i.owner_id=?`
	args := []any{ownerID}
	if itemID != "" {
		q += ` AND c.item_id=?`
		args = append(args, itemID)
	}
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var itemID, key string
		var ms, rev int64
		if err := rows.Scan(&itemID, &key, &ms, &rev); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"item_id": itemID, "occurrence_key": key, "completed_at": formatMillis(ms), "rev": rev})
	}
	return out, rows.Err()
}

// ListItemTags returns tag relations for export.
func (s *Store) ListItemTags(ctx context.Context, ownerID string) ([]map[string]string, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT it.item_id,it.tag_id FROM yice_item_tags it JOIN yice_items i ON i.id=it.item_id WHERE i.owner_id=?`, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]string{}
	for rows.Next() {
		var itemID, tagID string
		if err := rows.Scan(&itemID, &tagID); err != nil {
			return nil, err
		}
		out = append(out, map[string]string{"item_id": itemID, "tag_id": tagID})
	}
	return out, rows.Err()
}

// RebuildAllOccurrences deletes and rebuilds the entire occurrence read model
// for an owner inside the rolling window (verifies rebuildability per v0.4).
func (s *Store) RebuildAllOccurrences(ctx context.Context, ownerID string) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM yice_occurrences WHERE owner_id=?`, ownerID); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT `+itemCols+` FROM yice_items WHERE owner_id=? AND deleted_at IS NULL`, ownerID)
		if err != nil {
			return err
		}
		items, err := collectItemRows(rows)
		if err != nil {
			return err
		}
		win := rollingWindow()
		for _, r := range items {
			occs, err := buildItemOccurrences(ctx, tx, r, win)
			if err != nil {
				return err
			}
			for _, o := range occs {
				if err := insertOccurrenceTx(ctx, tx, o); err != nil {
					return err
				}
			}
		}
		_, err = bumpProjectionEpochTx(tx)
		return err
	})
}

var _ = json.Marshal
