package accounts

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/budget"
	"github.com/ReignBock/myfi/internal/financeday"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
	"github.com/ReignBock/myfi/internal/splits"
)

// The kinds of PayItem.
const (
	PayDue      = "due"
	PayBill     = "bill"
	PayExpected = "expected"
	PayMatched  = "matched"
)

// LabelSpending is the look-ahead label of the spending amount, which the
// pages call the Spending Budget.
const LabelSpending = "Spending Budget"

// LabelCardCharges is the look-ahead label of the current period's card
// charges that no amount due holds yet.
const LabelCardCharges = "Card charges this period"

// labelDeposit is the look-ahead label of a savings deposit, before the name of its
// savings account.
const labelDeposit = "Savings deposit to "

// LabelSplitBill names a split bill the viewer is not in, paid from an account
// they see. Such a bill shows no payee, group or shares.
const LabelSplitBill = "Split bill"

// lookAheadDays is how far the look-ahead runs: from today to lookAheadDays
// days after today, both included.
const lookAheadDays = 365

// billPaymentDays is how far apart a possible bill payment and its bill may be
// dated.
const billPaymentDays = 7

// FinanceDay is the finance-day screen of one person.
//
// On is the finance day. Period is the finance-day period that ended the day
// before On: step 2 reviews it. Next is the finance day after On: step 3
// lists what falls from On to the day before Next. Without finance days,
// FinanceDaysSet is false and nothing else is set. Panels are the person's
// budget panels in the order Panels gives them.
//
// LookAheadShown is true on the current finance day only. Any other finance day
// shows steps 1 to 3 and no look-ahead: its panels' LookAhead and
// LookAheadItems are empty.
//
// Upcoming is true on the finance day after the current one. Its Period is
// not over: step 2 counts it through today.
type FinanceDay struct {
	On             time.Time
	Period         budget.Period
	Next           time.Time
	FinanceDaysSet bool
	LookAheadShown bool
	Upcoming       bool
	Panels         []PanelDay
}

// PanelDay is one budget panel worked through on a finance day.
//
// Confirm (step 1) lists the predictions waiting on the panel's accounts.
// Summary (step 2) counts the panel's posted transactions in the period.
// SpendingAmount is the amount in effect for that period; Panel.SpendingAmount
// is today's. PossibleTransfers and PossibleBillPayments are what step 2 lists
// for the person to link; they still count in Summary until linked. ToPay (step
// 3) lists what falls due from On to the day before Next, overdue items first.
// Deposits lists the savings deposits that the viewer makes from the panel's accounts, by
// the name of the savings account. A past finance day has none, and on the upcoming one each
// is still whole.
// LookAhead (step 4) starts today with today's cash and runs to 365 days after
// today. It has a point today and at each of the viewer's finance days after
// today; Lowest and LowestByAccount are the lowest points of every day.
//
// Every number opens to what is behind it: SummaryItems holds what each Summary
// total counts, and LookAheadItems[k] the items that move the balance from
// point k-1 to point k of LookAhead.Points, with LookAheadItems[0] those
// applied today, overdue ones included. An item's Kind and RefID name what it
// stands for, as a step 3 item's RefKind and RefID do.
//
// An item's AccountID names its line in LookAhead.ByAccount. An item with no
// cash account of its own goes on the panel's first checking or savings
// account; in a panel with none, such as an empty Mine panel or one of cards
// only, its AccountID is 0, and ByAccount[0] and LowestByAccount[0] are the
// line of those items, not an account.
type PanelDay struct {
	Panel
	Confirm              []Prediction
	Summary              budget.Summary
	SummaryItems         SummaryItems
	SpendingAmount       *money.Cents
	PossibleTransfers    []TxPair
	PossibleBillPayments []BillCandidate
	ToPay                []PayItem
	Deposits             []DepositStep
	LookAhead            budget.Result
	LookAheadItems       [][]budget.Item
	// After is set with LookAhead.
	After AfterDay
	// LatePay is the pay that waits for an answer, oldest first, on the
	// current finance day only.
	LatePay []LatePay
	// Upcoming is set on the upcoming finance day only.
	Upcoming *UpcomingDay
}

// DepositStep is a savings deposit to make on a finance day, in the panel of its From
// account. Left is what is still to set aside there. Done means nothing is: the money
// arrived or is on its way, or the person ticked it. Arrived means all of it is in the
// savings account, so taking the tick back changes nothing.
type DepositStep struct {
	AccountID, FromAccountID int64
	AccountName, FromName    string
	Amount, Left             money.Cents
	Done, Ticked, Arrived    bool
}

// AfterDay is a panel's cash once everything step 3 lists is paid, with what
// is left of the period's spending amount and of its savings deposits, and the money out
// typed for a day before the next finance day, taken off (afterFinanceDay).
type AfterDay struct {
	Balance             money.Cents
	Expected, Predicted bool
}

