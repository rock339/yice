// Package export renders v0.4 user exports: JSON archive with manifest,
// ledger/subscriptions/todos CSV, and range-scoped iCalendar.
package export

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"yice/internal/store"
	"yice/internal/version"
)

const (
	JSONFormatVersion = "yice.export.v1"
	ProgramVersion    = version.Version
)

type Manifest struct {
	Format         string            `json:"format"`
	Version        string            `json:"version"`
	ExportedAt     string            `json:"exported_at"`
	IncludeDeleted bool              `json:"include_deleted"`
	Counts         map[string]int    `json:"counts"`
	Checksums      map[string]string `json:"checksums"`
}

type ExportDoc struct {
	Manifest Manifest       `json:"manifest"`
	Data     map[string]any `json:"data"`
}

// WriteJSON writes the full user export with a versioned manifest + counts +
// checksums. It never includes passwords, sessions, tokens, SMTP/Bark secrets
// or audit logs.
func WriteJSON(ctx context.Context, s *store.Store, ownerID string, includeDeleted bool, w io.Writer) error {
	items, err := s.ExportAllItems(ctx, ownerID, includeDeleted)
	if err != nil {
		return fmt.Errorf("export items: %w", err)
	}
	lists, err := s.ListLists(ctx, ownerID, true)
	if err != nil {
		return err
	}
	accounts, err := s.ListAccounts(ctx, ownerID, true)
	if err != nil {
		return err
	}
	categories, err := s.ListCategories(ctx, ownerID, true)
	if err != nil {
		return err
	}
	tags, err := s.ListTags(ctx, ownerID, true)
	if err != nil {
		return err
	}
	itemTags, err := s.ListItemTags(ctx, ownerID)
	if err != nil {
		return err
	}
	reminders, err := s.ListReminders(ctx, ownerID, "", includeDeleted)
	if err != nil {
		return err
	}
	exceptions, err := s.ListRecurrenceExceptions(ctx, ownerID, "")
	if err != nil {
		return err
	}
	completions, err := s.ListTodoCompletions(ctx, ownerID, "")
	if err != nil {
		return err
	}
	attachments, err := s.ListAllAttachments(ctx, ownerID, includeDeleted)
	if err != nil {
		return err
	}
	user, err := s.GetUserByID(ctx, ownerID)
	if err != nil {
		return err
	}
	data := map[string]any{
		"user": map[string]any{
			"id": user.ID, "username": user.Username, "email": user.Email,
			"created_at": user.CreatedAt, "updated_at": user.UpdatedAt,
		},
		"items":                 items,
		"lists":                 lists,
		"accounts":              accounts,
		"categories":            categories,
		"tags":                  tags,
		"item_tags":             itemTags,
		"reminders":             reminders,
		"recurrence_exceptions": exceptions,
		"todo_completions":      completions,
		"attachments":           attachments,
	}
	dataJSON, err := json.Marshal(data)
	if err != nil {
		return err
	}
	counts := map[string]int{
		"items": len(items), "lists": len(lists), "accounts": len(accounts), "categories": len(categories),
		"tags": len(tags), "item_tags": len(itemTags), "reminders": len(reminders),
		"recurrence_exceptions": len(exceptions), "todo_completions": len(completions),
		"attachments": len(attachments),
	}
	manifest := Manifest{
		Format: JSONFormatVersion, Version: ProgramVersion, ExportedAt: store.Now(),
		IncludeDeleted: includeDeleted, Counts: counts,
		Checksums: map[string]string{"data_sha256": store.SHA256Hex(dataJSON)},
	}
	manifestJSON, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	// Emit the already-marshaled data directly instead of re-encoding the whole
	// document (avoids a second full serialization buffer for large exports).
	if _, err := io.WriteString(w, `{"manifest":`); err != nil {
		return err
	}
	if _, err := w.Write(manifestJSON); err != nil {
		return err
	}
	if _, err := io.WriteString(w, `,"data":`); err != nil {
		return err
	}
	if _, err := w.Write(dataJSON); err != nil {
		return err
	}
	_, err = io.WriteString(w, "}\n")
	return err
}

func formatAmount(minor int64) string {
	neg := minor < 0
	if neg {
		minor = -minor
	}
	s := fmt.Sprintf("%d.%02d", minor/100, minor%100)
	if neg {
		return "-" + s
	}
	return s
}

