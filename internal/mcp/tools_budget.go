package mcp

import (
	"context"
	"slices"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/budget"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

// The finance day and budget panels. Amounts are dollar strings: money in and
// out of the look-ahead and transactions keep the bank's sign, and totals,
// amounts to pay and pay are positive. Every value that has not happened yet
// carries expected: true, and every one worked out from a predicted balance
// predicted: true.

// panelAccountOut is an account in a panel, shortened.
type panelAccountOut struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	OwnerName string `json:"owner_name"`
	Balance   string `json:"balance" jsonschema:"dollars; negative is owed"`
	Predicted bool   `json:"predicted" jsonschema:"true when the balance is a prediction"`
}

// confirmOut is a predicted balance waiting to be confirmed.
type confirmOut struct {
	AccountID   int64  `json:"account_id"`
	PromotionID *int64 `json:"promotion_id,omitempty"`
	OnDay       string `json:"on_day" jsonschema:"YYYY-MM-DD"`
	Balance     string `json:"balance" jsonschema:"predicted balance in dollars, negative when owed"`
	Predicted   bool   `json:"predicted" jsonschema:"always true"`
}

// budgetTxOut is a transaction, shortened. get_account and
// list_transactions show the rest.
type budgetTxOut struct {
	ID          int64  `json:"id"`
	AccountID   int64  `json:"account_id"`
	PostedOn    string `json:"posted_on" jsonschema:"YYYY-MM-DD"`
	Amount      string `json:"amount" jsonschema:"dollars with the bank's sign: negative is money out"`
	Description string `json:"description"`
}

func toBudgetTxOut(t accounts.Transaction) budgetTxOut {
	return budgetTxOut{ID: t.ID, AccountID: t.AccountID, PostedOn: t.PostedOn.Format(dateOnly),
		Amount: money.FormatDollars(t.Amount), Description: t.Description}
}

func toBudgetTxOuts(ts []accounts.Transaction) []budgetTxOut {
	out := make([]budgetTxOut, 0, len(ts))
	for _, t := range ts {
		out = append(out, toBudgetTxOut(t))
	}
	return out
}

// budgetBillOut is a split bill as the budget sees it.
type budgetBillOut struct {
	EntryID     int64  `json:"entry_id,omitempty" jsonschema:"the payment in its group's month, which get_month takes; missing for a due date that is not in a month yet"`
	BillID      *int64 `json:"bill_id,omitempty" jsonschema:"the bill it is a due date of; missing for a transaction split alone and for a bill you cannot see"`
	ScheduledOn string `json:"scheduled_on,omitempty" jsonschema:"with bill_id: the due date's date on the bill's schedule, YYYY-MM-DD"`
	GroupID     int64  `json:"group_id"`
	BillType    string `json:"bill_type"`
	Payee       string `json:"payee"`
	PayerID     int64  `json:"payer_id"`
	Date        string `json:"date" jsonschema:"YYYY-MM-DD"`
	Amount      string `json:"amount" jsonschema:"the actual dollars, else the expected dollars"`
	Expected    bool   `json:"expected" jsonschema:"true when the bill has no actual amount yet"`
}

func toBudgetBillOut(b splits.Entry) budgetBillOut {
	out := budgetBillOut{EntryID: b.ID, BillID: b.BillID, ScheduledOn: dateOf(b.ScheduledOn), GroupID: b.GroupID, BillType: b.BillTypeName,
		Payee: b.Payee, PayerID: int64(b.Payer), Date: b.Date.Format(dateOnly), Expected: b.Actual == nil}
	switch {
	case b.Actual != nil:
		out.Amount = money.FormatDollars(*b.Actual)
	case b.Expected != nil:
		out.Amount = money.FormatDollars(*b.Expected)
	}
	return out
}

type billShareOut struct {
	Bill  budgetBillOut `json:"bill"`
	Share string        `json:"share" jsonschema:"the panel members' share in dollars"`
}

type summaryOut struct {
	In                   string         `json:"in" jsonschema:"dollars in, positive"`
	Out                  string         `json:"out" jsonschema:"dollars out, positive"`
	Spending             string         `json:"spending" jsonschema:"dollars of spending, positive: money out that is not a payment, bill or transfer"`
	Bills                string         `json:"bills" jsonschema:"dollars of bills, positive: split bill shares and payments of other bills"`
	InTransactions       []budgetTxOut  `json:"in_transactions"`
	OutTransactions      []budgetTxOut  `json:"out_transactions"`
	SpendingTransactions []budgetTxOut  `json:"spending_transactions"`
	BillShares           []billShareOut `json:"bill_shares"`
	BillTransactions     []budgetTxOut  `json:"bill_transactions" jsonschema:"payments of bills that no group splits, counted in bills"`
}

type transferPairOut struct {
	Out budgetTxOut `json:"out"`
	In  budgetTxOut `json:"in"`
}

type billPaymentOut struct {
	Transaction budgetTxOut   `json:"transaction"`
	Bill        budgetBillOut `json:"bill"`
}