// UpcomingDay is what a panel expects on the upcoming finance day. Balance is
// the look-ahead's point that day, so it takes everything before it as paid,
// overdue items included. ToPay is what is left to pay of the ToPay items
// whose amounts are known and of the Deposits (toSetAside), and Unknown counts the others.
// Predicted and Expected tell whether an amount in ToPay is.
//
// Pay is the panel's pay still expected (expectedPayOf) that counts toward
// this finance day, in date order, and PayTotal its sum. Pay counts toward
// the first finance day on or after its date, the other
// way around from an amount due. Pay that arrived is in Summary.In instead,
// so the two add up to the money in this finance day.
type UpcomingDay struct {
	Balance             budget.Point
	ToPay               money.Cents
	Unknown             int
	Predicted, Expected bool
	Pay                 []budget.Item
	PayTotal            money.Cents
}

// SummaryItems are the transactions and bills behind each Summary total.
// In, Out and Spending are the transactions counted in those totals. Bills
// are the split bills whose shares count in Summary.Bills, with the share
// counted, and BillTransactions the money out matched to expected
// transactions that counts there too.
type SummaryItems struct {
	In, Out, Spending []Transaction
	Bills             []BillShare
	BillTransactions  []Transaction
}

// BillShare is a split bill and the panel members' share of it.
type BillShare struct {
	Bill  splits.Entry
	Share money.Cents
}

// TxPair is a possible transfer: money out of one account and the same
// amount into another, neither linked yet.
type TxPair struct {
	Out, In Transaction
}

// BillCandidate is a possible bill payment: an unlinked transaction whose
// amount matches an unlinked split bill the viewer is in.
type BillCandidate struct {
	Transaction Transaction
	Bill        splits.Entry
}

// PayItem is one thing to pay before the next finance day.
//
//   - PayDue: a card, loan or promotion amount due, in Due. Amount is Due.Amount;
//     Covered, Overdue and Predicted are the Due's.
//   - PayBill: one due date of any other bill. BillID is the bill and ScheduledOn the due date's
//     day on its schedule, both nil for a transaction split alone. Expected means it has no
//     actual amount yet, and Overdue that its date has passed without one. Covered means a
//     transaction is linked to it, or that a loan or promotion payment is paid. The part of
//     such a payment already made is not in Amount when the panel pays the whole. A split
//     one has Bill. Amount is what this panel pays: the whole bill when its paying account
//     is in the panel, else the viewer's share. Share is the panel members' share. One of a
//     group the viewer is not in has no Bill, no BillID and no Share, and its Name is
//     LabelSplitBill. A private one has no Bill. AccountID is the account it is paid from,
//     0 for none. Once paid, Transaction is its newest payment from the panel, Match how
//     its payments compare with it, and Amount what the panel paid.
//   - PayExpected: an expected transaction, in Transaction. Amount is its size.
//     Overdue means its date has passed and it is neither matched nor handled.
//     Expected is always true.
//   - PayMatched: a real transaction matched to an expected transaction.
//     Transaction is the real one and Match its match;
//     On is the expected date, which decides the step it belongs to, and
//     Amount the actual amount. Covered is always true.
//
// An item with a Match still different or waiting on its offer stays listed on
// every later finance day, at the top with the overdue items.
//
// AmountUnknown marks a card's amount due on the upcoming finance day without
// a planned payment: it comes from the balance that day, which has not
// happened. Amount is then 0.
//
// Amounts are positive. Name is the account name, the payee or the
// description. RefKind, RefID and BillID are the Kind, RefID and BillID of the
// look-ahead item for the same thing (budget.Item), so the two can be linked. A bill not
// made yet and a private bill have RefID 0 and are named by BillID; an anonymous bill has
// neither. An item with a Match has no RefKind: it is not in the look-ahead.
type PayItem struct {
	Kind          string
	On            time.Time
	Name          string
	Amount        money.Cents
	Share         money.Cents
	Due           *Due
	Bill          *splits.Entry
	Transaction   *Transaction
	Covered       bool
	Overdue       bool
	Predicted     bool
	Expected      bool
	RefKind       string
	RefID         int64
	BillID        *int64
	ScheduledOn   *time.Time
	AccountID     int64
	Match         *ExpectedMatch
	AmountUnknown bool
}

