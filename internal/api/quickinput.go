package api

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

const quickParserVersion = "1"

var (
	reISODate    = regexp.MustCompile(`\d{4}-\d{2}-\d{2}`)
	reCNMonthDay = regexp.MustCompile(`(\d{1,2})月(\d{1,2})[日号]?`)
	reTime       = regexp.MustCompile(`(?:(上午|下午|晚上|早上|中午)\s*)?(\d{1,2})[:：](\d{2})`)
	reAmountCur  = regexp.MustCompile(`[¥￥$]\s*(\d+(?:\.\d{1,2})?)`)
	reAmount     = regexp.MustCompile(`(\d+(?:\.\d{1,2})?)`)
)

func parseMinor(s string) (int64, bool) {
	parts := strings.SplitN(s, ".", 2)
	major, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return 0, false
	}
	var minor int64
	if len(parts) == 2 {
		frac := parts[1]
		if len(frac) == 1 {
			frac += "0"
		}
		minor, _ = strconv.ParseInt(frac[:2], 10, 64)
	}
	return major*100 + minor, true
}

func cnWeekday(s string) (time.Weekday, bool) {
	switch s {
	case "一":
		return time.Monday, true
	case "二":
		return time.Tuesday, true
	case "三":
		return time.Wednesday, true
	case "四":
		return time.Thursday, true
	case "五":
		return time.Friday, true
	case "六":
		return time.Saturday, true
	case "日", "天":
		return time.Sunday, true
	}
	return 0, false
}

func nextWeekday(base time.Time, target time.Weekday, nextWeek bool) time.Time {
	offset := (int(target) - int(base.Weekday()) + 7) % 7
	if nextWeek {
		offset += 7
		if offset == 7 {
			offset = 7
		}
	}
	if target == base.Weekday() && !nextWeek {
		offset = 0
	}
	return base.AddDate(0, 0, offset)
}