// payItemOut is one thing to pay before the next finance day.
type payItemOut struct {
	Kind          string         `json:"kind" jsonschema:"due (a card, loan or promotion), bill (any other bill; one that a group splits has bill), expected (an expected transaction), or matched (a real transaction matched to one; on is the expected date, amount the actual)"`
	On            string         `json:"on" jsonschema:"YYYY-MM-DD"`
	Name          string         `json:"name"`
	Amount        string         `json:"amount" jsonschema:"dollars this panel pays, positive; 0.00 when amount_unknown"`
	AmountUnknown bool           `json:"amount_unknown,omitempty" jsonschema:"the upcoming finance day: a card's amount comes from its balance that day, so it is not known yet"`
	Share         string         `json:"share,omitempty" jsonschema:"bill: the panel members' share in dollars"`
	AccountID     int64          `json:"account_id,omitempty" jsonschema:"due: the card, loan or promotion; bill: the account chosen to pay it from, when no group splits it"`
	TransactionID int64          `json:"transaction_id,omitempty" jsonschema:"expected: the expected transaction; matched: the real transaction; bill: the newest payment of one that no group splits"`
	BillID        *int64         `json:"bill_id,omitempty" jsonschema:"bill: the bill this is a due date of; missing for a transaction split alone, for a Split bill of a group you are not in, and for a bill you cannot see"`
	ScheduledOn   string         `json:"scheduled_on,omitempty" jsonschema:"with bill_id: the due date's day on the bill's schedule, YYYY-MM-DD, which names it for link_transaction; on is the day it is due"`
	Match         *matchOut      `json:"match,omitempty" jsonschema:"matched, and bill with a payment when no group splits it: how the payment compares with what was expected; one still different or waiting on change or keep stays listed on later finance days"`
	Bill          *budgetBillOut `json:"bill,omitempty"`
	Covered       bool           `json:"covered"`
	Overdue       bool           `json:"overdue"`
	OverdueSince  string         `json:"overdue_since,omitempty" jsonschema:"due: the oldest due date this item holds, YYYY-MM-DD: the open past ones of a card whose full balance goes out are one item, the newest, with what is left of them all"`
	Predicted     bool           `json:"predicted"`
	Expected      bool           `json:"expected"`
	RefKind       string         `json:"ref_kind,omitempty" jsonschema:"the kind of the matching look-ahead change; none for an item with a match"`
	RefID         int64          `json:"ref_id,omitempty" jsonschema:"the ref_id of the matching look-ahead change; a bill's has the same bill_id or entry_id instead"`
}

func toPayItemOut(it accounts.PayItem) payItemOut {
	out := payItemOut{Kind: it.Kind, On: it.On.Format(dateOnly), Name: it.Name, Amount: money.FormatDollars(it.Amount),
		AmountUnknown: it.AmountUnknown, Covered: it.Covered, Overdue: it.Overdue, Predicted: it.Predicted, Expected: it.Expected, RefKind: it.RefKind,
		BillID: it.BillID, ScheduledOn: dateOf(it.ScheduledOn), AccountID: it.AccountID, Match: toMatchOut(it.Match)}
	if !ofBill(it.RefKind) {
		out.RefID = it.RefID
	}
	if it.Due != nil {
		out.AccountID, out.OverdueSince = it.Due.AccountID, dateOf(it.Due.OverdueSince)
	}
	if it.Transaction != nil {
		out.TransactionID = it.Transaction.ID
	}
	if it.Bill != nil {
		b := toBudgetBillOut(*it.Bill)
		out.Bill, out.Share = &b, money.FormatDollars(it.Share)
	}
	return out
}

// changeOut is the look-ahead items of one kind for one thing between two
// points, added up.
type changeOut struct {
	Kind      string   `json:"kind" jsonschema:"pay, spending, expected, due, bill (a whole bill), share (a share of a split one), or deposit (your savings deposit, out of one account or into the other)"`
	Label     string   `json:"label"`
	AccountID int64    `json:"account_id" jsonschema:"the account line it moves; 0 when the panel has no checking or savings account"`
	RefID     int64    `json:"ref_id,omitempty" jsonschema:"the pay source, expected transaction, account due, or savings account of a deposit"`
	GroupID   int64    `json:"group_id,omitempty" jsonschema:"bill and share: the group that splits it, with entry_id"`
	EntryID   int64    `json:"entry_id,omitempty" jsonschema:"bill and share: the payment in the group's month, which get_month takes"`
	BillID    int64    `json:"bill_id,omitempty" jsonschema:"the bill it is a due date of; missing for a transaction split alone, for a Split bill of a group you are not in, and for a bill you cannot see"`
	Dates     []string `json:"dates" jsonschema:"each date it falls on, YYYY-MM-DD"`
	Amount    string   `json:"amount" jsonschema:"total dollars with the bank's sign: negative is money out"`
	Expected  bool     `json:"expected"`
	Predicted bool     `json:"predicted"`
}

