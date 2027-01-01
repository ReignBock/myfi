package accounts_test

import (
	"slices"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
)

func TestIncome(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-15")
	joint := f.syncedAccount(f.jordan, accounts.KindChecking, "Joint")
	f.share(joint, f.casey, accounts.RightsView)
	add := func(acct int64, in accounts.PaySourceInput) accounts.PaySource {
		t.Helper()
		p, err := f.svc.AddPaySource(f.ctx, f.jordan, acct, in)
		f.check(err)
		return p
	}
	// Dec 20 is a Sunday: Salary comes on Friday the 18th.
	salary := add(f.everyday, accounts.PaySourceInput{Name: "Salary", Amount: 250000, Schedule: "semimonthly", Day1: 5, Day2: 20, StartOn: day("2026-11-05")})
	// It ended on Dec 11, so December holds two of its payments.
	add(f.everyday, accounts.PaySourceInput{Name: "Old job", Amount: 10000, Schedule: "weekly", StartOn: day("2026-12-04"), StoppedOn: ptr(day("2026-12-12"))})
	add(joint, accounts.PaySourceInput{Name: "Rent in", Amount: 90000, Schedule: "monthly", Day1: 1, StartOn: day("2027-06-01")})

	in, err := f.svc.Income(f.ctx, f.jordan)
	f.check(err)
	var names []string
	for _, s := range in.Sources {
		names = append(names, s.Name)
	}
	if !slices.Equal(names, []string{"Salary", "Rent in", "Old job"}) {
		t.Fatalf("sources = %v", names)
	}
	first := in.Sources[0]
	if !first.NextOn.Equal(day("2026-12-18")) || first.NextPlanned == nil || !first.NextPlanned.Equal(day("2026-12-20")) || !first.CanEdit {
		t.Fatalf("Salary = %+v", first)
	}
	if later := in.Sources[1]; !later.NextOn.Equal(day("2027-06-01")) || later.NextPlanned != nil || later.AccountName != "Joint" {
		t.Fatalf("Rent in = %+v", later)
	}
	if in.Sources[2].NextOn != nil {
		t.Fatalf("Old job = %+v, want no next date", in.Sources[2])
	}
	// Salary on Dec 4 and 18, Old job on Dec 4 and 11.
	if in.MonthTotal != 520000 || in.MonthCount != 4 {
		t.Fatalf("month = %d in %d", in.MonthTotal, in.MonthCount)
	}

	// A deposit linked to the next date moves on to the one after it.
	f.tx(f.everyday, "2026-12-15", 250000, "ACME PAYROLL")
	f.suggestRun(f.jordan)
	in, err = f.svc.Income(f.ctx, f.jordan)
	f.check(err)
	if got := in.Sources[0]; got.ID != salary.ID || !got.NextOn.Equal(day("2027-01-05")) {
		t.Fatalf("after its deposit, Salary = %+v", got)
	}

	// Others see the income of accounts shared with them, and only that.
	theirs, err := f.svc.Income(f.ctx, f.casey)
	f.check(err)
	if len(theirs.Sources) != 1 || theirs.Sources[0].Name != "Rent in" || theirs.Sources[0].CanEdit || theirs.MonthCount != 0 {
		t.Fatalf("Casey's income = %+v", theirs)
	}
	for who, want := range map[string]int{"casey": 1, "riley": 0} {
		id := f.casey
		if who == "riley" {
			id = f.riley
		}
		h, err := f.svc.IncomeHistory(f.ctx, id, 0, 50)
		f.check(err)
		if len(h) != want {
			t.Fatalf("%s reads %d changes, want %d", who, len(h), want)
		}
	}
	if _, err := f.svc.IncomeHistory(f.ctx, f.jordan, 0, 101); validationField(err) != "limit" {
		t.Fatalf("limit 101 = %v", err)
	}
}

// Pay moved off a weekend is expected, late and matched on the day it moved to.
func TestPayMovedOffAWeekend(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-19")
	f.salary(func(in *accounts.PaySourceInput) { in.ClosedDay = "before" })
	paid := f.tx(f.everyday, "2026-12-18", 250000, "ACME PAYROLL")
	f.suggestRun(f.jordan)
	f.isPay(paid, "2026-12-18")
}

func TestPreviewPay(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-15")
	pays, err := f.svc.PreviewPay(f.ctx, f.jordan, accounts.PaySourceInput{Schedule: "biweekly", StartOn: day("2026-12-13")})
	f.check(err)
	var got []string
	for _, p := range pays {
		got = append(got, p.On.Format("2006-01-02")+" "+p.Planned.Format("2006-01-02"))
	}
	if !slices.Equal(got, []string{"2026-12-24 2026-12-27", "2027-01-08 2027-01-10", "2027-01-22 2027-01-24"}) {
		t.Fatalf("dates = %v", got)
	}
	stop := accounts.PaySourceInput{Schedule: "monthly", Day1: 20, StartOn: day("2026-12-01"), StoppedOn: ptr(day("2027-01-01"))}
	if pays, err = f.svc.PreviewPay(f.ctx, f.jordan, stop); err != nil || len(pays) != 1 {
		t.Fatalf("stopping pay = %v, %v", pays, err)
	}
	if _, err := f.svc.PreviewPay(f.ctx, f.jordan, accounts.PaySourceInput{Schedule: "monthly", StartOn: day("2026-12-01")}); validationField(err) != "day1" {
		t.Fatalf("no day = %v", err)
	}
	if n := f.count(`pay_sources`); n != 0 {
		t.Fatalf("a preview saved %d pay sources", n)
	}
}
