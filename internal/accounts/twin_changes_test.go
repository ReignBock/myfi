package accounts_test

import (
	"fmt"
	"math/rand"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

// TestChangesOfOneDayAreOne: two accounts have the same payments, split and details. On some
// days one of them gets extra changes of its details before the last one, which the other
// gets alone. A member can change how an entry of both is split before that one. Everything that people see of them stays equal, in a random order for each
// seed.
//
// MYFI_TEST_TWO_PAYER_RUNS sets how many orders run.
func TestChangesOfOneDayAreOne(t *testing.T) {
	t.Parallel()
	runs := int64(12)
	if n, err := strconv.ParseInt(os.Getenv("MYFI_TEST_TWO_PAYER_RUNS"), 10, 64); err == nil {
		runs = n
	}
	for seed := range runs {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			twinsInOrder(t, seed)
		})
	}
}

func twinsInOrder(t *testing.T, seed int64) {
	f := newLinkFixture(t)
	r := rand.New(rand.NewSource(seed)) //nolint:gosec // the same orders on every run
	kind := []string{accounts.KindLoan, accounts.KindPromotion, accounts.KindLoan, accounts.KindPromotion, accounts.KindCard, accounts.KindPromotion}[seed%6]
	today := day("2026-12-10")
	f.moveTo("2026-12-10")
	if r.Intn(4) > 0 {
		f.days(f.jordan, [][]int{{1, 15}, {1}, {10}}[r.Intn(3)]...)
	}
	added := []string{"2025-11-20", "2026-09-05", "2026-10-20", "2026-12-08"}[r.Intn(4)]
	owed := []money.Cents{25000000, 300000}[r.Intn(2)]
	terms := mortgageTerms
	terms.DueDay, terms.PaymentCents = []int{5, 15, 31}[r.Intn(3)], cents(25000)
	switch kind {
	case accounts.KindPromotion:
		terms = accounts.Details{DueDay: terms.DueDay, PaymentCents: cents(25000), PromoEndOn: ptr(day([]string{"2026-12-25", "2027-01-15", "2027-05-25"}[r.Intn(3)])),
			PostPromoRateBP: ptr(money.RateBP(2499)), PayoffDays: ptr(3)}
	case accounts.KindCard:
		terms = accounts.Details{DueDay: terms.DueDay, RateBP: 2499, MinPaymentCents: cents(3500), CardPayment: accounts.CardPaymentDueDate}
	}
	log := []string{kind, added, fmt.Sprint("due day ", terms.DueDay)}
	var twins [2]int64
	for i := range twins {
		twins[i] = f.syncedAccount(f.jordan, kind, fmt.Sprint("Twin ", i))
		f.addedOn(twins[i], added)
		f.share(twins[i], f.casey, accounts.RightsView)
		f.balance(twins[i], day(added).AddDate(0, -2, 0).Format(time.DateOnly), -owed)
		f.enter(twins[i], terms)
	}
	set := func(account int64, d accounts.Details) string {
		if err := f.svc.SetDetails(f.ctx, f.jordan, account, d); err != nil {
			return err.Error()
		}
		return ""
	}
	state := func(account int64) string {
		var out []string
		for _, who := range []money.PersonID{f.jordan, f.casey} {
			for _, d := range f.dueFor(who, account) {
				out = append(out, fmt.Sprintf("%s payoff %v: %d of %d, overdue %v, marked %v, mark offered %v", d.DueOn.Format(time.DateOnly), d.Payoff, d.Paid, d.Amount, d.Overdue, d.Handled, d.Movable))
			}
		}
		out = append(out, f.entryAmounts(f.billOf(account))...)
		return strings.Join(append(out, f.entrySplits(f.billOf(account))...), "\n    ")
	}
	same := func() {
		t.Helper()
		if a, b := state(twins[0]), state(twins[1]); a != b {
			t.Fatalf("with the extra changes\n    %s\nwithout\n    %s\nlog %s", a, b, strings.Join(log, "\n    "))
		}
	}
	other := func(d accounts.Details) accounts.Details {
		switch n := r.Intn(3); {
		case n == 0 && kind == accounts.KindPromotion:
			d.PromoEndOn = ptr(day([]string{"2026-12-01", "2026-12-19", "2026-12-25", "2027-01-15", "2027-05-25"}[r.Intn(5)]))
		case n == 0 && kind == accounts.KindCard:
			d.CardPayment, d.PaymentCents = accounts.CardPaymentAmount, cents(20000)
		case n == 1 && kind != accounts.KindCard:
			d.PaymentCents = cents([]money.Cents{25000, 30000, 10000}[r.Intn(3)])
		default:
			d.DueDay = []int{1, 5, 12, 20, 28, 31}[r.Intn(6)]
		}
		return d
	}
	water, err := f.sp.CreateBillType(f.ctx, f.casey, f.group, "Water", []money.Portion{{Person: f.jordan, BP: 5000}, {Person: f.casey, BP: 5000}})
	f.check(err)
	// changeEntry has Casey change how a due date that both accounts share is split.
	changeEntry := func() {
		on := f.entryDays(f.billOf(twins[0]))
		theirs := f.entryDays(f.billOf(twins[1]))
		on = slices.DeleteFunc(on, func(d time.Time) bool { return !slices.ContainsFunc(theirs, d.Equal) })
		if len(on) == 0 {
			return
		}
		d, in := on[r.Intn(len(on))], splits.EntryChange{}
		switch r.Intn(3) {
		case 0:
			in.Payer = &f.casey
		case 1:
			in.BillTypeID = &water.ID
		default:
			in.Portions = []money.Portion{{Person: f.jordan, BP: 7000}, {Person: f.casey, BP: 3000}}
		}
		log = append(log, fmt.Sprintf("Casey changes %s: %+v", d.Format(time.DateOnly), in))
		for _, a := range twins {
			if _, err := f.svc.UpdateDue(f.ctx, f.casey, f.billOf(a), d, accounts.DueInput{Split: in}); err != nil {
				log = append(log, err.Error())
			}
		}
	}
	for range 14 {
		switch n := r.Intn(8); {
		case n < 2:
			on, amount := today.AddDate(0, 0, -r.Intn(60)).Format(time.DateOnly), []money.Cents{25000, 25000, 10000}[r.Intn(3)]
			log = append(log, fmt.Sprintf("%d paid on %s", amount, on))
			for _, a := range twins {
				f.pay(a, on, amount)
			}
		case n == 2 && kind != accounts.KindCard:
			from := f.halves(today.AddDate(0, 0, r.Intn(50)-20).Format(time.DateOnly))
			log = append(log, "split from "+from.FromOn.Format(time.DateOnly))
			for _, a := range twins {
				_, _ = f.svc.SplitBill(f.ctx, f.jordan, f.billOf(a), from)
			}
		case n == 3:
			if past := slices.DeleteFunc(f.dueFor(f.jordan, twins[1]), func(d accounts.Due) bool { return !d.Overdue }); len(past) > 0 {
				d := past[r.Intn(len(past))]
				log = append(log, "mark "+d.DueOn.Format(time.DateOnly))
				for _, a := range twins {
					f.check(f.svc.MarkHandled(f.ctx, f.jordan, a, d.DueOn, accounts.DueItem{Payoff: d.Payoff}))
				}
			}
		case n == 4:
			today = today.AddDate(0, 0, 1+r.Intn(9))
			log = append(log, "today is "+today.Format(time.DateOnly))
			f.moveTo(today.Format(time.DateOnly))
			f.generate()
		default:
			last := other(terms)
			for range 1 + r.Intn(3) {
				extra := other(terms)
				log = append(log, fmt.Sprintf("extra: due day %d, payment %v, end %v: %s", extra.DueDay, deref(extra.PaymentCents), extra.PromoEndOn, set(twins[0], extra)))
			}
			if r.Intn(3) == 0 {
				changeEntry()
			}
			a, b := set(twins[0], last), set(twins[1], last)
			log = append(log, fmt.Sprintf("last: due day %d, payment %v, end %v: %s", last.DueDay, deref(last.PaymentCents), last.PromoEndOn, b))
			if a != b {
				t.Fatalf("the last change gives %q and %q\nlog %s", a, b, strings.Join(log, "\n    "))
			}
			if b != "" { // refused, so an extra one would stay
				set(twins[0], terms)
			} else {
				terms = last
			}
			same()
			today = today.AddDate(0, 0, 1) // the next change is one of another day
			log = append(log, "today is "+today.Format(time.DateOnly))
			f.moveTo(today.Format(time.DateOnly))
			f.generate()
		}
		same()
	}
}

// entryDays returns the scheduled dates of a bill's due dates that have an entry.
func (f *linkFixture) entryDays(bill int64) []time.Time {
	f.t.Helper()
	var out []time.Time
	f.check(f.db.QueryRow(f.ctx, `select coalesce(array_agg(d.scheduled_on order by d.scheduled_on), '{}') from bill_dues d
		join split_entries e on e.bill_due_id = d.id and e.deleted_at is null where d.bill_id = $1`, bill).Scan(&out))
	return out
}

func deref(c *money.Cents) money.Cents {
	if c == nil {
		return 0
	}
	return *c
}