// pointOut is the panel's combined balance on one day of the look-ahead.
type pointOut struct {
	On        string      `json:"on" jsonschema:"YYYY-MM-DD"`
	Balance   string      `json:"balance" jsonschema:"expected dollars in checking and savings that day"`
	Cause     string      `json:"cause,omitempty" jsonschema:"the largest amount taken off that day"`
	Expected  bool        `json:"expected"`
	Predicted bool        `json:"predicted"`
	Changes   []changeOut `json:"changes,omitzero" jsonschema:"what moves the balance since the point before, added up per thing"`
}

func toPointOut(p budget.Point) pointOut {
	return pointOut{On: p.On.Format(dateOnly), Balance: money.FormatDollars(p.Balance), Cause: p.Cause,
		Expected: p.Expected, Predicted: p.Predicted}
}

// ofBill reports whether the RefID of look-ahead changes of a kind is a split entry.
func ofBill(kind string) bool { return kind == budget.ItemBill || kind == budget.ItemShare }

// changesOf adds up items per thing, in the order each first appears.
func changesOf(items []budget.Item) []changeOut {
	type key struct {
		kind, label        string
		account, ref, bill int64
	}
	out := make([]changeOut, 0, len(items))
	sums := make([]money.Cents, 0, len(items))
	at := map[key]int{}
	for _, it := range items {
		k := key{it.Kind, it.Label, it.AccountID, it.RefID, it.BillID}
		i, ok := at[k]
		if !ok {
			i = len(out)
			at[k] = i
			c := changeOut{Kind: it.Kind, Label: it.Label, AccountID: it.AccountID, BillID: it.BillID, Dates: []string{}}
			if ofBill(it.Kind) {
				c.GroupID, c.EntryID = it.GroupID, it.RefID
			} else {
				c.RefID = it.RefID
			}
			out = append(out, c)
			sums = append(sums, 0)
		}
		c := &out[i]
		if d := it.On.Format(dateOnly); !slices.Contains(c.Dates, d) {
			c.Dates = append(c.Dates, d)
		}
		sums[i] += it.Amount
		c.Expected = c.Expected || it.Expected
		c.Predicted = c.Predicted || it.Predicted
	}
	for i := range out {
		out[i].Amount = money.FormatDollars(sums[i])
	}
	return out
}

type accountLowestOut struct {
	AccountID int64    `json:"account_id" jsonschema:"0 is the line of items with no checking or savings account"`
	Lowest    pointOut `json:"lowest"`
}

type lookAheadOut struct {
	Points   []pointOut         `json:"points" jsonschema:"today, then each of your finance days for a year"`
	Lowest   pointOut           `json:"lowest" jsonschema:"the lowest balance of any day in the year"`
	After    afterOut           `json:"after_this_finance_day" jsonschema:"dollars in checking and savings after everything in to_pay, and money out typed for a day before the next finance day, goes out; later income is not in it"`
	Accounts []accountLowestOut `json:"accounts" jsonschema:"the lowest balance of each account line"`
}

type afterOut struct {
	Balance   string `json:"balance"`
	Expected  bool   `json:"expected"`
	Predicted bool   `json:"predicted"`
}

func toLookAheadOut(p accounts.PanelDay) *lookAheadOut {
	la := p.LookAhead
	out := &lookAheadOut{Points: make([]pointOut, 0, len(la.Points)), Lowest: toPointOut(la.Lowest),
		After:    afterOut{Balance: money.FormatDollars(p.After.Balance), Expected: p.After.Expected, Predicted: p.After.Predicted},
		Accounts: make([]accountLowestOut, 0, len(la.LowestByAccount))}
	for k, pt := range la.Points {
		x := toPointOut(pt)
		if k < len(p.LookAheadItems) {
			x.Changes = changesOf(p.LookAheadItems[k])
		}
		out.Points = append(out.Points, x)
	}
	// The panel's accounts first, in its order, then any other line.
	var ids []int64
	for _, a := range p.Accounts {
		if _, ok := la.LowestByAccount[a.ID]; ok {
			ids = append(ids, a.ID)
		}
	}
	var rest []int64
	for id := range la.LowestByAccount {
		if !slices.Contains(ids, id) {
			rest = append(rest, id)
		}
	}
	slices.Sort(rest)
	for _, id := range append(ids, rest...) {
		out.Accounts = append(out.Accounts, accountLowestOut{AccountID: id, Lowest: toPointOut(la.LowestByAccount[id])})
	}
	return out
}

// latePayOut is a pay date that passed with no deposit matched to it.
type latePayOut struct {
	PaySourceID int64         `json:"pay_source_id"`
	Name        string        `json:"name"`
	On          string        `json:"on" jsonschema:"the pay date, YYYY-MM-DD"`
	Amount      string        `json:"amount" jsonschema:"the scheduled dollars"`
	Expected    bool          `json:"expected" jsonschema:"true while it still counts as expected, at most 7 days late"`
	Deposits    []budgetTxOut `json:"deposits" jsonschema:"unlinked deposits it may be, the nearest amount first"`
}