// csvSafe escapes spreadsheet formula injection prefixes, including leading
// whitespace (spaces/tabs/full-width spaces) that spreadsheets ignore when
// parsing a cell as a formula.
func csvSafe(s string) string {
	if s == "" {
		return s
	}
	first, _ := utf8.DecodeRuneInString(s)
	if first == '\t' || first == '\r' || first == '\n' {
		return "'" + s
	}
	trimmed := strings.TrimLeftFunc(s, unicode.IsSpace)
	if trimmed == "" {
		return s
	}
	r, _ := utf8.DecodeRuneInString(trimmed)
	if strings.ContainsRune("=+-@", r) {
		return "'" + s
	}
	return s
}

func dictNames(accounts []*store.Account, categories []*store.Category, lists []*store.List, tags []*store.Tag) (map[string]string, map[string]string, map[string]string, map[string]string) {
	am := map[string]string{}
	for _, a := range accounts {
		am[a.ID] = a.Name
	}
	cm := map[string]string{}
	for _, c := range categories {
		cm[c.ID] = c.Name
	}
	lm := map[string]string{}
	for _, l := range lists {
		lm[l.ID] = l.Name
	}
	tm := map[string]string{}
	for _, t := range tags {
		tm[t.ID] = t.Name
	}
	return am, cm, lm, tm
}

func allItemsTyped(ctx context.Context, s *store.Store, ownerID string) ([]*store.Todo, []*store.Subscription, []*store.LedgerEntry, error) {
	raw, err := s.ExportAllItems(ctx, ownerID, false)
	if err != nil {
		return nil, nil, nil, err
	}
	var todos []*store.Todo
	var subs []*store.Subscription
	var ledgers []*store.LedgerEntry
	for _, it := range raw {
		switch v := it.(type) {
		case *store.Todo:
			todos = append(todos, v)
		case *store.Subscription:
			subs = append(subs, v)
		case *store.LedgerEntry:
			ledgers = append(ledgers, v)
		}
	}
	return todos, subs, ledgers, nil
}

