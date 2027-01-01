package accounts

import (
	"cmp"
	"maps"
	"slices"
	"time"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

// This file decides which shared due date each payment of an account goes to. It reads and
// writes no database. An accountPlan with payments on its due dates is a board. Every
// function here leaves the board it is given as it is, and returns a new one. Only take
// changes one, and its callers give it a copy of their own.

// placed is the index of the due date that each payment is given to, by the payment's
// ID, -1 for none.
type placed map[int64]int

// copied returns a board that take can change without changing p.
func (p accountPlan) copied() accountPlan {
	p.dues = slices.Clone(p.dues)
	for i := range p.dues {
		p.dues[i].given = slices.Clip(p.dues[i].given)
	}
	return p
}

// giveAll releases the payments and gives them out. It returns the board then, and the
// payments that change. One that counts for an amount due nobody shares goes to a shared due
// date instead when that takes more of it.
func (p accountPlan) giveAll(pays []accountPayment, why change) (accountPlan, placed, error) {
	var shared []int64
	for {
		released, free := p.release(pays, why.added, shared)
		board, out, err := released.giveOut(free, why)
		if err != nil {
			return p, nil, err
		}
		if i, ok := out[why.added]; why.added != 0 && (!ok || i < 0) {
			// It pays an amount due nobody shares, or none. A later payment that paid that one
			// before is free now.
			why = change{}
			continue
		}
		_, more := board.giveMore(slices.DeleteFunc(slices.Clone(pays), func(l accountPayment) bool {
			i, ok := out[l.id]
			return ok && i >= 0 || !ok && l.dueID != 0 || !l.inGroup || slices.Contains(shared, l.id)
		}), false)
		if len(more) == 0 {
			return board, out, nil
		}
		shared = slices.AppendSeq(shared, maps.Keys(more))
	}
}

// giveOut gives out the payments. It returns the board then, and the payments that change.
// Each payment keeps the due date it has. Three things change that:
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
func (p accountPlan) giveOut(pays []accountPayment, why change) (accountPlan, placed, error) {
	pays = slices.Clone(pays)
	slices.SortStableFunc(pays, func(a, b accountPayment) int { return a.on.Compare(b.on) })
	p.pays = p.sinceFirst(pays)
	g := giveOut{start: p, pays: pays}
	before := g.named()
	out := before
	if i := slices.IndexFunc(pays, func(l accountPayment) bool { return l.id == why.added }); i >= 0 {
		var err error
		if out, err = g.add(before, pays[i], why.again); err != nil {
			return p, nil, err
		}
	}
	out = g.arrange(out)
	board := g.board(out)
	maps.DeleteFunc(out, func(id int64, i int) bool {
		return i == before[id] && (i < 0 || board.dues[i].ID != 0)
	})
	return board, out, nil
}

// giveOut is one round of giving out the payments pays, by date. start is the board
// without them. Its functions take and return where the payments are.
type giveOut struct {
	start accountPlan
	pays  []accountPayment
}

// named returns where the payments are by the due dates they name.
func (g giveOut) named() placed {
	out := placed{}
	for _, l := range g.pays {
		out[l.id] = -1
		if l.dueID != 0 {
			out[l.id] = slices.IndexFunc(g.start.dues, func(d splitDue) bool { return d.ID == l.dueID })
		}
	}
	return out
}

// board returns the board with the payments on the due dates that at has.
func (g giveOut) board(at placed) accountPlan {
	board := g.start.copied()
	for _, l := range g.pays {
		if i := at[l.id]; i >= 0 {
			board.take(i, l)
		}
	}
	return board
}

// score returns what the payments pay when they are where at has them.
func (g giveOut) score(at placed) score { return g.board(at).score() }

// without returns the payments that leave does not name.
func (g giveOut) without(leave func(accountPayment) bool) []accountPayment {
	return slices.DeleteFunc(slices.Clone(g.pays), leave)
}

// arrange gives the payments without a due date in at to those still open, and all out
// by date, until nothing changes. A payment that going by date leaves without a due
// date gets one that is still open in the end.
func (g giveOut) arrange(at placed) placed {
	for range len(g.pays) + 1 {
		at = g.fill(at)
		next := at
		if got := g.byDate(at, 0); got != nil {
			next = got
		}
		for _, l := range g.pays {
			if next[l.id] >= 0 {
				continue
			}
			if got := g.byDate(next, l.id); got != nil && got[l.id] >= 0 {
				next = got
				break
			}
		}
		if maps.Equal(next, at) {
			break
		}
		at = next
	}
	return g.fill(at)
}

// add gives the payment l, which was just linked, a due date beside those in at. The first
// of these that can be is the one:
//
//   - The due date it was unlinked from: see takeBack.
//   - All go by date with it, when nobody has less that way than before the link: see byDate.
//   - Each stays, and it goes to the oldest due date open to it. When another person pays
//     that one, it is refused, unless again says that it was linked to the account before:
//     then it passes that due date by, as fill has it.
func (g giveOut) add(at placed, l accountPayment, again bool) (placed, error) {
	if got := g.takeBack(at, l); got != nil {
		return got, nil
	}
	if got := g.byDate(at, l.id); got != nil && got[l.id] >= 0 {
		return got, nil
	}
	i, refused := g.board(at).target(l, true)
	if refused && !again {
		return nil, &ConflictError{Reason: splits.ReasonOneOwner}
	}
	out := maps.Clone(at)
	if !refused {
		out[l.id] = i
	}
	return out, nil
}

// takeBack gives the payment l the due date back that it was unlinked from: see giveBack. It
// is nil when that cannot be, or when someone has less for it than before the link. Its own
// payer may have no less in total or in due dates that are paid in full. Each other person
// may have no less in total, but for what their payments paid that got a due date free and
// give it back now.
func (g giveOut) takeBack(at placed, l accountPayment) placed {
	i := slices.IndexFunc(l.pastDues, func(past pastDue) bool { return past.how == unlinked })
	if i < 0 {
		return nil
	}
	got := g.giveBack(at, l, l.pastDues[i].due, l.pastDues[i].seq)
	if got == nil {
		return nil
	}
	after := g.arrange(got)
	// What a payment paid that got its due date free, and gives it back now, does not
	// count as its payer's.
	firm := maps.Clone(at)
	for _, o := range g.pays {
		how := o.currentDue().how
		if how == gotMoved && got[o.id] < 0 && after[o.id] < 0 {
			return nil // it moved here, does not go back, and finds no other due date
		}
		if how == gotFree && got[o.id] < 0 && after[o.id] != at[o.id] {
			firm[o.id] = -1
		}
	}
	now, before := g.score(after), g.score(firm)
	for payer := range before.credit {
		if payer != l.payer && !now.keeps(before, payer, false) {
			return nil
		}
	}
	if !now.keeps(g.score(at), l.payer, true) {
		return nil
	}
	return got
}

// fill gives the payments without a due date in at to those still open.
func (g giveOut) fill(at placed) placed {
	_, got, _ := g.board(at).give(g.without(func(l accountPayment) bool { return at[l.id] >= 0 }), false)
	out := maps.Clone(at)
	maps.Copy(out, got)
	return out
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
func (g giveOut) byDate(at placed, added int64) placed {
	board, got, err := g.start.give(g.without(func(l accountPayment) bool { return at[l.id] < 0 && l.id != added }), true)
	if err != nil {
		return nil
	}
	now, before := board.score(), g.score(at)
	amounts := slices.Concat(now.amounts, before.amounts)
	same := !slices.ContainsFunc(amounts, func(amount money.Cents) bool { return amount != amounts[0] })
	for payer := range before.credit {
		if !now.keeps(before, payer, same) {
			return nil
		}
	}
	out := maps.Clone(at)
	maps.Copy(out, got)
	return out
}

// giveBack puts l on the due date that it had until left, a place in the order of
// pastDue.seq. The payments that got it after that without a person's link lose it: those
// that got it when it came free, and those that moved there. One that moved goes back to
// the due date it came from in the same way. The caller finds the others a due date. It
// is nil when another person pays the due date with a payment that a person linked, or
// when the payments that keep it pay it in full.
func (g giveOut) giveBack(at placed, l accountPayment, due, left int64) placed {
	i := slices.IndexFunc(g.start.dues, func(d splitDue) bool { return d.ID == due && d.takes() })
	if i < 0 {
		return nil
	}
	out := maps.Clone(at)
	var moved []accountPayment
	for _, o := range g.pays {
		current := o.currentDue()
		if o.id == l.id || o.dueID != due || at[o.id] != i || current.seq <= left {
			continue
		}
		switch current.how {
		case gotMoved:
			out[o.id] = -1
			moved = append(moved, o)
		case gotFree:
			out[o.id] = -1
		}
	}
	if d := g.board(out).dues[i]; d.payer != 0 && d.payer != l.payer || !d.open() {
		return nil
	}
	out[l.id] = i
	for _, o := range moved {
		// pastDues[0] is the one it moved to, pastDues[1] the one it had before.
		if len(o.pastDues) < 2 {
			continue
		}
		if got := g.giveBack(out, o, o.pastDues[1].due, o.pastDues[0].seq); got != nil {
			out = got
		}
	}
	return out
}

// score is what the payments on a board pay, by their payer.
type score struct {
	credit  map[int64]money.Cents // of the amounts due: money beyond them counts for nobody
	full    map[int64]int         // how many due dates they pay in full
	amounts []money.Cents         // of the due dates with payments
}

// score returns what the payments on the board pay.
func (p accountPlan) score() score {
	out := score{credit: map[int64]money.Cents{}, full: map[int64]int{}}
	for _, d := range p.dues {
		if !d.takes() || d.links == 0 || d.Expected == nil {
			continue
		}
		out.credit[d.payer] += min(d.paid, *d.Expected)
		if d.paid >= *d.Expected {
			out.full[d.payer]++
		}
		out.amounts = append(out.amounts, *d.Expected)
	}
	return out
}

// keeps reports whether the payments of payer pay no less than they did before, and with
// full set no fewer due dates in full.
func (s score) keeps(before score, payer int64, full bool) bool {
	return s.credit[payer] >= before.credit[payer] && (!full || s.full[payer] >= before.full[payer])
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

// release takes the payments off the due dates that wait for them. It returns the board
// then, and the payments to give out again. A payment stays where it is when it names a due
// date that is settled, marked Paid another way or not in the running split, when it counts
// for an amount due nobody shares and is not in shared, or when its payer has left the
// group or is unknown.
func (p accountPlan) release(pays []accountPayment, added int64, shared []int64) (accountPlan, []accountPayment) {
	board := p.copied()
	for i := range board.dues {
		if d := &board.dues[i]; d.takes() {
			d.paid, d.links, d.payer = 0, 0, 0
			d.settle("")
		}
	}
	left := p.privateLeft()
	var free []accountPayment
	for _, l := range pays {
		if l.id == added || slices.Contains(shared, l.id) {
			free = append(free, l)
			continue
		}
		if l.dueID != 0 {
			i := slices.IndexFunc(board.dues, func(d splitDue) bool { return d.ID == l.dueID })
			switch {
			case i < 0 || !board.dues[i].takes():
			case l.inGroup:
				free = append(free, l)
			default:
				board.take(i, l)
			}
			continue
		}
		var total money.Cents
		if left, total = p.privateTakes(left, l.paymentLink); total == 0 && l.inGroup {
			free = append(free, l)
		}
	}
	return board, free
}

// give gives payments, oldest first, to the due dates that take them. It returns the board
// then, and where they went. Among the payments of one date, a due date takes the one
// nearest to its own amount.
//
// One person pays a due date. With strict set, a payment that finds another
// person's is a ConflictError. Else it passes that one by.
func (p accountPlan) give(pays []accountPayment, strict bool) (accountPlan, placed, error) {
	type choice struct {
		pay, due int
		refused  int         // 1 when another person pays the due date
		off      money.Cents // how far the payment is from the due date's own amount
	}
	board, out := p.copied(), placed{}
	for pays = slices.Clone(pays); len(pays) > 0; {
		var best *choice
		for k, l := range pays {
			if !l.on.Equal(pays[0].on) {
				break
			}
			i, refused := board.target(l, strict)
			if i < 0 {
				continue
			}
			c := choice{pay: k, due: i, off: abs(l.amount - board.dues[i].own())}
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
			return p, nil, &ConflictError{Reason: splits.ReasonOneOwner}
		}
		l := pays[best.pay]
		board.take(best.due, l)
		out[l.id] = best.due
		pays = slices.Delete(pays, best.pay, best.pay+1)
	}
	return board, out, nil
}

// giveMore gives each of the payments without a due date to the shared one it would go to,
// when that takes more of it than the amounts due nobody shares. It returns the board then,
// and where they went. strict is as in target. Without it, as in a split that runs, a
// payment that counts for at least half stays.
func (p accountPlan) giveMore(pays []accountPayment, strict bool) (accountPlan, placed) {
	board, out := p.copied(), placed{}
	board.pays = p.sinceFirst(pays)
	left := p.privateLeft()
	for _, l := range pays {
		rest, total := p.privateTakes(left, l.paymentLink)
		// What the account owes today can leave a due date less than its payment, or nothing.
		i, _ := board.target(l, strict)
		if i >= 0 && l.payer != unknownPayer && min(l.amount, board.raisedBy(i, l)-board.dues[i].paid) > total && (strict || 2*total < l.amount) {
			board.take(i, l)
			out[l.id] = i
			continue
		}
		left = rest
	}
	return board, out
}

// spills reports whether a due date has more than it takes while another one is open.
func (p accountPlan) spills() bool {
	return slices.ContainsFunc(p.dues, func(d splitDue) bool { return d.takes() && d.Expected != nil && d.paid > d.own() }) &&
		slices.ContainsFunc(p.dues, func(d splitDue) bool { return d.covered && d.open() })
}

// target returns the index of the due date that the payment l goes to, -1 for none:
// the oldest one open, else the oldest one it raises. With strict set, refused says
// that another person pays the oldest one open. Any other due date of another
// person takes none. The finance days can change after a payment was linked, so it
// also counts for the due dates it has named so far.
func (p accountPlan) target(l accountPayment, strict bool) (i int, refused bool) {
	other := func(d splitDue) bool { return d.payer != 0 && d.payer != l.payer }
	counts := func(d splitDue) bool {
		return !l.on.Before(d.start) || d.ID != 0 && (l.dueID == d.ID || slices.ContainsFunc(l.pastDues, func(past pastDue) bool { return past.due == d.ID }))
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

// take gives a payment to the shared due date i, which it can raise. It changes the board,
// so the caller has a copy of its own: see copied.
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
	for _, given := range d.given {
		links = append(links, given.paymentLink)
	}
	// The payments not given out lowered the balance too.
	taken := d.share.private
	for _, o := range p.pays {
		if o.id != l.id && !p.has(o.id) {
			taken -= toLoan(o.amount, d.share.escrow)
		}
	}
	for _, earlier := range p.dues[:i] {
		if earlier.takes() && !earlier.gone && earlier.share.result != nil && earlier.paid < earlier.share.amount {
			taken += toLoan(earlier.share.amount-earlier.paid, earlier.share.escrow)
		}
	}
	return d.share.raised(d.share.result(taken, links), d.paid+l.amount, d.share.early(links))
}

// has reports whether the payment id is on a due date of the board.
func (p accountPlan) has(id int64) bool {
	return slices.ContainsFunc(p.dues, func(d splitDue) bool {
		return slices.ContainsFunc(d.given, func(l accountPayment) bool { return l.id == id })
	})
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

// privateTakes returns what the amounts due nobody shares can still take after a payment,
// when they could take left before it, and how much of the payment they take.
func (p accountPlan) privateTakes(left []money.Cents, l paymentLink) (rest []money.Cents, total money.Cents) {
	rest = slices.Clone(left)
	for _, i := range byOrder(p.private) {
		if p.privateWindows[i].has(l.on) {
			takes := min(l.amount-total, rest[i])
			rest[i] -= takes
			total += takes
		}
	}
	return rest, total
}
