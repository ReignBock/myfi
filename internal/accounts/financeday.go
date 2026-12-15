package accounts

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/budget"
	"github.com/ReignBock/myfi/internal/financeday"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

// The kinds of PayItem.
const (
	PayDue      = "due"
	PayBill     = "bill"
	PayExpected = "expected"
)

// LabelSpending is the look-ahead label of the spending amount.
const LabelSpending = "Spending amount"

// lookAheadDays is how far the look-ahead runs, the finance day included
// (design section 5).
const lookAheadDays = 365

// billPaymentDays is how far apart a possible bill payment and its bill may
// be dated (plan decision B8).
const billPaymentDays = 7

// FinanceDay is the finance-day screen of one person (design section 6).
//
// On is the finance day. Period is the finance-day period that ended the day
// before On: step 2 reviews it. Next is the finance day after On: step 3
// lists what falls from On to the day before Next. Without finance days,
// FinanceDaysSet is false and nothing else is set. Panels are the person's
// budget panels in the order Panels gives them.
type FinanceDay struct {
	On             time.Time
	Period         budget.Period
	Next           time.Time
	FinanceDaysSet bool
	Panels         []PanelDay
}

// PanelDay is one budget panel worked through on a finance day.
//
// Confirm (step 1) lists the predictions waiting on the panel's accounts.
// Summary (step 2) counts the panel's posted transactions in the period by
// plan decision B8. SpendingAmount is the amount in effect for that period;
// Panel.SpendingAmount is today's. PossibleTransfers and
// PossibleBillPayments are what step 2 lists for the person to link; they
// still count in Summary until linked. ToPay (step 3) lists what falls due
// from On to the day before Next, overdue items first. LookAhead (step 4)
// has points only at the viewer's finance days in the 365 days from On;
// Lowest and LowestByAccount are the lowest points of every day.
//
// Every number opens to what is behind it (design section 5, ruling R7):
// SummaryItems holds what each Summary total counts, and LookAheadItems[k]
// the items that move the balance from point k-1 to point k of
// LookAhead.Points, with LookAheadItems[0] those applied on the first day.
// An item's AccountID names its line in LookAhead.ByAccount.
type PanelDay struct {
	Panel
	Confirm              []Prediction
	Summary              budget.Summary
	SummaryItems         SummaryItems
	SpendingAmount       *money.Cents
	PossibleTransfers    []TxPair
	PossibleBillPayments []BillCandidate
	ToPay                []PayItem
	LookAhead            budget.Result
	LookAheadItems       [][]budget.Item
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
	Bill  splits.Bill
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
	Bill        splits.Bill
}

// PayItem is one thing to pay before the next finance day. Kind says which
// of Due, Bill or Transaction is set.
//
//   - PayDue: a card, loan or promotion amount due. Amount is Due.Amount;
//     Covered, Overdue and Predicted are the Due's.
//   - PayBill: a split bill. Amount is what this panel pays: the whole bill
//     when its paying account is in the panel, else the viewer's share.
//     Share is the panel members' share. Covered means a transaction is
//     linked to the bill. Expected means it has no actual amount yet.
//   - PayExpected: an expected transaction. Amount is its size. Overdue
//     means its date has passed and it is neither matched nor handled.
//     Expected is always true.
//
// Amounts are positive. Name is the account name, the payee or the
// description.
type PayItem struct {
	Kind        string
	On          time.Time
	Name        string
	Amount      money.Cents
	Share       money.Cents
	Due         *Due
	Bill        *splits.Bill
	Transaction *Transaction
	Covered     bool
	Overdue     bool
	Predicted   bool
	Expected    bool
}

