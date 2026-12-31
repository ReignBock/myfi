package accounts_test

import (
	"errors"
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
	"github.com/ReignBock/myfi/internal/months"
)

// TestPaidInAnyOrder: a loan, a card or a promotion is paid, corrected, marked, planned,
// split and given other details in a random order for each seed. It checks these rules:
//
//   - A change of details makes no due date overdue that was not, and no paid one unpaid or
//     gone. It lists no past month that nobody owed.
//   - The due dates never have more paid of them than was linked.
//   - Paid has the paid rows of the bills' pages, for everyone who sees the account.
//   - A step and its undo leave the due dates as they were.
//
// MYFI_TEST_TWO_PAYER_RUNS sets how many orders run.
func TestPaidInAnyOrder(t *testing.T) {
	t.Parallel()
	runs := int64(18)
	if n, err := strconv.ParseInt(os.Getenv("MYFI_TEST_TWO_PAYER_RUNS"), 10, 64); err == nil {
		runs = n
	}
	for seed := range runs {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			paidInOrder(t, seed)
		})
	}
}

// paidOrder is one run of TestPaidInAnyOrder.
type paidOrder struct {
	*linkFixture
	r       *rand.Rand
	account int64
	kind    string
	terms   accounts.Details
	today   time.Time
	split   bool // a group has shared the bill, so other tests have its rules
	seen    map[months.Month]bool
	log     []string
}

func (o *paidOrder) fail(format string, args ...any) {
	o.t.Helper()
	o.t.Fatalf("%s\nlog %s", fmt.Sprintf(format, args...), strings.Join(o.log, "\n    "))
}

// try makes a change that can be refused, and nothing else.
func (o *paidOrder) try(name string, act func() error) bool {
	o.t.Helper()
	err := act()
	var conflict *accounts.ConflictError
	var invalid *accounts.ValidationError
	if o.log = append(o.log, fmt.Sprintf("%s: %v", name, err)); err != nil && !isNotFound(err) && !errors.As(err, &conflict) && !errors.As(err, &invalid) {
		o.fail("%s: %v", name, err)
	}
	return err == nil
}

func settledDue(d accounts.Due) bool { return d.Covered || d.Handled }

// state is what Jordan sees of the due dates.
func (o *paidOrder) state() string {
	o.t.Helper()
	var out []string
	for _, d := range o.dueFor(o.jordan, o.account) {
		out = append(out, fmt.Sprintf("%s payoff %v extra %v: %d of %d, handled %v", d.DueOn.Format(time.DateOnly), d.Payoff, d.OnFinanceDay, d.Paid, d.Amount, d.Handled))
	}
	_, dues := o.readBill(o.jordan, o.billOf(o.account))
	for _, d := range dues {
		out = append(out, "page "+dueText(0, d))
	}
	return strings.Join(out, "\n    ")
}

// step makes a change, and then takes it back and makes it again: the state after the undo
// is the one before.
func (o *paidOrder) step(name string, act, undo func() error) bool {
	o.t.Helper()
	before := o.state()
	if !o.try(name, act) {
		return false
	}
	o.check()
	if !o.split {
		if !o.try("take back "+name, undo) {
			if strings.HasPrefix(name, "plan ") {
				return true // it made the due date paid, and that one keeps its amount
			}
			o.fail("%s cannot be taken back", name)
		}
		if after := o.state(); after != before {
			o.fail("%s and its undo change\n    %s\nto\n    %s", name, before, after)
		}
		if o.r.Intn(3) == 0 {
			return false
		}
		if !o.try(name+" again", act) {
			o.fail("%s cannot be made again", name)
		}
	}
	return true
}

func (o *paidOrder) check() {
	o.t.Helper()
	linked := money.Cents(o.scalar(`select coalesce(sum(counted_cents), 0) from payment_links where target_account_id = $1`, o.account))
	for _, who := range []money.PersonID{o.jordan, o.casey, o.riley} {
		var paid money.Cents
		for _, d := range o.dueFor(who, o.account) {
			paid += d.Paid
			o.seen[months.Of(d.DueOn)] = true
		}
		if paid > linked {
			o.fail("%d sees %d paid, and %d is linked", who, paid, linked)
		}
		if diff := o.paidDiffers(who); diff != "" {
			o.fail("Paid for %d: %s", who, diff)
		}
	}
}