// FinanceDay builds the actor's finance day on the finance day on, or on the
// latest finance day before it; nil means the current finance day. A finance
// day after the upcoming one is a ValidationError on "on". The actor's own finance days
// decide, on shared panels too. Past finance days are worked out from today's data with the
// spending amounts in effect then, and have no look-ahead.
func (s *Service) FinanceDay(ctx context.Context, actor money.PersonID, on *time.Time) (FinanceDay, error) {
	if err := requirePerson(ctx, s.db, actor); err != nil {
		return FinanceDay{}, err
	}
	if s.splits == nil {
		return FinanceDay{}, errNoSplits
	}
	days, err := financeDaysOf(ctx, s.db, actor)
	if err != nil {
		return FinanceDay{}, err
	}
	if len(days) == 0 {
		return FinanceDay{}, nil
	}
	today := s.today()
	at := today
	if on != nil {
		at = months.DateOf(*on)
	}
	start, _ := financeday.Current(at, days)
	current, _ := financeday.Current(today, days)
	upcoming := financeday.Next(current, days)
	if start.After(upcoming) {
		return FinanceDay{}, &ValidationError{Field: "on", Message: "Choose your next finance day or an earlier day."}
	}
	fd := FinanceDay{On: start, Next: financeday.Next(start, days), FinanceDaysSet: true, LookAheadShown: start.Equal(current),
		Upcoming: start.Equal(upcoming)}
	fd.Period, _ = budget.PeriodOf(start.AddDate(0, 0, -1), days)

	b := &dayBuilder{svc: s, actor: actor, fd: fd, days: days, current: current, today: today, end: today.AddDate(0, 0, lookAheadDays), loc: s.loc, reads: payoffReads{}}
	// The bills are read in the splits service's own snapshots, before the
	// accounts snapshot below. A bill changed between the two reads can show
	// its old links or picks until the next read; at family scale that is
	// rare, and the next read is right.
	// The upcoming finance day reads as far back as the current one, so both
	// count the same overdue bills.
	reviewed := fd.Period
	if fd.Upcoming {
		reviewed, _ = budget.PeriodOf(current.AddDate(0, 0, -1), days)
	}
	from := reviewed.Start.AddDate(0, 0, -billPaymentDays)
	split, err := s.splits.BillsFor(ctx, actor, from, b.end)
	if err != nil {
		return FinanceDay{}, err
	}
	picked, payoffs, err := pickedBills(ctx, s.db, actor)
	if err != nil {
		return FinanceDay{}, err
	}
	others, err := s.splits.EntriesOfBills(ctx, slices.Concat(picked, payoffs), from, b.end)
	if err != nil {
		return FinanceDay{}, err
	}
	err = s.snapshot(ctx, func(tx pgx.Tx) error {
		if err := b.load(ctx, tx, split, others, payoffs); err != nil {
			return err
		}
		fd.Panels = make([]PanelDay, 0, len(b.panels))
		for i := range b.panels {
			pd, err := b.panelDay(ctx, tx, i)
			if err != nil {
				return err
			}
			fd.Panels = append(fd.Panels, pd)
		}
		return nil
	})
	if err != nil {
		return FinanceDay{}, err
	}
	return fd, nil
}

// dayBuilder holds what one finance day reads once for all its panels.
type dayBuilder struct {
	svc      *Service
	actor    money.PersonID
	fd       FinanceDay
	days     financeday.Days
	current  time.Time // the current finance day
	today    time.Time
	end      time.Time // the last day of the look-ahead
	loc      *time.Location
	reads    payoffReads
	panels   []Panel
	panelOf  map[int64]int // account ID to panel index
	mine     int           // the index of the actor's Mine panel, or -1
	txs      []dayTx
	expected []Transaction
	ahead    []aheadEntry
	matched  []Transaction
	paid     []paidBill
	bills    []placedBill
	editable map[int64]bool
	// toCome is what the payments to come of each card, loan and promotion follow from.
	// The due dates that a group shares are among the bills.
	toCome map[int64]toComeInput
	// payoffFrom is the payoff account of each of their promotions, by payoffKey, whether
	// the viewer sees it or not.
	payoffFrom map[string]int64
	// deposits are the viewer's own savings deposits, none on a past finance day.
	deposits []ownDeposit
	// upcomingDue is their amounts due on through the upcoming finance day, for its
	// step 3 only: the look-ahead works out later payments itself.
	upcomingDue map[int64][]Due
	// pay is the pay still expected, and latePay what waits for an answer, by
	// panel index.
	pay     map[int][]payDate
	latePay map[int][]LatePay
}

// dayTx is a posted transaction of a panel account with its links.
type dayTx struct {
	Transaction
	payment, billLinked, budgetBill, transferOut bool
	// pairAccount is the account of the transfer pair's other side, 0 when
	// there is none.
	pairAccount int64
	// payOn is the pay date a deposit is matched to.
	payOn *time.Time
}

// aheadEntry is money out of an account that a person typed for a later day, or one side of a
// transfer typed for one. No balance has it yet. other is the other side of a transfer, when
// that is to come too.
type aheadEntry struct {
	Transaction
	other transferHalf
}

// paidBill is a payment of a private bill's due date.
type paidBill struct {
	Transaction
	bill, due   int64
	scheduledOn time.Time
}

func (t dayTx) unlinked() bool {
	return !t.payment && !t.billLinked && !t.budgetBill && t.pairAccount == 0 && !t.transferOut && t.payOn == nil
}

// inPeriod reports whether a day counts in step 2: in the period, and not
// after today.
func (b *dayBuilder) inPeriod(d time.Time) bool {
	return !d.Before(b.fd.Period.Start) && !d.After(b.fd.Period.End) && !d.After(b.today)
}

// reviewed reports whether step 2 counts a transaction. Matched pay counts
// toward the finance day of its pay date, whenever it arrived: the first
// finance day on or after that date, so a date from the day after the period
// starts to the day after it ends.
func (b *dayBuilder) reviewed(t dayTx) bool {
	if t.payOn == nil {
		return b.inPeriod(t.PostedOn)
	}
	d := t.payOn.AddDate(0, 0, -1)
	return !d.Before(b.fd.Period.Start) && !d.After(b.fd.Period.End) && !t.PostedOn.After(b.today)
}

