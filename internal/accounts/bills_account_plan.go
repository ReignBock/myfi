package accounts

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/financeday"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
	"github.com/ReignBock/myfi/internal/splits"
)

// splitDue is a due date of an account's bill that a split covers or has an
// entry for, as it should be now. A stored one keeps in was what the database
// has.
type splitDue struct {
	bills.Due
	name     *string // its own, once it is paid
	was      bills.Due
	wasName  *string
	covered  bool        // by the running split: see of
	paid     money.Cents // the total of its payments
	links    int
	payer    int64 // who paid it, 0 for nobody, or unknownPayer
	entry    int64
	group    int64 // that has the entry
	settled  bool
	start    time.Time // payments count from this day on
	gone     bool      // the account no longer has it, or its balance ended it
	share    shareAmount
	wasShare shareAmount
	raised   bool // a payment gives it a higher amount again
	listed   bool // the account has it among its amounts due
	payoff   bool
	moved    bool             // see Due.Moved
	order    time.Time        // see Due.order
	onWay    []countedPayment // typed on the account, and yet to be linked
	paying   bool             // paid in full with those
	given    []accountPayment // its payments, as accountPlan gives them out
}

// of reports whether a split with the group, from the day from on, shares the stored
// due date: its entry, if it has one, is of that group. One that a split with another
// group kept when it ended stays with that group, and so do its payments.
func (d splitDue) of(group int64, from time.Time) bool {
	return !d.was.ScheduledOn.Before(from) && (d.entry == 0 || d.group == group)
}

// paidUp reports whether the due date is Paid another way, or its payments reach
// its amount. It then keeps its date and amount.
func (d splitDue) paidUp() bool {
	return d.Closed || d.links > 0 && d.Expected != nil && d.paid >= *d.Expected
}

// hidden reports whether the balance never gave the due date an amount: the ones before
// it take all that the account owes. It is stored for a payment that is linked late.
func (d splitDue) hidden() bool { return d.gone && d.was.Expected == nil }

// open reports whether the due date still waits for money.
func (d splitDue) open() bool { return !d.gone && !d.settled && d.Actual == nil && !d.Closed }

// kept reports whether a stored due date keeps its date: it has a payment, or
// was paid or closed.
func (d splitDue) kept() bool { return d.settled || d.links > 0 || d.was.Actual != nil || d.was.Closed }

// accountPlan is what the bill of an account's payment is due: private are the
// amounts due nobody shares, dues the rest in the order in which they take
// payments. privateWindows are the days whose payments count toward each of private. from is
// the start of the split. While it is to come it moves with the due day.
type accountPlan struct {
	private        []Due
	privateWindows []payWindow
	dues           []splitDue
	from           time.Time
	det            *Details
	pays           []accountPayment // those that giveOut gives out, since the first due date
}