func parseQuickInput(text string, now time.Time, tz string) quickResult {
	loc, _ := time.LoadLocation(tz)
	localNow := now.In(loc)
	orig := strings.TrimSpace(text)
	explicitType := ""
	lower := strings.ToLower(orig)
	for _, p := range []struct {
		prefix string
		typ    string
	}{
		{"/todo", "todo"}, {"/t", "todo"},
		{"/memo", "memo"}, {"/m", "memo"},
		{"/diary", "diary"}, {"/d", "diary"},
		{"/event", "event"}, {"/e", "event"},
		{"/ledger", "ledger_entry"}, {"/l", "ledger_entry"},
	} {
		if strings.HasPrefix(lower, p.prefix) && (len(orig) == len(p.prefix) || orig[len(p.prefix)] == ' ' || orig[len(p.prefix)] == '\t') {
			explicitType = p.typ
			orig = strings.TrimSpace(orig[len(p.prefix):])
			break
		}
	}
	work := orig
	fields := map[string]any{"tz": tz}
	missing := []string{}

	// Date parsing.
	date := ""
	if m := reISODate.FindString(work); m != "" {
		if _, err := time.Parse("2006-01-02", m); err == nil {
			date = m
			work = strings.Replace(work, m, " ", 1)
		}
	} else if m := reCNMonthDay.FindStringSubmatch(work); m != nil {
		mo, _ := strconv.Atoi(m[1])
		d, _ := strconv.Atoi(m[2])
		if mo >= 1 && mo <= 12 && d >= 1 && d <= 31 {
			t := time.Date(localNow.Year(), time.Month(mo), d, 0, 0, 0, 0, loc)
			// time.Date normalizes impossible dates (e.g. 2月31日 -> 3月3日);
			// only accept dates that round-trip to the same month/day.
			if int(t.Month()) == mo && t.Day() == d {
				date = t.Format("2006-01-02")
				work = strings.Replace(work, m[0], " ", 1)
			}
		}
	} else {
		rel := []struct {
			word string
			days int
		}{{"大后天", 3}, {"今天", 0}, {"明天", 1}, {"后天", 2}, {"昨天", -1}}
		for _, r := range rel {
			if strings.Contains(work, r.word) {
				date = localNow.AddDate(0, 0, r.days).Format("2006-01-02")
				work = strings.Replace(work, r.word, " ", 1)
				break
			}
		}
		if date == "" {
			// 下周X / 这周X / 周X / 星期X
			re := regexp.MustCompile(`(下|这)?(?:周|星期)([一二三四五六日天])`)
			if m := re.FindStringSubmatch(work); m != nil {
				if wd, ok := cnWeekday(m[2]); ok {
					next := m[1] == "下"
					t := nextWeekday(time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, loc), wd, next)
					date = t.Format("2006-01-02")
					work = strings.Replace(work, m[0], " ", 1)
				}
			}
		}
	}

	// Time parsing.
	timeStr := ""
	if m := reTime.FindStringSubmatch(work); m != nil {
		h, _ := strconv.Atoi(m[2])
		mi, _ := strconv.Atoi(m[3])
		switch m[1] {
		case "下午", "晚上":
			if h < 12 {
				h += 12
			}
		case "中午":
			if h < 11 {
				h += 12
			}
		case "上午", "早上":
			if h == 12 {
				h = 0
			}
		}
		if h >= 0 && h < 24 && mi >= 0 && mi < 60 {
			timeStr = strconv.Itoa(h) + ":" + m[3]
			work = strings.Replace(work, m[0], " ", 1)
		}
	}

	// Recurrence keywords.
	var rec map[string]any
	switch {
	case strings.Contains(work, "每天") || strings.Contains(work, "每日"):
		rec = map[string]any{"freq": "DAILY", "interval": 1, "tz": tz, "invalid_date_policy": "skip"}
		work = strings.NewReplacer("每天", " ", "每日", " ").Replace(work)
	case strings.Contains(work, "每周") || strings.Contains(work, "每星期"):
		rec = map[string]any{"freq": "WEEKLY", "interval": 1, "tz": tz, "invalid_date_policy": "skip"}
		work = strings.NewReplacer("每周", " ", "每星期", " ").Replace(work)
	case strings.Contains(work, "每月"):
		rec = map[string]any{"freq": "MONTHLY", "interval": 1, "tz": tz, "invalid_date_policy": "skip"}
		work = strings.Replace(work, "每月", " ", 1)
	case strings.Contains(work, "每年"):
		rec = map[string]any{"freq": "YEARLY", "interval": 1, "tz": tz, "invalid_date_policy": "skip"}
		work = strings.Replace(work, "每年", " ", 1)
	case strings.Contains(work, "工作日"):
		rec = map[string]any{"freq": "WEEKLY", "interval": 1, "byday": []string{"MO", "TU", "WE", "TH", "FR"}, "tz": tz, "invalid_date_policy": "skip"}
		work = strings.Replace(work, "工作日", " ", 1)
	}

	// Amount parsing.
	var amount *int64
	currency := "CNY"
	if m := reAmountCur.FindStringSubmatch(work); m != nil {
		if v, ok := parseMinor(m[1]); ok {
			amount = &v
			if strings.HasPrefix(m[0], "$") {
				currency = "USD"
			}
			work = strings.Replace(work, m[0], " ", 1)
		}
	} else if (explicitType == "ledger_entry" || strings.ContainsAny(orig, "¥￥$")) && len(work) > 0 {
		if m := reAmount.FindStringSubmatch(work); m != nil {
			if v, ok := parseMinor(m[1]); ok {
				amount = &v
				work = strings.Replace(work, m[0], " ", 1)
			}
		}
	}

	title := strings.TrimSpace(strings.NewReplacer("  ", " ").Replace(work))
	if title == "" {
		title = strings.TrimSpace(orig)
	}

	typ := explicitType
	confidence := 0.95
	if typ == "" {
		confidence = 0.65
		if amount != nil {
			typ = "ledger_entry"
		} else if date != "" && timeStr != "" {
			typ = "event"
		} else if date != "" && rec != nil {
			typ = "event"
		} else if strings.Contains(orig, "日记") {
			typ = "diary"
		} else {
			typ = "todo"
		}
	}
	fields["title"] = title
	fields["type"] = typ
	if amount != nil {
		fields["amount_minor"] = *amount
		fields["currency"] = currency
		fields["direction"] = "expense"
	}
	if rec != nil {
		fields["recurrence"] = rec
	}

	switch typ {
	case "todo":
		fields["status"] = "open"
		fields["due_tz"] = tz
		if date != "" {
			if timeStr != "" {
				if t, err := time.ParseInLocation("2006-01-02 15:04", date+" "+timeStr, loc); err == nil {
					fields["due_at"] = t.UTC().Format(time.RFC3339)
				}
			} else {
				fields["due_date"] = date
			}
		}
		if rec == nil && date == "" && timeStr == "" {
			missing = append(missing, "due_date_or_due_at")
		}
	case "event":
		fields["all_day"] = false
		if date != "" && timeStr == "" {
			fields["all_day"] = true
			fields["start_date"] = date
			fields["end_date"] = addDays(date, 1)
		} else if date != "" && timeStr != "" {
			if t, err := time.ParseInLocation("2006-01-02 15:04", date+" "+timeStr, loc); err == nil {
				fields["starts_at"] = t.UTC().Format(time.RFC3339)
				fields["ends_at"] = t.Add(time.Hour).UTC().Format(time.RFC3339)
			}
		} else {
			missing = append(missing, "starts_at")
		}
	case "diary":
		if date == "" {
			date = localNow.Format("2006-01-02")
		}
		fields["diary_date"] = date
	case "ledger_entry":
		if amount == nil {
			missing = append(missing, "amount_minor")
		}
		if date == "" {
			date = localNow.Format("2006-01-02")
		}
		fields["occurred_date"] = date
		fields["currency"] = currency
		fields["direction"] = "expense"
	case "memo":
		// title/body only
	}
	if title == "" {
		missing = append(missing, "title")
	}
	if len(missing) > 0 {
		confidence -= 0.25
		if confidence < 0.1 {
			confidence = 0.1
		}
	}
	return quickResult{
		ParserVersion: quickParserVersion,
		Candidates: []quickCandidate{{
			Type: typ, Confidence: confidence, Fields: fields, Missing: missing, RemainingText: title,
		}},
	}
}