func (b *dayBuilder) inComing(d time.Time) bool {
	return !d.Before(b.fd.On) && d.Before(b.fd.Next)
}

// load reads the panels, their transactions, expected transactions, details
// and amounts due, and places the bills. payoffs are as in placeBills (payoffsOnly).
func (b *dayBuilder) load(ctx context.Context, q querier, split, others []splits.PersonBill, payoffs []int64) error {
	var err error
	if b.panels, err = panelsOf(ctx, q, b.actor, b.today); err != nil {
		return err
	}
	b.panelOf, b.mine = map[int64]int{}, -1
	b.editable, b.toCome, b.upcomingDue = map[int64]bool{}, map[int64]toComeInput{}, map[int64][]Due{}
	b.payoffFrom = map[string]int64{}
	var ids []int64
	for i, p := range b.panels {
		if len(p.Members) == 1 && p.Members[0] == b.actor {
			b.mine = i
		}
		for _, a := range p.Accounts {
			b.panelOf[a.ID] = i
			b.editable[a.ID] = a.Rights.atLeast(RightsEdit)
			ids = append(ids, a.ID)
			if !paymentKind(a.Kind) {
				continue
			}
			planned, err := readPlanned(ctx, q, dueAccountOf(a, b.loc), b.days, b.today)
			if err != nil {
				return err
			}
			in, err := readToCome(ctx, q, b.reads, a, planned, b.days, b.today, b.end)
			if err != nil {
				return err
			}
			b.toCome[a.ID] = in
			for _, plan := range planned.plans {
				from, _, err := payoffAccountOf(ctx, q, b.reads, a.ID, plan.PromotionID)
				if err != nil {
					return err
				}
				if from != nil {
					b.payoffFrom[payoffKey(a.ID, plan.PromotionID)] = from.ID
				}
			}
			if b.fd.Upcoming {
				if b.upcomingDue[a.ID], err = dueItemsThrough(ctx, q, dueAccountOf(a, b.loc), b.days, b.today, b.fd.On); err != nil {
					return err
				}
			}
		}
	}
	if b.fd.LookAheadShown || b.fd.Upcoming {
		if b.deposits, err = depositsOf(ctx, q, b.actor, b.today); err != nil {
			return err
		}
		for k := range b.deposits {
			d := &b.deposits[k]
			if d.typed, err = typedTransfers(ctx, q, d.AccountID, b.today, b.end); err != nil {
				return err
			}
		}
	}
	if err := b.loadTransactions(ctx, q, ids); err != nil {
		return err
	}
	private, err := b.svc.dollarDues(ctx, q, b.actor, b.today, b.end, `b.paid_from_account_id = any($1) or b.owner_id = $2 and `+bills.CurrencySQL+` = 'USD'
		and (b.paid_from_account_id is null or (select a.currency from accounts a where a.id = b.paid_from_account_id) <> 'USD')`, ids, int64(b.actor))
	if err != nil {
		return err
	}
	// placeBills can add a panel, and pay is kept by panel index.
	if err := b.placeBills(ctx, q, split, others, payoffs, private); err != nil {
		return err
	}
	return b.loadPay(ctx, q)
}

// loadPay works out each panel's pay still expected and late.
func (b *dayBuilder) loadPay(ctx context.Context, q querier) error {
	b.pay, b.latePay = map[int][]payDate{}, map[int][]LatePay{}
	for i, p := range b.panels {
		if len(p.PaySources) == 0 {
			continue
		}
		from := b.today.AddDate(0, 0, -payLateDays)
		accts := []int64{}
		for _, ps := range p.PaySources {
			accts = append(accts, ps.AccountID)
			if ps.AskFrom.Before(from) {
				from = ps.AskFrom
			}
		}
		// Older dates are read too, so the deposits near from find their own.
		open, err := openPayOf(ctx, q, p.PaySources, from.AddDate(0, 0, -2*expectedDays), b.end)
		if err != nil {
			return err
		}
		deposits, err := openDeposits(ctx, q, accts, from.AddDate(0, 0, -expectedDays), b.today)
		if err != nil {
			return err
		}
		b.pay[i] = expectedPayOf(open, deposits, b.today)
		b.latePay[i] = latePayOf(open, b.pay[i], deposits, b.today)
	}
	return nil
}