// upcomingOut is what a panel expects on the upcoming finance day.
type upcomingOut struct {
	Balance      pointOut    `json:"balance" jsonschema:"the expected balance that day, with everything due before it taken off"`
	ToPay        string      `json:"to_pay" jsonschema:"dollars left to pay of the to_pay items with known amounts, and of deposits, positive"`
	UnknownCount int         `json:"unknown_count" jsonschema:"to_pay items with no amount yet, not in to_pay"`
	Pay          string      `json:"pay" jsonschema:"dollars of pay still expected dated after the current finance day, up to and including this one; pay that arrived is in summary.in instead"`
	PayItems     []changeOut `json:"pay_items" jsonschema:"the pay dates behind pay"`
	Expected     bool        `json:"expected"`
	Predicted    bool        `json:"predicted"`
}

type panelOut struct {
	Members              []personOut       `json:"members" jsonschema:"the people who see the panel; save_budget names a panel by their IDs"`
	Mine                 bool              `json:"mine" jsonschema:"true for your own panel"`
	CanEdit              bool              `json:"can_edit" jsonschema:"true when you may change the panel's settings"`
	Accounts             []panelAccountOut `json:"accounts"`
	SpendingAmount       string            `json:"spending_amount,omitempty" jsonschema:"the Spending Budget: dollars planned for spending each period, from now on; missing when never set"`
	PeriodSpendingAmount string            `json:"period_spending_amount,omitempty" jsonschema:"the Spending Budget in effect for the period reviewed"`
	DefaultAccountID     *int64            `json:"default_account_id,omitempty" jsonschema:"the checking or savings account bills come from by default"`
	LatePay              []latePayOut      `json:"late_pay" jsonschema:"on the current finance day: pay whose date passed with no deposit matched; answer with save_budget action answer_pay"`
	Confirm              []confirmOut      `json:"confirm" jsonschema:"step 1: predicted balances to confirm"`
	Summary              summaryOut        `json:"summary" jsonschema:"step 2: the period reviewed"`
	PossibleTransfers    []transferPairOut `json:"possible_transfers" jsonschema:"step 2: money out and in that may be one transfer; link with link_transaction"`
	PossibleBillPayments []billPaymentOut  `json:"possible_bill_payments" jsonschema:"step 2: money out that may pay a split bill; link with link_transaction"`
	ToPay                []payItemOut      `json:"to_pay" jsonschema:"step 3: what falls due from this finance day to the next, overdue first"`
	Deposits             []depositStepOut  `json:"deposits" jsonschema:"step 3: your own savings deposits from the panel's accounts; empty on a past finance day, and each still whole on the upcoming one"`
	LookAhead            *lookAheadOut     `json:"look_ahead,omitempty" jsonschema:"step 4, on the current finance day only"`
	Upcoming             *upcomingOut      `json:"upcoming,omitempty" jsonschema:"on the upcoming finance day only: its expected balance and total to pay"`
}

func toPanelOut(me money.PersonID, p accounts.PanelDay, lookAhead bool) panelOut {
	out := panelOut{Members: make([]personOut, 0, len(p.Members)), Mine: len(p.Members) == 1 && p.Members[0] == me,
		CanEdit: p.CanEdit, Accounts: make([]panelAccountOut, 0, len(p.Accounts)),
		SpendingAmount: dollarsOf(p.Panel.SpendingAmount), PeriodSpendingAmount: dollarsOf(p.SpendingAmount),
		DefaultAccountID:     p.DefaultAccountID,
		Confirm:              make([]confirmOut, 0, len(p.Confirm)),
		PossibleTransfers:    make([]transferPairOut, 0, len(p.PossibleTransfers)),
		PossibleBillPayments: make([]billPaymentOut, 0, len(p.PossibleBillPayments)),
		ToPay:                make([]payItemOut, 0, len(p.ToPay)),
		Deposits:             toDepositStepsOut(p.Deposits)}
	for i, m := range p.Members {
		out.Members = append(out.Members, personOut{ID: int64(m), Name: p.MemberNames[i]})
	}
	for _, a := range p.Accounts {
		out.Accounts = append(out.Accounts, panelAccountOut{ID: a.ID, Name: a.ShownName(), Kind: a.Kind,
			OwnerName: a.OwnerName, Balance: money.FormatDollars(a.Balance), Predicted: a.Predicted})
	}
	out.LatePay = make([]latePayOut, 0, len(p.LatePay))
	for _, l := range p.LatePay {
		out.LatePay = append(out.LatePay, latePayOut{PaySourceID: l.Source.ID, Name: l.Source.Name, On: l.On.Format(dateOnly),
			Amount: money.FormatDollars(l.Source.Amount), Expected: l.Expected, Deposits: toBudgetTxOuts(l.Deposits)})
	}
	for _, c := range p.Confirm {
		out.Confirm = append(out.Confirm, confirmOut{AccountID: c.AccountID, PromotionID: c.PromotionID,
			OnDay: c.OnDay.Format(dateOnly), Balance: money.FormatDollars(c.Balance), Predicted: true})
	}
	si := p.SummaryItems
	out.Summary = summaryOut{In: money.FormatDollars(p.Summary.In), Out: money.FormatDollars(p.Summary.Out),
		Spending: money.FormatDollars(p.Summary.Spending), Bills: money.FormatDollars(p.Summary.Bills),
		InTransactions: toBudgetTxOuts(si.In), OutTransactions: toBudgetTxOuts(si.Out),
		SpendingTransactions: toBudgetTxOuts(si.Spending), BillShares: make([]billShareOut, 0, len(si.Bills)),
		BillTransactions: toBudgetTxOuts(si.BillTransactions)}
	for _, b := range si.Bills {
		out.Summary.BillShares = append(out.Summary.BillShares, billShareOut{Bill: toBudgetBillOut(b.Bill),
			Share: money.FormatDollars(b.Share)})
	}
	for _, t := range p.PossibleTransfers {
		out.PossibleTransfers = append(out.PossibleTransfers, transferPairOut{Out: toBudgetTxOut(t.Out), In: toBudgetTxOut(t.In)})
	}
	for _, c := range p.PossibleBillPayments {
		out.PossibleBillPayments = append(out.PossibleBillPayments, billPaymentOut{Transaction: toBudgetTxOut(c.Transaction),
			Bill: toBudgetBillOut(c.Bill)})
	}
	for _, it := range p.ToPay {
		out.ToPay = append(out.ToPay, toPayItemOut(it))
	}
	if lookAhead {
		out.LookAhead = toLookAheadOut(p)
	}
	if u := p.Upcoming; u != nil {
		out.Upcoming = &upcomingOut{Balance: toPointOut(u.Balance), ToPay: money.FormatDollars(u.ToPay), UnknownCount: u.Unknown,
			Pay: money.FormatDollars(u.PayTotal), PayItems: changesOf(u.Pay), Expected: u.Expected, Predicted: u.Predicted}
	}
	return out
}