// change sets other details, and checks what that may not do.
func (o *paidOrder) change(name string, terms accounts.Details) {
	o.t.Helper()
	was := o.terms
	before := o.dueFor(o.jordan, o.account)
	set := func(d accounts.Details) func() error {
		return func() error { return o.svc.SetDetails(o.ctx, o.jordan, o.account, d) }
	}
	state := o.state()
	if !o.try(name, set(terms)) {
		return
	}
	o.terms = terms
	after := o.dueFor(o.jordan, o.account)
	same := func(a, b accounts.Due) bool {
		if a.OnFinanceDay || b.OnFinanceDay || a.Payoff != b.Payoff {
			return false
		}
		return a.Payoff || months.Of(a.DueOn) == months.Of(b.DueOn)
	}
	find := func(l []accounts.Due, d accounts.Due) *accounts.Due {
		if i := slices.IndexFunc(l, func(x accounts.Due) bool { return same(x, d) }); i >= 0 {
			return &l[i]
		}
		return nil
	}
	// The change alone makes a due date paid, or lists one that was marked before, such as
	// one of a promotion whose payment was $0. That stays when the change is taken back.
	pays := false
	if !o.split {
		for _, d := range after {
			b := find(before, d)
			if d.Overdue && (b != nil && settledDue(*b) || b == nil && !o.seen[months.Of(d.DueOn)]) {
				o.fail("%s makes %s overdue, before\n    %s\nafter\n    %s", name, d.DueOn.Format(time.DateOnly), state, o.state())
			}
			if !d.Payoff && !d.OnFinanceDay && d.DueOn.Before(o.today) && !o.seen[months.Of(d.DueOn)] {
				o.fail("%s lists %s, which nobody owed, before\n    %s\nafter\n    %s", name, d.DueOn.Format(time.DateOnly), state, o.state())
			}
			pays = pays || d.Covered && !d.OnFinanceDay && (b == nil || !settledDue(*b)) || d.Handled && b == nil
		}
		for _, b := range before {
			d := find(after, b)
			if b.OnFinanceDay || !settledDue(b) || !b.DueOn.Before(o.today) && (d == nil || !d.DueOn.Before(o.today)) {
				continue
			}
			if d == nil || !settledDue(*d) || b.Covered && !b.Handled && d.Amount != b.Amount {
				o.fail("%s loses the paid %s, before\n    %s\nafter\n    %s", name, b.DueOn.Format(time.DateOnly), state, o.state())
			}
		}
	}
	o.check()
	if o.split || pays {
		return
	}
	if !o.try("take back "+name, set(was)) {
		o.fail("%s cannot be taken back", name)
	}
	if now := o.state(); now != state {
		o.fail("%s and its undo change\n    %s\nto\n    %s", name, state, now)
	}
	o.terms = was
	if o.r.Intn(3) > 0 {
		o.try(name+" again", set(terms))
		o.terms = terms
	}
}

// firstTerms are the details the account starts with.
func (o *paidOrder) firstTerms() accounts.Details {
	switch o.kind {
	case accounts.KindCard:
		return accounts.Details{DueDay: 15, RateBP: 2499, MinPaymentCents: cents(3500), CardPayment: accounts.CardPaymentDueDate}
	case accounts.KindPromotion:
		end := []string{"2026-11-20", "2027-01-12", "2027-08-20"}[o.r.Intn(3)]
		return accounts.Details{DueDay: 15, PaymentCents: cents(185000), PromoEndOn: ptr(day(end)), PostPromoRateBP: ptr(money.RateBP(2499)), PayoffDays: ptr(3)}
	}
	return mortgageTerms
}

