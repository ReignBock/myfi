package accounts

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

// accountPayment is a payment of an account whose bill a group splits. Its dueID is
// the stored due date it names, 0 for none, and before those it has named so far.
type accountPayment struct {
	payer   int64 // the owner of the account it is from, 0 when that is gone
	inGroup bool  // the payer is in the group, or nobody
	before  []int64
	paymentLink
}

// accountPayments returns the payments of an account by date, and those of one date
// by transaction. group is the one that splits its bill.
func accountPayments(ctx context.Context, q querier, accountID, group int64) ([]accountPayment, error) {
	rows, err := q.Query(ctx, `select l.id, coalesce(a.owner_id, 0),
			a.id is null or exists (select 1 from group_members m where m.group_id = $2 and m.person_id = a.owner_id),
			l.snap_posted_on, l.counted_cents, coalesce(l.bill_due_id, 0),
			array(select p.bill_due_id from payment_dues p where p.transaction_id = l.transaction_id)
		from payment_links l left join transactions t on t.id = l.transaction_id left join accounts a on a.id = t.account_id
		where l.target_account_id = $1 and (t.id is null or t.source <> 'expected')
		order by l.snap_posted_on, l.transaction_id, l.id`, accountID, group)
	if err != nil {
		return nil, fmt.Errorf("list the payments of account %d: %w", accountID, err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (accountPayment, error) {
		var l accountPayment
		err := r.Scan(&l.id, &l.payer, &l.inGroup, &l.on, &l.amount, &l.dueID, &l.before)
		return l, err
	})
	if err != nil {
		return nil, fmt.Errorf("list the payments of account %d: %w", accountID, err)
	}
	return out, nil
}

// paySplit gives the new payment linkID of a locked account to the due date it
// pays, when a group splits the account's payment.
func (s *Service) paySplit(ctx context.Context, tx pgx.Tx, actor money.PersonID, accountID, linkID int64) error {
	b, sp, ok, err := accountBill(ctx, tx, accountID)
	if err != nil || !ok || sp == nil {
		return err
	}
	return s.givePayments(ctx, tx, &actor, b, sp, linkID)
}

// givePayments gives the payments of a locked account to the due dates of its
// running split sp, and brings the entries in line. It runs after each link and
// unlink and starts over each time, so the order in which people link payments does
// not matter. added is the payment just linked, 0 after an unlink. actor is nil when no
// person made the change.
//
// Payments go by date. Each goes whole to the oldest due date that is not paid in
// full and counts payments of its day. With none open, it goes to the oldest one
// that the balance lowered or ended, if it raises that one again. One that no due
// date can take names none.
//
// It first brings the split in line with the account, so the payments meet the
// amounts due as they are now.
func (s *Service) givePayments(ctx context.Context, tx pgx.Tx, actor *money.PersonID, b bills.Bill, sp *splits.Split, added int64) error {
	if err := s.syncSplit(ctx, tx, actor, b, sp); err != nil {
		return err
	}
	return s.placePayments(ctx, tx, actor, b, sp, func(p accountPlan) (map[int64]int, error) {
		pays, err := accountPayments(ctx, tx, *b.AccountID, sp.GroupID)
		if err != nil {
			return nil, err
		}
		return p.giveOut(p.release(pays, added), added)
	})
}

// giveOut is give in the first of these orders that puts no two people on one due date:
//
//  1. all payments by date
//  2. those that name a due date and the added one, then the rest
//  3. those that name a due date, then the rest, while the added one counts for nobody.
//     It is refused when the oldest due date open to it has another person's payment.
//
// So a second person's payment that was left over takes no due date from the one who
// paid it. After an unlink nothing is refused: the last order passes other people's due
// dates by.
func (p accountPlan) giveOut(pays []accountPayment, added int64) (map[int64]int, error) {
	var named, rest, extra []accountPayment
	for _, l := range pays {
		switch {
		case l.id == added:
			extra = append(extra, l)
		case l.dueID != 0:
			named = append(named, l)
		default:
			rest = append(rest, l)
		}
	}
	due := slices.Clone(p.dues)
	try := func(strict bool, turns ...[]accountPayment) (map[int64]int, error) {
		copy(p.dues, due)
		for i := range p.dues {
			p.dues[i].given = slices.Clip(p.dues[i].given)
		}
		out := map[int64]int{}
		for _, t := range turns {
			got, err := p.give(slices.Clone(t), added, strict)
			if err != nil {
				return nil, err
			}
			maps.Copy(out, got)
		}
		return out, nil
	}
	out, err := try(true, pays)
	if err == nil {
		return out, nil
	}
	both := slices.DeleteFunc(slices.Clone(pays), func(l accountPayment) bool { return l.dueID == 0 && l.id != added })
	if out, err := try(true, both, rest); err == nil {
		return out, nil
	}
	if len(extra) == 0 {
		return try(false, pays)
	}
	if out, err = try(true, named); err != nil {
		return nil, err
	}
	if _, refused := p.target(extra[0], true); refused {
		return nil, &ConflictError{Reason: splits.ReasonOneOwner}
	}
	left, err := p.give(rest, added, true)
	if err != nil {
		return nil, err
	}
	maps.Copy(out, left)
	return out, nil
}

// release takes the payments off the due dates that wait for them and returns those
// to give out again. A payment stays where it is when it names a due date that is
// settled, marked Paid another way or not in the running split, when it counts for
// an amount due nobody shares, or when its payer has left the group.
func (p accountPlan) release(pays []accountPayment, added int64) []accountPayment {
	for i := range p.dues {
		if d := &p.dues[i]; d.takes() {
			d.paid, d.links, d.payer = 0, 0, 0
			d.settle("")
		}
	}
	left := p.privateLeft()
	return slices.DeleteFunc(pays, func(l accountPayment) bool {
		if l.id == added {
			return false
		}
		if l.dueID != 0 {
			i := slices.IndexFunc(p.dues, func(d splitDue) bool { return d.ID == l.dueID })
			if i < 0 || !p.dues[i].takes() {
				return true
			}
			if !l.inGroup {
				p.take(i, l)
			}
			return !l.inGroup
		}
		takes, total := p.privateTakes(left, l.paymentLink)
		for i := range left {
			left[i] -= takes[i]
		}
		return total > 0 || !l.inGroup
	})
}

// give gives payments to the due dates that take them, and returns the index of the
// due date of each one that changes, -1 for none. Among the payments of one date, a
// due date takes the one nearest to its own amount.
//
// One person pays a due date. A payment that finds another person's is a
// ConflictError with strict set, unless it is not the added one and named no due date
// before: it then passes that one by.
func (p accountPlan) give(pays []accountPayment, added int64, strict bool) (map[int64]int, error) {
	type choice struct {
		pay, due int
		refused  int         // 1 when another person pays the due date
		off      money.Cents // how far the payment is from the due date's own amount
	}
	out := map[int64]int{}
	for len(pays) > 0 {
		var best *choice
		for k, l := range pays {
			if !l.on.Equal(pays[0].on) {
				break
			}
			i, refused := p.target(l, strict && (l.id == added || l.dueID != 0))
			if i < 0 {
				continue
			}
			c := choice{pay: k, due: i, off: abs(l.amount - p.dues[i].own())}
			if refused {
				c.refused = 1
			}
			if best == nil || cmp.Or(c.due-best.due, c.refused-best.refused, cmp.Compare(c.off, best.off)) < 0 {
				best = &c
			}
		}
		if best == nil {
			// The rest of the date finds no due date.
			if l := pays[0]; l.dueID != 0 {
				out[l.id] = -1
			}
			pays = pays[1:]
			continue
		}
		if best.refused == 1 {
			return nil, &ConflictError{Reason: splits.ReasonOneOwner}
		}
		l := pays[best.pay]
		p.take(best.due, l)
		if id := p.dues[best.due].ID; id == 0 || id != l.dueID {
			out[l.id] = best.due
		}
		pays = slices.Delete(pays, best.pay, best.pay+1)
	}
	return out, nil
}

// target returns the index of the due date that the payment l goes to, -1 for none:
// the oldest one open, else the oldest one it raises. With strict set, refused says
// that another person pays the oldest one open. Any other due date of another
// person takes none. The finance days can change after a payment was linked, so it
// also counts for the due dates it has named so far.
func (p accountPlan) target(l accountPayment, strict bool) (i int, refused bool) {
	other := func(d splitDue) bool { return d.payer != 0 && l.payer != 0 && d.payer != l.payer }
	counts := func(d splitDue) bool {
		return !l.on.Before(d.start) || d.ID != 0 && (l.dueID == d.ID || slices.Contains(l.before, d.ID))
	}
	for i, d := range p.dues {
		if d.covered && d.open() && counts(d) && (strict || !other(d)) {
			return i, other(d)
		}
	}
	for i, d := range p.dues {
		if d.takes() && counts(d) && !other(d) && p.raisedBy(i, l) > d.share.amount {
			return i, false
		}
	}
	return -1, false
}

// take gives a payment to the shared due date i, which it can raise.
func (p accountPlan) take(i int, l accountPayment) {
	d := &p.dues[i]
	if amount := p.raisedBy(i, l); amount > d.share.amount {
		d.share.amount, d.raised, d.gone = amount, true, false
		d.Expected = &amount
	}
	d.paid += l.amount
	d.links++
	d.given = append(d.given, l)
	d.payer = cmp.Or(d.payer, l.payer)
	d.settle("")
}

// raisedBy returns the amount of the due date i once it has the payment l too.
func (p accountPlan) raisedBy(i int, l accountPayment) money.Cents {
	d := p.dues[i]
	if d.share.result == nil || d.share.highest == nil {
		return d.share.amount
	}
	links := []paymentLink{l.paymentLink}
	for _, g := range d.given {
		links = append(links, g.paymentLink)
	}
	taken := d.share.private
	for _, e := range p.dues[:i] {
		if e.takes() && !e.gone && e.share.result != nil && e.paid < e.share.amount {
			taken += toLoan(e.share.amount-e.paid, e.share.escrow)
		}
	}
	return d.share.raised(d.share.result(taken, links), d.paid+l.amount)
}

// takes reports whether payments can go to the due date.
func (d splitDue) takes() bool { return d.covered && !d.settled && !d.Closed }

// own is the due date's own amount: the most it can be, whatever the balance made of
// it since.
func (d splitDue) own() money.Cents {
	if d.share.highest != nil {
		return *d.share.highest
	}
	return *d.Expected
}

// privateLeft returns what the amounts due nobody shares can take of payments.
func (p accountPlan) privateLeft() []money.Cents {
	left := make([]money.Cents, len(p.private))
	for i, d := range p.private {
		if !d.Handled {
			left[i] = d.Amount
		}
	}
	return left
}

// privateTakes returns what each amount due nobody shares takes of a payment when
// it can still take left, and the total.
func (p accountPlan) privateTakes(left []money.Cents, l paymentLink) (takes []money.Cents, total money.Cents) {
	takes = make([]money.Cents, len(left))
	for i := range left {
		if !l.on.Before(p.privateStarts[i]) {
			takes[i] = min(l.amount-total, left[i])
			total += takes[i]
		}
	}
	return takes, total
}