type getFinanceDayIn struct {
	On             string  `json:"on,omitempty" jsonschema:"YYYY-MM-DD: show the finance day on or before it, up to the upcoming one, which is next_on of the current one; leave out for the current one"`
	HistoryMembers []int64 `json:"history_members,omitempty" jsonschema:"instead: a panel's member IDs, from panels[].members, to list its recorded changes"`
	Before         *int64  `json:"before,omitempty" jsonschema:"history: only entries with a smaller ID; pass next_before for the next page"`
	Limit          *int    `json:"limit,omitempty" jsonschema:"history: entries per page, 1 to 100, default 50"`
}

type getFinanceDayOut struct {
	FinanceDaysSet *bool             `json:"finance_days_set,omitempty" jsonschema:"false when you have no finance days yet; set them with set_finance_days. Left out with history_members"`
	On             string            `json:"on,omitempty" jsonschema:"the finance day shown, YYYY-MM-DD"`
	PeriodStartOn  string            `json:"period_start_on,omitempty" jsonschema:"the first day of the period reviewed"`
	PeriodEndOn    string            `json:"period_end_on,omitempty" jsonschema:"the last day of the period reviewed, the day before on"`
	NextOn         string            `json:"next_on,omitempty" jsonschema:"the next finance day"`
	LookAheadShown bool              `json:"look_ahead_shown" jsonschema:"true on the current finance day only"`
	Upcoming       bool              `json:"upcoming,omitempty" jsonschema:"true on the finance day after the current one"`
	Panels         []panelOut        `json:"panels" jsonschema:"your own panel first, then shared panels"`
	History        []historyEntryOut `json:"history,omitzero" jsonschema:"with history_members: the panel's changes, newest first"`
	NextBefore     *int64            `json:"next_before,omitempty" jsonschema:"history: pass as before for the next page; missing on the last page"`
}

var getFinanceDayTool = Tool{
	Name:     "get_finance_day",
	Ops:      []string{"getFinanceDay", "listBudgetHistory"},
	Register: registerGetFinanceDay,
}

func registerGetFinanceDay(s *sdk.Server, e env, t Tool) {
	readTool(s, e, t, &sdk.Tool{
		Title: "Finance day",
		Description: "Shows your finance day as budget panels: your own accounts, and each set of accounts shared " +
			"among the same people. Each panel has step 1, predicted balances to confirm; step 2, money in, out, " +
			"spending and bills in the period since the finance day before, with the transactions behind each " +
			"total; step 3, what to pay before the next finance day, with charges that pay a bill or match an expected transaction, " +
			"and the savings deposits for you to move, because myFi never moves money; " +
			"and step 4, on the current finance day only, " +
			"the look-ahead: the panel's expected cash today and on each finance day for a year, what changes it " +
			"between them, and its lowest point with the cause. Give on (YYYY-MM-DD) for a past finance day or the upcoming one, which reviews the current period so far. " +
			"Give history_members (a panel's member IDs) instead to list the panel's recorded changes; get_income has those to pay. " +
			"Amounts are dollar strings. Balances and changes keep the bank's sign: negative is money out. " +
			"Totals and amounts to pay are positive. A value marked expected has not happened yet, and one marked " +
			"predicted is myFi's estimate.",
	}, e.getFinanceDay)
}