// planAccount works out the due dates of an account's bill through a day, with
// the finance days days. With no split all but the kept entries are private, as
// DueFor has them. It changes nothing.
//
// Each amount due stands for one stored due date: see sharedDues.pair. A past one that is
// paid in full keeps its date and amount. Any other has the amount of shareAmount.next. One
// to come, or without a payment, moves to the account's date, or goes when the account no
// longer has it. The split's start never moves past a due date it covers.
func (s *Service) planAccount(ctx context.Context, q querier, b bills.Bill, sp *splits.Split, days financeday.Days, through time.Time) (accountPlan, error) {
	var p accountPlan
	stored, err := readSplitDues(ctx, q, b.ID)
	if err != nil {
		return p, err
	}
	if p.det, err = readDetails(ctx, q, *b.AccountID); err != nil {
		return p, err
	}
	today := s.today()
	var payoff *time.Time
	if p.det != nil {
		payoff = p.det.term().payoffOn
	}
	shared := sharedDues{rows: stored, payoff: payoff}
	if shared.apart, err = monthsApart(ctx, q, b.ID); err != nil {
		return p, err
	}
	if sp != nil {
		p.from = sp.FromOn
		if on, ok := p.movedStart(*sp, payoff, today); ok {
			p.from = on
		}
		for i := range stored {
			stored[i].covered = stored[i].of(sp.GroupID, sp.FromOn)
			if stored[i].covered && stored[i].kept() && stored[i].was.ScheduledOn.Before(p.from) {
				p.from = stored[i].was.ScheduledOn
			}
		}
		shared.from, shared.group = &p.from, sp.GroupID
	}
	var items []Due
	if p.det != nil {
		a, err := s.readDueAccount(ctx, q, *b.AccountID)
		if err != nil {
			return p, err
		}
		if items, err = s.paymentsThrough(ctx, q, b.Owner, a, p.det, days, shared, through); err != nil {
			return p, err
		}
	}

	on := make([]time.Time, len(items))
	for i, it := range items {
		on[i] = it.DueOn
	}
	pair := shared.pair(on)
	of := map[int]Due{}
	for i, k := range pair {
		if k >= 0 {
			of[k] = items[i]
		}
	}
	floor := dueFloor(today)
	for k := range stored {
		d := &stored[k]
		it, has := of[k]
		d.onWay, d.paying = it.counted, it.Covered
		d.moved = it.Moved
		d.order = d.On
		if has {
			d.order = it.order
		}
		d.listed, d.payoff = has, it.Payoff || payoff != nil && d.ScheduledOn.Equal(*payoff)
		if !d.covered || d.settled {
			continue
		}
		if it.share != nil {
			d.share = *it.share
			d.gone = d.share.amount == 0
			amount := d.share.amount // not a pointer into stored, which is sorted below
			d.Expected = &amount
		}
		if d.gone {
			if d.hidden() && !has && p.det != nil {
				d.share = shareAmount{}
			}
			continue
		}
		if !has && !d.kept() && p.det != nil && !d.was.ScheduledOn.Before(floor) && !d.was.ScheduledOn.After(through) {
			d.gone, d.share = true, shareAmount{}
			continue
		}
		if toCome := !d.ScheduledOn.Before(today); has && (toCome || !d.paidUp()) {
			if toCome || d.links == 0 {
				d.ScheduledOn, d.On = it.DueOn, it.DueOn
			}
			d.Closed = it.Handled
		}
		d.settle(b.Name)
		if d.ScheduledOn.Before(p.from) {
			p.from = d.ScheduledOn
		}
	}
	for i, it := range items {
		if pair[i] >= 0 {
			continue
		}
		if it.Amount == 0 {
			if it.share != nil && it.share.highest != nil && *it.share.highest > 0 {
				stored = append(stored, splitDue{Due: bills.Due{BillID: b.ID, ScheduledOn: it.DueOn, On: it.DueOn}, covered: true, listed: true, payoff: it.Payoff, gone: true, order: it.order, share: *it.share})
			}
			continue
		}
		if !shared.covers(it.DueOn) {
			p.private = append(p.private, it)
			p.privateWindows = append(p.privateWindows, it.window(days, p.det))
			continue
		}
		d := splitDue{Due: bills.Due{BillID: b.ID, ScheduledOn: it.DueOn, On: it.DueOn, Expected: &it.Amount, Closed: it.Handled}, covered: true, listed: true, payoff: it.Payoff, moved: it.Moved,
			order: it.order, onWay: it.counted, paying: it.Covered}
		if it.share != nil {
			d.share = *it.share
		}
		d.settle(b.Name)
		stored = append(stored, d)
	}
	for i := range stored {
		stored[i].start = startOf(stored[i].On, days, p.det)
	}
	slices.SortStableFunc(stored, func(a, b splitDue) int { return cmp.Or(a.order.Compare(b.order), a.On.Compare(b.On)) })
	p.dues = stored
	return p, nil
}

// movedStart returns the start of the split sp when its due day has changed since. A start
// that is past stays, and so does one on the payoff date payoff. It never moves past a payoff
// that the split covers.
func (p accountPlan) movedStart(sp splits.Split, payoff *time.Time, today time.Time) (time.Time, bool) {
	if p.det == nil || sp.ID == 0 || sp.FromOn.Before(today) || payoff != nil && payoff.Equal(sp.FromOn) {
		return time.Time{}, false
	}
	on, ok := p.det.dates().on(months.Of(sp.FromOn))
	if ok && payoff != nil && !payoff.Before(sp.FromOn) && on.After(*payoff) {
		on = *payoff
	}
	return on, ok
}

// settle gives the due date its actual amount, the amount due, once it is Paid
// another way or its payments reach that. It then keeps the name it has.
func (d *splitDue) settle(name string) {
	d.Actual = nil
	if d.paidUp() {
		d.Actual = d.Expected
		if d.name == nil {
			d.name = &name
		}
		return
	}
	d.name = nil
}

// startOf is the first day whose payments count toward the amount due on on, as
// dueItemsThrough has it.
func startOf(on time.Time, days financeday.Days, det *Details) time.Time {
	if fd, ok := financeday.For(on, days); ok || det == nil {
		return fd
	}
	return det.dates().before(on)
}

