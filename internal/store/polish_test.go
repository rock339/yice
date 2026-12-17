package store

import (
	"context"
	"testing"
)

func TestPolishAuditAscAppliesAllFilters(t *testing.T) {
	st := newTestStore(t)
	u, _ := setupOwner(t, st)
	ctx := context.Background()
	rows := []AuditLog{
		{ActorType: "user", ActorID: u.ID, Action: "a.one", TargetType: "item", Result: "success"},
		{ActorType: "token", ActorID: "tok-1", Action: "a.two", TargetType: "item", Result: "failure"},
		{ActorType: "user", ActorID: u.ID, Action: "a.three", TargetType: "settings", Result: "success"},
	}
	for _, r := range rows {
		if err := st.AddAudit(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	got, err := st.ListAuditAsc(ctx, AuditFilter{ActorID: u.ID, TargetType: "item", Result: "success"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Action != "a.one" {
		t.Fatalf("filtered audit=%d rows: %+v", len(got), got)
	}
	got, err = st.ListAuditAsc(ctx, AuditFilter{TargetType: "item", Result: "failure"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Action != "a.two" {
		t.Fatalf("filtered audit=%d rows: %+v", len(got), got)
	}
}

func TestPolishValidHHMMRejectsTrailingGarbage(t *testing.T) {
	for _, s := range []string{"09:30", "23:59", "00:00"} {
		if !validHHMM(s) {
			t.Fatalf("validHHMM(%q)=false", s)
		}
	}
	for _, s := range []string{"24:00", "12:60", "12:3a", "1:30", "12-30", "ab:cd"} {
		if validHHMM(s) {
			t.Fatalf("validHHMM(%q)=true", s)
		}
	}
}