func (e env) getFinanceDay(ctx context.Context, in getFinanceDayIn) (getFinanceDayOut, error) {
	me := e.p.PersonID
	if in.HistoryMembers != nil {
		return e.budgetHistory(ctx, in)
	}
	var on *time.Time
	if in.On != "" {
		d, err := time.Parse(dateOnly, in.On)
		if err != nil {
			return getFinanceDayOut{}, toolMessage("on: Enter a date as YYYY-MM-DD.")
		}
		on = &d
	}
	fd, err := e.d.Accounts.FinanceDay(ctx, me, on)
	if err != nil {
		return getFinanceDayOut{}, err
	}
	out := getFinanceDayOut{FinanceDaysSet: &fd.FinanceDaysSet, LookAheadShown: fd.LookAheadShown, Upcoming: fd.Upcoming,
		Panels: make([]panelOut, 0, len(fd.Panels))}
	if fd.FinanceDaysSet {
		out.On, out.NextOn = fd.On.Format(dateOnly), fd.Next.Format(dateOnly)
		out.PeriodStartOn, out.PeriodEndOn = fd.Period.Start.Format(dateOnly), fd.Period.End.Format(dateOnly)
	}
	for _, p := range fd.Panels {
		out.Panels = append(out.Panels, toPanelOut(me, p, fd.LookAheadShown))
	}
	return out, nil
}

func (e env) budgetHistory(ctx context.Context, in getFinanceDayIn) (getFinanceDayOut, error) {
	var before int64
	if in.Before != nil {
		before = *in.Before
	}
	limit := historyLimit
	if in.Limit != nil {
		limit = *in.Limit
	}
	hs, err := e.d.Accounts.BudgetHistory(ctx, e.p.PersonID, personIDs(in.HistoryMembers), before, limit)
	if err != nil {
		return getFinanceDayOut{}, fieldAs(err, func(f string) string {
			if f == "members" {
				return "history_members"
			}
			return f
		})
	}
	out := getFinanceDayOut{Panels: []panelOut{}}
	if out.History, err = accountEntries(hs); err != nil {
		return getFinanceDayOut{}, err
	}
	if len(hs) == limit {
		last := hs[len(hs)-1].ID
		out.NextBefore = &last
	}
	return out, nil
}

func personIDs(ids []int64) []money.PersonID {
	out := make([]money.PersonID, 0, len(ids))
	for _, id := range ids {
		out = append(out, money.PersonID(id))
	}
	return out
}

type saveBudgetIn struct {
	Action           string  `json:"action" jsonschema:"set, add_pay, update_pay, remove_pay, or answer_pay"`
	Members          []int64 `json:"members,omitempty" jsonschema:"set: the panel's member IDs, from get_finance_day panels[].members"`
	SpendingAmount   string  `json:"spending_amount,omitempty" jsonschema:"set: the Spending Budget: dollars planned for spending each period, such as 1200.00; leave out to keep it"`
	DefaultAccountID *int64  `json:"default_account_id,omitempty" jsonschema:"set: the panel's checking or savings account bills come from by default; 0 for none; leave out to keep it"`
	AccountID        *int64  `json:"account_id,omitempty" jsonschema:"add_pay: the checking or savings account pay arrives in"`
	PaySourceID      int64   `json:"pay_source_id,omitempty" jsonschema:"update_pay, remove_pay and answer_pay: the pay source, from get_income or late_pay in get_finance_day"`
	PayOn            string  `json:"pay_on,omitempty" jsonschema:"answer_pay: the pay date, YYYY-MM-DD, from late_pay"`
	TransactionID    *int64  `json:"transaction_id,omitempty" jsonschema:"answer_pay: the deposit the pay arrived as; leave out when it is not coming"`
	Name             string  `json:"name,omitempty" jsonschema:"add_pay and update_pay: what the pay is, such as Salary"`
	Amount           string  `json:"amount,omitempty" jsonschema:"add_pay and update_pay: dollars each time, positive, such as 2500.00"`
	Schedule         string  `json:"schedule,omitempty" jsonschema:"add_pay and update_pay: weekly, biweekly, semimonthly (two days a month), or monthly"`
	Day1             *int    `json:"day1,omitempty" jsonschema:"add_pay and update_pay: monthly and semimonthly: the day of the month, 1 to 31"`
	Day2             *int    `json:"day2,omitempty" jsonschema:"add_pay and update_pay: semimonthly: the second day of the month, 1 to 31"`
	StartOn          string  `json:"start_on,omitempty" jsonschema:"add_pay and update_pay: the first pay date, YYYY-MM-DD; weekly and biweekly pay counts from it"`
	StoppedOn        string  `json:"stopped_on,omitempty" jsonschema:"add_pay and update_pay: the first day without pay, YYYY-MM-DD; none to clear it"`
	ClosedDay        string  `json:"closed_day,omitempty" jsonschema:"add_pay and update_pay: when a pay date is a weekend or a Federal Reserve holiday: before pays the business day before (what add_pay uses when left out), after the business day after, keep the date itself"`
}

