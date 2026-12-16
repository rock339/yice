package store

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

var ErrUnsupportedRecurrence = errors.New("unsupported recurrence")
var ErrVersionConflict = errors.New("version conflict")
var ErrDiaryDateTaken = errors.New("diary date taken")
var ErrOccurrenceSettled = errors.New("occurrence already settled")
var ErrCursorExpired = errors.New("cursor expired")

var weekdayTokens = map[string]time.Weekday{
	"SU": time.Sunday, "MO": time.Monday, "TU": time.Tuesday, "WE": time.Wednesday,
	"TH": time.Thursday, "FR": time.Friday, "SA": time.Saturday,
}

var weekdayNames = map[time.Weekday]string{
	time.Sunday: "SU", time.Monday: "MO", time.Tuesday: "TU", time.Wednesday: "WE",
	time.Thursday: "TH", time.Friday: "FR", time.Saturday: "SA",
}

// NormalizeRule validates and normalizes an RRULE subset per v0.4.
func NormalizeRule(r *RecurrenceRule, defaultTZ, defaultPolicy string) (*RecurrenceRule, error) {
	if r == nil {
		return nil, nil
	}
	out := &RecurrenceRule{
		Freq:              strings.ToUpper(strings.TrimSpace(r.Freq)),
		Interval:          r.Interval,
		Byday:             append(BydayList{}, r.Byday...),
		Count:             r.Count,
		Until:             r.Until,
		TZ:                strings.TrimSpace(r.TZ),
		InvalidDatePolicy: strings.TrimSpace(r.InvalidDatePolicy),
	}
	switch out.Freq {
	case "DAILY", "WEEKLY", "MONTHLY", "YEARLY":
	default:
		return nil, fmt.Errorf("%w: FREQ must be DAILY|WEEKLY|MONTHLY|YEARLY", ErrUnsupportedRecurrence)
	}
	if out.Interval == 0 {
		out.Interval = 1
	}
	if out.Interval < 1 || out.Interval > 1000 {
		return nil, fmt.Errorf("%w: interval out of range", ErrUnsupportedRecurrence)
	}
	if out.Count != nil && out.Until != nil {
		return nil, fmt.Errorf("%w: COUNT and UNTIL are mutually exclusive", ErrUnsupportedRecurrence)
	}
	if out.Count != nil && (*out.Count < 1 || *out.Count > 100000) {
		return nil, fmt.Errorf("%w: invalid COUNT", ErrUnsupportedRecurrence)
	}
	if len(out.Byday) > 0 {
		if out.Freq != "WEEKLY" {
			return nil, fmt.Errorf("%w: BYDAY is only supported with WEEKLY", ErrUnsupportedRecurrence)
		}
		seen := map[string]bool{}
		clean := BydayList{}
		for _, d := range out.Byday {
			d = strings.ToUpper(strings.TrimSpace(d))
			if _, ok := weekdayTokens[d]; !ok {
				return nil, fmt.Errorf("%w: unsupported BYDAY %q (nth weekday is not supported)", ErrUnsupportedRecurrence, d)
			}
			if !seen[d] {
				seen[d] = true
				clean = append(clean, d)
			}
		}
		sort.Slice(clean, func(i, j int) bool {
			return (int(weekdayTokens[clean[i]])+6)%7 < (int(weekdayTokens[clean[j]])+6)%7
		})
		out.Byday = clean
	}
	if out.TZ == "" {
		out.TZ = defaultTZ
	}
	if out.TZ == "" {
		out.TZ = "Asia/Shanghai"
	}
	if err := validateTZ(out.TZ); err != nil {
		return nil, err
	}
	if out.Until != nil && strings.TrimSpace(*out.Until) != "" {
		u := strings.TrimSpace(*out.Until)
		if strings.Contains(u, "T") || strings.Contains(u, ":") {
			ms, err := parseMillis(u)
			if err != nil {
				return nil, fmt.Errorf("%w: invalid UNTIL", ErrUnsupportedRecurrence)
			}
			s := formatMillis(ms)
			out.Until = &s
		} else {
			if err := validateDate(u); err != nil {
				return nil, fmt.Errorf("%w: invalid UNTIL", ErrUnsupportedRecurrence)
			}
			out.Until = &u
		}
	} else {
		out.Until = nil
	}
	if out.InvalidDatePolicy == "" {
		out.InvalidDatePolicy = defaultPolicy
	}
	if out.InvalidDatePolicy == "" {
		out.InvalidDatePolicy = "skip"
	}
	if out.InvalidDatePolicy != "skip" && out.InvalidDatePolicy != "clamp" {
		return nil, fmt.Errorf("%w: invalid_date_policy must be skip or clamp", ErrUnsupportedRecurrence)
	}
	return out, nil
}

