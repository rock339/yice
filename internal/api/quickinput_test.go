package api

import (
	"testing"
	"time"
)

func hasMissing(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

func TestQuickInputRejectsNonexistentDates(t *testing.T) {
	now := time.Date(2026, 12, 17, 1, 0, 0, 0, time.UTC)

	// ISO date that does not exist must not be accepted or normalized.
	res := parseQuickInput("2026-02-31 交报告", now, "Asia/Shanghai")
	cand := res.Candidates[0]
	if _, ok := cand.Fields["due_date"]; ok {
		t.Fatalf("invalid ISO date accepted: %+v", cand.Fields)
	}
	if !hasMissing(cand.Missing, "due_date_or_due_at") {
		t.Fatalf("invalid ISO date should report missing due date: %+v", cand)
	}
	if got := cand.Fields["title"]; got != "2026-02-31 交报告" {
		t.Fatalf("invalid date text should stay in title, got %q", got)
	}

	// Valid ISO date still parses.
	res = parseQuickInput("2026-02-28 交报告", now, "Asia/Shanghai")
	if got := res.Candidates[0].Fields["due_date"]; got != "2026-02-28" {
		t.Fatalf("valid ISO date due_date=%v", got)
	}

	// Chinese month/day that does not exist must not be normalized to 3月3日.
	res = parseQuickInput("2月31日 开会", now, "Asia/Shanghai")
	cand = res.Candidates[0]
	if _, ok := cand.Fields["due_date"]; ok {
		t.Fatalf("2月31日 accepted: %+v", cand.Fields)
	}
	if _, ok := cand.Fields["start_date"]; ok {
		t.Fatalf("2月31日 accepted as event: %+v", cand.Fields)
	}
	if !hasMissing(cand.Missing, "due_date_or_due_at") {
		t.Fatalf("2月31日 missing list=%v", cand.Missing)
	}

	// Leap day is accepted only in a leap year.
	res = parseQuickInput("2月29日 开会", now, "Asia/Shanghai")
	if _, ok := res.Candidates[0].Fields["due_date"]; ok {
		t.Fatalf("2月29日 accepted in non-leap year: %+v", res.Candidates[0].Fields)
	}
	leapNow := time.Date(2028, 1, 1, 1, 0, 0, 0, time.UTC)
	res = parseQuickInput("2月29日 开会", leapNow, "Asia/Shanghai")
	if got := res.Candidates[0].Fields["due_date"]; got != "2028-02-29" {
		t.Fatalf("leap day in 2028 due_date=%v", got)
	}
}
