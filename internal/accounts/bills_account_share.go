package accounts

import (
	"cmp"
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/financeday"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

// shareWait is how many days a shared due date keeps its amount after the account
// owes too little for it. A payment lowers the balance at the lender on one day and
// can be linked days later, or the other way round.
const shareWait = 7

// shareAmount is what a group shares on a due date of a loan or promotion account.
//
// The payments linked to the due date plus what the account still owes for it give
// a result, at most the payment in the details. Until the lender has taken off
// a linked payment that is too high, and before a payment is linked it is too low.
// So the amount follows the result with care: see next.
type shareAmount struct {
	amount    money.Cents  // 0 when nothing is due
	highest   *money.Cents // the most it can be, nil to work the amount out anew: see shareFacts.most
	highestOn *time.Time   // the day highest was worked out: see early
	unraised  *money.Cents // the amount before a payment raised it, until the balance confirms it
	owed      *money.Cents // what the account owed when it was last worked out, nil to compare anew
	// The first day the result was lower than the amount, and the first day it was
	// higher with no payment linked. Of one paid in full, the first day the account was
	// overpaid, and the first day the result was the amount.
	lowerOn, higherOn *time.Time
	// What accountPlan.raisedBy needs: the result for other payments than those linked
	// now. result is nil when the account no longer lists the due date.
	result  func(taken money.Cents, links []paymentLink) money.Cents
	private money.Cents // what the amounts due nobody shares before it still take
	escrow  money.Cents // the part of the amount that does not go to the loan
}

// shareFacts are what a due date's amount follows. most is the result with nothing
// taken off for the due dates before it: a payment of one of those can be out of the
// balance and not linked yet. early is the part of linked that shareAmount.early
// gives. overpaid is by how much the payments of the account, those that count for
// nobody too, overpaid it, for its newest paid due date, and 0 for any other. limit is
// the payment in the details. exact says that the balance has every linked payment in
// it, as a manual account's has. wasPaid says that the due date was paid in full when
// last stored.
type shareFacts struct {
	result, most, linked, early, owed, overpaid, limit money.Cents
	exact, wasPaid                                     bool
	today                                              time.Time
}

// next returns the amount after the facts f. Payments raise it up to themselves: see
// raised. One paid in full stays, unless its payments raised it by more than the
// account owed, for shareWait days. A higher result counts when the account owes more,
// and the payments linked cannot be why: there are none, or the balance is exact.
// With none linked, any higher result counts after shareWait days. A lower one
// always waits that long, and one of 0 then ends a due date without payments. Until
// then, and for one worked out anew, a payment that is linked late brings it back.
func (a shareAmount) next(f shareFacts) shareAmount {
	rose := a.owed != nil && f.owed > *a.owed
	a.owed = &f.owed
	result := max(0, f.result)
	if a.highest == nil && f.wasPaid && f.linked >= a.amount && a.amount > 0 {
		return a
	}
	lower, higher := a.lowerOn, a.higherOn
	a.lowerOn, a.higherOn = nil, nil
	if a.highest == nil {
		if result > 0 || f.linked == 0 {
			a.amount = result
		}
		highest := max(a.amount, f.most)
		if a.amount == 0 {
			highest = f.limit // its payment can be out of the balance already
		}
		a.highest, a.highestOn, a.unraised = &highest, &f.today, nil
		return a
	}
	a = a.raise(a.raised(f.result, f.linked, f.early))
	waited := func(since *time.Time) bool {
		return since != nil && !f.today.Before(since.AddDate(0, 0, shareWait))
	}
	paid := a.amount > 0 && f.linked >= a.amount
	if paid != f.wasPaid {
		lower, higher = nil, nil
	}
	switch {
	case paid:
		if a.unraised == nil {
			break
		}
		low := max(*a.unraised, f.linked-f.overpaid)
		over := f.overpaid > 0 && low > 0 && low < a.amount
		switch {
		case over && waited(lower):
			a.amount, a.unraised = low, nil
		case over:
			a.lowerOn = cmp.Or(lower, &f.today)
		case f.result == a.amount && waited(higher):
			a.unraised = nil
		case f.result == a.amount:
			a.higherOn = cmp.Or(higher, &f.today)
		}
	case result > a.amount && (rose && (f.linked == 0 || f.exact) || f.linked == 0 && waited(higher)):
		highest := max(*a.highest, result, f.most)
		a.amount, a.highest, a.unraised = result, &highest, nil
	case result > a.amount && f.linked == 0:
		a.higherOn = cmp.Or(higher, &f.today)
	case result < a.amount && !waited(lower):
		a.lowerOn = cmp.Or(lower, &f.today)
	case result < a.amount && (result > 0 || f.linked == 0):
		a.amount, a.unraised = result, nil
	}
	return a
}

// raised returns the amount once payments of linked are linked, with the result that
// gives. They raise it up to themselves: a person who pays more than the amount shown
// pays what the lender asked for. early of them can add to the most it can be.
func (a shareAmount) raised(result, linked, early money.Cents) money.Cents {
	return max(a.amount, min(*a.highest+early, result, linked))
}

// raise gives the due date the amount that its payments raised it to.
func (a shareAmount) raise(to money.Cents) shareAmount {
	if to > a.amount {
		was := a.amount
		a.amount, a.unraised = to, cmp.Or(a.unraised, &was)
	}
	return a
}

// early returns what the payments links pay that are dated before the most the due date
// can be was worked out: the balance could have them already then, with nothing linked.
func (a shareAmount) early(links []paymentLink) money.Cents {
	var n money.Cents
	for _, l := range links {
		if a.highestOn != nil && l.on.Before(*a.highestOn) {
			n += l.amount
		}
	}
	return n
}

// same reports whether two amounts are stored alike.
func (a shareAmount) same(b shareAmount) bool {
	return a.amount == b.amount && equalCents(a.owed, b.owed) && equalDate(a.lowerOn, b.lowerOn) && equalDate(a.higherOn, b.higherOn) &&
		equalCents(a.highest, b.highest) && equalDate(a.highestOn, b.highestOn) && equalCents(a.unraised, b.unraised)
}

// runs reports whether the running split covers the due date on on, which the
// stored one k stands for, -1 for none.
func (s sharedDues) runs(k int, on time.Time) bool {
	if k < 0 {
		return s.covers(on)
	}
	r := s.rows[k]
	return (s.covers(on) || s.covers(r.was.ScheduledOn)) && r.of(s.group, time.Time{})
}

// countShared works out the amounts that a group shares and fills in what is paid
// of all the amounts due of a loan or promotion account.
func countShared(ctx context.Context, q querier, a dueAccount, det *Details, items []Due, links []paymentLink, shared sharedDues, days financeday.Days, today time.Time) error {
	countPayments(items, links, shared, days, det, today)
	if a.kind == KindPromotion {
		leavePayoffs(items, links)
	}
	if shared.from != nil {
		if err := shareAmounts(ctx, q, a, det, items, links, shared, days, today); err != nil {
			return err
		}
	} else if a.kind != KindPromotion {
		return nil
	}
	countPayments(items, links, shared, days, det, today)
	return nil
}

// owesNow returns what a loan or promotion account owes today, negative when it is
// overpaid. It is what the due date due can have to pay, so the interest a manual
// account's prediction adds from that day on is not in it. known is false when
// nobody knows. exact says that every linked payment is in it.
//
// A balance a person typed can already have a payment in it that is dated later. So
// payments take a manual account down to $0, and not on to a credit, which only
// a person types.
func owesNow(ctx context.Context, q querier, a dueAccount, det *Details, due, today time.Time) (owed money.Cents, known, predicted, exact bool, err error) {
	if a.manual {
		mb, err := manualBalanceOn(ctx, q, a.id, a.kind, det, nil, today, earlier(today, due.AddDate(0, 0, -1)))
		if err != nil || mb.known {
			return max(-mb.balance, min(0, -mb.confirmed)), mb.known, mb.predicted, true, err
		}
	} else {
		balance, known, err := syncedBalanceOn(ctx, q, a.id, today)
		if err != nil || known {
			return -balance, known, false, false, err
		}
	}
	if a.kind != KindPromotion {
		return 0, false, false, a.manual, nil
	}
	owed, known, err = purchaseLeft(ctx, q, a, det, today)
	return owed, known, true, true, err
}

// shareAmounts works out the amounts of the due dates the running split covers,
// in the order in which they take payments. Each leaves the ones after it what the account
// owes less what is still to pay of it. So does an amount due nobody shares that is still to
// come, and to a payoff also an overdue one: see leavePayoffs. The private ones already have
// what is paid of them.
func shareAmounts(ctx context.Context, q querier, a dueAccount, det *Details, items []Due, links []paymentLink, shared sharedDues, days financeday.Days, today time.Time) error {
	var escrow []Escrow
	var err error
	if a.kind == KindLoan {
		if escrow, err = readEscrow(ctx, q, a.id); err != nil {
			return err
		}
	}
	on := make([]time.Time, len(items))
	for i, d := range items {
		on[i] = d.DueOn
	}
	since := startOf(*shared.from, days, det)
	var taken, toCome, late money.Cents
	pair := shared.pair(on)
	newest := newestPaid(shared, on, pair)
	spare := leftOver(items, links, escrow, since)
	for _, i := range byOrder(items) {
		k, d := pair[i], &items[i]
		in := escrowOn(escrow, d.DueOn)
		if !shared.runs(k, d.DueOn) {
			switch left := toLoan(d.Amount-d.Paid, in); {
			case d.shared || d.Covered || d.Handled || d.older:
			case d.DueOn.Before(today):
				late += left
			default:
				toCome += left
			}
			continue
		}
		var row splitDue
		if k >= 0 {
			row = shared.rows[k]
		}
		if row.settled {
			continue
		}
		owed, known, predicted, exact, err := owesNow(ctx, q, a, det, d.DueOn, today)
		if err != nil {
			return err
		}
		var linked []paymentLink
		for _, l := range links {
			if row.ID != 0 && l.dueID == row.ID {
				linked = append(linked, l)
			}
		}
		// result is what the due date comes to when the ones before it still take taken
		// of what the account owes, and links are its payments. A payment pays the escrow
		// first, and the rest is what it took off the loan.
		limit := money.MaxBillCents
		payment := det.at(d.DueOn).PaymentCents
		if !d.Payoff && payment != nil {
			limit = *payment
		}
		result := func(taken money.Cents, links []paymentLink) money.Cents {
			if !known {
				if d.Payoff {
					return row.share.amount
				}
				return limit
			}
			var paid, off money.Cents
			for _, l := range links {
				paid += l.amount
				off += toLoan(l.amount, escrowOn(escrow, l.on))
			}
			if !exact {
				off = toLoan(paid, in)
			}
			if owed-taken+off <= 0 {
				return 0
			}
			return min(limit, owed-taken+off+in)
		}
		private := toCome
		if d.Payoff {
			private += late
		}
		comes := result(private+taken, linked)
		now := shareAmount{owed: &owed}
		// A hidden one is worked out anew until its payments count, and shows at once.
		hidden := k >= 0 && row.hidden() && row.links == 0
		switch {
		case k < 0 || hidden && today.Before(startOf(d.DueOn, days, det)):
			now.amount = max(0, comes)
			if known && owed <= 0 {
				now.amount = d.Amount // its payment came first: the finance day still had it
			}
			highest := max(now.amount, result(0, linked))
			now.highest, now.highestOn = &highest, &today
		case row.Closed:
			now = row.share
		case hidden && comes > 0:
			now = row.share
			now.owed, now.amount, now.higherOn, now.lowerOn = &owed, comes, nil, nil
		default:
			var overpaid money.Cents
			if i == newest && known {
				overpaid = max(0, -owed-spare)
			}
			now = row.share.next(shareFacts{result: comes, most: result(0, linked), linked: row.paid, early: row.share.early(linked), owed: owed,
				overpaid: overpaid, limit: limit, exact: exact, wasPaid: row.was.Actual != nil, today: today})
			// Paid another way: a lower result does not wait, unless nothing is linked. The
			// fall is then most likely the payment, and the person confirms what they see.
			if d.Handled && row.paid > 0 && comes > 0 && comes < now.amount {
				now.amount, now.lowerOn = comes, nil
			}
		}
		now.result, now.private, now.escrow = result, private, in
		d.Amount, d.share = now.amount, &now
		d.Predicted = predicted && (d.Payoff || payment == nil || d.Amount < *payment) || d.Payoff && private+taken > 0
		if !d.Handled && row.paid < d.Amount {
			taken += toLoan(d.Amount-row.paid, in)
		}
	}
	return nil
}

// newestPaid returns the index of the newest amount due whose shared due date is paid in
// full, -1 for none. on are the days of the amounts due, and pair their stored due
// dates. A payment that overpays the account paid that one last. One that is settled,
// Paid another way or of another group keeps its amount, so there is none then.
func newestPaid(shared sharedDues, on []time.Time, pair []int) int {
	for i := len(pair) - 1; i >= 0; i-- {
		k := pair[i]
		if k < 0 || !shared.covers(on[i]) && !shared.covers(shared.rows[k].was.ScheduledOn) {
			continue
		}
		if r := shared.rows[k]; !r.gone && r.paidUp() {
			if r.settled || r.Closed || !shared.runs(k, on[i]) {
				return -1
			}
			return i
		}
	}
	return -1
}

// leftOver returns what the payments since a day that count for nobody took off a loan.
func leftOver(items []Due, links []paymentLink, escrow []Escrow, since time.Time) money.Cents {
	private := map[int64]bool{}
	for _, d := range items {
		for _, c := range d.counted {
			private[c.id] = !c.onWay
		}
	}
	var n money.Cents
	for _, l := range links {
		if l.dueID == 0 && !l.onWay && !private[l.id] && !l.on.Before(since) {
			n += toLoan(l.amount, escrowOn(escrow, l.on))
		}
	}
	return n
}

// shareChange tells the shared due dates of a bill about a change by a person, before
// their amounts are worked out again.
type shareChange func(ctx context.Context, tx pgx.Tx, billID int64) error

// typedBalance is the shareChange of a balance a person typed. It counts as the
// bank's does. One that is higher can lack the payments linked, so it does not raise
// a due date that has some.
func typedBalance(ctx context.Context, tx pgx.Tx, billID int64) error {
	_, err := tx.Exec(ctx, `update bill_dues d set owed_cents = null
		where d.bill_id = $1 and exists (select 1 from payment_links l where l.bill_due_id = d.id)`, billID)
	return err
}

// startAnew is the shareChange of the escrow: the amounts become what they come to now. A
// due date kept from a split that ended keeps what it was.
func startAnew(ctx context.Context, tx pgx.Tx, billID int64) error {
	_, err := tx.Exec(ctx, `update bill_dues d set highest_cents = null, highest_on = null, unraised_cents = null, lower_on = null, higher_on = null
		from bill_splits sp where `+sharedNow, billID)
	return err
}

// sharedNow is the SQL test that the running split sp of bill $1 shares its due date d, which
// is not marked.
const sharedNow = `d.bill_id = $1 and d.closed_at is null and sp.bill_id = d.bill_id and sp.ended_on is null and ` + splits.CoversSQL + `
	and not exists (select 1 from split_entries e where e.bill_due_id = d.id and e.group_id <> sp.group_id and e.deleted_at is null)`

// newDetails is the shareChange of the details, for the due dates to come and the unpaid
// ones that det does not list any more. One that is paid ahead has its new amount too, and
// the rest is due, unless its month is settled. A payoff that keeps its date since was, with
// no payment due before it then or now, has nothing new.
func (s *Service) newDetails(was, det *Details) shareChange {
	today := s.today()
	payoff := det.term().payoffOn
	same := payoff
	if payoff != nil {
		paysFirst := func(d *Details) bool {
			return len(d.dates().in(today.AddDate(0, 0, -1), payoff.AddDate(0, 0, -1))) > 0
		}
		if !equalDate(payoff, was.term().payoffOn) || paysFirst(was) || paysFirst(det) {
			same = nil
		}
	}
	return func(ctx context.Context, tx pgx.Tx, billID int64) error {
		var first *time.Time
		if err := tx.QueryRow(ctx, `select min(scheduled_on) from bill_dues where bill_id = $1`, billID).Scan(&first); err != nil || first == nil {
			return err
		}
		listed := det.dates().in(first.AddDate(0, 0, -1), today)
		for _, k := range det.kept {
			listed = append(listed, k.on)
		}
		if payoff != nil {
			listed = append(listed, *payoff)
		}
		_, err := tx.Exec(ctx, `update bill_dues d set highest_cents = null, highest_on = null, unraised_cents = null, lower_on = null, higher_on = null,
				actual_cents = case when d.scheduled_on < $2 or exists (select 1 from split_entries e
					join settled_months m on m.group_id = e.group_id and m.month = e.month where e.bill_due_id = d.id and e.deleted_at is null) then d.actual_cents end
			from bill_splits sp where (d.scheduled_on >= $2 or d.actual_cents is null and d.scheduled_on <> all($3))
				and d.scheduled_on is distinct from $4 and `+sharedNow, billID, today, listed, same)
		return err
	}
}

// storeShare stores the amount a group shares on a due date. One of 0 is put away:
// a payment linked later can bring it back.
func storeShare(ctx context.Context, tx pgx.Tx, dueID int64, a shareAmount) error {
	_, err := tx.Exec(ctx, `update bill_dues set highest_cents = $2, highest_on = $3, unraised_cents = $4, lower_on = $5, higher_on = $6, owed_cents = $7,
		deleted_at = case when $8 then coalesce(deleted_at, now()) end where id = $1`,
		dueID, a.highest, a.highestOn, a.unraised, a.lowerOn, a.higherOn, a.owed, a.amount == 0)
	return err
}