// readSplitDues returns the stored due dates of an account's bill, oldest first,
// with those its balance ended (gone), and without those that stay out of its splits.
func readSplitDues(ctx context.Context, q querier, billID int64) ([]splitDue, error) {
	rows, err := q.Query(ctx, `select d.id, d.bill_id, d.scheduled_on, d.due_on, d.expected_cents, d.actual_cents, d.comment,
			d.closed_at is not null, d.name, coalesce(e.id, 0), coalesce(e.group_id, 0),
			`+splits.SettledSQL+`,
			(select count(*) from payment_links l where l.bill_due_id = d.id and l.counted_cents > 0),
			(select coalesce(min(coalesce(l.payer_id, $2)), 0) from payment_links l where l.bill_due_id = d.id and l.counted_cents > 0),
			(select coalesce(sum(l.counted_cents), 0)::bigint from payment_links l where l.bill_due_id = d.id),
			d.highest_cents, d.highest_on, d.unraised_cents, d.lower_on, d.higher_on, d.owed_cents, d.deleted_at is not null
		from bill_dues d left join split_entries e on e.bill_due_id = d.id and e.deleted_at is null
		where d.bill_id = $1 and not d.unshared order by d.scheduled_on`, billID, unknownPayer)
	if err != nil {
		return nil, fmt.Errorf("list the shared due dates of bill %d: %w", billID, err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (splitDue, error) {
		var d splitDue
		err := r.Scan(&d.ID, &d.BillID, &d.ScheduledOn, &d.On, &d.Expected, &d.Actual, &d.Comment, &d.Closed, &d.name, &d.entry, &d.group,
			&d.settled, &d.links, &d.payer, &d.paid, &d.share.highest, &d.share.highestOn, &d.share.unraised, &d.share.lowerOn, &d.share.higherOn, &d.share.owed, &d.gone)
		if !d.gone && d.Expected != nil {
			d.share.amount = *d.Expected
		}
		d.was, d.wasName, d.wasShare = d.Due, d.name, d.share
		return d, err
	})
	if err != nil {
		return nil, fmt.Errorf("list the shared due dates of bill %d: %w", billID, err)
	}
	return out, nil
}

// paymentsThrough returns the amounts due of a loan or promotion account through
// a day, with what is paid of them: those the account lists, and later ones as
// the look-ahead counts them. shared are the due dates a group shares.
func (s *Service) paymentsThrough(ctx context.Context, q querier, owner money.PersonID, a dueAccount, det *Details, days financeday.Days,
	shared sharedDues, through time.Time) ([]Due, error) {
	today := s.today()
	split := shared.from != nil
	last, _ := financeday.Current(today, days)
	soon := today.AddDate(0, 0, shareWait)
	if split {
		if last = lastOfMonth(today); soon.After(last) {
			last = soon
		}
	}
	items, links, err := amountsDue(ctx, q, a, det, days, today, last, shared)
	if err != nil {
		return nil, err
	}
	if split {
		// One after this month counts once its payments are about to.
		last = lastOfMonth(today)
		items = slices.DeleteFunc(items, func(d Due) bool { return d.DueOn.After(last) && startOf(d.DueOn, days, det).After(soon) })
		if n := len(items); n > 0 && items[n-1].DueOn.After(last) {
			last = items[n-1].DueOn
		}
	}
	if a.kind != KindCard { // amountsDue counts those of a card
		if err := countShared(ctx, q, a, det, items, links, shared, days, today); err != nil {
			return nil, err
		}
	}
	if !split || !through.After(last) {
		return items, nil
	}
	acct, err := getAccount(ctx, q, owner, a.id, today)
	if err != nil {
		return nil, err
	}
	plans, err := readPlans(ctx, q, a, days, today)
	if err != nil {
		return nil, err
	}
	var escrow []Escrow
	if a.kind == KindLoan {
		if escrow, err = readEscrow(ctx, q, a.id); err != nil {
			return nil, err
		}
	}
	owed := owedOf(acct.Balance)
	left := &owed
	if acct.BalanceOn.IsZero() {
		left = nil
	}
	for _, d := range items {
		if !d.Covered && !d.Handled {
			owed -= toLoan(d.Amount-d.Paid, escrowOn(escrow, d.DueOn))
		}
	}
	handled, err := readHandled(ctx, q, a.id)
	if err != nil {
		return nil, err
	}
	for _, l := range laterPayments(det, plans, escrow, left, last, through) {
		d := Due{AccountID: a.id, AccountName: a.name, Kind: a.kind, DueOn: l.on, order: l.on, Amount: l.amount, Predicted: l.predicted, Payoff: l.payoff != ""}
		d.Moved, d.Handled = handled[keyOf(d.DueOn, DueItem{Payoff: d.Payoff})]
		items = append(items, d)
	}
	slices.SortStableFunc(items, func(a, b Due) int { return a.DueOn.Compare(b.DueOn) })
	return items, nil
}
