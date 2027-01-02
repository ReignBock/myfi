package accounts

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/financeday"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

// toComeInput is what the payments to come of one card, loan or promotion follow from.
// shared are the due dates a group shares, and current is the current finance day of days.
// ahead are the payments dated after today, with what no amount due took of them. payoffFrom
// has the account that each payoff leaves, by the promotion inside a card, 0 for the account.
type toComeInput struct {
	account    Account
	days       financeday.Days
	ahead      []paymentLink
	dues       []Due
	details    *Details
	plans      []PromoPlan
	escrow     []Escrow
	shared     sharedDues
	payoffFrom map[int64]int64
	current    time.Time
	today, end time.Time
}

// readToCome reads the payments to come of a card, loan or promotion through end. planned
// is the account with its plans, by the finance days days.
func readToCome(ctx context.Context, q querier, reads payoffReads, a Account, planned plannedAccount, days financeday.Days, today, end time.Time) (toComeInput, error) {
	in := toComeInput{account: a, days: days, details: planned.details, dues: planned.dues, plans: planned.plans, today: today, end: end}
	all, links := planned.dues, planned.links
	in.shared = planned.shared
	in.current, _ = financeday.Current(today, days)
	var err error
	if !planned.counted {
		if all, links, in.shared, err = countedDues(ctx, q, planned.account, in.details, days, today, in.current); err != nil {
			return in, err
		}
		in.dues = listedDues(slices.Clone(all))
	}
	if slices.ContainsFunc(links, func(l paymentLink) bool { return l.on.After(today) }) {
		in.payoffFrom = map[int64]int64{}
		for _, plan := range planned.plans {
			from, _, err := payoffAccountOf(ctx, q, reads, a.ID, plan.PromotionID)
			if err != nil {
				return in, err
			}
			if from != nil {
				in.payoffFrom[idOf(plan.PromotionID)] = from.ID
			} else if det := in.details; det != nil {
				in.payoffFrom[idOf(plan.PromotionID)] = idOf(det.PaidFromAccountID)
			}
		}
	}
	for _, l := range links {
		if !l.on.After(today) {
			continue
		}
		if a.Kind != KindCard { // those of a card are already less what its amounts due took
			for _, d := range all {
				for _, c := range d.counted {
					if c.same(l) {
						l.amount -= c.amount
					}
				}
			}
		}
		if l.amount > 0 {
			in.ahead = append(in.ahead, l)
		}
	}
	if a.Kind == KindLoan {
		in.escrow, err = readEscrow(ctx, q, a.ID)
	}
	return in, err
}

// paymentsToCome are the payments of a card, loan or promotion from today through end: the
// open amounts due, then the later ones. An overdue one keeps its date. Those a group shares
// have an amount of 0 here, and still lower what the account owes.
//
// A payment dated after today, which a person typed ahead, is the same money as what it pays.
// So it comes off that payment to come. What no amount due took of it goes to the later ones
// by the same windows (payOldest), and to a payoff by paysPayoff.
func paymentsToCome(in toComeInput) []laterPayment {
	a, det := in.account, in.details
	owed, capped := owedOf(a.Balance), !a.BalanceOn.IsZero()
	// A card's promotions have payoffs of their own.
	for _, pl := range in.plans {
		if pl.PromotionID != nil {
			owed -= pl.Remaining
		}
	}
	var out []laterPayment
	last := in.today
	for _, d := range in.dues {
		last = d.DueOn
		counted := d.paidAfter(in.today)
		ahead := append(slices.Clone(counted), in.aheadFor(d.dueID)...)
		if (d.Covered && len(ahead) == 0) || d.Handled {
			continue
		}
		p := laterPayment{on: d.DueOn, amount: d.left(), promotionID: d.PromotionID, predicted: d.Predicted, listed: true, ahead: ahead}
		owed -= toLoan(p.amount+total(counted), escrowOn(in.escrow, d.DueOn))
		p.shared = d.shared
		if d.Payoff {
			other := func(c countedPayment) bool { return !in.paysPayoff(c.paymentLink, d.PromotionID, d.DueOn) }
			p.ahead = slices.DeleteFunc(p.ahead, other)
			for _, c := range counted {
				if other(c) {
					p.amount += c.amount
				}
			}
			p.payoff = cmp.Or(d.PromotionName, d.AccountName)
		} else if d.FinanceDay.After(in.current) && det != nil && det.CardPayment == CardPaymentFinanceDay {
			p.on = d.FinanceDay
		}
		out = append(out, p)
	}
	if a.Kind == KindCard && det != nil && det.CardPayment != CardPaymentAmount {
		det = nil
	}
	for _, l := range in.ahead {
		owed -= toLoan(l.amount, escrowOn(in.escrow, l.on))
	}
	left := &owed
	if !capped {
		left = nil
	}
	later := laterPayments(det, in.plans, in.escrow, left, last, in.end)
	on := make([]time.Time, 0, len(in.dues)+len(later))
	for _, d := range in.dues {
		on = append(on, d.DueOn)
	}
	for _, l := range later {
		on = append(on, l.on)
	}
	pair := in.shared.pair(on)[len(in.dues):]
	for i, l := range later {
		if pair[i] >= 0 {
			l.ahead = in.aheadFor(in.shared.rows[pair[i]].ID)
			if l.payoff != "" {
				l.ahead = slices.DeleteFunc(l.ahead, func(c countedPayment) bool { return !in.paysPayoff(c.paymentLink, l.promotionID, l.on) })
			}
			l.amount = max(0, l.amount-total(l.ahead))
		}
		l.shared = pair[i] >= 0 || in.shared.covers(l.on)
		out = append(out, l)
	}
	in.payAhead(out)
	for i := range out {
		if out[i].shared {
			out[i].amount = 0
		}
	}
	return out
}

