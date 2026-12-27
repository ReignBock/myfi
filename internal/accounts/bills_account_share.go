package accounts

import (
	"cmp"
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/financeday"
	"github.com/ReignBock/myfi/internal/money"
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
	amount  money.Cents  // 0 when nothing is due
	highest *money.Cents // the most it can be, nil to work the amount out anew: see shareFacts.most
	owed    *money.Cents // what the account owed when it was last worked out, nil to compare anew
	// The first day the result was lower than the amount, and the first day it was
	// higher with no payment linked.
	lowerOn, higherOn *time.Time
	// after is the result once a payment of extra is linked too.
	after func(extra money.Cents) money.Cents
}

// shareFacts are what a due date's amount follows. most is the result with nothing
// taken off for the due dates before it: a payment of one of those can be out of the
// balance and not linked yet. exact says that the balance has
// every linked payment in it, as a manual account's has. wasPaid says that the
// due date was paid in full when last stored.
type shareFacts struct {
	result, most, linked, owed money.Cents
	exact, wasPaid             bool
	today                      time.Time
}

// next returns the amount after the facts f. Payments raise it up to themselves: see
// raised. One paid in full stays. A higher result counts when the account owes more,
// and the payments linked cannot be why: there are none, or the balance is exact.
// With none linked, any higher result counts after shareWait days. A lower one
// always waits that long, and one of 0 then ends a due date without payments.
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
		a.highest = &highest
		return a
	}
	a.amount = a.raised(f.result, f.linked)
	waited := func(since *time.Time) bool {
		return since != nil && !f.today.Before(since.AddDate(0, 0, shareWait))
	}
	switch {
	case a.amount > 0 && f.linked >= a.amount: // paid
	case result > a.amount && (rose && (f.linked == 0 || f.exact) || f.linked == 0 && waited(higher)):
		highest := max(*a.highest, result, f.most)
		a.amount, a.highest = result, &highest
	case result > a.amount && f.linked == 0:
		a.higherOn = cmp.Or(higher, &f.today)
	case result < a.amount && !waited(lower):
		a.lowerOn = cmp.Or(lower, &f.today)
	case result < a.amount && (result > 0 || f.linked == 0):
		a.amount = result
	}
	return a
}

// raised returns the amount once payments of linked are linked, with the result that
// gives. They raise it up to themselves: a person who pays more than the amount shown
// pays what the lender asked for.
func (a shareAmount) raised(result, linked money.Cents) money.Cents {
	return max(a.amount, min(*a.highest, result, linked))
}

// same reports whether two amounts are stored alike.
func (a shareAmount) same(b shareAmount) bool {
	return a.amount == b.amount && equalCents(a.owed, b.owed) && equalDate(a.lowerOn, b.lowerOn) && equalDate(a.higherOn, b.higherOn) && equalCents(a.highest, b.highest)
}

// runs reports whether the running split covers the due date on on, which the
// stored one k stands for, -1 for none.
func (s sharedDues) runs(k int, on time.Time) bool {
	return s.covers(on) || k >= 0 && s.covers(s.rows[k].was.ScheduledOn)
}