func bydayString(byday BydayList) string { return strings.Join(byday, ",") }

func parseByday(s string) BydayList {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make(BydayList, 0, len(parts))
	for _, p := range parts {
		p = strings.ToUpper(strings.TrimSpace(p))
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// GeneratedOccurrence is the raw expansion output before exceptions/completions.
type GeneratedOccurrence struct {
	LocalKey   string // local wall-clock key without timezone
	TimeShape  string // "date" | "instant"
	Date       string // local date YYYY-MM-DD
	StartDate  string
	EndDate    string // exclusive for date shape
	StartsAtMs int64  // for instant; for date shape local midnight (ordering only)
	EndsAtMs   int64
	HasEnd     bool
}

type ExpandWindow struct {
	FromDate string // inclusive YYYY-MM-DD (local)
	ToDate   string // exclusive YYYY-MM-DD (local)
	FromMs   int64  // inclusive UTC ms
	ToMs     int64  // exclusive UTC ms
}

func ruleContains(rule *RecurrenceRule, localDate string, startMs int64) bool {
	if rule.Until == nil {
		return true
	}
	u := *rule.Until
	if strings.Contains(u, "T") {
		um, err := parseMillis(u)
		return err != nil || startMs <= um
	}
	return localDate <= u
}

// ExpandRule expands a recurrence rule (or single occurrence when rule==nil)
// anchored at baseDate (date shape) or baseMs (instant shape).
func ExpandRule(rule *RecurrenceRule, baseDate string, baseMs int64, allDay bool, durDays int, durMs int64, tz string, win ExpandWindow) []GeneratedOccurrence {
	loc := time.UTC
	if rule != nil {
		loc = loadLocation(rule.TZ)
	} else if tz != "" {
		loc = loadLocation(tz)
	}

	mk := func(localDate string, startMs int64) GeneratedOccurrence {
		if allDay {
			endDate := addDaysDate(localDate, durDays)
			if durDays <= 0 {
				endDate = addDaysDate(localDate, 1)
			}
			midnight, _ := dateAtLocalMidnight(localDate, loc.String())
			return GeneratedOccurrence{
				LocalKey: localDate, TimeShape: TimeShapeDate, Date: localDate,
				StartDate: localDate, EndDate: endDate, StartsAtMs: midnight,
			}
		}
		return GeneratedOccurrence{
			LocalKey:   time.UnixMilli(startMs).In(loc).Format("2006-01-02T15:04:05"),
			TimeShape:  TimeShapeInstant,
			Date:       time.UnixMilli(startMs).In(loc).Format("2006-01-02"),
			StartsAtMs: startMs,
			EndsAtMs:   startMs + durMs,
			HasEnd:     durMs > 0,
		}
	}

	var baseLocalDate string
	var hour, minute, sec int
	if allDay {
		if baseDate == "" {
			return nil
		}
		baseLocalDate = baseDate
	} else {
		baseLocal := time.UnixMilli(baseMs).In(loc)
		baseLocalDate = baseLocal.Format("2006-01-02")
		hour, minute, sec = baseLocal.Clock()
	}

	atDate := func(date string) (int64, time.Time) {
		if allDay {
			ms, _ := dateAtLocalMidnight(date, loc.String())
			return ms, time.UnixMilli(ms).In(loc)
		}
		d, _ := time.Parse("2006-01-02", date)
		t := time.Date(d.Year(), d.Month(), d.Day(), hour, minute, sec, 0, loc)
		return t.UTC().UnixMilli(), t
	}

	inWindow := func(g GeneratedOccurrence) bool {
		if g.TimeShape == TimeShapeDate {
			return g.Date >= win.FromDate && g.Date < win.ToDate
		}
		return g.StartsAtMs >= win.FromMs && g.StartsAtMs < win.ToMs
	}

	if rule == nil {
		ms, _ := atDate(baseLocalDate)
		if !allDay {
			ms = baseMs
		}
		g := mk(baseLocalDate, ms)
		if inWindow(g) {
			return []GeneratedOccurrence{g}
		}
		return nil
	}

	policy := rule.InvalidDatePolicy
	var out []GeneratedOccurrence
	emitted := 0
	baseLocalMs := int64(0)
	if !allDay {
		baseLocalMs = baseMs
	}
	const maxEmitted = 5000
	const maxIter = 200000

	emit := func(localDate string, ms int64) bool {
		if allDay {
			if localDate < baseLocalDate {
				return true
			}
		} else if ms < baseLocalMs {
			return true
		}
		if !ruleContains(rule, localDate, ms) {
			return false
		}
		emitted++
		g := mk(localDate, ms)
		if inWindow(g) && len(out) < maxEmitted {
			out = append(out, g)
		}
		if rule.Count != nil && emitted >= *rule.Count {
			return false
		}
		if g.TimeShape == TimeShapeDate {
			return localDate < win.ToDate
		}
		return ms < win.ToMs
	}

	switch rule.Freq {
	case "DAILY":
		b, _ := time.Parse("2006-01-02", baseLocalDate)
		for k := 0; k < maxIter; k++ {
			date := b.AddDate(0, 0, k*rule.Interval).Format("2006-01-02")
			ms, _ := atDate(date)
			if !emit(date, ms) {
				break
			}
		}
	case "WEEKLY":
		byday := rule.Byday
		if len(byday) == 0 {
			wt, _ := time.Parse("2006-01-02", baseLocalDate)
			byday = BydayList{weekdayNames[wt.Weekday()]}
		}
		baseT, _ := time.Parse("2006-01-02", baseLocalDate)
		offset := (int(baseT.Weekday()) + 6) % 7
		weekStart := baseT.AddDate(0, 0, -offset)
	loop:
		for w := 0; w < maxIter; w++ {
			week := weekStart.AddDate(0, 0, 7*w*rule.Interval)
			for _, wdName := range byday {
				wd, ok := weekdayTokens[wdName]
				if !ok {
					continue
				}
				dayOffset := (int(wd) + 6) % 7
				date := week.AddDate(0, 0, dayOffset).Format("2006-01-02")
				ms, _ := atDate(date)
				if allDay {
					if date < baseLocalDate {
						continue
					}
				} else if ms < baseLocalMs {
					continue
				}
				if !emit(date, ms) {
					break loop
				}
			}
		}
	case "MONTHLY":
		bt, _ := time.Parse("2006-01-02", baseLocalDate)
		y, m, day := bt.Date()
		for k := 0; k < maxIter; k++ {
			totalM := (int(m) - 1) + k*rule.Interval
			yy := y + totalM/12
			mm := time.Month(totalM%12 + 1)
			lastDay := time.Date(yy, mm+1, 0, 0, 0, 0, 0, time.UTC).Day()
			dd := day
			if dd > lastDay {
				if policy == "skip" {
					continue
				}
				dd = lastDay
			}
			date := time.Date(yy, mm, dd, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
			ms, _ := atDate(date)
			if !emit(date, ms) {
				break
			}
		}
	case "YEARLY":
		bt, _ := time.Parse("2006-01-02", baseLocalDate)
		y, m, day := bt.Date()
		for k := 0; k < maxIter; k++ {
			yy := y + k*rule.Interval
			lastDay := time.Date(yy, m+1, 0, 0, 0, 0, 0, time.UTC).Day()
			dd := day
			if dd > lastDay {
				if policy == "skip" {
					continue
				}
				dd = lastDay
			}
			date := time.Date(yy, m, dd, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
			ms, _ := atDate(date)
			if !emit(date, ms) {
				break
			}
		}
	}
	return out
}
