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
// the stored due date it names, 0 for none, and had those it has named so far, the
// latest first.
type accountPayment struct {
	payer   int64 // the owner of the account it is from, 0 when that is gone
	inGroup bool  // the payer is in the group, or nobody
	had     []hadDue
	paymentLink
}

// hadDue is a due date that a payment names or has named.
type hadDue struct {
	due      int64
	seq      int64 // when it got it or was unlinked from it, higher for later
	leftOver bool  // it got it when it came free, not when a person linked it
}

// named returns when the payment got the due date it names, and how.
func (l accountPayment) named() hadDue {
	for _, h := range l.had {
		if h.due == l.dueID {
			return h
		}
	}
	return hadDue{due: l.dueID}
}

// accountPayments returns the payments of an account by date, and those of one date
// by transaction. group is the one that splits its bill. One that counts for 0, since
// nobody knows what arrived, pays no due date and is left out.
func accountPayments(ctx context.Context, q querier, accountID, group int64) ([]accountPayment, error) {
	rows, err := q.Query(ctx, `select l.id, coalesce(a.owner_id, 0),
			a.id is null or exists (select 1 from group_members m where m.group_id = $2 and m.person_id = a.owner_id),
			l.snap_posted_on, l.counted_cents, coalesce(l.bill_due_id, 0),
			(select coalesce(array_agg(p.bill_due_id order by p.seq desc), '{}') from payment_dues p where p.transaction_id = l.transaction_id),
			(select coalesce(array_agg(p.seq order by p.seq desc), '{}') from payment_dues p where p.transaction_id = l.transaction_id),
			(select coalesce(array_agg(p.left_over order by p.seq desc), '{}') from payment_dues p where p.transaction_id = l.transaction_id)
		from payment_links l left join transactions t on t.id = l.transaction_id left join accounts a on a.id = t.account_id
		where l.target_account_id = $1 and l.counted_cents > 0 and (t.id is null or t.source <> 'expected')
		order by l.snap_posted_on, l.transaction_id, l.id`, accountID, group)
	if err != nil {
		return nil, fmt.Errorf("list the payments of account %d: %w", accountID, err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (accountPayment, error) {
		var l accountPayment
		var dues, seqs []int64
		var leftOver []bool
		err := r.Scan(&l.id, &l.payer, &l.inGroup, &l.on, &l.amount, &l.dueID, &dues, &seqs, &leftOver)
		for i, due := range dues {
			l.had = append(l.had, hadDue{due: due, seq: seqs[i], leftOver: leftOver[i]})
		}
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
	return s.givePayments(ctx, tx, &actor, b, sp, change{added: linkID})
}

// change is why the payments of an account are given out again: a payment was linked,
// or one of a person was unlinked, or neither.
type change struct {
	added int64 // the payment just linked, 0 for none
	gone  int64 // whose payment was just unlinked, 0 for none
}

// givePayments gives the payments of a locked account to the due dates of its
// running split sp, and brings the entries in line. It runs after each link and
// unlink. While one person pays, it starts over each time, so the order in which
// people link payments does not matter. actor is nil when no person made the change.
//
// Payments go by date. Each goes whole to the oldest due date that is not paid in
// full and counts payments of its day. With none open, it goes to the oldest one
// that the balance lowered or ended, if it raises that one again. One that no due
// date can take names none. accountPlan.giveOut has the rules for more than one person.
//
// It first brings the due dates in line with the account, so the payments meet the
// amounts due as they are now.
func (s *Service) givePayments(ctx context.Context, tx pgx.Tx, actor *money.PersonID, b bills.Bill, sp *splits.Split, why change) error {
	if _, err := s.syncDues(ctx, tx, actor, b, sp); err != nil {
		return err
	}
	var filled []int64
	if err := s.placePayments(ctx, tx, actor, b, sp, func(p accountPlan) (map[int64]int, error) {
		pays, err := accountPayments(ctx, tx, *b.AccountID, sp.GroupID)
		if err != nil {
			return nil, err
		}
		out, err := p.giveOut(p.release(pays, why.added), why)
		for _, l := range pays {
			if i, ok := out[l.id]; ok && i >= 0 && l.dueID == 0 && l.id != why.added {
				filled = append(filled, l.id)
			}
		}
		return out, err
	}); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update payment_dues p set left_over = true from payment_links l
		where l.id = any($1) and p.transaction_id = l.transaction_id and p.bill_due_id = l.bill_due_id`, filled); err != nil {
		return fmt.Errorf("mark the left-over payments of bill %d: %w", b.ID, err)
	}
	return nil
}

// placed is the index of the due date that each payment is given to, by the payment's
// ID, -1 for none.
type placed map[int64]int

// giveOut gives out the payments, and returns those that change.
//
// While one person pays, all go by date. With more than one, a payment that has a
// due date is never left without:
//
//   - One linked again gets back the due date it had: see giveBack.
//   - Else those with a due date and the added one go by date: see byDate.
//   - Else each keeps the one it has, and the added one goes to the oldest open to it.
//     It is refused when that one has another person's payment, unless that is only a
//     left-over part.
//
// The left-over payments, which have no due date, follow and pass other people's due
// dates by. So a payment counts for nobody only when no due date is open to it.
func (p accountPlan) giveOut(pays []accountPayment, why change) (placed, error) {
	slices.SortStableFunc(pays, func(a, b accountPayment) int { return a.on.Compare(b.on) })
	if i := slices.IndexFunc(p.dues, func(d splitDue) bool { return d.covered }); i >= 0 {
		p.pays = slices.DeleteFunc(slices.Clone(pays), func(l accountPayment) bool { return l.on.Before(p.dues[i].start) })
	}
	was := placed{}
	for _, l := range pays {
		was[l.id] = -1
		if l.dueID != 0 {
			was[l.id] = slices.IndexFunc(p.dues, func(d splitDue) bool { return d.ID == l.dueID })
		}
	}
	var out placed
	if p.onePayer(pays, why.gone) {
		var err error
		if out, err = p.give(pays, true); err != nil {
			return nil, err
		}
	} else {
		start := slices.Clone(p.dues)
		if i := slices.IndexFunc(pays, func(l accountPayment) bool { return l.id == why.added }); i < 0 {
			out = p.fill(start, pays, was)
		} else {
			got, err := p.add(start, pays, was, pays[i])
			if err != nil {
				return nil, err
			}
			out = p.fill(start, pays, got)
			for _, l := range pays {
				if out[l.id] >= 0 {
					continue
				}
				if better := p.byDate(start, pays, out, l); better != nil {
					out = p.fill(start, pays, better)
				}
			}
			p.put(start, pays, out)
		}
	}
	maps.DeleteFunc(out, func(id int64, i int) bool {
		return i == was[id] && (i < 0 || p.dues[i].ID != 0)
	})
	return out, nil
}

// add gives the payment l a due date beside those that have one in at.
func (p accountPlan) add(start []splitDue, pays []accountPayment, at placed, l accountPayment) (placed, error) {
	for _, h := range l.had {
		if got := p.giveBack(start, pays, at, l, h); got != nil {
			return got, nil
		}
	}
	if got := p.byDate(start, pays, at, l); got != nil {
		return got, nil
	}
	p.put(start, pays, at)
	i, refused := p.target(l, true)
	out := maps.Clone(at)
	if !refused {
		out[l.id] = i
		return out, nil
	}
	for _, o := range pays {
		if at[o.id] == i && o.named().leftOver {
			out[o.id] = -1
		}
	}
	if p.put(start, pays, out); p.dues[i].payer != 0 {
		return nil, &ConflictError{Reason: splits.ReasonOneOwner}
	}
	out[l.id] = i
	return out, nil
}

// put starts the due dates over from start, with the payments on those at has.
func (p accountPlan) put(start []splitDue, pays []accountPayment, at placed) {
	copy(p.dues, start)
	for i := range p.dues {
		p.dues[i].given = slices.Clip(p.dues[i].given)
	}
	for _, l := range pays {
		if i := at[l.id]; i >= 0 {
			p.take(i, l)
		}
	}
}

// fill gives the payments without a due date in at to those still open.
func (p accountPlan) fill(start []splitDue, pays []accountPayment, at placed) placed {
	p.put(start, pays, at)
	out := maps.Clone(at)
	got, _ := p.give(slices.DeleteFunc(slices.Clone(pays), func(l accountPayment) bool { return at[l.id] >= 0 }), false)
	maps.Copy(out, got)
	return out
}

// byDate gives out the payments that have a due date in at and l by date. It is nil
// when two people meet on a due date, when one is left without, or when l has none open
// to it and the due dates get no more than before.
func (p accountPlan) byDate(start []splitDue, pays []accountPayment, at placed, l accountPayment) placed {
	p.put(start, pays, at)
	covered := p.covered(start)
	open, _ := p.target(l, true)
	p.put(start, nil, nil)
	got, err := p.give(slices.DeleteFunc(slices.Clone(pays), func(o accountPayment) bool { return at[o.id] < 0 && o.id != l.id }), true)
	if err != nil {
		return nil
	}
	for _, i := range got {
		if i < 0 {
			return nil
		}
	}
	if open < 0 && p.covered(start) <= covered {
		return nil
	}
	out := maps.Clone(at)
	maps.Copy(out, got)
	return out
}

// giveBack puts l, which is linked again, on the due date h that it had. The
// left-over payments that got it since lose it. It is nil when the due date has
// another person's payment, or payments linked since pay it in full.
func (p accountPlan) giveBack(start []splitDue, pays []accountPayment, at placed, l accountPayment, h hadDue) placed {
	i := slices.IndexFunc(p.dues, func(d splitDue) bool { return d.ID == h.due && d.takes() })
	if i < 0 {
		return nil
	}
	out, since := maps.Clone(at), false
	for _, o := range pays {
		if n := o.named(); at[o.id] == i && n.seq > h.seq {
			if n.leftOver {
				out[o.id] = -1
			} else {
				since = true
			}
		}
	}
	p.put(start, pays, out)
	if d := p.dues[i]; d.payer != 0 && l.payer != 0 && d.payer != l.payer || since && !d.open() {
		return nil
	}
	out[l.id] = i
	return out
}

// onePayer reports whether one person at most pays the due dates of the split. gone
// is whose payment was just unlinked, 0 for none.
func (p accountPlan) onePayer(pays []accountPayment, gone int64) bool {
	who := gone
	same := func(payer int64) bool {
		who = cmp.Or(who, payer)
		return payer == 0 || payer == who
	}
	return !slices.ContainsFunc(pays, func(l accountPayment) bool { return !same(l.payer) }) &&
		!slices.ContainsFunc(p.dues, func(d splitDue) bool { return d.takes() && !same(d.payer) })
}

// covered returns what the payments pay of the amounts that the due dates had in was,
// before payments raised them.
func (p accountPlan) covered(was []splitDue) money.Cents {
	var n money.Cents
	for i, d := range was {
		if d.covered && !d.gone && d.Expected != nil {
			n += min(p.dues[i].paid, *d.Expected)
		}
	}
	return n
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

// give gives payments, oldest first, to the due dates that take them. Among the
// payments of one date, a due date takes the one nearest to its own amount.
//
// One person pays a due date. With strict set, a payment that finds another
// person's is a ConflictError. Else it passes that one by.
func (p accountPlan) give(pays []accountPayment, strict bool) (placed, error) {
	type choice struct {
		pay, due int
		refused  int         // 1 when another person pays the due date
		off      money.Cents // how far the payment is from the due date's own amount
	}
	out := placed{}
	for pays = slices.Clone(pays); len(pays) > 0; {
		var best *choice
		for k, l := range pays {
			if !l.on.Equal(pays[0].on) {
				break
			}
			i, refused := p.target(l, strict)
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
			out[pays[0].id] = -1 // the rest of the date finds no due date
			pays = pays[1:]
			continue
		}
		if best.refused == 1 {
			return nil, &ConflictError{Reason: splits.ReasonOneOwner}
		}
		l := pays[best.pay]
		p.take(best.due, l)
		out[l.id] = best.due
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
		return !l.on.Before(d.start) || d.ID != 0 && (l.dueID == d.ID || slices.ContainsFunc(l.had, func(h hadDue) bool { return h.due == d.ID }))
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
		d.share, d.raised, d.gone = d.share.raise(amount), true, false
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
	// The payments not given out lowered the balance too.
	taken := d.share.private
	for _, o := range p.pays {
		if o.id != l.id {
			taken -= toLoan(o.amount, d.share.escrow)
		}
	}
	for _, e := range p.dues {
		for _, g := range e.given {
			if slices.ContainsFunc(p.pays, func(o accountPayment) bool { return o.id == g.id }) {
				taken += toLoan(g.amount, d.share.escrow)
			}
		}
	}
	taken = min(taken, d.share.private)
	for _, e := range p.dues[:i] {
		if e.takes() && !e.gone && e.share.result != nil && e.paid < e.share.amount {
			taken += toLoan(e.share.amount-e.paid, e.share.escrow)
		}
	}
	return d.share.raised(d.share.result(taken, links), d.paid+l.amount, d.share.early(links))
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