// WriteLedgerCSV writes ledger_entries.csv.
func WriteLedgerCSV(ctx context.Context, s *store.Store, ownerID string, w io.Writer) error {
	_, subs, ledgers, err := allItemsTyped(ctx, s, ownerID)
	if err != nil {
		return err
	}
	accounts, _ := s.ListAccounts(ctx, ownerID, true)
	categories, _ := s.ListCategories(ctx, ownerID, true)
	lists, _ := s.ListLists(ctx, ownerID, true)
	tags, _ := s.ListTags(ctx, ownerID, true)
	am, cm, _, _ := dictNames(accounts, categories, lists, tags)
	subTitle := map[string]string{}
	for _, sub := range subs {
		subTitle[sub.ID] = sub.Title
	}
	sort.SliceStable(ledgers, func(i, j int) bool {
		if ledgers[i].OccurredDate != ledgers[j].OccurredDate {
			return ledgers[i].OccurredDate < ledgers[j].OccurredDate
		}
		return ledgers[i].CreatedAt < ledgers[j].CreatedAt
	})
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"occurred_date", "direction", "amount", "currency", "account", "category", "note", "subscription", "period_key", "voided_at"})
	for _, e := range ledgers {
		acc, cat, sub := "", "", ""
		if e.AccountID != nil {
			acc = am[*e.AccountID]
			if acc == "" {
				acc = *e.AccountID
			}
		}
		if e.CategoryID != nil {
			cat = cm[*e.CategoryID]
			if cat == "" {
				cat = *e.CategoryID
			}
		}
		if e.SubscriptionID != nil {
			sub = subTitle[*e.SubscriptionID]
			if sub == "" {
				sub = *e.SubscriptionID
			}
		}
		note := e.Title
		if e.BodyMD != "" {
			if note != "" {
				note += " "
			}
			note += e.BodyMD
		}
		row := []string{
			e.OccurredDate, e.Direction, formatAmount(e.AmountMinor), e.Currency,
			csvSafe(acc), csvSafe(cat), csvSafe(note), csvSafe(sub), ptrVal(e.PeriodKey), ptrVal(e.VoidedAt),
		}
		if err := cw.Write(row); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// WriteSubscriptionsCSV writes subscriptions.csv.
func WriteSubscriptionsCSV(ctx context.Context, s *store.Store, ownerID string, w io.Writer) error {
	_, subs, _, err := allItemsTyped(ctx, s, ownerID)
	if err != nil {
		return err
	}
	sort.SliceStable(subs, func(i, j int) bool { return subs[i].StartDate < subs[j].StartDate })
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"title", "amount", "currency", "cycle", "next_due", "status"})
	for _, sub := range subs {
		amount, currency, cycle := "0.00", "CNY", ""
		if sub.CurrentTerm != nil {
			amount = formatAmount(sub.CurrentTerm.AmountMinor)
			currency = sub.CurrentTerm.Currency
			cycle = sub.CurrentTerm.Freq
			if sub.CurrentTerm.Interval > 1 {
				cycle = fmt.Sprintf("%sx%d", cycle, sub.CurrentTerm.Interval)
			}
		}
		nextDue := store.NextSubscriptionDueDate(sub)
		row := []string{csvSafe(sub.Title), amount, currency, cycle, nextDue, sub.Status}
		if err := cw.Write(row); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// WriteTodosCSV writes todos.csv.
func WriteTodosCSV(ctx context.Context, s *store.Store, ownerID string, w io.Writer) error {
	todos, _, _, err := allItemsTyped(ctx, s, ownerID)
	if err != nil {
		return err
	}
	lists, _ := s.ListLists(ctx, ownerID, true)
	accounts, _ := s.ListAccounts(ctx, ownerID, true)
	categories, _ := s.ListCategories(ctx, ownerID, true)
	tags, _ := s.ListTags(ctx, ownerID, true)
	_, _, lm, tm := dictNames(accounts, categories, lists, tags)
	sort.SliceStable(todos, func(i, j int) bool { return todos[i].CreatedAt < todos[j].CreatedAt })
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"title", "list", "status", "due", "priority", "tags", "completed_at"})
	for _, t := range todos {
		listName := ""
		if t.ListID != nil {
			listName = lm[*t.ListID]
			if listName == "" {
				listName = *t.ListID
			}
		}
		due := ""
		if t.DueDate != nil {
			due = *t.DueDate
		} else if t.DueAt != nil {
			due = *t.DueAt
		}
		tagNames := make([]string, 0, len(t.TagIDs))
		for _, id := range t.TagIDs {
			if n := tm[id]; n != "" {
				tagNames = append(tagNames, n)
			} else {
				tagNames = append(tagNames, id)
			}
		}
		row := []string{
			csvSafe(t.Title), csvSafe(listName), t.Status, due, strconv.Itoa(t.Priority),
			csvSafe(strings.Join(tagNames, ";")), ptrVal(t.CompletedAt),
		}
		if err := cw.Write(row); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// ---- iCalendar ----

func icsEscape(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\n", `\n`)
	s = strings.ReplaceAll(s, ",", `\,`)
	s = strings.ReplaceAll(s, ";", `\;`)
	return s
}

func foldLine(line string) string {
	const limit = 75
	if len(line) <= limit {
		return line
	}
	var b strings.Builder
	count := 0
	for _, r := range line {
		n := len(string(r))
		if count+n > limit {
			b.WriteString("\r\n ")
			count = 1
		}
		b.WriteRune(r)
		count += n
	}
	return b.String()
}

func parseDateParam(s string) (time.Time, error) {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: invalid date %q", store.ErrInvalid, s)
	}
	return t, nil
}

func parseTsMillis(s string) int64 {
	ms, _ := store.ParseMillisForExport(s)
	return ms
}

