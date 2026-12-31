package accounts

import (
	"slices"
	"time"

	"github.com/ReignBock/myfi/internal/budget"
	"github.com/ReignBock/myfi/internal/financeday"
	"github.com/ReignBock/myfi/internal/money"
)

// lookAhead runs panel i's look-ahead from the cash today to lookAheadDays days
// after today, and keeps the points today and on the viewer's later finance
// days.
//
// Pay counts while it is expected (expectedPayOf): what arrived is in today's
// cash, and pay up to payLateDays days late comes in today. A bill counts only
// until it is paid (placedBill.paid): an unpaid bill dated
// before today, overdue, comes off today. Amounts due count what is still
// unpaid; loan and promotion payments go on at each later due date from their
// details, never more than is owed when the balance is known. A loan's payment
// lowers what it owes by the payment less escrow, and is never more than it
// owes plus escrow. A promotion's payoff after the listed due dates comes off
// once on its payoff date, for its plan's PayoffAmount, and a promotion
// account's payments stop there. Expected transactions count on the dates
// expectedDates gives, so an overdue one comes off once, today. What is left of
// the current period's spending amount comes off today, and so do the card
// charges no amount due holds yet (periodSpending); the amount in effect at
// each later finance day comes off whole on that day.
//
// A card paid in full every finance day pays its next amount due on that
// amount's finance day. A card paid a set amount goes on at each later due
// date, as a loan does, until today's balance outside promotions is paid.
//
// While a group splits an account's payment, the due dates the split covers come
// off with the bills instead (Due.shared), and still lower what the account owes.
//
// An item without its own cash account uses the card's paid-from account, else
// the panel's default paying account, else its first checking or savings
// account; a pick that is not one of the panel's cash accounts is read as none.
// In a panel without cash accounts such items use account 0 (see PanelDay).
func (b *dayBuilder) lookAhead(p Panel, i int, amounts []dated) (budget.Result, [][]budget.Item) {
	start := map[int64]money.Cents{}
	for _, a := range p.Accounts {
		if a.Kind == KindChecking || a.Kind == KindSavings {
			start[a.ID] = a.Balance
		}
	}
	cash := func(acct *int64) bool {
		if acct == nil {
			return false
		}
		_, ok := start[*acct]
		return ok
	}
	paidFrom := func(acct int64) int64 {
		if cash(&acct) {
			return acct
		}
		if det := b.details[acct]; det != nil && cash(det.PaidFromAccountID) {
			return *det.PaidFromAccountID
		}
		if cash(p.DefaultAccountID) {
			return *p.DefaultAccountID
		}
		for _, a := range p.Accounts {
			if cash(&a.ID) {
				return a.ID
			}
		}
		return 0
	}

	items := payItems(b.pay[i], b.today.AddDate(0, 0, -payLateDays), b.end)
	for _, e := range b.expected {
		if b.panelOf[e.AccountID] != i {
			continue
		}
		for _, d := range expectedDates(e, b.today, b.end) {
			items = append(items, budget.Item{AccountID: paidFrom(e.AccountID), On: d, Amount: e.Amount, Label: e.Description, Expected: true,
				Kind: budget.ItemExpected, RefID: e.ID})
		}
	}
	for _, a := range p.Accounts {
		dues := b.dueByAcct[a.ID]
		if !paymentKind(a.Kind) {
			continue
		}
		acct := paidFrom(a.ID)
		owed, capped := owedOf(a.Balance), !a.BalanceOn.IsZero()
		// A card's promotions have payoffs of their own below.
		for _, pl := range b.plans[a.ID] {
			if pl.PromotionID != nil {
				owed -= pl.Remaining
			}
		}
		last := b.today
		for _, d := range dues {
			last = d.DueOn
			if d.Covered || d.Handled {
				continue
			}
			left := d.Amount - d.Paid
			owed -= toLoan(left, escrowOn(b.escrow[a.ID], d.DueOn))
			if d.shared {
				continue // among the bills
			}
			on := d.DueOn
			if d.FinanceDay.After(b.current) && !d.Payoff && b.cardPayment(a.ID) == CardPaymentFinanceDay {
				on = d.FinanceDay
			}
			items = append(items, budget.Item{AccountID: acct, On: on, Amount: -left, Label: d.AccountName, Predicted: d.Predicted,
				Kind: budget.ItemDue, RefID: a.ID})
		}
		det := b.details[a.ID]
		if a.Kind == KindCard && !b.paysAmount(a.ID) {
			det = nil
		}
		left := &owed
		if !capped {
			left = nil
		}
		later := laterPayments(det, b.plans[a.ID], b.escrow[a.ID], left, last, b.end)
		// A due date a group shares is among the bills here too.
		on := make([]time.Time, 0, len(dues)+len(later))
		for _, d := range dues {
			on = append(on, d.DueOn)
		}
		for _, l := range later {
			on = append(on, l.on)
		}
		pair := b.shared[a.ID].pair(on)[len(dues):]
		for i, l := range later {
			if pair[i] >= 0 || b.shared[a.ID].covers(l.on) {
				continue
			}
			items = append(items, budget.Item{AccountID: acct, On: l.on, Amount: -l.amount, Label: l.label(a.ShownName()), Predicted: l.predicted,
				Expected: l.payoff == "", Kind: budget.ItemDue, RefID: a.ID})
		}
	}
	for _, pl := range b.bills {
		if pl.panel != i || pl.pays <= 0 || pl.paid() || pl.Date.After(b.end) {
			continue
		}
		label := pl.Payee
		if pl.anon {
			label = LabelSplitBill
		}
		items = append(items, budget.Item{AccountID: paidFrom(pl.account), On: pl.Date, Amount: -pl.pays, Label: label, Expected: true,
			Kind: pl.kind, RefID: pl.ref(), BillID: pl.billID(), GroupID: pl.group()})
	}
	spend := func(on, at time.Time) {
		if a := amountAt(amounts, at); a != nil && *a > 0 {
			items = append(items, budget.Item{AccountID: paidFrom(0), On: on, Amount: -*a, Label: LabelSpending, Expected: true,
				Kind: budget.ItemSpending})
		}
	}
	fdays := []time.Time{b.today}
	spent := b.spentThisPeriod(p, i)
	var left money.Cents
	if a := amountAt(amounts, b.current); a != nil {
		left = budget.SpendingLeft(*a, spent.all)
	}
	for _, it := range []budget.Item{{Amount: -left, Label: LabelSpending}, {Amount: -spent.open, Label: LabelCardCharges}} {
		if it.Amount < 0 {
			it.AccountID, it.On, it.Expected, it.Kind = paidFrom(0), b.today, true, budget.ItemSpending
			items = append(items, it)
		}
	}
	for d := financeday.Next(b.today, b.days); !d.After(b.end); d = financeday.Next(d, b.days) {
		fdays = append(fdays, d)
		spend(d, d)
	}

	res := budget.LookAhead(start, items, b.today, lookAheadDays+1)
	res.Points = atDays(res.Points, fdays)
	for id, pts := range res.ByAccount {
		res.ByAccount[id] = atDays(pts, fdays)
	}
	return res, itemsAtDays(items, fdays, b.end)
}

