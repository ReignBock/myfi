package accounts_test

import (
	"errors"
	"fmt"
	"math/rand"
	"os"
	"regexp"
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
//   - A change of details leaves every past due date as it was: its date, its amount, what
//     is paid of it and its mark. It lists no other past one.
//   - A change of details whose day in this month is still to come lists that day, when this
//     month had no due date yet.
//   - No step changes the date or the amount of a past due date of a loan or promotion.
//   - Every cent linked counts while a due date that it may count for is open.
//   - The due dates never have more paid of them than was linked.
//   - Paid has the paid rows of the bills' pages, for everyone who sees the account.
//   - A step and its undo leave the due dates as they were.
//
// Six cases are left out:
//
//   - A due date that a group keeps after its split ended leaves it for good once it is no
//     longer paid: see held.
//   - A payment to a loan that was a card can raise the due date of a small balance. When
//     the bank lowers the payment, the lower amount waits some days. So does that of a
//     payoff that a group shares: see step.
//   - A typed payment that lost its bank record gets it back when the record is linked
//     again: see typed.
//   - The first entry of the details can be corrected on its day, past months included,
//     while no due date is marked or split: see firstEntry.
//   - A payoff date that changes twice on one day, with a payment linked between, takes
//     that payment by the second change: see payoffGap. Other details that change twice
//     with a link between can keep a payoff with the amount it had: see change.
//   - A payment that the bank makes smaller, and then as large as it was, can stay with an
//     older due date that a group shares: see step.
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
	split   bool // a group has shared the bill
	// corrected is set once the bank corrected a payment after a group shared the bill.
	corrected bool
	added     time.Time
	other     bool      // the kind has changed, and a loan may owe nothing
	entered   time.Time // the day of the first details
	moved     string    // the day the payoff date changed, and the payments linked then
	entry     string    // the day and the payments at its first change of the details
	log       []string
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

// payoffAmount finds the amount of a payoff in a state.
var payoffAmount = regexp.MustCompile(`(payoff true extra false: \d+ of) \d+`)

// step makes a change, and then takes it back and makes it again: the state after the undo
// is the one before.
func (o *paidOrder) step(name string, act, undo func() error) bool {
	o.t.Helper()
	before, past, held, typed, pays := o.state(), o.past(false), o.held(), o.typed(), o.pays()
	if !o.try(name, act) {
		return false
	}
	o.check()
	left := o.held() < held    // it left the group for good
	if !left || !o.corrected { // one with a corrected payment had what was paid, and has its own amount again
		o.keeps(name, past, before)
	}
	if !o.try("take back "+name, undo) {
		o.fail("%s cannot be taken back", name)
	}
	// A loan that was a card can owe less than its payment. A correction then raises the due
	// date, and the lower amount waits some days. One down and back up can leave the payment
	// with another due date: see TestPaidInAnyOrder.
	waits := o.split && strings.Contains(name, " now") && (o.other || strings.Contains(name, " is only ") && o.pays() != pays)
	after := o.state()
	if o.split && strings.Contains(name, " now") { // the same for a payoff
		before, after = payoffAmount.ReplaceAllString(before, "$1"), payoffAmount.ReplaceAllString(after, "$1")
	}
	if after != before && !left && !waits && o.typed() == typed {
		o.fail("%s and its undo change\n    %s\nto\n    %s", name, before, after)
	}
	if o.r.Intn(3) == 0 {
		return false
	}
	if !o.try(name+" again", act) {
		o.fail("%s cannot be made again", name)
	}
	return true
}

// typed counts the payments typed on the account that have their bank record. To link a
// payment again gives it one that lost its own.
func (o *paidOrder) typed() int64 {
	return o.scalar(`select count(*) from transfer_pairs p join transactions t on t.id = p.in_transaction_id where t.account_id = $1`, o.account)
}

// held counts the due dates in the months of a group whose split ended, and their payments.
// One that is no longer paid leaves them, and only a new split brings it back. So does a
// payment that is unlinked.
func (o *paidOrder) held() int64 {
	return o.scalar(`select count(*) from split_entries e join bill_dues d on d.id = e.bill_due_id join bills b on b.id = d.bill_id
		left join payment_links l on l.bill_due_id = d.id where b.account_id = $1 and e.deleted_at is null and not exists (select 1 from bill_splits s where s.bill_id = b.id and s.ended_on is null)`, o.account)
}

func (o *paidOrder) check() {
	o.t.Helper()
	linked := money.Cents(o.scalar(`select coalesce(sum(counted_cents), 0) from payment_links where target_account_id = $1`, o.account))
	for _, who := range []money.PersonID{o.jordan, o.casey, o.riley} {
		var paid money.Cents
		for _, d := range o.dueFor(who, o.account) {
			paid += d.Paid
		}
		if paid > linked {
			o.fail("%d sees %d paid, and %d is linked", who, paid, linked)
		}
		dues := o.dueFor(who, o.account)
		listed := []time.Time{}
		for _, d := range dues {
			listed = append(listed, d.DueOn)
		}
		for _, d := range dues {
			if !d.Overdue || d.Payoff {
				continue
			}
			// A payment that names a shared due date stays with it, also what is beyond its amount.
			// While a group shares the bill, any other one goes whole to one due date too.
			most := money.MaxBillCents
			if o.split {
				most = d.Amount
			}
			later := money.Cents(o.scalar(`select coalesce(sum(least(l.counted_cents, $3)), 0)::bigint from payment_links l join transactions t on t.id = l.transaction_id
				where l.target_account_id = $1 and t.posted_on >= $2 and l.bill_due_id is null`, o.account, d.DueOn, int64(most)))
			later += money.Cents(o.scalar(`select coalesce(sum(least(l.paid, coalesce(b.actual_cents, b.expected_cents))), 0)::bigint from bill_dues b
				join (select bill_due_id, sum(counted_cents) paid from payment_links where target_account_id = $1 group by 1) l on l.bill_due_id = b.id
				where b.due_on = any($2)`, o.account, listed))
			if later > paid {
				o.fail("CENTS: %d sees %s open and %d paid, and %d is linked since\n    %s", who, d.DueOn.Format(time.DateOnly), paid, later, o.state())
			}
		}
		if diff := o.paidDiffers(who); diff != "" {
			o.fail("Paid for %d: %s", who, diff)
		}
	}
}

// past are the past due dates as Jordan sees them, by date. whole adds what is paid of each
// and its mark, and the payoffs that have either.
func (o *paidOrder) past(whole bool) []string {
	o.t.Helper()
	out := []string{}
	for _, d := range o.dueFor(o.jordan, o.account) {
		if d.OnFinanceDay || !d.DueOn.Before(o.today) || d.Payoff && (!whole || d.Paid == 0 && !d.Handled) {
			continue
		}
		text := fmt.Sprintf("%s payoff %v: %d", d.DueOn.Format(time.DateOnly), d.Payoff, d.Amount)
		if whole {
			text += fmt.Sprintf(", paid %d, marked %v", d.Paid, d.Handled)
		}
		out = append(out, text)
	}
	return out
}

// keeps checks that a step left the past due dates of a loan or promotion their dates and
// amounts. A card's amount follows its balance and its planned payment. A paid one that a
// group shares has what was paid, so a corrected payment changes it.
func (o *paidOrder) keeps(name string, past []string, before string) {
	o.t.Helper()
	if o.split && strings.Contains(name, " now") {
		return
	}
	if o.split && o.other {
		return // a loan that was a card can owe less than its payment, and a payment raises the due date again
	}
	if now := o.past(false); o.kind != accounts.KindCard && !slices.Equal(now, past) {
		o.fail("PAST AMOUNT: %s changes\n    %s\nto\n    %s\nbefore\n    %s\nafter\n    %s", name, strings.Join(past, "\n    "), strings.Join(now, "\n    "), before, o.state())
	}
}

// firstEntry reports whether a change now corrects the first entry of the details.
func (o *paidOrder) firstEntry() bool {
	return o.today.Equal(o.entered) && o.scalar(`select (select count(*) from due_handled where account_id = $1)
		+ (select count(*) from bill_splits s join bills b on b.id = s.bill_id where b.account_id = $1)
		+ (select count(*) from bill_dues d join bills b on b.id = d.bill_id where b.account_id = $1)`, o.account) == 0
}

// payments are the day and what is linked to the account.
func (o *paidOrder) payments() string {
	var out string
	o.linkFixture.check(o.db.QueryRow(o.ctx, `select coalesce(string_agg(transaction_id || ' ' || counted_cents, ',' order by id), '') from payment_links where target_account_id = $1`, o.account).Scan(&out))
	return o.today.Format(time.DateOnly) + " " + out
}

// pays are the shared due dates that the payments name.
func (o *paidOrder) pays() string {
	var out string
	o.linkFixture.check(o.db.QueryRow(o.ctx, `select coalesce(string_agg(concat_ws(' ', transaction_id, bill_due_id), ',' order by id), '') from payment_links where target_account_id = $1`, o.account).Scan(&out))
	return out
}

func (o *paidOrder) movedToday() bool {
	return strings.HasPrefix(o.moved, o.today.Format(time.DateOnly))
}

// payoffGap reports whether the payoff date changed today, and a payment since.
func (o *paidOrder) payoffGap() bool { return o.movedToday() && o.moved != o.payments() }

// change sets other details, and checks what that may not do.
func (o *paidOrder) change(name string, terms accounts.Details) {
	o.t.Helper()
	was := o.terms
	set := func(d accounts.Details) func() error {
		return func() error { return o.svc.SetDetails(o.ctx, o.jordan, o.account, d) }
	}
	state, past, first, gap := o.state(), o.past(true), o.firstEntry(), o.payoffGap()
	if !o.try(name, set(terms)) {
		return
	}
	o.terms = terms
	if first || gap {
		past = o.past(true)
	}
	had, today := slices.Clone(past), o.movedToday()
	// A payoff that a change of today gave its date is no due date that was past before.
	isNew := func(s string) bool {
		if was.PayoffDays == nil || !today && was.PromoEndOn.Equal(*terms.PromoEndOn) {
			return false
		}
		return (today || !slices.Contains(had, s)) && slices.ContainsFunc([]accounts.Details{was, terms}, func(d accounts.Details) bool {
			return strings.HasPrefix(s, d.PromoEndOn.AddDate(0, 0, -*d.PayoffDays).Format(time.DateOnly)+" payoff true")
		})
	}
	o.changed(name, state, slices.DeleteFunc(past, isNew), isNew)
	if !gap && !equalDay(was.PromoEndOn, terms.PromoEndOn) {
		o.moved = o.payments()
	}
	if !strings.HasPrefix(o.entry, o.today.Format(time.DateOnly)) {
		o.entry = o.payments()
	}
	between := o.entry != o.payments()
	o.check()
	if !o.try("take back "+name, set(was)) {
		o.fail("UNDO: %s cannot be taken back", name)
	}
	now := o.state()
	if between { // a payoff that was part-paid then keeps its amount of then
		state, now = payoffAmount.ReplaceAllString(state, "$1"), payoffAmount.ReplaceAllString(now, "$1")
	}
	if now != state && !gap {
		o.fail("UNDO: %s and its undo change\n    %s\nto\n    %s", name, state, now)
	}
	o.terms = was
	if o.r.Intn(3) > 0 {
		o.try(name+" again", set(terms))
		o.terms = terms
	}
}

func equalDay(a, b *time.Time) bool { return a == b || a != nil && b != nil && a.Equal(*b) }

// changed checks the due dates after a change of details, with what they were before it.
func (o *paidOrder) changed(name, state string, past []string, isNew func(string) bool) {
	o.t.Helper()
	now := slices.DeleteFunc(o.past(true), isNew)
	if !slices.Equal(now, past) {
		o.fail("PAST: %s changes\n    %s\nto\n    %s\nbefore\n    %s\nafter\n    %s", name, strings.Join(past, "\n    "), strings.Join(now, "\n    "), state, o.state())
	}
	month := months.Of(o.today)
	on := months.DueDate(month, o.terms.DueDay)
	if o.kind != accounts.KindLoan || o.other || on.Before(o.today) || slices.ContainsFunc(past, func(s string) bool { return strings.HasPrefix(s, month.String()) }) {
		return
	}
	if !slices.ContainsFunc(o.dueFor(o.jordan, o.account), func(d accounts.Due) bool { return d.DueOn.Equal(on) }) {
		o.fail("MISSING: %s does not list %s, before\n    %s\nafter\n    %s", name, on.Format(time.DateOnly), state, o.state())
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
		kind: []string{accounts.KindLoan, accounts.KindCard, accounts.KindPromotion}[seed%3]}
	r := o.r
	o.today = day("2026-12-10")
	o.moveTo("2026-12-10")
	o.days(o.jordan, 1, 15)
	o.days(o.casey, 10, 25)
	if r.Intn(3) == 0 {
		o.account = o.manualOf(o.jordan, o.kind, "Home payment", -90000000, "2025-10-01")
	} else {
		o.account = o.syncedAccount(o.jordan, o.kind, "Home payment")
	}
	o.share(o.account, o.casey, accounts.RightsView)
	o.share(o.account, o.riley, accounts.RightsView)
	switch r.Intn(4) {
	case 0: // this month
		o.added = day("2026-12-01").AddDate(0, 0, r.Intn(10))
	case 1: // near the 12 months that the list goes back
		o.added = day("2025-11-20").AddDate(0, 0, r.Intn(60))
	default:
		o.added = day("2026-09-05").AddDate(0, 0, r.Intn(45))
	}
	o.exec(`update accounts set created_at = $2 where id = $1`, o.account, o.added)
	first := o.added.AddDate(0, 0, -9)
	for on := first; on.Before(day("2027-04-01")); on = on.AddDate(0, 0, 9) {
		owed := money.Cents(90000000)
		if o.kind == accounts.KindCard {
			owed = []money.Cents{0, 90000, 185000, 210000}[r.Intn(4)]
		}
		o.balance(o.account, on.Format(time.DateOnly), -owed)
	}
	o.terms = o.firstTerms()
	o.terms.DueDay = []int{5, 15, 15, 31}[r.Intn(4)]
	if o.added.Month() == time.December && r.Intn(2) == 0 { // its day in this month was before it was added
		o.terms.DueDay = 1
	}
	if o.entered = o.today; r.Intn(3) > 0 { // the day before, so a change today is no correction
		o.entered = o.today.AddDate(0, 0, -1)
		o.moveTo(o.entered.Format(time.DateOnly))
	}
	o.linkFixture.check(o.svc.SetDetails(o.ctx, o.jordan, o.account, o.terms))
	o.moveTo(o.today.Format(time.DateOnly))
	if o.kind == accounts.KindCard && r.Intn(2) == 0 {
		o.must(o.svc.AddPromotion(o.ctx, o.jordan, o.account, accounts.PromotionInput{Name: "Laptop", PurchaseOn: day("2025-10-15"),
			EndOn: day([]string{"2026-11-20", "2027-01-12", "2027-08-20"}[r.Intn(3)]), PaymentCents: 10000, PostPromoRateBP: 2699,
			Balance: 50000, PurchaseCents: 120000, PayoffDays: ptr(3)}))
		o.log = append(o.log, "a promotion inside the card")
	}
	var linked, loose []int64
	date := func() string {
		return first.AddDate(0, 0, r.Intn(int(o.today.Sub(first).Hours()/24)+1)).Format(time.DateOnly)
	}
	link := func(tx int64) func() error {
		return func() error { return o.svc.LinkPayment(o.ctx, o.jordan, tx, o.account, nil) }
	}
	unlink := func(tx int64) func() error {
		return func() error { return o.svc.Unlink(o.ctx, o.jordan, tx) }
	}
	// Most months start paid.
	for m := first; m.Before(o.today); m = m.AddDate(0, 1, 0) {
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
		switch n := r.Intn(26); {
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
					o.svc.FollowCorrections(o.ctx)
					o.corrected = o.corrected || o.split
					return nil
				}
			}
			if now < 0 {
				is := "is"
				if now > was { // money out is negative
					is = "is only"
				}
				o.step(fmt.Sprintf("%d %s %d on %s now", tx, is, now, on.Format(time.DateOnly)), correct(now, on), correct(was, wasOn))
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
			terms.DueDay = []int{1, 5, 12, 15, 20, 28, 29, 30, 31}[r.Intn(9)]
			o.change(fmt.Sprintf("due day %d", terms.DueDay), terms)
		case n == 16 && o.kind == accounts.KindPromotion && r.Intn(2) == 0:
			terms := o.terms
			terms.PromoEndOn = ptr(day([]string{"2026-10-20", "2026-11-20", "2026-12-08", "2027-01-12", "2027-08-20"}[r.Intn(5)]))
			o.change("promotion ends "+terms.PromoEndOn.Format(time.DateOnly), terms)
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
				o.kind, o.other = kind, true
				return err
			})
			o.terms, o.entered = o.firstTerms(), time.Time{}
			o.try("new details", func() error { return o.svc.SetDetails(o.ctx, o.jordan, o.account, o.terms) })
		case n == 21 && o.kind != accounts.KindCard && r.Intn(3) == 0:
			state, past := o.state(), o.past(false)
			o.split = o.try("split", func() error {
				_, err := o.svc.SplitBill(o.ctx, o.jordan, o.billOf(o.account), o.halves(date()))
				return err
			}) || o.split
			o.keeps("split", past, state)
		case n == 22 && o.split:
			o.try("end the split", func() error {
				_, err := o.svc.EndBillSplit(o.ctx, o.jordan, o.billOf(o.account))
				return err
			})
		case n == 24:
			amount, on := []money.Cents{185000, 60000}[r.Intn(2)], day(date())
			var typed accounts.Transaction
			if o.try(fmt.Sprintf("type %d on %s", amount, on.Format(time.DateOnly)), func() (err error) {
				typed, err = o.svc.AddEntry(o.ctx, o.jordan, o.account, accounts.EntryInput{PostedOn: on, Amount: amount, Description: "Payment"})
				return err
			}) {
				o.check()
				tx := o.tx(o.everyday, on.AddDate(0, 0, r.Intn(3)).Format(time.DateOnly), -amount, "LENDER")
				if o.try(fmt.Sprintf("%d is the bank record of %d", tx, typed.ID), link(tx)) {
					linked = append(linked, tx)
				}
			}
		case (n == 23 || n == 25) && o.today.Before(day("2027-02-15")):
			o.today = o.today.AddDate(0, 0, 3+r.Intn(18))
			o.log = append(o.log, "today is "+o.today.Format(time.DateOnly))
			o.moveTo(o.today.Format(time.DateOnly))
			o.generate()
		}
		o.check()
	}
}