// loadTransactions reads the posted transactions of the accounts from three
// days before the period to three days after it, enough to pair transfers, the
// deposits matched to pay that counts in the period,
// the current period through today for the look-ahead,
// and all their expected transactions, and their matched transactions and
// payments of private bills, with expected dates before the next finance day.
func (b *dayBuilder) loadTransactions(ctx context.Context, q querier, ids []int64) error {
	through := b.fd.Period.End.AddDate(0, 0, transferDays)
	if b.fd.LookAheadShown && b.today.After(through) {
		through = b.today
	}
	rows, err := q.Query(ctx, `select t.id, t.account_id, t.posted_on, t.amount_cents, t.description, t.source, t.pending,
			t.repeat, t.repeat_anchor, t.budget_bill or bl.private is true,
			exists (select 1 from payment_links l where l.transaction_id = t.id), bl.private is false,
			exists (select 1 from transfer_pairs p where p.out_transaction_id = t.id),
			coalesce((select o.account_id from transfer_pairs p join transactions o
				on o.id = case when p.out_transaction_id = t.id then p.in_transaction_id else p.out_transaction_id end
				where p.out_transaction_id = t.id or p.in_transaction_id = t.id limit 1), 0),
			(select m.expected_on from expected_matches m where m.transaction_id = t.id and m.pay)
		from transactions t
		left join (select l.transaction_id, d.id is not null and not `+sharedDue+` as private
			from bill_links l left join bill_dues d on d.id = l.bill_due_id) bl on bl.transaction_id = t.id
		where t.account_id = any($1) and t.source <> 'expected' and not t.pending
		  and (t.posted_on between $2 and $3
			or exists (select 1 from expected_matches m where m.transaction_id = t.id and m.pay and m.expected_on between $4 and $5))
		order by t.posted_on, t.id`, ids, b.fd.Period.Start.AddDate(0, 0, -transferDays), through,
		b.fd.Period.Start.AddDate(0, 0, 1), b.fd.Period.End.AddDate(0, 0, 1))
	if err != nil {
		return fmt.Errorf("list transactions: %w", err)
	}
	b.txs, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (dayTx, error) {
		var t dayTx
		var amount int64
		err := r.Scan(&t.ID, &t.AccountID, &t.PostedOn, &amount, &t.Description, &t.Source, &t.Pending,
			&t.Repeat, &t.RepeatAnchor, &t.budgetBill, &t.payment, &t.billLinked, &t.transferOut, &t.pairAccount, &t.payOn)
		t.Amount = money.Cents(amount)
		return t, err
	})
	if err != nil {
		return fmt.Errorf("list transactions: %w", err)
	}
	rows, err = q.Query(ctx, `select `+transactionColumns+` from transactions
		where account_id = any($1) and source = 'expected' order by posted_on, id`, ids)
	if err != nil {
		return fmt.Errorf("list expected transactions: %w", err)
	}
	if b.expected, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Transaction, error) { return scanTransaction(r) }); err != nil {
		return fmt.Errorf("list expected transactions: %w", err)
	}
	rows, err = q.Query(ctx, `select t.id, t.account_id, t.posted_on, t.amount_cents, t.description,
			coalesce(o.id, 0), coalesce(o.account_id, 0), coalesce(o.posted_on, t.posted_on), coalesce(o.amount_cents, 0)
		from transactions t
		left join transfer_pairs p on t.id in (p.out_transaction_id, p.in_transaction_id)
		left join transactions o on o.other_side_id = t.id
			or o.id in (p.out_transaction_id, p.in_transaction_id) and o.id <> t.id and o.source = 'manual' and o.posted_on > $2
		where t.account_id = any($1) and t.source = 'manual' and t.posted_on > $2 and t.posted_on <= $3
			and (t.amount_cents < 0 or p.out_transaction_id is not null or o.id is not null)
		order by t.posted_on, t.id`, ids, b.today, b.end)
	if err != nil {
		return fmt.Errorf("list what is typed ahead: %w", err)
	}
	if b.ahead, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (aheadEntry, error) {
		var e aheadEntry
		err := r.Scan(&e.ID, &e.AccountID, &e.PostedOn, &e.Amount, &e.Description, &e.other.id, &e.other.account, &e.other.on, &e.other.amount)
		return e, err
	}); err != nil {
		return fmt.Errorf("list what is typed ahead: %w", err)
	}
	// Matches dated before the next finance day; toPay picks those it lists.
	rows, err = q.Query(ctx, `select `+transactionColumns+` from transactions where id in (select transaction_id from expected_matches
		where account_id = any($1) and expected_cents < 0 and expected_on < $2
		union all
		select l.transaction_id from bill_links l join transactions x on x.id = l.transaction_id join bill_dues d on d.id = l.bill_due_id
		where x.account_id = any($1) and d.due_on < $2 and not `+sharedDue+`) order by id`, ids, b.fd.Next)
	if err != nil {
		return fmt.Errorf("list matched transactions: %w", err)
	}
	if b.matched, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Transaction, error) { return scanTransaction(r) }); err != nil {
		return fmt.Errorf("list matched transactions: %w", err)
	}
	if err := b.svc.fillMatches(ctx, q, b.actor, b.matched); err != nil {
		return err
	}
	// A payment of a bill the viewer does not see says nothing of the bill.
	b.matched = slices.DeleteFunc(b.matched, func(t Transaction) bool { return t.Match == nil })
	return b.takePaid(ctx, q)
}