// laterPayment is a payment of a card, loan or promotion after its listed amounts
// due. payoff names what a payoff pays off, "" for a regular payment.
type laterPayment struct {
	on        time.Time
	amount    money.Cents
	payoff    string
	predicted bool
}

// label is the payment's name in the look-ahead, of the account name.
func (l laterPayment) label(name string) string {
	if l.payoff != "" {
		return l.payoff + " payoff"
	}
	return name
}

// laterPayments returns the payoffs and regular payments after last through end,
// as lookAhead counts them. No details, or none with a payment, give payoffs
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
		out = append(out, laterPayment{on: *pl.PayoffOn, amount: pl.PayoffAmount, payoff: pl.Name, predicted: pl.PayoffPredicted})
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

// periodSpending is what a panel spent from the current finance day through
// today. All counts toward the spending amount. Money spent from checking or
// savings has left today's cash. A card charge has not:
//
//   - open are the card charges no amount due holds yet. They come off today.
//   - later are those an amount due of a later finance day holds. That amount
//     is the card's balance today, so the look-ahead takes them off on its
//     due date, and only afterFinanceDay counts them now.
//
// A charge on a card paid a set amount is in neither: it stays card debt.
//
// A charge on the finance day itself is in that day's balance, so an amount
// due that belongs to it already holds the charge.
type periodSpending struct {
	all, open, later money.Cents
}

