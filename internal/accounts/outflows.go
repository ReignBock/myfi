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
// shared are the due dates a group shares, and current is the current finance day.
type toComeInput struct {
	account    Account
	dues       []Due
	details    *Details
	plans      []PromoPlan
	escrow     []Escrow
	shared     sharedDues
	current    time.Time
	today, end time.Time
}

// readToCome reads the payments to come of a card, loan or promotion through end. planned
// is the account with its plans, by the finance days days.
func readToCome(ctx context.Context, q querier, a Account, planned plannedAccount, days financeday.Days, today, end time.Time) (toComeInput, error) {
	in := toComeInput{account: a, details: planned.details, dues: planned.dues, plans: planned.plans, today: today, end: end}
	in.current, _ = financeday.Current(today, days)
	var err error
	if a.Kind != KindPromotion {
		items, _, err := countedDues(ctx, q, planned.account, in.details, days, today, in.current)
		if err != nil {
			return in, err
		}
		in.dues = listedDues(items)
	}
	if a.Kind != KindCard {
		if in.shared, err = readShared(ctx, q, a.ID); err != nil {
			return in, err
		}
	}
	if a.Kind == KindLoan {
		in.escrow, err = readEscrow(ctx, q, a.ID)
	}
	return in, err
}

// paymentsToCome are the payments of a card, loan or promotion from today through end: the
// open amounts due, then the later ones, without those a group shares. An overdue one keeps
// its date. Those a group shares still lower what the account owes.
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
		if d.Covered || d.Handled {
			continue
		}
		left := d.Amount - d.Paid
		owed -= toLoan(left, escrowOn(in.escrow, d.DueOn))
		if d.shared {
			continue
		}
		p := laterPayment{on: d.DueOn, amount: left, promotionID: d.PromotionID, predicted: d.Predicted, listed: true}
		if d.Payoff {
			p.payoff = cmp.Or(d.PromotionName, d.AccountName)
		} else if d.FinanceDay.After(in.current) && det != nil && det.CardPayment == CardPaymentFinanceDay {
			p.on = d.FinanceDay
		}
		out = append(out, p)
	}
	if a.Kind == KindCard && det != nil && det.CardPayment != CardPaymentAmount {
		det = nil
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
		if pair[i] < 0 && !in.shared.covers(l.on) {
			out = append(out, l)
		}
	}
	return out
}

// laterPayment is a payment to come of a card, loan or promotion. payoff names what a
// payoff pays off, "" for a regular payment, and promotionID is that of a payoff inside a
// card. listed says that it is what is left of an amount due.
type laterPayment struct {
	on          time.Time
	amount      money.Cents
	payoff      string
	promotionID *int64
	predicted   bool
	listed      bool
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

// walkedPayoff is a payoff in the walk of an account: its day, and whether its amount is
// not known.
type walkedPayoff struct {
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
//   - the expected money out on them.
//
// What nobody gave a Paid from, and the Spending Budget, are not in it.
//
// inWalk has the payoffs that are in the walk of any account, by payoffKey. Such a payoff is
// not in it, nor is a payment of that promotion account from the payoff on, nor an overdue
// one: the payoff's amount has those (PromoPlan.left), unless it is not known. A payoff in no
// walk leaves the Paid from, as any other amount due.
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
	for _, p := range payments {
		a, err := getAccount(ctx, tx, p.owner, p.id, today)
		if err != nil {
			return nil, err
		}
		days, err := financeDaysOf(ctx, tx, p.owner)
		if err != nil {
			return nil, err
		}
		planned := reads.of(ctx, tx, p.id, days)
		if planned.err != nil {
			return nil, planned.err
		}
		in, err := readToCome(ctx, tx, a, planned.plannedAccount, days, today, end)
		if err != nil {
			return nil, err
		}
		for _, l := range paymentsToCome(in) {
			if l.payoff != "" {
				if _, ok := inWalk[payoffKey(a.ID, l.promotionID)]; ok {
					continue
				}
			}
			if !counted(a.ID, l.on, l.on) {
				add(l.on, l.amount, l.predicted)
			}
		}
	}

	placed, err := s.billsPaidFrom(ctx, tx, ids, today, end)
	if err != nil {
		return nil, err
	}
	for _, pl := range placed {
		scheduled := pl.Date
		if pl.ScheduledOn != nil {
			scheduled = *pl.ScheduledOn
		}
		if pl.loan == 0 || !counted(pl.loan, scheduled, pl.Date) {
			add(pl.Date, pl.pays, false)
		}
	}

	rows, err := tx.Query(ctx, `select `+transactionColumns+` from transactions
		where account_id = any($1) and source = 'expected' and amount_cents < 0 order by posted_on, id`, ids)
	if err != nil {
		return nil, fmt.Errorf("list expected transactions: %w", err)
	}
	expected, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Transaction, error) { return scanTransaction(r) })
	if err != nil {
		return nil, fmt.Errorf("list expected transactions: %w", err)
	}
	for _, e := range expected {
		for _, on := range expectedDates(e, today, end) {
			add(on, -e.Amount, false)
		}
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
func (s *Service) billsPaidFrom(ctx context.Context, tx pgx.Tx, accountIDs []int64, today, end time.Time) ([]placedBill, error) {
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
	b := &dayBuilder{svc: s, panels: make([]Panel, 1), panelOf: map[int64]int{}, mine: -1, today: today, end: end}
	for _, id := range accountIDs {
		b.panelOf[id] = 0
	}
	if err := b.placeBills(ctx, tx, nil, split, private); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(b.bills, func(pl placedBill) bool { return pl.panel != 0 || pl.byDefault || pl.paid() }), nil
}