// paysPayoff reports whether a payment typed ahead is the same money as a payoff on on. One
// from the account that the payoff leaves is, for a promotion account on any day and for a
// promotion inside a card from the start of the payoff's days on. One from another account
// only pays a promotion account, and only through the payoff date: a later one comes too late,
// and nobody can tell what a card does with its money.
func (in toComeInput) paysPayoff(l paymentLink, promotionID *int64, on time.Time) bool {
	if from := in.payoffFrom[idOf(promotionID)]; from == 0 || l.from != from {
		return promotionID == nil && !l.on.After(on)
	}
	return promotionID == nil || !l.on.Before(startOf(on, in.days, in.details))
}

// aheadFor lists the payments of in.ahead that name the due date dueID, which a group shares.
func (in toComeInput) aheadFor(dueID int64) []countedPayment {
	var out []countedPayment
	for _, l := range in.ahead {
		if dueID != 0 && l.dueID == dueID {
			out = append(out, countedPayment{l, l.amount})
		}
	}
	return out
}

// payAhead takes the payments of in.ahead that name no due date off the payments to come.
func (in toComeInput) payAhead(toCome []laterPayment) {
	pays := slices.DeleteFunc(slices.Clone(in.ahead), func(l paymentLink) bool { return l.dueID != 0 })
	if len(pays) == 0 {
		return
	}
	items, windows := make([]Due, len(toCome)), make([]payWindow, len(toCome))
	room := make([]money.Cents, len(toCome))
	for i, l := range toCome {
		items[i].order, room[i] = l.on, l.amount
		windows[i].from = startOf(l.on, in.days, in.details)
		if l.payoff != "" {
			windows[i] = payWindow{from: notYet, also: slices.DeleteFunc(slices.Clone(pays), func(pay paymentLink) bool { return !in.paysPayoff(pay, l.promotionID, l.on) })}
		}
	}
	payOldest(items, windows, room, pays, func(i, k int, part money.Cents) {
		toCome[i].amount -= part
		toCome[i].ahead = append(toCome[i].ahead, countedPayment{pays[k], part})
	})
}

// laterPayment is a payment to come of a card, loan or promotion. payoff names what a
// payoff pays off, "" for a regular payment, and promotionID is that of a payoff inside a
// card. listed says that it is what is left of an amount due. ahead are the parts that
// payments dated after today pay: amount does not have them. shared says that a group
// shares it.
type laterPayment struct {
	on          time.Time
	amount      money.Cents
	payoff      string
	promotionID *int64
	predicted   bool
	listed      bool
	shared      bool
	ahead       []countedPayment
}

// total adds up parts of payments.
func total(parts []countedPayment) money.Cents {
	var sum money.Cents
	for _, c := range parts {
		sum += c.amount
	}
	return sum
}

// label is the payment's name in the look-ahead, of the account name.
func (l laterPayment) label(name string) string {
	if l.payoff != "" && !l.listed {
		return l.payoff + " payoff"
	}
	return name
}

