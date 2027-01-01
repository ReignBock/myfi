package accounts

import (
	"cmp"
	"maps"
	"slices"
	"time"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

// giveAll releases the payments and gives them out. One that counts for an amount due nobody
// shares goes to a shared due date instead when that takes more of it.
func (p accountPlan) giveAll(pays []accountPayment, why change) (placed, error) {
	dues := slices.Clone(p.dues)
	var shared []int64
	for {
		out, err := p.giveOut(p.release(slices.Clone(pays), why.added, shared), why)
		if err != nil {
			return nil, err
		}
		if i, ok := out[why.added]; why.added != 0 && (!ok || i < 0) {
			// It pays an amount due nobody shares, or none. A later payment that paid that one
			// before is free now.
			why = change{}
		} else {
			more := placed{}
			p.giveMore(slices.DeleteFunc(slices.Clone(pays), func(l accountPayment) bool {
				i, ok := out[l.id]
				return ok && i >= 0 || !ok && l.dueID != 0 || !l.inGroup || slices.Contains(shared, l.id)
			}), more, false)
			if len(more) == 0 {
				return out, nil
			}
			shared = slices.AppendSeq(shared, maps.Keys(more))
		}
		copy(p.dues, dues)
	}
}

// placed is the index of the due date that each payment is given to, by the payment's
// ID, -1 for none.
type placed map[int64]int

// giveOut gives out the payments, and returns those that change. Each payment keeps
// the due date it has. Three things change that:
//
//   - The payment just linked gets a due date: see add.
//   - One without a due date goes to the oldest one open to it. It passes by a due date
//     that another person pays: see fill.
//   - All go by date, when nobody has less that way: see byDate.
//
// So a payment counts for nobody only when no due date is open to it. What a person's
// payments pay gets less only by what that person's own unlink or correction takes
// away. One thing more can take from it: a payment that is linked again takes its due
// date back from one that got it free. See add and giveBack.
func (p accountPlan) giveOut(pays []accountPayment, why change) (placed, error) {
	slices.SortStableFunc(pays, func(a, b accountPayment) int { return a.on.Compare(b.on) })
	p.pays = p.sinceFirst(pays)
	was := placed{}
	for _, l := range pays {
		was[l.id] = -1
		if l.dueID != 0 {
			was[l.id] = slices.IndexFunc(p.dues, func(d splitDue) bool { return d.ID == l.dueID })
		}
	}
	start := slices.Clone(p.dues)
	out := was
	if i := slices.IndexFunc(pays, func(l accountPayment) bool { return l.id == why.added }); i >= 0 {
		var err error
		if out, err = p.add(start, pays, was, pays[i], why.again); err != nil {
			return nil, err
		}
	}
	out = p.arrange(start, pays, out)
	p.put(start, pays, out)
	maps.DeleteFunc(out, func(id int64, i int) bool {
		return i == was[id] && (i < 0 || p.dues[i].ID != 0)
	})
	return out, nil
}

// sinceFirst returns the payments since the ones of the first shared due date count.
func (p accountPlan) sinceFirst(pays []accountPayment) []accountPayment {
	var first *time.Time
	for _, d := range p.dues {
		if d.covered && (first == nil || d.start.Before(*first)) {
			first = &d.start
		}
	}
	if first == nil {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(pays), func(l accountPayment) bool { return l.on.Before(*first) })
}

// arrange gives the payments without a due date in at to those still open, and all out
// by date, until nothing changes. A payment that going by date leaves without a due
// date gets one that is still open in the end.
func (p accountPlan) arrange(start []splitDue, pays []accountPayment, at placed) placed {
	for range len(pays) + 1 {
		at = p.fill(start, pays, at)
		next := at
		if got := p.byDate(start, pays, at, 0); got != nil {
			next = got
		}
		for _, l := range pays {
			if next[l.id] >= 0 {
				continue
			}
			if got := p.byDate(start, pays, next, l.id); got != nil && got[l.id] >= 0 {
				next = got
				break
			}
		}
		if maps.Equal(next, at) {
			break
		}
		at = next
	}
	return p.fill(start, pays, at)
}

// add gives the payment l, which was just linked, a due date beside those in at. One
// that was unlinked from a due date gets that one back if it can: see giveBack. Nobody
// has less for that than before the link. Its own payer has no less in total or in due
// dates that are paid in full. Each other person has no less in total, but for what
// their payments paid that got a due date free and give it back now. Else all go by
// date with it, when nobody has less that way than before the link: see byDate. Else
// each stays, and it goes to the oldest due date open to it. When another person pays
// that one, it is refused, unless again says that it was linked to the account before:
// then it passes that due date by, as fill has it.
func (p accountPlan) add(start []splitDue, pays []accountPayment, at placed, l accountPayment, again bool) (placed, error) {
	if i := slices.IndexFunc(l.had, func(h hadDue) bool { return h.how == unlinked }); i >= 0 {
		if got := p.giveBack(start, pays, at, l, l.had[i].due, l.had[i].seq); got != nil {
			// A payment that moved here and does not go back must find another due date. Else
			// all stay, and l goes like a new payment.
			after := p.arrange(start, pays, got)
			lost := slices.ContainsFunc(pays, func(o accountPayment) bool { return got[o.id] < 0 && after[o.id] < 0 && o.named().how == gotMoved })
			now := p.credits(start, pays, after)
			full := p.paidInFull(l.payer)
			// What a payment paid that got its due date free, and gives it back now, does not
			// count as its payer's.
			firm := maps.Clone(at)
			for _, o := range pays {
				if o.named().how == gotFree && got[o.id] < 0 && after[o.id] != at[o.id] {
					firm[o.id] = -1
				}
			}
			for who, was := range p.credits(start, pays, firm) {
				lost = lost || who != l.payer && now[who] < was
			}
			was := p.credits(start, pays, at)[l.payer]
			if !lost && now[l.payer] >= was && full >= p.paidInFull(l.payer) {
				return got, nil
			}
		}
	}
	if got := p.byDate(start, pays, at, l.id); got != nil && got[l.id] >= 0 {
		return got, nil
	}
	p.put(start, pays, at)
	i, refused := p.target(l, true)
	if refused && !again {
		return nil, &ConflictError{Reason: splits.ReasonOneOwner}
	}
	out := maps.Clone(at)
	if !refused {
		out[l.id] = i
	}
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

// credits returns what each person's payments pay of the amounts due, with the payments
// on the due dates that at has. Money beyond a due date's amount counts for nobody.
func (p accountPlan) credits(start []splitDue, pays []accountPayment, at placed) map[int64]money.Cents {
	p.put(start, pays, at)
	return p.credit()
}

// credit is credits for the payments as the due dates have them now.
func (p accountPlan) credit() map[int64]money.Cents {
	out := map[int64]money.Cents{}
	for _, d := range p.dues {
		if d.takes() && d.links > 0 && d.Expected != nil {
			out[d.payer] += min(d.paid, *d.Expected)
		}
	}
	return out
}

// paidInFull returns how many due dates the payments of who reach the amount of, as the
// due dates have them now.
func (p accountPlan) paidInFull(who int64) int {
	n := 0
	for _, d := range p.dues {
		if d.takes() && d.links > 0 && d.payer == who && d.Expected != nil && d.paid >= *d.Expected {
			n++
		}
	}
	return n
}

// byDate gives out the payments that have a due date in at, and the payment added, by
// date: the oldest first, each to the oldest due date open to it. One that finds none
// counts for nobody. It is nil unless that is as good for each person as at is: no two
// people meet on a due date, and the person's payments pay at least as much of the
// amounts due as they do where at has them. While the amounts due are the same, they
// pay at least as many due dates in full too: a payment that the bank gave an earlier
// date can count for a later due date only, and must not leave it half paid.
//
// This is the one rule for giving payments out again, whatever the reason: a link, an
// unlink, a correction or a new month, of one person's payments or of two. While
// nothing stands against it, the payments are where they are when each is linked on
// its day, in any order of linking.
func (p accountPlan) byDate(start []splitDue, pays []accountPayment, at placed, added int64) placed {
	p.put(start, nil, nil)
	got, err := p.give(slices.DeleteFunc(slices.Clone(pays), func(o accountPayment) bool { return at[o.id] < 0 && o.id != added }), true)
	if err != nil {
		return nil
	}
	now := p.credit()
	full, owed := map[int64]int{}, map[money.Cents]bool{}
	for _, d := range p.dues {
		if d.takes() && d.links > 0 && d.Expected != nil {
			full[d.payer], owed[*d.Expected] = p.paidInFull(d.payer), true
		}
	}
	credits := p.credits(start, pays, at)
	for _, d := range p.dues {
		if d.takes() && d.links > 0 && d.Expected != nil {
			owed[*d.Expected] = true
		}
	}
	for who, was := range credits {
		if now[who] < was || len(owed) == 1 && full[who] < p.paidInFull(who) {
			return nil
		}
	}
	out := maps.Clone(at)
	maps.Copy(out, got)
	return out
}

// giveBack puts l on the due date that it had until left, a place in the order of
// hadDue.seq. The payments that got it after that without a person's link lose it: those
// that got it when it came free, and those that moved there. One that moved goes back to
// the due date it came from in the same way. The caller finds the others a due date. It
// is nil when another person pays the due date with a payment that a person linked, or
// when the payments that keep it pay it in full.
func (p accountPlan) giveBack(start []splitDue, pays []accountPayment, at placed, l accountPayment, due, left int64) placed {
	i := slices.IndexFunc(p.dues, func(d splitDue) bool { return d.ID == due && d.takes() })
	if i < 0 {
		return nil
	}
	out := maps.Clone(at)
	var moved []accountPayment
	for _, o := range pays {
		n := o.named()
		if o.id == l.id || o.dueID != due || at[o.id] != i || n.seq <= left {
			continue
		}
		switch n.how {
		case gotMoved:
			out[o.id] = -1
			moved = append(moved, o)
		case gotFree:
			out[o.id] = -1
		}
	}
	p.put(start, pays, out)
	if d := p.dues[i]; d.payer != 0 && d.payer != l.payer || !d.open() {
		return nil
	}
	out[l.id] = i
	for _, o := range moved {
		// had[0] is the one it moved to, had[1] the one it had before.
		if len(o.had) < 2 {
			continue
		}
		if got := p.giveBack(start, pays, out, o, o.had[1].due, o.had[0].seq); got != nil {
			out = got
		}
	}
	return out
}

// release takes the payments off the due dates that wait for them and returns those
// to give out again. A payment stays where it is when it names a due date that is
// settled, marked Paid another way or not in the running split, when it counts for
// an amount due nobody shares and is not in shared, or when its payer has left the
// group or is unknown.
func (p accountPlan) release(pays []accountPayment, added int64, shared []int64) []accountPayment {
	for i := range p.dues {
		if d := &p.dues[i]; d.takes() {
			d.paid, d.links, d.payer = 0, 0, 0
			d.settle("")
		}
	}
	left := p.privateLeft()
	return slices.DeleteFunc(pays, func(l accountPayment) bool {
		if l.id == added || slices.Contains(shared, l.id) {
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
	other := func(d splitDue) bool { return d.payer != 0 && d.payer != l.payer }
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
	for _, i := range byOrder(p.private) {
		if p.privateWindows[i].has(l.on) {
			takes[i] = min(l.amount-total, left[i])
			total += takes[i]
		}
	}
	return takes, total
}