// FinanceDay builds the actor's finance day on the finance day on, or on
// the latest finance day before it; nil means the current finance day. A
// finance day after the current one is a ValidationError on "on" (ruling
// R8). The actor's own finance days decide, on shared panels too. Past
// finance days are worked out from today's data with the spending amounts in
// effect then.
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
		at = dateOf(*on)
	}
	start, _ := financeday.Current(at, days)
	if current, _ := financeday.Current(today, days); start.After(current) {
		return FinanceDay{}, &ValidationError{Field: "on", Message: "Choose a finance day on or before today."}
	}
	fd := FinanceDay{On: start, Next: financeday.Next(start, days), FinanceDaysSet: true}
	fd.Period, _ = budget.PeriodOf(start.AddDate(0, 0, -1), days)

	b := &dayBuilder{actor: actor, fd: fd, days: days, today: today, end: start.AddDate(0, 0, lookAheadDays-1), loc: s.loc}
	bills, err := s.splits.BillsFor(ctx, actor, fd.Period.Start.AddDate(0, 0, -billPaymentDays), b.end)
	if err != nil {
		return FinanceDay{}, err
	}
	err = s.snapshot(ctx, func(tx pgx.Tx) error {
		if err := b.load(ctx, tx, bills); err != nil {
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
	actor     money.PersonID
	fd        FinanceDay
	days      financeday.Days
	today     time.Time
	end       time.Time // the last day of the look-ahead
	loc       *time.Location
	panels    []Panel
	panelOf   map[int64]int // account ID to panel index
	mine      int           // the index of the actor's Mine panel, or -1
	txs       []dayTx
	expected  []Transaction
	bills     []placedBill
	details   map[int64]*Details
	editable  map[int64]bool
	dueByAcct map[int64][]Due
}

// dayTx is a posted transaction of a panel account with its links.
type dayTx struct {
	Transaction
	payment, billLinked, budgetBill, transferOut bool
	// pairAccount is the account of the transfer pair's other side, 0 when
	// there is none.
	pairAccount int64
}

func (t dayTx) unlinked() bool {
	return !t.payment && !t.billLinked && !t.budgetBill && t.pairAccount == 0 && !t.transferOut
}

// placedBill is a split bill with the panel it lands in for the viewer
// (plan decision B10).
type placedBill struct {
	splits.PersonBill
	linked bool
	// panel is the index of the panel the bill lands in, -1 for none.
	panel int
	// account is the bill's paying account when the panel holds it, else 0.
	account int64
	// pays is what the panel pays: the whole bill, or the viewer's share.
	pays money.Cents
	// share is the panel members' share, counted in Summary.Bills.
	share money.Cents
}

func (b *dayBuilder) inPeriod(d time.Time) bool {
	return !d.Before(b.fd.Period.Start) && !d.After(b.fd.Period.End)
}

func (b *dayBuilder) inComing(d time.Time) bool {
	return !d.Before(b.fd.On) && d.Before(b.fd.Next)
}

// load reads the panels, their transactions, expected transactions, details
// and amounts due, and places the bills.
func (b *dayBuilder) load(ctx context.Context, q querier, bills []splits.PersonBill) error {
	var err error
	if b.panels, err = panelsOf(ctx, q, b.actor, b.today); err != nil {
		return err
	}
	b.panelOf, b.mine = map[int64]int{}, -1
	b.details, b.editable, b.dueByAcct = map[int64]*Details{}, map[int64]bool{}, map[int64][]Due{}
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
			if b.details[a.ID], err = readDetails(ctx, q, a.ID); err != nil {
				return err
			}
			if b.dueByAcct[a.ID], err = dueItems(ctx, q, dueAccountOf(a, b.loc), b.days, b.today); err != nil {
				return err
			}
		}
	}
	if err := b.loadTransactions(ctx, q, ids); err != nil {
		return err
	}
	return b.placeBills(ctx, q, bills)
}