func paidInOrder(t *testing.T, seed int64) {
	o := &paidOrder{linkFixture: newLinkFixture(t), r: rand.New(rand.NewSource(seed)), //nolint:gosec // the same orders on every run
		kind: []string{accounts.KindLoan, accounts.KindCard, accounts.KindPromotion}[seed%3], seen: map[months.Month]bool{}}
	r := o.r
	o.today = day("2026-12-10")
	o.moveTo("2026-12-10")
	o.days(o.jordan, 1, 15)
	o.days(o.casey, 10, 25)
	o.account = o.syncedAccount(o.jordan, o.kind, "Home payment")
	o.share(o.account, o.casey, accounts.RightsView)
	o.share(o.account, o.riley, accounts.RightsView)
	o.exec(`update accounts set created_at = $2 where id = $1`, o.account, day("2026-09-05").AddDate(0, 0, r.Intn(45)))
	for on := day("2026-08-10"); on.Before(day("2027-04-01")); on = on.AddDate(0, 0, 9) {
		owed := money.Cents(90000000)
		if o.kind == accounts.KindCard {
			owed = []money.Cents{0, 90000, 185000, 210000}[r.Intn(4)]
		}
		o.balance(o.account, on.Format(time.DateOnly), -owed)
	}
	o.terms = o.firstTerms()
	o.linkFixture.check(o.svc.SetDetails(o.ctx, o.jordan, o.account, o.terms))
	conn := o.scalar(`select connection_id from accounts where id = $1`, o.everyday)
	var linked, loose []int64
	date := func() string {
		return day("2026-09-12").AddDate(0, 0, r.Intn(int(o.today.Sub(day("2026-09-12")).Hours()/24)+1)).Format(time.DateOnly)
	}
	link := func(tx int64) func() error {
		return func() error { return o.svc.LinkPayment(o.ctx, o.jordan, tx, o.account, nil) }
	}
	unlink := func(tx int64) func() error {
		return func() error { return o.svc.Unlink(o.ctx, o.jordan, tx) }
	}
	// Most months start paid.
	for m := day("2026-09-14"); m.Before(o.today); m = m.AddDate(0, 1, 0) {
		if r.Intn(4) > 0 {
			tx := o.tx(o.everyday, m.AddDate(0, 0, r.Intn(6)).Format(time.DateOnly), -185000, "LENDER")
			if o.try(fmt.Sprintf("%d pays", tx), link(tx)) {
				linked = append(linked, tx)
			}
		}
	}
	o.check()
	for range 30 {
		dues := o.dueFor(o.jordan, o.account)
		switch n := r.Intn(24); {
		case n < 4:
			amount, on := []money.Cents{185000, 185000, 100000, 5000}[r.Intn(4)], date()
			tx := o.tx(o.everyday, on, -amount, "LENDER")
			if o.step(fmt.Sprintf("%d pays %d on %s", tx, amount, on), link(tx), unlink(tx)) {
				linked = append(linked, tx)
			}
		case n < 7 && len(linked) > 0:
			i := r.Intn(len(linked))
			if tx := linked[i]; o.step(fmt.Sprintf("unlink %d", tx), unlink(tx), link(tx)) {
				linked, loose = slices.Delete(linked, i, i+1), append(loose, tx)
			}
		case n == 7 && len(loose) > 0:
			i := r.Intn(len(loose))
			if tx := loose[i]; o.step(fmt.Sprintf("link %d again", tx), link(tx), unlink(tx)) {
				loose, linked = slices.Delete(loose, i, i+1), append(linked, tx)
			}
		case n < 10 && len(linked) > 0:
			tx := linked[r.Intn(len(linked))]
			was := o.scalar(`select amount_cents from transactions where id = $1`, tx)
			var wasOn time.Time
			o.linkFixture.check(o.db.QueryRow(o.ctx, `select posted_on from transactions where id = $1`, tx).Scan(&wasOn))
			now, on := was, wasOn
			if r.Intn(3) == 0 {
				on = wasOn.AddDate(0, 0, r.Intn(5)-2)
			} else {
				now += []int64{100, -100, 85000}[r.Intn(3)]
			}
			correct := func(amount int64, on time.Time) func() error {
				return func() error {
					o.exec(`update transactions set amount_cents = $2, posted_on = $3 where id = $1`, tx, amount, on)
					return o.svc.FollowPayments(o.ctx, conn)
				}
			}
			if now < 0 {
				o.step(fmt.Sprintf("%d is %d on %s now", tx, now, on.Format(time.DateOnly)), correct(now, on), correct(was, wasOn))
			}
		case n < 13 && len(dues) > 0:
			d := dues[r.Intn(len(dues))]
			item := accounts.DueItem{Payoff: d.Payoff, PromotionID: d.PromotionID}
			mark := func() error { return o.svc.MarkHandled(o.ctx, o.jordan, o.account, d.DueOn, item) }
			undo := func() error { return o.svc.UnmarkHandled(o.ctx, o.jordan, o.account, d.DueOn, item) }
			switch on := d.DueOn.Format(time.DateOnly); {
			case d.OnFinanceDay:
			case d.Handled && !d.DueOn.Before(o.today): // only a past one can be marked
				o.try("undo "+on, undo)
			case d.Handled:
				o.step("undo "+on, undo, mark)
			default:
				o.step("mark "+on, mark, undo)
			}
		case n < 16:
			terms := o.terms
			terms.DueDay = []int{2, 5, 12, 15, 20, 28}[r.Intn(6)]
			o.change(fmt.Sprintf("due day %d", terms.DueDay), terms)
		case n < 19:
			terms := o.terms
			amount := []money.Cents{190000, 185000, 100000, 250000}[r.Intn(4)]
			if o.kind == accounts.KindPromotion && r.Intn(4) == 0 {
				amount = 0
			}
			terms.PaymentCents = &amount
			if o.kind == accounts.KindCard {
				if terms.CardPayment = accounts.CardPaymentAmount; r.Intn(2) == 0 {
					terms.CardPayment, terms.PaymentCents = []string{accounts.CardPaymentDueDate, accounts.CardPaymentFinanceDay}[r.Intn(2)], nil
				}
			}
			o.change(fmt.Sprintf("payment %s %d", terms.CardPayment, amount), terms)
		case n == 19 && o.kind == accounts.KindCard && len(dues) > 0:
			d := dues[r.Intn(len(dues))]
			plan := func(amount *money.Cents) func() error {
				return func() error { return o.svc.SetPlannedPayment(o.ctx, o.jordan, o.account, d.DueOn, amount) }
			}
			if !d.Payoff && !d.OnFinanceDay {
				o.try("no plan", plan(nil))
				o.step("plan "+d.DueOn.Format(time.DateOnly), plan(cents(120000)), plan(nil))
			}
		case n == 20 && r.Intn(3) == 0 && !o.split:
			o.try("another kind", func() error {
				kind := accounts.KindCard
				if o.kind == kind {
					kind = accounts.KindLoan
				}
				_, err := o.svc.UpdateAccount(o.ctx, o.jordan, o.account, accounts.AccountUpdate{Kind: &kind})
				o.kind = kind
				return err
			})
			o.terms, o.seen = o.firstTerms(), map[months.Month]bool{}
			o.try("new details", func() error { return o.svc.SetDetails(o.ctx, o.jordan, o.account, o.terms) })
		case n == 21 && o.kind != accounts.KindCard && r.Intn(3) == 0:
			o.split = o.try("split", func() error {
				_, err := o.svc.SplitBill(o.ctx, o.jordan, o.billOf(o.account), o.halves(date()))
				return err
			}) || o.split
		case n == 22 && o.split:
			o.try("end the split", func() error {
				_, err := o.svc.EndBillSplit(o.ctx, o.jordan, o.billOf(o.account))
				return err
			})
		case n == 23 && o.today.Before(day("2027-02-15")):
			o.today = o.today.AddDate(0, 0, 3+r.Intn(18))
			o.log = append(o.log, "today is "+o.today.Format(time.DateOnly))
			o.moveTo(o.today.Format(time.DateOnly))
		}
		o.check()
	}
}