func (b *dayBuilder) spentThisPeriod(p Panel, i int) periodSpending {
	card := map[int64]bool{}
	// The latest day whose balance an amount due of the card reads.
	held := map[int64]time.Time{}
	for _, a := range p.Accounts {
		card[a.ID] = a.Kind == KindCard && !b.paysAmount(a.ID)
		for _, d := range b.dueByAcct[a.ID] {
			if !d.Payoff && d.FinanceDay.After(held[a.ID]) {
				held[a.ID] = d.FinanceDay
			}
		}
	}
	var out periodSpending
	for _, t := range b.txs {
		if j, ok := b.panelOf[t.AccountID]; !ok || j != i || t.PostedOn.Before(b.current) || t.PostedOn.After(b.today) ||
			!budget.Classify(b.budgetTx(t, i)).Spending {
			continue
		}
		out.all -= t.Amount
		switch through := held[t.AccountID]; {
		case !card[t.AccountID]:
		case t.PostedOn.After(through):
			out.open -= t.Amount
		case through.After(b.current):
			out.later -= t.Amount
		}
	}
	return out
}

// afterFinanceDay is the balance once everything step 3 lists is paid: first,
// the look-ahead's first point, which has taken off what is overdue or due
// today and the spending, less each later item to pay and the card charges a
// later amount due holds. Pay still to come is not in it.
func (b *dayBuilder) afterFinanceDay(first budget.Point, toPay []PayItem, later money.Cents) AfterDay {
	out := AfterDay{Balance: first.Balance - later, Expected: first.Expected || later > 0, Predicted: first.Predicted}
	for _, it := range toPay {
		if it.Covered || !it.On.After(b.today) {
			continue
		}
		out.Balance -= it.Amount
		if it.Due != nil {
			out.Balance += it.Due.Paid
		}
		out.Expected = out.Expected || it.Expected
		out.Predicted = out.Predicted || it.Predicted
	}
	return out
}

// itemsAtDays groups the look-ahead items by the finance-day point they lead
// to: group k holds the items applied after day k-1 up to and including day
// k, and group 0 those on the first day, earlier ones included. Items after
// the last finance day, or after end, lead to no point. Each group is in
// date order.
func itemsAtDays(items []budget.Item, days []time.Time, end time.Time) [][]budget.Item {
	out := make([][]budget.Item, len(days))
	for k := range out {
		out[k] = []budget.Item{}
	}
	for _, it := range items {
		if it.On.After(end) {
			continue
		}
		k, _ := slices.BinarySearchFunc(days, it.On, func(a, b time.Time) int { return a.Compare(b) })
		if k < len(days) {
			out[k] = append(out[k], it)
		}
	}
	for _, g := range out {
		slices.SortStableFunc(g, func(a, b budget.Item) int { return a.On.Compare(b.On) })
	}
	return out
}

// atDays keeps the points on the given days. Both are in date order.
func atDays(pts []budget.Point, days []time.Time) []budget.Point {
	out := make([]budget.Point, 0, len(days))
	for _, p := range pts {
		if _, ok := slices.BinarySearchFunc(days, p.On, func(a, b time.Time) int { return a.Compare(b) }); ok {
			out = append(out, p)
		}
	}
	return out
}

// expectedDates returns the dates an expected transaction e counts on, up to
// to: its own date once, overdue or not, then for a repeating one each repeat
// after today and after its own date, counted from its anchor. Repeats from its
// own date through today are not counted: the row stands for the one it is
// waiting to match.
func expectedDates(e Transaction, today, to time.Time) []time.Time {
	var out []time.Time
	if !e.PostedOn.After(to) {
		out = append(out, e.PostedOn)
	}
	if e.Repeat == RepeatNone || e.RepeatAnchor == nil {
		return out
	}
	from := today.AddDate(0, 0, 1)
	if after := e.PostedOn.AddDate(0, 0, 1); after.After(from) {
		from = after
	}
	return append(out, budget.Repeat(*e.RepeatAnchor, e.Repeat, from, to)...)
}