// budgetPanelOut is a panel's settings after set.
type budgetPanelOut struct {
	Members          []int64 `json:"members"`
	SpendingAmount   string  `json:"spending_amount,omitempty" jsonschema:"dollars; missing when never set"`
	DefaultAccountID *int64  `json:"default_account_id,omitempty"`
}

type saveBudgetOut struct {
	Panel     *budgetPanelOut `json:"panel,omitempty" jsonschema:"set: the panel's settings now"`
	PaySource *paySourceOut   `json:"pay_source,omitempty" jsonschema:"add_pay and update_pay: the pay source now"`
	Removed   bool            `json:"removed,omitempty" jsonschema:"true after remove_pay"`
	Answered  bool            `json:"answered,omitempty" jsonschema:"true after answer_pay"`
}

var saveBudgetActions = actionsOf[saveBudgetIn](
	action{"set", "members spending_amount default_account_id"},
	action{"add_pay", "account_id name amount schedule day1 day2 start_on stopped_on closed_day"},
	action{"update_pay", "pay_source_id name amount schedule day1 day2 start_on stopped_on closed_day"},
	action{"remove_pay", "pay_source_id"},
	action{"answer_pay", "pay_source_id pay_on transaction_id"},
)

var saveBudgetSchema = saveBudgetActions.schema(map[string][]string{
	"schedule":   {budget.Weekly, budget.Biweekly, budget.Semimonthly, budget.Monthly},
	"closed_day": {budget.ClosedBefore, budget.ClosedAfter, budget.ClosedKeep},
})

var saveBudgetTool = Tool{Name: "save_budget",
	Ops:   []string{"setBudget", "addPaySource", "updatePaySource", "removePaySource", "answerPay"},
	Write: true, Register: registerSaveBudget}

func registerSaveBudget(s *sdk.Server, e env, t Tool) {
	actionTool(s, e, t, &sdk.Tool{
		Title:       "Change a budget panel",
		InputSchema: saveBudgetSchema,
		Description: "Changes what the finance day's look-ahead plans with. A field left out never changes or " +
			"clears anything. action set changes a panel (members: its member IDs from get_finance_day): " +
			"spending_amount, the Spending Budget: dollars planned for spending each period from the current one on, and " +
			"default_account_id, the checking or savings account bills come from (0 for none). " +
			"action add_pay adds pay to a checking or savings account (account_id): name, amount (dollars each " +
			"time), schedule (weekly, biweekly, semimonthly or monthly), day1 for monthly, day1 and day2 for " +
			"semimonthly, start_on (the first pay date) and an optional stopped_on (the first day without pay). " +
			"closed_day says what pay due on a weekend or bank holiday does: before (the default), after or keep. " +
			"action update_pay changes the fields given of a pay source (pay_source_id); stopped_on none clears " +
			"the stop date, and a new schedule takes only the days given with it. action remove_pay removes a " +
			"pay source. action answer_pay says what happened to a pay date with no deposit matched (pay_source_id and " +
			"pay_on, from late_pay): transaction_id for the deposit it arrived as, or none when it is not coming; " +
			"link_transaction action unlink undoes a matched deposit. Amounts are dollar strings " +
			"such as \"2500.00\".",
	}, saveBudgetActions, func(ctx context.Context, in saveBudgetIn) (saveBudgetOut, error) {
		switch in.Action {
		case "set":
			return e.setBudget(ctx, in)
		case "add_pay":
			if in.AccountID == nil {
				return saveBudgetOut{}, toolMessage("account_id: Choose the account pay arrives in.")
			}
			pi, err := in.payInput(accounts.PaySource{})
			if err != nil {
				return saveBudgetOut{}, err
			}
			p, err := e.d.Accounts.AddPaySource(ctx, e.p.PersonID, *in.AccountID, pi)
			if err != nil {
				return saveBudgetOut{}, err
			}
			out := toPaySourceOut(p)
			return saveBudgetOut{PaySource: &out}, nil
		case "update_pay":
			if in.PaySourceID == 0 {
				return saveBudgetOut{}, toolMessage("pay_source_id: Choose the pay source.")
			}
			cur, err := e.paySource(ctx, in.PaySourceID)
			if err != nil {
				return saveBudgetOut{}, err
			}
			pi, err := in.payInput(cur)
			if err != nil {
				return saveBudgetOut{}, err
			}
			p, err := e.d.Accounts.UpdatePaySource(ctx, e.p.PersonID, in.PaySourceID, pi)
			if err != nil {
				return saveBudgetOut{}, err
			}
			out := toPaySourceOut(p)
			return saveBudgetOut{PaySource: &out}, nil
		case "remove_pay":
			if in.PaySourceID == 0 {
				return saveBudgetOut{}, toolMessage("pay_source_id: Choose the pay source.")
			}
			if err := e.d.Accounts.RemovePaySource(ctx, e.p.PersonID, in.PaySourceID); err != nil {
				return saveBudgetOut{}, err
			}
			return saveBudgetOut{Removed: true}, nil
		default: // answer_pay
			if in.PaySourceID == 0 {
				return saveBudgetOut{}, toolMessage("pay_source_id: Choose the pay source.")
			}
			on, err := time.Parse(dateOnly, in.PayOn)
			if err != nil {
				return saveBudgetOut{}, toolMessage("pay_on: Enter a date as YYYY-MM-DD.")
			}
			if err := e.d.Accounts.AnswerPay(ctx, e.p.PersonID, in.PaySourceID, accounts.PayAnswer{On: on, TransactionID: in.TransactionID}); err != nil {
				return saveBudgetOut{}, fieldAs(err, func(f string) string {
					return map[string]string{"on": "pay_on", "transactionId": "transaction_id"}[f]
				})
			}
			return saveBudgetOut{Answered: true}, nil
		}
	})
}