// countShared works out the amounts that a group shares and fills in what is paid
// of all the amounts due of a loan or promotion account.
func countShared(ctx context.Context, q querier, a dueAccount, items []Due, links []paymentLink, shared sharedDues, days financeday.Days, today time.Time) error {
	det, err := readDetails(ctx, q, a.id)
	if err != nil {
		return err
	}
	countPayments(items, links, shared, days, det, today)
	if shared.from == nil {
		return nil
	}
	if err := shareAmounts(ctx, q, a, det, items, links, shared, today); err != nil {
		return err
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
// oldest first. Each leaves the ones after it what the account owes less what is
// still to pay of it, and so does an amount due nobody shares that is still to come.
// The private ones already have what is paid of them.
func shareAmounts(ctx context.Context, q querier, a dueAccount, det *Details, items []Due, links []paymentLink, shared sharedDues, today time.Time) error {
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
	var taken money.Cents
	for i, k := range shared.pair(on) {
		d := &items[i]
		in := escrowOn(escrow, d.DueOn)
		if !shared.runs(k, d.DueOn) {
			if !d.shared && !d.Covered && !d.Handled && !d.DueOn.Before(today) {
				taken += toLoan(d.Amount-d.Paid, in)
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
		left := owed - taken
		// result is what the due date comes to when the account still owes left for it
		// and a payment of extra is linked too. A payment pays the escrow first, and the
		// rest is what it took off the loan.
		result := func(left, extra money.Cents) money.Cents {
			most := money.MaxBillCents
			if !d.Payoff && det.PaymentCents != nil {
				most = *det.PaymentCents
			}
			if !known {
				if d.Payoff {
					return row.share.amount
				}
				return most
			}
			off := toLoan(row.paid+extra, in)
			if exact {
				off = toLoan(extra, in)
				for _, l := range links {
					if row.ID != 0 && l.dueID == row.ID {
						off += toLoan(l.amount, escrowOn(escrow, l.on))
					}
				}
			}
			if left+off <= 0 {
				return 0
			}
			return min(most, left+off+in)
		}
		after := func(extra money.Cents) money.Cents { return result(left, extra) }
		now := shareAmount{owed: &owed}
		switch {
		case k >= 0 && row.Closed:
			now = row.share
		case k >= 0:
			now = row.share.next(shareFacts{result: after(0), most: result(owed, 0), linked: row.paid, owed: owed, exact: exact, wasPaid: row.was.Actual != nil, today: today})
			// Paid another way: a lower result does not wait, unless nothing is linked. The
			// fall is then most likely the payment, and the person confirms what they see.
			if r := after(0); d.Handled && row.paid > 0 && r > 0 && r < now.amount {
				now.amount, now.lowerOn = r, nil
			}
		default:
			now.amount = max(0, after(0))
			if known && owed <= 0 {
				now.amount = d.Amount // its payment came first: the finance day still had it
			}
			highest := max(now.amount, result(owed, 0))
			now.highest = &highest
		}
		now.after = after
		d.Amount, d.share = now.amount, &now
		d.Predicted = predicted && (d.Payoff || det.PaymentCents == nil || d.Amount < *det.PaymentCents) || d.Payoff && taken > 0
		if !d.Handled && row.paid < d.Amount {
			taken += toLoan(d.Amount-row.paid, in)
		}
	}
	return nil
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

// startAnew is the shareChange of the details and the escrow: the amounts become what
// they come to now.
func startAnew(ctx context.Context, tx pgx.Tx, billID int64) error {
	_, err := tx.Exec(ctx, `update bill_dues set highest_cents = null, lower_on = null, higher_on = null where bill_id = $1 and closed_at is null`, billID)
	return err
}

// storeShare stores the amount a group shares on a due date. One of 0 is put away:
// a payment linked later can bring it back.
func storeShare(ctx context.Context, tx pgx.Tx, dueID int64, a shareAmount) error {
	_, err := tx.Exec(ctx, `update bill_dues set highest_cents = $2, lower_on = $3, higher_on = $4, owed_cents = $5,
		deleted_at = case when $6 then coalesce(deleted_at, now()) end where id = $1`, dueID, a.highest, a.lowerOn, a.higherOn, a.owed, a.amount == 0)
	return err
}

// lowered returns the index of the due date that the payment l of payer's account
// goes to when no shared one is open, and its amount with l. It is the oldest one that l
// raises: the balance lowered or ended it before l was linked. One that another person
// pays takes none. -1 for none.
func (p accountPlan) lowered(l paymentLink, payer int64) (int, money.Cents) {
	for i, d := range p.dues {
		if !d.covered || d.settled || d.Closed || d.share.after == nil || d.share.highest == nil || l.on.Before(d.start) || d.payer != 0 && d.payer != payer {
			continue
		}
		if amount := d.share.raised(d.share.after(l.amount), d.paid+l.amount); amount > d.share.amount {
			return i, amount
		}
	}
	return -1, 0
}