// takePaid moves the payments of bills from matched to paid, newest first.
func (b *dayBuilder) takePaid(ctx context.Context, q querier) error {
	at := make(map[int64]Transaction, len(b.matched))
	ids := make([]int64, 0, len(b.matched))
	for _, t := range b.matched {
		at[t.ID] = t
		ids = append(ids, t.ID)
	}
	rows, err := q.Query(ctx, `select l.transaction_id, d.bill_id, d.id, d.scheduled_on from bill_links l join bill_dues d on d.id = l.bill_due_id
		where l.transaction_id = any($1) order by l.at desc, l.id desc`, ids)
	if err != nil {
		return fmt.Errorf("list payments of bills: %w", err)
	}
	b.paid, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (paidBill, error) {
		var tx int64
		var p paidBill
		err := r.Scan(&tx, &p.bill, &p.due, &p.scheduledOn)
		p.Transaction = at[tx]
		delete(at, tx)
		return p, err
	})
	if err != nil {
		return fmt.Errorf("list payments of bills: %w", err)
	}
	b.matched = slices.DeleteFunc(b.matched, func(t Transaction) bool { _, left := at[t.ID]; return !left })
	return nil
}

// panelDay works through panel i.
func (b *dayBuilder) panelDay(ctx context.Context, q querier, i int) (PanelDay, error) {
	p := b.panels[i]
	pd := PanelDay{Panel: p, Confirm: []Prediction{}, PossibleTransfers: []TxPair{}, PossibleBillPayments: []BillCandidate{}, ToPay: []PayItem{},
		Deposits: b.depositSteps(i), LatePay: []LatePay{}}
	if late := b.latePay[i]; b.fd.LookAheadShown && late != nil {
		pd.LatePay = late
	}
	in := func(acct int64) bool { return b.inPanel(acct, i) }

	for _, a := range p.Accounts {
		got, err := predictionsOf(ctx, q, a.ID, b.today)
		if err != nil {
			return PanelDay{}, err
		}
		pd.Confirm = append(pd.Confirm, got...)
	}

	amounts, err := spendingAmounts(ctx, q, p.Members)
	if err != nil {
		return PanelDay{}, err
	}
	pd.SpendingAmount = amountAt(amounts, b.fd.Period.Start)

	si := SummaryItems{In: []Transaction{}, Out: []Transaction{}, Spending: []Transaction{}, Bills: []BillShare{}, BillTransactions: []Transaction{}}
	var period []budget.Tx
	for _, t := range b.txs {
		if !in(t.AccountID) || !b.reviewed(t) {
			continue
		}
		bt := b.budgetTx(t, i)
		period = append(period, bt)
		c := budget.Classify(bt)
		for _, put := range []struct {
			on   bool
			list *[]Transaction
		}{{c.In, &si.In}, {c.Out, &si.Out}, {c.Spending, &si.Spending}, {c.Bill, &si.BillTransactions}} {
			if put.on {
				*put.list = append(*put.list, t.Transaction)
			}
		}
	}
	var shares money.Cents
	for _, pl := range b.bills {
		if pl.panel == i && b.inPeriod(pl.Date) && pl.share > 0 {
			shares += pl.share
			si.Bills = append(si.Bills, BillShare{Bill: pl.shown(), Share: pl.share})
		}
	}
	pd.Summary = budget.Summarize(period, shares)
	pd.SummaryItems = si
	pd.PossibleTransfers = b.possibleTransfers(in)
	pd.PossibleBillPayments = b.possibleBillPayments(in)
	pd.ToPay = b.toPay(i)
	if b.fd.LookAheadShown {
		pd.LookAhead, pd.LookAheadItems = b.lookAhead(p, i, amounts)
		pd.After = b.afterFinanceDay(pd.LookAhead.Points[0], pd.ToPay, b.spentThisPeriod(p, i).later, i)
	} else {
		pd.LookAhead = budget.Result{Points: []budget.Point{}, ByAccount: map[int64][]budget.Point{}, LowestByAccount: map[int64]budget.Point{}}
		pd.LookAheadItems = [][]budget.Item{}
	}
	if b.fd.Upcoming {
		la, _ := b.lookAhead(p, i, amounts)
		pd.Upcoming = upcomingDay(la.Points, b.fd.On, pd.ToPay)
		pd.Upcoming.ToPay += b.toSetAside(i)
		pd.Upcoming.Pay = payItems(b.pay[i], b.current.AddDate(0, 0, 1), b.fd.On)
		for _, it := range pd.Upcoming.Pay {
			pd.Upcoming.PayTotal += it.Amount
		}
	}
	return pd, nil
}

// budgetTx is t as the budget counts it in panel i.
func (b *dayBuilder) budgetTx(t dayTx, i int) budget.Tx {
	pair, ok := b.panelOf[t.pairAccount]
	return budget.Tx{ID: t.ID, AccountID: t.AccountID, On: t.PostedOn, Amount: t.Amount,
		Payment: t.payment, BillLinked: t.billLinked, BudgetBill: t.budgetBill,
		TransferInPanel: t.pairAccount != 0 && ok && pair == i, TransferOut: t.transferOut}
}

// upcomingDay sums up the upcoming finance day on from the look-ahead's
// points and the items to pay from then on.
func upcomingDay(points []budget.Point, on time.Time, items []PayItem) *UpcomingDay {
	u := &UpcomingDay{}
	for _, p := range points {
		if p.On.Equal(on) {
			u.Balance = p
		}
	}
	for _, it := range items {
		switch {
		case it.Covered:
			continue
		case it.AmountUnknown:
			u.Unknown++
			continue
		}
		u.ToPay += it.Amount
		if it.Due != nil {
			u.ToPay -= it.Due.Paid
		}
		u.Predicted = u.Predicted || it.Predicted
		u.Expected = u.Expected || it.Expected
	}
	return u
}