// laterPayments returns the payoffs and regular payments after last through end,
// as paymentsToCome counts them. No details, or none with a payment, give payoffs
// alone. owed is what the account still owes after the amounts due through last,
// nil when nobody knows.
func laterPayments(det *Details, plans []PromoPlan, escrow []Escrow, owed *money.Cents, last, end time.Time) []laterPayment {
	var out []laterPayment
	// A payoff after the listed due dates comes off once, on its date.
	var payoffOn *time.Time
	for _, pl := range plans {
		if pl.PromotionID == nil {
			payoffOn = pl.PayoffOn
		}
		if pl.PayoffOn == nil || !pl.PayoffOn.After(last) || pl.PayoffOn.After(end) || pl.PayoffAmount <= 0 {
			continue
		}
		out = append(out, laterPayment{on: *pl.PayoffOn, amount: pl.PayoffAmount, payoff: pl.Name, promotionID: pl.PromotionID, predicted: pl.PayoffPredicted})
	}
	if det == nil || det.PaymentCents == nil {
		return out
	}
	for _, due := range det.dates().in(last, end) {
		// A promotion account pays nothing more on or after its payoff date.
		if payoffOn != nil && !due.Before(*payoffOn) {
			break
		}
		payment := det.at(due).PaymentCents
		if payment == nil {
			continue
		}
		pay := *payment
		if owed != nil {
			// A loan's payment pays escrow too: only the rest lowers what it
			// owes, and it stops once nothing is owed.
			if *owed <= 0 {
				break
			}
			in := escrowOn(escrow, due)
			pay = min(pay, *owed+in)
			left := *owed - toLoan(pay, in)
			owed = &left
		}
		if pay <= 0 {
			break
		}
		out = append(out, laterPayment{on: due, amount: pay})
	}
	return out
}

// walkedPayoff is a payoff in the walk of the account from: its day, and whether its amount
// is not known.
type walkedPayoff struct {
	from    int64
	on      time.Time
	unknown bool
}

// outflow is money out of an account. predicted says that its amount is an estimate.
type outflow struct {
	money.CoverOut
	predicted bool
}

