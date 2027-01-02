package accounts

import (
	"cmp"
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
// account's payments stop there. A payoff leaves its payoff account, in the panel of that
// account, when the viewer sees it (payoffAccount). Expected transactions count on the dates
// expectedDates gives, so an overdue one comes off once, today. What is left of
// the current period's spending amount comes off today, and so do the card
// charges no amount due holds yet (periodSpending); the amount in effect at
// each later finance day comes off whole on that day.
//
// A savings deposit of the viewer leaves its From account and reaches the savings account,
// each in its own panel: what is still allocated today, and the whole amount on each later
// finance day. A typed transfer on its way has left the From account, and its other side is
// among the expected transactions. One typed for a later day stands for that much of the
// deposit of its period (ownDeposit.move). Its expected side is among the expected
// transactions too, and the side a person typed, which no balance has yet, moves on its day.
//
// So does any other money out that a person typed for a later day, and each side of a
// transfer, whoever typed it and whether the bank has its other side already (ahead). Two
// sides that move in one panel on one day leave its total as it is.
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
		if det := b.toCome[acct].details; det != nil && cash(det.PaidFromAccountID) {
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
	// inside has the expected sides of transfers whose typed side moves in the panel that day.
	type side struct {
		id int64
		on time.Time
	}
	inside := map[side]bool{}
	deposited := map[int64]bool{}
	between := func(typed, other transferHalf) bool {
		both := typed.on.After(b.today) && typed.on.Equal(other.on) && cash(&typed.account) && cash(&other.account)
		if both {
			inside[side{other.id, other.on}] = true
		}
		return both
	}
	var ahead []budget.Item
	for _, d := range b.deposits {
		for _, t := range d.typed {
			if !t.typed.on.After(b.today) || !cash(&t.typed.account) {
				continue
			}
			deposited[t.typed.id] = true
			ahead = append(ahead, budget.Item{AccountID: t.typed.account, On: t.typed.on, Amount: t.typed.amount, Label: labelDeposit + d.name, Expected: true,
				Inside: between(t.typed, t.expected), Kind: budget.ItemDeposit, RefID: d.AccountID})
		}
	}
	for _, e := range b.ahead {
		if !deposited[e.ID] && cash(&e.AccountID) {
			ahead = append(ahead, budget.Item{AccountID: e.AccountID, On: e.PostedOn, Amount: e.Amount, Label: e.Description, Expected: true,
				Inside: between(transferHalf{account: e.AccountID, on: e.PostedOn}, e.other), Kind: budget.ItemExpected, RefID: e.ID})
		}
	}
	for _, e := range b.expected {
		if b.panelOf[e.AccountID] != i {
			continue
		}
		for _, d := range expectedDates(e, b.today, b.end) {
			items = append(items, budget.Item{AccountID: paidFrom(e.AccountID), On: d, Amount: e.Amount, Label: e.Description, Expected: true, Inside: inside[side{e.ID, d}],
				Kind: budget.ItemExpected, RefID: e.ID})
		}
	}
	for _, a := range b.owing() {
		for _, l := range paymentsToCome(b.toCome[a.ID]) {
			if l.amount <= 0 || b.payingPanel(a.ID, l.payoff != "", l.promotionID) != i {
				continue
			}
			acct := paidFrom(a.ID)
			if l.payoff != "" {
				acct = cmp.Or(b.payoffAccount(a.ID, l.promotionID), acct)
			}
			items = append(items, budget.Item{AccountID: acct, On: l.on, Amount: -l.amount, Label: l.label(a.ShownName()), Predicted: l.predicted,
				Expected: !l.listed && l.payoff == "", Kind: budget.ItemDue, RefID: a.ID})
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
	for _, d := range b.deposits {
		from, to := b.inPanel(d.FromAccountID, i), b.inPanel(d.AccountID, i)
		move := budget.Item{Label: labelDeposit + d.name, Inside: from && to, Kind: budget.ItemDeposit, RefID: d.AccountID}
		for k, on := range fdays {
			amount := d.move(on, b.today)
			if amount == 0 {
				continue
			}
			move.On, move.Expected = on, k > 0
			if from {
				move.AccountID, move.Amount = d.FromAccountID, -amount
				items = append(items, move)
			}
			if to {
				move.AccountID, move.Amount = d.AccountID, amount
				items = append(items, move)
			}
		}
	}
	items = append(items, ahead...)

	res := budget.LookAhead(start, items, b.today, lookAheadDays+1)
	res.Points = atDays(res.Points, fdays)
	for id, pts := range res.ByAccount {
		res.ByAccount[id] = atDays(pts, fdays)
	}
	return res, itemsAtDays(items, fdays, b.end)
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
		for _, d := range b.toCome[a.ID].dues {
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

// afterFinanceDay is the balance of panel i once everything step 3 lists is paid: first,
// the look-ahead's first point, which has taken off what is overdue or due
// today and the spending, less each later item to pay and the card charges a
// later amount due holds, less what the savings deposits set aside (setAside),
// and less the money out that a person typed for a later day (typedOut). Pay
// still to come is not in it.
//
// What a typed payment pays of an amount due is paid, so it comes off once. A payoff that one
// pays too late is still to pay, as in the look-ahead (paysPayoff).
func (b *dayBuilder) afterFinanceDay(first budget.Point, toPay []PayItem, later money.Cents, i int) AfterDay {
	typed := b.typedOut(i)
	out := AfterDay{Balance: first.Balance - later - b.setAside(i) - typed, Expected: first.Expected || later > 0 || typed > 0, Predicted: first.Predicted}
	for _, it := range toPay {
		left := it.Amount
		if it.Covered {
			left = 0
		}
		if d := it.Due; d != nil {
			left = d.left()
			for _, c := range d.paidAfter(b.today) {
				if d.Payoff && !b.toCome[d.AccountID].paysPayoff(c.paymentLink, d.PromotionID, d.DueOn) {
					left += c.amount
				}
			}
		}
		if left == 0 || !it.On.After(b.today) {
			continue
		}
		out.Balance -= left
		out.Expected = out.Expected || it.Expected
		out.Predicted = out.Predicted || it.Predicted
	}
	return out
}

// typedOut is the money out of panel i that a person typed for a later day before the next
// finance day. A transfer inside the panel is not in it, nor is what the savings deposits have
// taken off already (stillToSetAside).
func (b *dayBuilder) typedOut(i int) money.Cents {
	cash := func(acct int64) bool {
		return slices.ContainsFunc(b.panels[i].Accounts, func(a Account) bool { return a.ID == acct && (a.Kind == KindChecking || a.Kind == KindSavings) })
	}
	var out money.Cents
	deposited := make([]money.Cents, len(b.deposits))
	for _, e := range b.ahead {
		if e.Amount >= 0 || !e.PostedOn.Before(b.fd.Next) || !cash(e.AccountID) || cash(e.other.account) {
			continue
		}
		k := slices.IndexFunc(b.deposits, func(d ownDeposit) bool {
			return b.inPanel(d.FromAccountID, i) && slices.ContainsFunc(d.typed, func(t typedTransfer) bool {
				return (t.typed.id == e.ID || t.in.id == e.other.id) && d.arrivesIn(t, b.fd.On, b.today)
			})
		})
		if k < 0 {
			out -= e.Amount
		} else {
			deposited[k] -= e.Amount
		}
	}
	for k, typed := range deposited {
		if typed > 0 {
			out += max(0, typed-b.stillToSetAside(b.deposits[k], i))
		}
	}
	return out
}

// setAside is what the savings deposits take off the cash of panel i on top of the
// look-ahead's first point and step 3. They take off what is still to set aside in the
// panel (toSetAside), and bring nothing in, whatever the first point has of their moves.
func (b *dayBuilder) setAside(i int) money.Cents {
	out := b.toSetAside(i)
	for _, d := range b.deposits {
		move := d.move(b.today, b.today)
		if b.inPanel(d.FromAccountID, i) {
			out -= move
		}
		if b.inPanel(d.AccountID, i) {
			out += move
		}
	}
	return out
}

// toSetAside is what the savings deposits in the steps of panel i still take.
func (b *dayBuilder) toSetAside(i int) money.Cents {
	var out money.Cents
	for _, d := range b.deposits {
		if b.inPanel(d.FromAccountID, i) {
			out += b.stillToSetAside(d, i)
		}
	}
	return out
}

// stillToSetAside is what a savings deposit in the steps of panel i still takes. A typed
// transfer whose expected side is money out of the panel is in step 3 already, so it takes
// off that much of its deposit.
func (b *dayBuilder) stillToSetAside(d ownDeposit, i int) money.Cents {
	left := d.allocated()
	if b.fd.Upcoming {
		left = d.Amount
	}
	for _, t := range d.typed {
		listed := t.expected.on.Before(b.fd.Next) && (!b.fd.Upcoming || !t.expected.on.Before(b.fd.On))
		if t.expected.amount < 0 && listed && b.inPanel(t.expected.account, i) && d.arrivesIn(t, b.fd.On, b.today) {
			left = max(0, left+t.expected.amount)
		}
	}
	return left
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