// loadTransactions reads the posted transactions of the accounts from three
// days before the period to three days after it, enough to pair transfers,
// and all their expected transactions.
func (b *dayBuilder) loadTransactions(ctx context.Context, q querier, ids []int64) error {
	rows, err := q.Query(ctx, `select t.id, t.account_id, t.posted_on, t.amount_cents, t.description, t.source, t.pending,
			t.repeat, t.repeat_anchor, t.budget_bill,
			exists (select 1 from payment_links l where l.transaction_id = t.id),
			exists (select 1 from bill_links l where l.transaction_id = t.id),
			exists (select 1 from transfer_pairs p where p.out_transaction_id = t.id),
			coalesce((select o.account_id from transfer_pairs p join transactions o
				on o.id = case when p.out_transaction_id = t.id then p.in_transaction_id else p.out_transaction_id end
				where p.out_transaction_id = t.id or p.in_transaction_id = t.id limit 1), 0)
		from transactions t
		where t.account_id = any($1) and t.source <> 'expected' and not t.pending and t.posted_on between $2 and $3
		order by t.posted_on, t.id`, ids, b.fd.Period.Start.AddDate(0, 0, -transferDays), b.fd.Period.End.AddDate(0, 0, transferDays))
	if err != nil {
		return fmt.Errorf("list transactions: %w", err)
	}
	b.txs, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (dayTx, error) {
		var t dayTx
		var amount int64
		err := r.Scan(&t.ID, &t.AccountID, &t.PostedOn, &amount, &t.Description, &t.Source, &t.Pending,
			&t.Repeat, &t.RepeatAnchor, &t.budgetBill, &t.payment, &t.billLinked, &t.transferOut, &t.pairAccount)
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
	return nil
}

// placeBills finds each bill's paying account and the panel it lands in for
// the viewer (plan decision B10, design section 4).
//
// The paying account is the account of the bill's first linked transaction,
// else the payer's pick for its recurring bill, else the payer's Mine
// default paying account. When the viewer sees that account, the bill lands
// in its panel: the panel pays the whole bill, and its members' shares are
// its bills. Otherwise it lands in the viewer's Mine panel: the whole bill
// when the viewer is the payer, else the viewer's share. A viewer without a
// Mine panel gets one with no accounts for this (addMine). Other people's
// shares then land in panels of theirs the viewer does not see.
func (b *dayBuilder) placeBills(ctx context.Context, q querier, bills []splits.PersonBill) error {
	var billIDs, recurringIDs, payers []int64
	for _, pb := range bills {
		if pb.ID != 0 {
			billIDs = append(billIDs, pb.ID)
		}
		if pb.RecurringBillID != nil {
			recurringIDs = append(recurringIDs, *pb.RecurringBillID)
		}
		payers = append(payers, int64(pb.Payer))
	}
	linked, linkAccount := map[int64]bool{}, map[int64]int64{}
	err := collect(ctx, q, `select l.bill_id, t.account_id from bill_links l left join transactions t on t.id = l.transaction_id
		where l.bill_id = any($1) order by l.id`, billIDs, func(r pgx.Rows) error {
		var bill int64
		var acct *int64
		if err := r.Scan(&bill, &acct); err != nil {
			return err
		}
		linked[bill] = true
		if _, ok := linkAccount[bill]; !ok && acct != nil {
			linkAccount[bill] = *acct
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("read bill links: %w", err)
	}
	type pickKey struct{ recurring, person int64 }
	picks := map[pickKey]int64{}
	err = collect(ctx, q, `select recurring_bill_id, person_id, account_id from recurring_paid_from where recurring_bill_id = any($1)`,
		recurringIDs, func(r pgx.Rows) error {
			var k pickKey
			var acct int64
			err := r.Scan(&k.recurring, &k.person, &acct)
			picks[k] = acct
			return err
		})
	if err != nil {
		return fmt.Errorf("read recurring paying accounts: %w", err)
	}
	defaults := map[money.PersonID]int64{}
	err = collect(ctx, q, `select members[1], default_account_id from budgets
		where cardinality(members) = 1 and members[1] = any($1) and default_account_id is not null`, payers, func(r pgx.Rows) error {
		var person, acct int64
		err := r.Scan(&person, &acct)
		defaults[money.PersonID(person)] = acct
		return err
	})
	if err != nil {
		return fmt.Errorf("read default paying accounts: %w", err)
	}

	// The paying account of each bill, 0 when there is none or the viewer
	// does not see it.
	paying := make([]int64, len(bills))
	needMine := false
	for k, pb := range bills {
		acct, ok := linkAccount[pb.ID]
		if !ok && pb.RecurringBillID != nil {
			acct, ok = picks[pickKey{*pb.RecurringBillID, int64(pb.Payer)}]
		}
		if !ok {
			acct, ok = defaults[pb.Payer]
		}
		if _, seen := b.panelOf[acct]; ok && seen {
			paying[k] = acct
		} else if pb.Payer == b.actor || slices.ContainsFunc(pb.Shares, func(s money.Share) bool { return s.Person == b.actor && s.Amount > 0 }) {
			needMine = true
		}
	}
	if needMine && b.mine < 0 {
		if err := b.addMine(ctx, q); err != nil {
			return err
		}
	}

	for k, pb := range bills {
		pl := placedBill{PersonBill: pb, linked: linked[pb.ID], panel: -1}
		var whole money.Cents
		shares := map[money.PersonID]money.Cents{}
		for _, s := range pb.Shares {
			whole += s.Amount
			shares[s.Person] = s.Amount
		}
		if acct := paying[k]; acct != 0 {
			i := b.panelOf[acct]
			pl.panel, pl.account, pl.pays = i, acct, whole
			for _, m := range b.panels[i].Members {
				pl.share += shares[m]
			}
		} else if b.mine >= 0 {
			pl.panel, pl.share, pl.pays = b.mine, shares[b.actor], shares[b.actor]
			if pb.Payer == b.actor {
				pl.pays = whole
			}
		}
		b.bills = append(b.bills, pl)
	}
	return nil
}

// addMine puts a Mine panel with no accounts first, for a viewer whose
// accounts are all shared, so their bills still land in a panel they see.
// It has the Mine panel's spending amount of today and no default paying
// account.
func (b *dayBuilder) addMine(ctx context.Context, q querier) error {
	var name string
	if err := q.QueryRow(ctx, `select display_name from people where id = $1`, int64(b.actor)).Scan(&name); err != nil {
		return fmt.Errorf("read the viewer's name: %w", err)
	}
	mine := Panel{Members: []money.PersonID{b.actor}, MemberNames: []string{name}, Accounts: []Account{}, CanEdit: true,
		PaySources: []PaySource{}}
	id, _, err := budgetOf(ctx, q, mine.Members)
	if err != nil {
		return err
	}
	if id != 0 {
		if mine.SpendingAmount, err = amountOn(ctx, q, id, b.today); err != nil {
			return err
		}
	}
	b.panels = append([]Panel{mine}, b.panels...)
	for acct, i := range b.panelOf {
		b.panelOf[acct] = i + 1
	}
	b.mine = 0
	return nil
}

// panelDay works through panel i.
func (b *dayBuilder) panelDay(ctx context.Context, q querier, i int) (PanelDay, error) {
	p := b.panels[i]
	pd := PanelDay{Panel: p, Confirm: []Prediction{}, PossibleTransfers: []TxPair{}, PossibleBillPayments: []BillCandidate{}, ToPay: []PayItem{}}
	in := func(acct int64) bool { j, ok := b.panelOf[acct]; return ok && j == i }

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
		if !in(t.AccountID) || !b.inPeriod(t.PostedOn) {
			continue
		}
		bt := budget.Tx{ID: t.ID, AccountID: t.AccountID, On: t.PostedOn, Amount: t.Amount,
			Payment: t.payment, BillLinked: t.billLinked, BudgetBill: t.budgetBill,
			TransferInPanel: t.pairAccount != 0 && in(t.pairAccount), TransferOut: t.transferOut}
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
			si.Bills = append(si.Bills, BillShare{Bill: pl.Bill, Share: pl.share})
		}
	}
	pd.Summary = budget.Summarize(period, shares)
	pd.SummaryItems = si
	pd.PossibleTransfers = b.possibleTransfers(in)
	pd.PossibleBillPayments = b.possibleBillPayments(in)
	pd.ToPay = b.toPay(p, i)
	pd.LookAhead, pd.LookAheadItems = b.lookAhead(p, i, amounts)
	return pd, nil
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
// period with the unlinked bills whose expected or actual amount is its
// size, dated at most billPaymentDays apart.
func (b *dayBuilder) possibleBillPayments(in func(int64) bool) []BillCandidate {
	out := []BillCandidate{}
	for _, t := range b.txs {
		if t.Amount >= 0 || !t.unlinked() || !in(t.AccountID) || !b.inPeriod(t.PostedOn) {
			continue
		}
		for _, pl := range b.bills {
			if pl.ID == 0 || pl.linked || daysBetween(t.PostedOn, pl.Date) > billPaymentDays {
				continue
			}
			if (pl.Actual != nil && *pl.Actual == -t.Amount) || (pl.Expected != nil && *pl.Expected == -t.Amount) {
				out = append(out, BillCandidate{Transaction: t.Transaction, Bill: pl.Bill})
			}
		}
	}
	return out
}

// toPay lists panel i's step 3: amounts due that belong to the finance day
// and older ones still overdue, the bills that land in the panel from On to
// the day before Next, and money-out expected transactions in that time plus
// those overdue. Handled amounts due are left out.
func (b *dayBuilder) toPay(p Panel, i int) []PayItem {
	out := []PayItem{}
	for _, a := range p.Accounts {
		for _, d := range b.dueByAcct[a.ID] {
			listed := d.FinanceDay.Equal(b.fd.On) || (d.Overdue && d.FinanceDay.Before(b.fd.On))
			if d.Handled || !listed {
				continue
			}
			out = append(out, PayItem{Kind: PayDue, On: d.DueOn, Name: d.AccountName, Amount: d.Amount, Due: &d,
				Covered: d.Covered, Overdue: d.Overdue, Predicted: d.Predicted})
		}
	}
	for _, pl := range b.bills {
		if pl.panel != i || pl.pays <= 0 || !b.inComing(pl.Date) {
			continue
		}
		bill := pl.Bill
		out = append(out, PayItem{Kind: PayBill, On: pl.Date, Name: pl.Payee, Amount: pl.pays, Share: pl.share, Bill: &bill,
			Covered: pl.linked, Overdue: pl.Overdue, Expected: pl.Actual == nil})
	}
	for _, e := range b.expected {
		if e.Amount >= 0 || b.panelOf[e.AccountID] != i {
			continue
		}
		for _, d := range expectedDates(e, b.today, b.fd.Next.AddDate(0, 0, -1)) {
			overdue := d.Equal(e.PostedOn) && d.Before(b.today)
			if overdue || b.inComing(d) {
				out = append(out, PayItem{Kind: PayExpected, On: d, Name: e.Description, Amount: -e.Amount,
					Transaction: &e, Overdue: overdue, Expected: true})
			}
		}
	}
	slices.SortStableFunc(out, func(a, b PayItem) int {
		if a.Overdue != b.Overdue {
			if a.Overdue {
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

// lookAhead runs panel i's look-ahead (plan decisions B9 and B10) from the
// cash today, and keeps the points on the viewer's finance days.
//
// Items that already happened are in today's cash, so pay and split bills
// count only after today, and a bill only while no transaction is linked to
// it. Amounts due count what is still unpaid; loan and promotion payments go
// on at each later due date from their details, never more than is owed
// when the balance is known. Expected transactions count on the dates
// expectedDates gives, so an overdue one comes off once, on the first day.
// The spending
// amount in effect comes off on the first day of each period. An item
// without its own cash account uses the card's paid-from account, else the
// panel's default paying account, else its first checking or savings
// account.
func (b *dayBuilder) lookAhead(p Panel, i int, amounts []dated) (budget.Result, [][]budget.Item) {
	start := map[int64]money.Cents{}
	for _, a := range p.Accounts {
		if a.Kind == KindChecking || a.Kind == KindSavings {
			start[a.ID] = a.Balance
		}
	}
	paidFrom := func(acct int64) int64 {
		if _, cash := start[acct]; cash {
			return acct
		}
		if det := b.details[acct]; det != nil && det.PaidFromAccountID != nil {
			if _, cash := start[*det.PaidFromAccountID]; cash {
				return *det.PaidFromAccountID
			}
		}
		if p.DefaultAccountID != nil {
			return *p.DefaultAccountID
		}
		for _, a := range p.Accounts {
			if _, cash := start[a.ID]; cash {
				return a.ID
			}
		}
		return 0
	}

	var items []budget.Item
	for _, ps := range p.PaySources {
		for _, d := range ps.PayDates().Dates(b.today.AddDate(0, 0, 1), b.end) {
			items = append(items, budget.Item{AccountID: ps.AccountID, On: d, Amount: ps.Amount, Label: ps.Name, Expected: true})
		}
	}
	for _, e := range b.expected {
		if b.panelOf[e.AccountID] != i {
			continue
		}
		for _, d := range expectedDates(e, b.today, b.end) {
			items = append(items, budget.Item{AccountID: paidFrom(e.AccountID), On: d, Amount: e.Amount, Label: e.Description, Expected: true})
		}
	}
	for _, a := range p.Accounts {
		dues := b.dueByAcct[a.ID]
		if !paymentKind(a.Kind) {
			continue
		}
		acct := paidFrom(a.ID)
		owed, capped := owedOf(a.Balance), !a.BalanceOn.IsZero()
		last := b.today
		for _, d := range dues {
			last = d.DueOn
			if d.Covered || d.Handled {
				continue
			}
			left := d.Amount - d.Paid
			owed -= left
			items = append(items, budget.Item{AccountID: acct, On: d.DueOn, Amount: -left, Label: d.AccountName})
		}
		det := b.details[a.ID]
		if a.Kind == KindCard || det == nil || det.PaymentCents == nil {
			continue
		}
		for _, due := range dueDatesIn(det.DueDay, last, b.end) {
			pay := *det.PaymentCents
			if capped {
				pay = min(pay, max(owed, 0))
				owed -= pay
			}
			if pay <= 0 {
				break
			}
			items = append(items, budget.Item{AccountID: acct, On: due, Amount: -pay, Label: a.ShownName(), Expected: true})
		}
	}
	for _, pl := range b.bills {
		if pl.panel != i || pl.linked || !pl.Date.After(b.today) || pl.pays <= 0 {
			continue
		}
		acct := pl.account
		if acct == 0 {
			acct = paidFrom(0)
		}
		items = append(items, budget.Item{AccountID: acct, On: pl.Date, Amount: -pl.pays, Label: pl.Payee, Expected: true})
	}
	var fdays []time.Time
	for d := b.fd.On; !d.After(b.end); d = financeday.Next(d, b.days) {
		fdays = append(fdays, d)
		if a := amountAt(amounts, d); a != nil && *a > 0 {
			items = append(items, budget.Item{AccountID: paidFrom(0), On: d, Amount: -*a, Label: LabelSpending, Expected: true})
		}
	}

	res := budget.LookAhead(start, items, b.fd.On, lookAheadDays)
	res.Points = atDays(res.Points, fdays)
	for id, pts := range res.ByAccount {
		res.ByAccount[id] = atDays(pts, fdays)
	}
	return res, itemsAtDays(items, fdays, b.end)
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
// to (ruling R9): its own date once, overdue or not, then for a repeating
// one each repeat after today and after its own date, counted from its
// anchor. Repeats from its own date through today are not counted: the row
// stands for the one it is waiting to match.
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

// dated is a spending amount from a day on.
type dated struct {
	from   time.Time
	amount money.Cents
}

// spendingAmounts returns a panel's spending amounts, oldest first. A panel
// without a budgets row has none.
func spendingAmounts(ctx context.Context, q querier, members []money.PersonID) ([]dated, error) {
	id, _, err := budgetOf(ctx, q, members)
	if err != nil || id == 0 {
		return nil, err
	}
	var out []dated
	err = collect(ctx, q, `select from_on, amount_cents from budget_amounts where budget_id = $1 order by from_on`, id, func(r pgx.Rows) error {
		var d dated
		var amount int64
		err := r.Scan(&d.from, &amount)
		d.amount = money.Cents(amount)
		out = append(out, d)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("read spending amounts: %w", err)
	}
	return out, nil
}

// amountAt returns the spending amount in effect on day: the one with the
// latest start on or before it (plan decision B3). It is nil when none is.
func amountAt(amounts []dated, day time.Time) *money.Cents {
	var out *money.Cents
	for _, a := range amounts {
		if a.from.After(day) {
			break
		}
		v := a.amount
		out = &v
	}
	return out
}