// VTIMEZONE emits one observance per offset transition in the range years.
func buildVTimezone(tz string, startYear, endYear int) []string {
	loc := store.LoadLocationForExport(tz)
	lines := []string{"BEGIN:VTIMEZONE", "TZID:" + tz}
	// Find transitions by scanning hourly over the years.
	start := time.Date(startYear, 1, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(endYear+1, 1, 1, 0, 0, 0, 0, time.UTC)
	prevTime := start
	_, prevOff := prevTime.In(loc).Zone()
	type trans struct {
		at   time.Time
		from int
		to   int
		name string
	}
	var transitions []trans
	step := time.Hour
	for t := start.Add(step); t.Before(end); t = t.Add(step) {
		_, off := t.In(loc).Zone()
		if off != prevOff {
			name, _ := t.In(loc).Zone()
			transitions = append(transitions, trans{at: t, from: prevOff, to: off, name: name})
			prevOff = off
		}
	}
	if len(transitions) == 0 {
		cc := time.Date(startYear, 1, 1, 0, 0, 0, 0, loc)
		abbr, off := cc.Zone()
		lines = append(lines,
			"BEGIN:STANDARD",
			"DTSTART:19700101T000000",
			"TZOFFSETFROM:"+formatOffset(off),
			"TZOFFSETTO:"+formatOffset(off),
			"TZNAME:"+abbr,
			"END:STANDARD",
		)
	} else {
		for _, tr := range transitions {
			kind := "STANDARD"
			if tr.to > tr.from {
				kind = "DAYLIGHT"
			}
			localBefore := tr.at.Add(time.Duration(tr.from) * time.Second).UTC()
			lines = append(lines,
				"BEGIN:"+kind,
				"DTSTART:"+localBefore.Format("20060102T150405"),
				"TZOFFSETFROM:"+formatOffset(tr.from),
				"TZOFFSETTO:"+formatOffset(tr.to),
				"TZNAME:"+tr.name,
				"END:"+kind,
			)
		}
	}
	lines = append(lines, "END:VTIMEZONE")
	return lines
}

func formatOffset(sec int) string {
	sign := "+"
	if sec < 0 {
		sign = "-"
		sec = -sec
	}
	return fmt.Sprintf("%s%02d%02d", sign, sec/3600, (sec%3600)/60)
}

func localDateKey(occKey, itemID string) string {
	suffix := ":" + itemID
	if strings.HasSuffix(occKey, suffix) {
		return strings.TrimSuffix(occKey, suffix)
	}
	return occKey
}

func icsLocalDateTime(ms int64, loc *time.Location) string {
	return time.UnixMilli(ms).In(loc).Format("20060102T150405")
}

func icsDateFromKey(localKey string, loc *time.Location) (string, bool) {
	// localKey is either YYYY-MM-DD or YYYY-MM-DDTHH:MM:SS
	if len(localKey) == 10 {
		return strings.ReplaceAll(localKey, "-", ""), true
	}
	if len(localKey) >= 19 {
		t, err := time.ParseInLocation("2006-01-02T15:04:05", localKey[:19], loc)
		if err == nil {
			return t.UTC().Format("20060102T150405"), false
		}
	}
	return strings.ReplaceAll(localKey, "-", ""), true
}

// WriteICS writes a range-scoped iCalendar feed:
//   - events: VEVENT with RRULE + EXDATE (skip) + RECURRENCE-ID (override)
//   - todos: VTODO with DUE
//   - subscriptions: clamped independent all-day VEVENT instances
func WriteICS(ctx context.Context, s *store.Store, ownerID, fromDate, toDateInclusive string, w io.Writer) error {
	fromT, err := parseDateParam(fromDate)
	if err != nil {
		return err
	}
	toT, err := parseDateParam(toDateInclusive)
	if err != nil {
		return err
	}
	if toT.Before(fromT) {
		return fmt.Errorf("%w: to must not be before from", store.ErrInvalid)
	}
	if toT.Sub(fromT) > 731*24*time.Hour {
		return fmt.Errorf("%w: ical range must not exceed 2 years", store.ErrInvalid)
	}
	toExclusive := toT.AddDate(0, 0, 1)
	toExclusiveDate := toExclusive.Format("2006-01-02")
	fromMs := fromT.UTC().UnixMilli()
	toMs := toExclusive.UTC().UnixMilli()

	raw, err := s.ExportAllItems(ctx, ownerID, false)
	if err != nil {
		return err
	}
	usedTZ := map[string]bool{}
	nowStamp := time.Now().UTC().Format("20060102T150405Z")
	var body []string
	for _, it := range raw {
		switch v := it.(type) {
		case *store.Event:
			loc := store.LoadLocationForExport(v.TZ)
			uid := v.ID + "@yice"
			if v.AllDay {
				sd := ""
				ed := ""
				if v.StartDate != nil {
					sd = *v.StartDate
				}
				if v.EndDate != nil {
					ed = *v.EndDate
				} else {
					ed = store.AddDaysForExport(sd, 1)
				}
				// Intersect [sd, ed) with [from, toExclusive)
				if ed <= fromDate || sd >= toExclusiveDate {
					continue
				}
				usedTZ[v.TZ] = true
				body = append(body, "BEGIN:VEVENT", "UID:"+uid, "DTSTAMP:"+nowStamp,
					"DTSTART;VALUE=DATE:"+strings.ReplaceAll(sd, "-", ""),
					"DTEND;VALUE=DATE:"+strings.ReplaceAll(ed, "-", ""),
					"SUMMARY:"+icsEscape(v.Title), "SEQUENCE:"+strconv.FormatInt(v.Rev, 10))
				if v.Location != "" {
					body = append(body, "LOCATION:"+icsEscape(v.Location))
				}
				if v.Recurrence != nil {
					body = append(body, "RRULE:"+ruleToICS(v.Recurrence))
				}
			} else {
				if v.StartsAt == nil || v.EndsAt == nil {
					continue
				}
				startsMs := parseTsMillis(*v.StartsAt)
				endsMs := parseTsMillis(*v.EndsAt)
				// For recurring events, include if series may intersect range.
				if v.Recurrence == nil && (endsMs <= fromMs || startsMs >= toMs) {
					continue
				}
				usedTZ[v.TZ] = true
				body = append(body, "BEGIN:VEVENT", "UID:"+uid, "DTSTAMP:"+nowStamp,
					"DTSTART;TZID="+v.TZ+":"+icsLocalDateTime(startsMs, loc),
					"DTEND;TZID="+v.TZ+":"+icsLocalDateTime(endsMs, loc),
					"SUMMARY:"+icsEscape(v.Title), "SEQUENCE:"+strconv.FormatInt(v.Rev, 10))
				if v.Location != "" {
					body = append(body, "LOCATION:"+icsEscape(v.Location))
				}
				if v.Recurrence != nil {
					body = append(body, "RRULE:"+ruleToICS(v.Recurrence))
				}
			}
			if v.BodyMD != "" {
				body = append(body, "DESCRIPTION:"+icsEscape(v.BodyMD))
			}
			body = append(body, "END:VEVENT")
			// Exceptions: EXDATE for skip; RECURRENCE-ID VEVENT for override.
			excs, _ := s.ListRecurrenceExceptions(ctx, ownerID, v.ID)
			for _, ex := range excs {
				localKey := localDateKey(ex.OccurrenceKey, v.ID)
				if ex.Action == "skip" {
					if v.AllDay {
						d := strings.ReplaceAll(localKey, "-", "")
						if len(d) > 8 {
							d = d[:8]
						}
						body = append(body, "EXDATE;VALUE=DATE:"+d)
					} else {
						d, isDate := icsDateFromKey(localKey, loc)
						if isDate {
							body = append(body, "EXDATE;VALUE=DATE:"+d)
						} else {
							body = append(body, "EXDATE;TZID="+v.TZ+":"+d)
						}
					}
				} else if ex.Action == "override" {
					body = append(body, "BEGIN:VEVENT", "UID:"+uid, "DTSTAMP:"+nowStamp,
						"SEQUENCE:"+strconv.FormatInt(v.Rev, 10), "SUMMARY:"+icsEscape(v.Title))
					if v.BodyMD != "" {
						body = append(body, "DESCRIPTION:"+icsEscape(v.BodyMD))
					}
					if v.Location != "" {
						body = append(body, "LOCATION:"+icsEscape(v.Location))
					}
					if v.AllDay {
						orig, _ := icsDateFromKey(localKey, loc)
						orig = orig[:8]
						body = append(body, "RECURRENCE-ID;VALUE=DATE:"+orig)
						if ex.OverrideStartD != nil && ex.OverrideEndD != nil {
							body = append(body, "DTSTART;VALUE=DATE:"+strings.ReplaceAll(*ex.OverrideStartD, "-", ""))
							body = append(body, "DTEND;VALUE=DATE:"+strings.ReplaceAll(*ex.OverrideEndD, "-", ""))
						}
					} else {
						orig, _ := icsDateFromKey(localKey, loc)
						body = append(body, "RECURRENCE-ID;TZID="+v.TZ+":"+orig)
						if ex.OverrideStarts != nil && ex.OverrideEnds != nil {
							body = append(body, "DTSTART;TZID="+v.TZ+":"+icsLocalDateTime(parseTsMillis(*ex.OverrideStarts), loc))
							body = append(body, "DTEND;TZID="+v.TZ+":"+icsLocalDateTime(parseTsMillis(*ex.OverrideEnds), loc))
						}
					}
					body = append(body, "END:VEVENT")
				}
			}
		case *store.Todo:
			// Export todos with due dates in range as VTODO.
			var dueLine string
			if v.DueDate != nil && *v.DueDate >= fromDate && *v.DueDate <= toDateInclusive {
				dueLine = "DUE;VALUE=DATE:" + strings.ReplaceAll(*v.DueDate, "-", "")
			} else if v.DueAt != nil {
				ms := parseTsMillis(*v.DueAt)
				if ms >= fromMs && ms < toMs {
					loc := store.LoadLocationForExport(v.DueTZ)
					usedTZ[v.DueTZ] = true
					dueLine = "DUE;TZID=" + v.DueTZ + ":" + icsLocalDateTime(ms, loc)
				}
			}
			if dueLine == "" && v.Recurrence == nil {
				continue
			}
			body = append(body, "BEGIN:VTODO", "UID:"+v.ID+"@yice", "DTSTAMP:"+nowStamp,
				"SUMMARY:"+icsEscape(v.Title))
			if v.BodyMD != "" {
				body = append(body, "DESCRIPTION:"+icsEscape(v.BodyMD))
			}
			if dueLine != "" {
				body = append(body, dueLine)
			}
			if v.Recurrence != nil {
				body = append(body, "RRULE:"+ruleToICS(v.Recurrence))
			}
			if v.Status == "done" {
				body = append(body, "STATUS:COMPLETED")
			} else {
				body = append(body, "STATUS:NEEDS-ACTION")
			}
			if v.Priority > 0 {
				p := 9
				switch v.Priority {
				case 1:
					p = 1
				case 2:
					p = 5
				}
				body = append(body, "PRIORITY:"+strconv.Itoa(p))
			}
			body = append(body, "END:VTODO")
		case *store.Subscription:
			if v.Status == "ended" {
				// still export occurrences up to end_date
			}
			dates, err := s.SubscriptionOccurrencesForExport(ctx, ownerID, v.ID, fromDate, toExclusiveDate)
			if err != nil || len(dates) == 0 {
				continue
			}
			usedTZ[v.TZ] = true
			for _, d := range dates {
				body = append(body, "BEGIN:VEVENT",
					"UID:"+v.ID+"-"+d+"@yice", "DTSTAMP:"+nowStamp,
					"DTSTART;VALUE=DATE:"+strings.ReplaceAll(d, "-", ""),
					"DTEND;VALUE=DATE:"+strings.ReplaceAll(store.AddDaysForExport(d, 1), "-", ""),
					"SUMMARY:"+icsEscape("订阅到期: "+v.Title),
					"SEQUENCE:"+strconv.FormatInt(v.Rev, 10),
					"END:VEVENT")
			}
		}
	}
	lines := []string{"BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//yice//yice//CN", "CALSCALE:GREGORIAN", "METHOD:PUBLISH"}
	if len(usedTZ) > 0 {
		tzs := make([]string, 0, len(usedTZ))
		for tz := range usedTZ {
			tzs = append(tzs, tz)
		}
		sort.Strings(tzs)
		for _, tz := range tzs {
			lines = append(lines, buildVTimezone(tz, fromT.Year(), toT.Year())...)
		}
	}
	lines = append(lines, body...)
	lines = append(lines, "END:VCALENDAR")
	for _, l := range lines {
		if _, err := io.WriteString(w, foldLine(l)+"\r\n"); err != nil {
			return err
		}
	}
	return nil
}

func ruleToICS(r *store.RecurrenceRule) string {
	parts := []string{"FREQ=" + strings.ToUpper(r.Freq)}
	if r.Interval > 1 {
		parts = append(parts, "INTERVAL="+strconv.Itoa(r.Interval))
	}
	if len(r.Byday) > 0 {
		parts = append(parts, "BYDAY="+strings.Join(r.Byday, ","))
	}
	if r.Count != nil {
		parts = append(parts, "COUNT="+strconv.Itoa(*r.Count))
	}
	if r.Until != nil && *r.Until != "" {
		u := *r.Until
		if strings.Contains(u, "T") {
			ms := parseTsMillis(u)
			// UTC UNTIL
			parts = append(parts, "UNTIL="+time.UnixMilli(ms).UTC().Format("20060102T150405Z"))
		} else {
			parts = append(parts, "UNTIL="+strings.ReplaceAll(u, "-", ""))
		}
	}
	return strings.Join(parts, ";")
}

func ptrVal(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

var _ = json.Marshal