// outflowsOf lists the money out of a cash account from today through end, other than
// the payoffs in a walk, for the cover check. It is the same for everyone: an account or a
// bill that a viewer cannot see counts too. What is overdue leaves today. It has:
//
//   - the amounts due and later payments of the cards, loans and promotions whose Paid from
//     is the account (paymentsToCome), while someone can edit both,
//   - the bills that are paid from it or from one of those cards, a split bill whole,
//   - the expected money out on them, and what a person typed on the account for a later day.
//
// What nobody gave a Paid from, and the Spending Budget, are not in it.
//
// inWalk has the payoffs that are in the walk of any account, by payoffKey. Such a payoff is
// not in it, nor is a payment of that promotion account from the payoff on, nor an overdue
// one: the payoff's amount has those (PromoPlan.left), unless it is not known. A payoff in no
// walk leaves the Paid from, as any other amount due. A group's payoff leaves it with no more
// than the promotion's plan says is left.
//
// A payment that a person typed ahead is the same money as what it pays. So what it pays from
// the account of a payoff in the walk of that account is not in it, and the rest of it is.
func (s *Service) outflowsOf(ctx context.Context, tx pgx.Tx, accountID int64, inWalk map[string]walkedPayoff, reads *planReads, end time.Time) ([]outflow, error) {
	today := reads.today
	var out []outflow
	add := func(on time.Time, amount money.Cents, predicted bool) {
		if amount <= 0 || on.After(end) {
			return
		}
		if on.Before(today) {
			on = today
		}
		out = append(out, outflow{money.CoverOut{On: on, Amount: amount}, predicted})
	}
	// counted reports whether the payoff of a promotion account stands for a payment of it
	// that is scheduled on scheduled and due on on.
	counted := func(promotion int64, scheduled, on time.Time) bool {
		payoff, ok := inWalk[payoffKey(promotion, nil)]
		return ok && (!scheduled.Before(payoff.on) || on.Before(today) && !payoff.unknown)
	}

	ids := []int64{accountID}
	type payment struct {
		id    int64
		owner money.PersonID
	}
	var payments []payment
	if err := collect(ctx, tx, `select a.id, a.owner_id from accounts a join account_details d on d.account_id = a.id
			join accounts cash on cash.id = d.paid_from_account_id
		where cash.id = $1 and a.removed_at is null and a.currency = 'USD' and a.kind in ('card', 'loan', 'promotion')
			and exists (select 1 from people p where `+editsAccount("a", "p.id")+` and `+editsAccount("cash", "p.id")+`)
		order by a.id`, accountID, func(r pgx.Rows) error {
		var p payment
		err := r.Scan(&p.id, &p.owner)
		payments = append(payments, p)
		ids = append(ids, p.id)
		return err
	}); err != nil {
		return nil, fmt.Errorf("list what account %d pays: %w", accountID, err)
	}
	toCome, err := readOutToCome(ctx, tx, accountID, ids, today)
	if err != nil {
		return nil, err
	}
	inPayoff := map[int64]money.Cents{} // by typed transaction
	for _, p := range payments {
		toCome.debts[p.id] = p.owner
	}
	for _, id := range slices.Sorted(maps.Keys(toCome.debts)) {
		owner := toCome.debts[id]
		days, err := reads.daysOf(ctx, tx, owner)
		if err != nil {
			return nil, err
		}
		pays := slices.ContainsFunc(payments, func(p payment) bool { return p.id == id })
		planned := reads.of(ctx, tx, id, days)
		if planned.err != nil {
			if !pays { // its payoff has no known amount, so what is typed for it counts whole
				continue
			}
			return nil, planned.err
		}
		a, err := getAccount(ctx, tx, owner, id, today)
		if err != nil {
			return nil, err
		}
		in, err := readToCome(ctx, tx, reads.from, a, planned.plannedAccount, days, today, end)
		if err != nil {
			return nil, err
		}
		for _, l := range paymentsToCome(in) {
			payoff, walked := inWalk[payoffKey(id, l.promotionID)]
			if walked = walked && (l.payoff != "" || counted(id, l.on, l.on)); !walked {
				if pays {
					add(l.on, l.amount, l.predicted)
				}
				continue
			}
			for _, c := range l.ahead {
				if c.from == payoff.from && !payoff.unknown {
					inPayoff[c.typed] += c.amount
				}
			}
		}
	}

	// payoffOf returns the payoff date of a promotion account that a group shares, and what is
	// left of its payoff. It is nil for a loan, and when nobody knows what is left.
	type splitPayoff struct {
		on   time.Time
		left money.Cents
	}
	payoffs := map[int64]*splitPayoff{}
	payoffOf := func(id int64) (*splitPayoff, error) {
		if p, ok := payoffs[id]; ok {
			return p, nil
		}
		owner, ok := toCome.debts[id]
		if !ok {
			if err := tx.QueryRow(ctx, `select owner_id from accounts where id = $1`, id).Scan(&owner); err != nil {
				return nil, fmt.Errorf("read the owner of account %d: %w", id, err)
			}
		}
		days, err := reads.daysOf(ctx, tx, owner)
		if err != nil {
			return nil, err
		}
		payoffs[id] = nil
		for _, p := range reads.of(ctx, tx, id, days).plans {
			if p.PromotionID == nil && !p.AmountUnknown {
				payoffs[id] = &splitPayoff{on: p.until(), left: p.PayoffAmount}
			}
		}
		return payoffs[id], nil
	}
	placed, err := s.billsPaidFrom(ctx, tx, reads, ids, end)
	if err != nil {
		return nil, err
	}
	for _, pl := range placed {
		scheduled := pl.Date
		if pl.ScheduledOn != nil {
			scheduled = *pl.ScheduledOn
		}
		if pl.loan == 0 {
			add(pl.Date, pl.pays, false)
			continue
		}
		if counted(pl.loan, scheduled, pl.Date) {
			continue
		}
		pays := pl.pays
		payoff, err := payoffOf(pl.loan)
		if err != nil {
			return nil, err
		}
		if payoff != nil && !scheduled.Before(payoff.on) {
			pays = min(pays, payoff.left)
			payoff.left -= pays
		}
		add(pl.Date, pays, false)
	}

	for _, e := range toCome.out {
		for _, on := range expectedDates(e, today, end) {
			amount := -e.Amount
			if on.Equal(e.PostedOn) {
				amount -= inPayoff[toCome.typed[e.ID]]
			}
			add(on, amount, false)
		}
	}
	return out, nil
}

// outToCome is the money out of accounts that is a transaction of its own: what is expected,
// and what a person typed on a cash account for a later day. typed has the transaction that
// a person typed for one, itself or its other side, by ID. debts are the cards and
// promotions that those pay, each with its owner.
type outToCome struct {
	out   []Transaction
	typed map[int64]int64
	debts map[int64]money.PersonID
}