// setBudget changes a panel's settings. A setting left out keeps the value the
// panel shows now: the service reads a nil default account as none.
func (e env) setBudget(ctx context.Context, in saveBudgetIn) (saveBudgetOut, error) {
	me := e.p.PersonID
	amount, err := optDollarsArg("spending_amount", in.SpendingAmount)
	if err != nil {
		return saveBudgetOut{}, err
	}
	members := personIDs(in.Members)
	var def *int64
	switch {
	case in.DefaultAccountID == nil:
		if p, ok, err := e.panel(ctx, members); err != nil {
			return saveBudgetOut{}, err
		} else if ok {
			def = p.DefaultAccountID
		}
	case *in.DefaultAccountID != 0:
		def = in.DefaultAccountID
	}
	if err := e.d.Accounts.SetBudget(ctx, me, members, amount, def); err != nil {
		return saveBudgetOut{}, err
	}
	p, ok, err := e.panel(ctx, members)
	if err != nil {
		return saveBudgetOut{}, err
	}
	if !ok {
		return saveBudgetOut{}, somethingWrong
	}
	out := budgetPanelOut{Members: make([]int64, 0, len(p.Members)), SpendingAmount: dollarsOf(p.SpendingAmount),
		DefaultAccountID: p.DefaultAccountID}
	for _, m := range p.Members {
		out.Members = append(out.Members, int64(m))
	}
	return saveBudgetOut{Panel: &out}, nil
}

// panel finds the actor's panel with members, in any order.
func (e env) panel(ctx context.Context, members []money.PersonID) (accounts.Panel, bool, error) {
	set := slices.Clone(members)
	slices.Sort(set)
	set = slices.Compact(set)
	ps, err := e.d.Accounts.Panels(ctx, e.p.PersonID)
	if err != nil {
		return accounts.Panel{}, false, err
	}
	i := slices.IndexFunc(ps, func(p accounts.Panel) bool { return slices.Equal(p.Members, set) })
	if i < 0 {
		return accounts.Panel{}, false, nil
	}
	return ps[i], true, nil
}

// paySource finds a pay source in the actor's panels. One they cannot see
// comes back empty, and the service then refuses the change.
func (e env) paySource(ctx context.Context, id int64) (accounts.PaySource, error) {
	ps, err := e.d.Accounts.Panels(ctx, e.p.PersonID)
	if err != nil {
		return accounts.PaySource{}, err
	}
	for _, p := range ps {
		for _, s := range p.PaySources {
			if s.ID == id {
				return s, nil
			}
		}
	}
	return accounts.PaySource{}, nil
}

// payInput reads the pay fields over cur, the pay source as it is: a field left
// out keeps cur's value. A new schedule keeps none of cur's days.
func (in saveBudgetIn) payInput(cur accounts.PaySource) (accounts.PaySourceInput, error) {
	out := accounts.PaySourceInput{Name: cur.Name, Amount: cur.Amount, Schedule: cur.Schedule, Day1: cur.Day1,
		Day2: cur.Day2, StartOn: cur.StartOn, StoppedOn: cur.StoppedOn, ClosedDay: cur.ClosedDay}
	if in.Name != "" {
		out.Name = in.Name
	}
	if in.Amount != "" {
		a, err := dollarsArg("amount", in.Amount)
		if err != nil {
			return accounts.PaySourceInput{}, err
		}
		out.Amount = a
	}
	if in.Schedule != "" && in.Schedule != cur.Schedule {
		out.Schedule, out.Day1, out.Day2 = in.Schedule, 0, 0
	}
	if in.Day1 != nil {
		out.Day1 = *in.Day1
	}
	if in.Day2 != nil {
		out.Day2 = *in.Day2
	}
	if in.StartOn != "" {
		d, err := dateArg("start_on", in.StartOn)
		if err != nil {
			return accounts.PaySourceInput{}, err
		}
		out.StartOn = d
	}
	switch in.StoppedOn {
	case "":
	case "none":
		out.StoppedOn = nil
	default:
		d, err := dateArg("stopped_on", in.StoppedOn)
		if err != nil {
			return accounts.PaySourceInput{}, err
		}
		out.StoppedOn = &d
	}
	if in.ClosedDay != "" {
		out.ClosedDay = in.ClosedDay
	}
	return out, nil
}