// possibleTransfers pairs an unlinked money out with the same amount into
// another account at most transferDays apart, both on accounts the viewer
// can edit, when either side is in the panel and in the period.
func (b *dayBuilder) possibleTransfers(in func(int64) bool) []TxPair {
	out := []TxPair{}
	for _, o := range b.txs {
		if o.Amount >= 0 || !o.unlinked() || !b.editable[o.AccountID] {
			continue
		}
		for _, n := range b.txs {
			if n.Amount != -o.Amount || n.AccountID == o.AccountID || !n.unlinked() || !b.editable[n.AccountID] ||
				daysBetween(o.PostedOn, n.PostedOn) > transferDays {
				continue
			}
			if (in(o.AccountID) && b.inPeriod(o.PostedOn)) || (in(n.AccountID) && b.inPeriod(n.PostedOn)) {
				out = append(out, TxPair{Out: o.Transaction, In: n.Transaction})
			}
		}
	}
	return out
}

// possibleBillPayments matches each unlinked money out of the panel in the
// period with the unlinked bills whose expected or actual amount is its size,
// dated at most billPaymentDays apart, on accounts the viewer can edit (only
// they can link it). Bills that the viewer cannot open are never offered.
func (b *dayBuilder) possibleBillPayments(in func(int64) bool) []BillCandidate {
	out := []BillCandidate{}
	for _, t := range b.txs {
		if t.Amount >= 0 || !t.unlinked() || !in(t.AccountID) || !b.editable[t.AccountID] || !b.inPeriod(t.PostedOn) {
			continue
		}
		for _, pl := range b.bills {
			if pl.ID == 0 || pl.billID() == 0 || pl.linked || pl.loan != 0 || daysBetween(t.PostedOn, pl.Date) > billPaymentDays {
				continue
			}
			if (pl.Actual != nil && *pl.Actual == -t.Amount) || (pl.Expected != nil && *pl.Expected == -t.Amount) {
				out = append(out, BillCandidate{Transaction: t.Transaction, Bill: pl.shown()})
			}
		}
	}
	return out
}

// depositSteps lists the savings deposits from the accounts of panel i.
func (b *dayBuilder) depositSteps(i int) []DepositStep {
	out := []DepositStep{}
	for _, d := range b.deposits {
		if !b.inPanel(d.FromAccountID, i) {
			continue
		}
		step := d.step()
		if b.fd.Upcoming {
			step.Left, step.Done, step.Ticked, step.Arrived = d.Amount, false, false, false
		}
		out = append(out, step)
	}
	return out
}

// inPanel reports whether an account is in panel i.
func (b *dayBuilder) inPanel(acct int64, i int) bool {
	j, ok := b.panelOf[acct]
	return ok && j == i
}

// payoffAccount returns the account that a payoff of an account leaves, 0 when the viewer
// does not see it or there is none. Such a payoff leaves the Paid from account, as a
// regular payment does.
func (b *dayBuilder) payoffAccount(accountID int64, promotionID *int64) int64 {
	from := b.payoffFrom[payoffKey(accountID, promotionID)]
	if _, seen := b.panelOf[from]; !seen {
		return 0
	}
	return from
}

// payingPanel is the panel that pays an amount due or a later payment of an account: that of
// the payoff account for a payoff, else that of the account.
func (b *dayBuilder) payingPanel(accountID int64, payoff bool, promotionID *int64) int {
	if payoff {
		if from := b.payoffAccount(accountID, promotionID); from != 0 {
			return b.panelOf[from]
		}
	}
	return b.panelOf[accountID]
}

// owing lists the cards, loans and promotions of all panels.
func (b *dayBuilder) owing() []Account {
	var out []Account
	for _, p := range b.panels {
		for _, a := range p.Accounts {
			if paymentKind(a.Kind) {
				out = append(out, a)
			}
		}
	}
	return out
}