// readOutToCome reads the money out to come of the accounts ids, cash among them.
func readOutToCome(ctx context.Context, q querier, cash int64, ids []int64, today time.Time) (outToCome, error) {
	out := outToCome{typed: map[int64]int64{}, debts: map[int64]money.PersonID{}}
	const toCome = `amount_cents < 0 and (account_id = any($1) and source = 'expected' or account_id = $2 and source = 'manual' and posted_on > $3)`
	rows, err := q.Query(ctx, `select `+transactionColumns+` from transactions where `+toCome+` order by posted_on, id`, ids, cash, today)
	if err != nil {
		return out, fmt.Errorf("list the money out to come: %w", err)
	}
	if out.out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Transaction, error) { return scanTransaction(r) }); err != nil {
		return out, fmt.Errorf("list the money out to come: %w", err)
	}
	if len(out.out) == 0 {
		return out, nil
	}
	var id, typed int64
	var debt, owner *int64
	rows, err = q.Query(ctx, `select o.id, o.typed, a.id, a.owner_id
		from (select id, case source when 'manual' then id else other_side_id end as typed from transactions where `+toCome+`) o
		left join payment_links l on l.transaction_id = o.typed
		left join transactions t on t.id = o.typed
		left join accounts a on a.id = coalesce(l.target_account_id, t.account_id) and a.kind in ('card', 'promotion') and a.currency = 'USD' and a.removed_at is null
		where o.typed is not null`, ids, cash, today)
	if err != nil {
		return out, fmt.Errorf("list what is paid ahead: %w", err)
	}
	if _, err := pgx.ForEachRow(rows, []any{&id, &typed, &debt, &owner}, func() error {
		out.typed[id] = typed
		if debt != nil {
			out.debts[*debt] = money.PersonID(*owner)
		}
		return nil
	}); err != nil {
		return out, fmt.Errorf("list what is paid ahead: %w", err)
	}
	return out, nil
}

// editsAccount returns the SQL test that the person whom the SQL expression person names
// can edit the account with the SQL name account.
func editsAccount(account, person string) string {
	return `(` + account + `.owner_id = ` + person + ` or not ` + account + `.hidden and exists (select 1 from account_shares s
		where s.account_id = ` + account + `.id and s.person_id = ` + person + ` and s.rights = 'edit'))`
}

// billsPaidFrom returns the due dates through end that wait for a payment from one of the
// accounts, of private and split bills, by the rules of the finance day (placeBills). One
// that only falls to its payer's default paying account is not among them.
func (s *Service) billsPaidFrom(ctx context.Context, tx pgx.Tx, reads *planReads, accountIDs []int64, end time.Time) ([]placedBill, error) {
	today := reads.today
	const paidFrom = `b.account_id is null and b.paid_from_account_id = any($1)`
	rows, err := tx.Query(ctx, `select distinct b.owner_id from bills b where `+paidFrom+` order by 1`, accountIDs)
	if err != nil {
		return nil, fmt.Errorf("list the owners of bills: %w", err)
	}
	owners, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, fmt.Errorf("list the owners of bills: %w", err)
	}
	var private []privateDue
	for _, owner := range owners {
		dues, err := s.dollarDues(ctx, tx, money.PersonID(owner), today, end, paidFrom+` and b.owner_id = $2`, accountIDs, owner)
		if err != nil {
			return nil, err
		}
		private = append(private, dues...)
	}

	var split []splits.PersonBill
	if s.splits != nil {
		// A split payment of a loan can have a part paid from an account that nobody picked.
		picked, err := collectIDs(ctx, tx, `select bill_id from bill_splits where paid_from_account_id = any($1)
			union
			select b.id from bills b join bill_splits sp on sp.bill_id = b.id
				join payment_links l on l.target_account_id = b.account_id
				join transactions t on t.id = l.transaction_id where t.account_id = any($1)`, accountIDs)
		if err != nil {
			return nil, err
		}
		if split, err = s.splits.EntriesOfBillsIn(ctx, tx, slices.Sorted(maps.Keys(picked)), today.AddDate(0, -1, 0), end); err != nil {
			return nil, err
		}
	}

	// One panel of the accounts, with no viewer.
	b := &dayBuilder{svc: s, panels: make([]Panel, 1), panelOf: map[int64]int{}, mine: -1, today: today, end: end, reads: reads.from}
	for _, id := range accountIDs {
		b.panelOf[id] = 0
	}
	if err := b.placeBills(ctx, tx, nil, split, nil, private); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(b.bills, func(pl placedBill) bool { return pl.panel != 0 || pl.byDefault || pl.paid() }), nil
}