// toPay lists panel i's step 3: amounts due that belong to the finance day and
// older ones still overdue, a payoff in the panel of its payoff account
// (payingPanel); the bills that land in the panel from On to the day before Next,
// and older ones not paid yet (placedBill.paid); and money-out expected
// transactions in that time plus those overdue; and matches and paid private
// bills whose expected date is in that time, plus older ones still different or
// waiting on their offer. Handled amounts due are left out. Everything listed and not
// covered is also in the look-ahead. The upcoming finance day lists only what
// falls in its own time: what is overdue or still open belongs to the current
// one.
func (b *dayBuilder) toPay(i int) []PayItem {
	out := []PayItem{}
	earlier := !b.fd.Upcoming
	for _, a := range b.owing() {
		dues := b.toCome[a.ID].dues
		if b.fd.Upcoming {
			dues = b.upcomingDue[a.ID]
		}
		for _, d := range dues {
			listed := d.FinanceDay.Equal(b.fd.On) || (earlier && d.Overdue && d.FinanceDay.Before(b.fd.On))
			if d.Handled || !listed || d.shared || b.payingPanel(a.ID, d.Payoff, d.PromotionID) != i {
				continue
			}
			item := PayItem{Kind: PayDue, On: d.DueOn, Name: d.AccountName, Amount: d.Amount, Due: &d,
				Covered: d.Covered, Overdue: d.Overdue, Predicted: d.Predicted, RefKind: budget.ItemDue, RefID: d.AccountID}
			if b.fd.Upcoming && a.Kind == KindCard && !d.Payoff && d.Planned == nil && !b.paysAmount(a.ID) {
				item.Amount, item.AmountUnknown, item.Predicted = 0, true, false
			}
			out = append(out, item)
		}
	}
	for _, pl := range b.bills {
		if pl.panel != i || pl.pays <= 0 {
			continue
		}
		// A loan or promotion payment due on a finance day belongs to the one
		// before it, as amounts due do.
		before, coming := pl.Date.Before(b.fd.Next), b.inComing(pl.Date)
		if pl.loan != 0 {
			day, _ := financeday.For(pl.Date, b.days)
			before, coming = !day.After(b.fd.On), day.Equal(b.fd.On)
		}
		owing := !pl.paid() && before && (earlier || coming)
		if !owing && (pl.anon || !pl.paid() || !coming) {
			continue
		}
		item := PayItem{Kind: PayBill, On: pl.Date, Name: LabelSplitBill, Amount: pl.pays, Covered: pl.paid(),
			Overdue: pl.Actual == nil && pl.Date.Before(b.today), Expected: pl.Actual == nil, RefKind: pl.kind, RefID: pl.ref()}
		if !pl.anon {
			item.Name = pl.Payee
		}
		if id := pl.billID(); id != 0 {
			item.BillID, item.ScheduledOn = &id, pl.ScheduledOn
		}
		switch {
		case pl.private && pl.paidFrom != nil:
			item.AccountID = *pl.paidFrom
		case !pl.private && !pl.anon:
			bill := pl.shown()
			item.Share, item.Bill = pl.share, &bill
		}
		out = append(out, item)
	}
	for _, e := range b.expected {
		if e.Amount >= 0 || b.panelOf[e.AccountID] != i {
			continue
		}
		for _, d := range expectedDates(e, b.today, b.fd.Next.AddDate(0, 0, -1)) {
			overdue := d.Equal(e.PostedOn) && d.Before(b.today)
			if (earlier && overdue) || b.inComing(d) {
				out = append(out, PayItem{Kind: PayExpected, On: d, Name: e.Description, Amount: -e.Amount,
					Transaction: &e, Overdue: overdue, Expected: true, RefKind: budget.ItemExpected, RefID: e.ID})
			}
		}
	}
	listed := func(t Transaction) bool {
		m := t.Match
		return b.panelOf[t.AccountID] == i && (b.inComing(m.ExpectedOn) || (earlier && m.ExpectedOn.Before(b.fd.On) && matchOpen(m)))
	}
	// A due date is listed once, with the panel's newest payment of it.
	at := map[int64]int{}
	for _, t := range b.paid {
		if k, ok := at[t.due]; ok && b.panelOf[t.AccountID] == i {
			out[k].Amount -= t.Amount
			continue
		}
		if !listed(t.Transaction) {
			continue
		}
		at[t.due] = len(out)
		out = append(out, PayItem{Kind: PayBill, On: t.Match.ExpectedOn, Name: t.Match.Description, Amount: -t.Amount,
			BillID: &t.bill, ScheduledOn: &t.scheduledOn, Transaction: &t.Transaction, Match: t.Match, Covered: true})
	}
	for _, t := range b.matched {
		m := t.Match
		if !listed(t) {
			continue
		}
		out = append(out, PayItem{Kind: PayMatched, On: m.ExpectedOn, Name: m.Description, Amount: -t.Amount,
			Transaction: &t, Match: m, Covered: true})
	}
	slices.SortStableFunc(out, func(a, b PayItem) int {
		if sortsFirst(a) != sortsFirst(b) {
			if sortsFirst(a) {
				return -1
			}
			return 1
		}
		if c := a.On.Compare(b.On); c != 0 {
			return c
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out
}

// cardPayment is how account id is paid when it is a card with the setting.
func (b *dayBuilder) cardPayment(id int64) string {
	if det := b.toCome[id].details; det != nil {
		return det.CardPayment
	}
	return ""
}

// paysAmount reports whether account id is a card paid a set amount.
func (b *dayBuilder) paysAmount(id int64) bool { return b.cardPayment(id) == CardPaymentAmount }

// matchOpen reports whether a match still waits on a person: different, or
// acknowledged with its offer unanswered.
func matchOpen(m *ExpectedMatch) bool {
	return m.State == MatchDifferent || m.State == MatchOffer
}

// sortsFirst reports whether a step 3 item sorts at the top: overdue, or a match
// still open.
func sortsFirst(it PayItem) bool {
	return it.Overdue || it.Match != nil && matchOpen(it.Match)
}
