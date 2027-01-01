package mcp

import (
	"cmp"
	"context"
	"fmt"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

// Bills. Every answer is what the services show the person, so a tool tells no
// more than the pages. Amounts are positive text with their currency beside them. A
// bill is named by bill_id, a due date by bill_id and scheduled_on, and its payment
// in a group's month by group_id and entry_id.

// billOut is a bill as the person sees it. Dues and MoveTo are only in get_bill.
type billOut struct {
	ID                int64           `json:"id" jsonschema:"the bill_id that other tools take"`
	Revision          int64           `json:"revision" jsonschema:"goes up with every change; save_bill change needs it"`
	Kind              string          `json:"kind" jsonschema:"bill (one that a person entered), or loan, card or promotion: the payment of such an account, which sets the amount and due dates"`
	Name              string          `json:"name"`
	NameHidden        bool            `json:"name_hidden,omitempty" jsonschema:"true when you see only that an account you see pays a bill of a group you are not in; name is then Split bill"`
	Currency          string          `json:"currency" jsonschema:"the currency of the bill's amounts; a due date has its own"`
	Expected          string          `json:"expected,omitempty" jsonschema:"what each due date is expected to cost, in currency"`
	Repeat            string          `json:"repeat,omitempty" jsonschema:"never, monthly, or yearly"`
	FirstOn           string          `json:"first_on,omitempty" jsonschema:"the first due date you see, YYYY-MM-DD"`
	DueDay            int             `json:"due_day,omitempty" jsonschema:"the day of the month a bill that repeats is due on; a shorter month has it on its last day"`
	StoppedOn         string          `json:"stopped_on,omitempty" jsonschema:"the day it stopped, YYYY-MM-DD; nothing is due from then on"`
	Place             string          `json:"place" jsonschema:"where the Bills screen has it: upcoming, or once nothing is left to pay of a bill that is stopped or due once: stopped, paid (list_bills with paid_month has it), or older (due before the first of those months)"`
	LastDueOn         string          `json:"last_due_on,omitempty" jsonschema:"only for older: its last due date, YYYY-MM-DD"`
	AccountID         *int64          `json:"account_id,omitempty" jsonschema:"the loan, card or promotion whose payment it is, when you can see it"`
	PaidFromAccountID *int64          `json:"paid_from_account_id,omitempty" jsonschema:"the account it is paid from, when you can see it"`
	PaidFromName      string          `json:"paid_from_name,omitempty"`
	OwnerName         string          `json:"owner_name,omitempty" jsonschema:"whose bill it is, when it is not yours and you may choose its account; without one it is paid from this person's default account"`
	Split             *billSplitOut   `json:"split,omitempty" jsonschema:"how a group splits it now; missing when none does or you are not in the group"`
	Next              *billDueOut     `json:"next,omitempty" jsonschema:"the oldest due date not paid yet"`
	OverdueCount      int             `json:"overdue_count" jsonschema:"how many due dates are overdue"`
	Overdue           string          `json:"overdue" jsonschema:"what is left to pay of those, in currency"`
	LeftThisMonth     string          `json:"left_this_month" jsonschema:"what is left to pay by the end of this month, overdue included, in currency"`
	SharedOverdue     string          `json:"shared_overdue,omitempty" jsonschema:"only on a bill in another currency: US dollars overdue on due dates that a group shared before its split ended"`
	SharedLeft        string          `json:"shared_left_this_month,omitempty" jsonschema:"the same for left_this_month, in US dollars"`
	Can               []string        `json:"can" jsonschema:"what you may do now. With save_bill: change, stop, delete, move_to_account (to an account in move_to of get_bill, if there is one). With save_split: split (split_bill) and end_split (end_bill_split). pick_paid_from: choose the account it is paid from, with save_split set_paid_from while a group splits it, else with save_bill change. auto_confirm: get_account and set_auto_confirm have your switch, by bill_id for kind bill, else by account_id. history: get_bill with history"`
	Dues              []billDueOut    `json:"dues,omitzero" jsonschema:"get_bill: every due date so far and the next, oldest first"`
	MoveTo            []moveChoiceOut `json:"move_to,omitempty" jsonschema:"get_bill: the loans and promotions that save_bill move_to_account takes for it"`
}

type moveChoiceOut struct {
	AccountID int64  `json:"account_id"`
	Name      string `json:"name"`
}

// billSplitOut is how a group splits a bill.
type billSplitOut struct {
	GroupID    int64        `json:"group_id"`
	GroupName  string       `json:"group_name"`
	BillTypeID int64        `json:"bill_type_id"`
	PayerID    int64        `json:"payer_id" jsonschema:"the member who pays"`
	PayerName  string       `json:"payer_name,omitempty"`
	Portions   []portionOut `json:"portions" jsonschema:"the percentages of each due date that has none of its own"`
	FromOn     string       `json:"from_on" jsonschema:"the first due date it covers, YYYY-MM-DD"`
}

// billDueOut is one due date of a bill.
type billDueOut struct {
	ScheduledOn   string        `json:"scheduled_on" jsonschema:"its date on the bill's schedule, YYYY-MM-DD; with bill_id it names the due date in save_bill and link_transaction"`
	DueOn         string        `json:"due_on" jsonschema:"the day it is due, YYYY-MM-DD"`
	Currency      string        `json:"currency" jsonschema:"the currency of its amounts"`
	Expected      string        `json:"expected,omitempty"`
	Actual        string        `json:"actual,omitempty" jsonschema:"what was paid"`
	Left          string        `json:"left" jsonschema:"what is left to pay; 0.00 once it is paid"`
	Status        string        `json:"status" jsonschema:"not_paid, overdue, paid, or handled (paid another way)"`
	OverdueSince  string        `json:"overdue_since,omitempty" jsonschema:"the oldest due date this item holds, YYYY-MM-DD: the open past ones of a card whose full balance goes out are one item, the newest, with what is left of them all"`
	Comment       string        `json:"comment,omitempty"`
	Transactions  []billLinkOut `json:"transactions" jsonschema:"the transactions that pay it, oldest first"`
	Entry         *dueEntryOut  `json:"entry,omitempty" jsonschema:"its payment in the group's month; missing when no group splits it"`
	Payoff        bool          `json:"payoff,omitempty" jsonschema:"true for a 0% promotion's payoff"`
	PromotionID   *int64        `json:"promotion_id,omitempty" jsonschema:"the promotion inside the card whose payoff it is"`
	NoDueDate     bool          `json:"no_due_date,omitempty" jsonschema:"true for a payment of a card that counts toward no due date, such as an extra payment or the part above the amount due; scheduled_on and due_on are then the date of the payment"`
	PromotionName string        `json:"promotion_name,omitempty"`
	Predicted     bool          `json:"predicted,omitempty" jsonschema:"true when the amount is myFi's estimate"`
	Can           []string      `json:"can" jsonschema:"what you may do with it now. With save_bill change_due: change (due_on, expected, actual, clear_actual and comment), portions (bill_type_id and portions) and payer (payer_id). handled: mark it paid another way, or take that back once its status is handled, with save_bill change_due for kind bill, else with plan_payment mark_handled or unmark_handled: give it the bill's account_id, this due_on, and for a payoff also payoff true and the promotion_id beside it, if there is one. remove: save_bill remove_due"`
}

// dueEntryOut is the payment of a due date in a group's month.
type dueEntryOut struct {
	EntryID      int64        `json:"entry_id" jsonschema:"with group_id it names the payment in get_month"`
	GroupID      int64        `json:"group_id"`
	Month        string       `json:"month" jsonschema:"the month it counts in, YYYY-MM"`
	Settled      bool         `json:"settled" jsonschema:"true when that month is settled: reopen it to change the due date"`
	BillTypeID   int64        `json:"bill_type_id"`
	BillTypeName string       `json:"bill_type_name"`
	PayerID      int64        `json:"payer_id"`
	PayerName    string       `json:"payer_name,omitempty"`
	Portions     []portionOut `json:"portions" jsonschema:"its own percentages"`
}

// allowed returns the names whose value is true, in the order given.
func allowed(names []string, can ...bool) []string {
	out := []string{}
	for i, name := range names {
		if can[i] {
			out = append(out, name)
		}
	}
	return out
}

func billStatus(s accounts.BillStatus) string {
	switch s {
	case accounts.BillNotPaid:
		return "not_paid"
	case accounts.BillClosed:
		return "handled"
	}
	return string(s)
}

func toBillLinkOuts(links []splits.BillLink) []billLinkOut {
	out := make([]billLinkOut, 0, len(links))
	for _, l := range links {
		out = append(out, billLinkOut{TransactionID: l.TransactionID, PostedOn: l.PostedOn.Format(dateOnly),
			Amount: money.FormatDollars(-l.Amount), Description: l.Description, AccountName: l.AccountName, Automatic: l.Automatic})
	}
	return out
}

func toBillDueOut(d accounts.BillDue, n names) billDueOut {
	out := billDueOut{ScheduledOn: d.ScheduledOn.Format(dateOnly), DueOn: d.On.Format(dateOnly), Currency: d.Currency,
		Expected: dollarsOf(d.Expected), Actual: dollarsOf(d.Actual), Left: money.FormatDollars(d.Left), Status: billStatus(d.Status),
		Comment: d.Comment, Transactions: toBillLinkOuts(d.Links), Payoff: d.Payoff, NoDueDate: d.PaymentNumber > 0,
		Can: allowed([]string{"change", "portions", "payer", "handled", "remove"},
			d.Can.Change, d.Can.Percentages, d.Can.Payer, d.Can.Handle, d.Can.Remove)}
	if e := d.Entry; e != nil {
		out.Entry = &dueEntryOut{EntryID: e.ID, GroupID: e.GroupID, Month: e.Month.String(), Settled: d.Settled, BillTypeID: e.BillTypeID,
			BillTypeName: e.BillTypeName, PayerID: int64(e.Payer), PayerName: n[e.Payer], Portions: portionsOut(e.Portions, n)}
	}
	if a := d.AmountDue; a != nil {
		out.Predicted, out.PromotionID, out.PromotionName, out.OverdueSince = a.Predicted, a.PromotionID, a.PromotionName, dateOf(a.OverdueSince)
	}
	return out
}

// toBillOut shows a bill without its due dates.
func toBillOut(v accounts.BillView) *billOut {
	n := namesOf(v.People)
	out := &billOut{ID: v.ID, Revision: v.Revision, Kind: v.Kind, Name: v.Name, NameHidden: v.Rights.Anonymous, Currency: v.Currency,
		Expected: dollarsOf(v.Expected), Place: string(v.Place), AccountID: v.AccountID, PaidFromAccountID: v.PaidFrom, PaidFromName: v.PaidFromName,
		OwnerName: v.OwnerName, OverdueCount: v.OverdueCount, Overdue: money.FormatDollars(v.Overdue), LeftThisMonth: money.FormatDollars(v.LeftThisMonth),
		Can: allowed([]string{"change", "pick_paid_from", "stop", "delete", "split", "end_split", "move_to_account", "auto_confirm", "history"},
			v.Can.Change, v.Can.PickPaidFrom, v.Can.Stop, v.Can.Delete, v.Can.Split, v.Can.EndSplit, v.Can.MoveToAccount, v.Can.AutoConfirm, v.Can.History)}
	if !v.Rights.Anonymous {
		out.Repeat, out.FirstOn, out.StoppedOn = string(v.Schedule.Repeat), v.Schedule.First.Format(dateOnly), dateOf(v.Schedule.StoppedOn)
		if v.Schedule.Repeat != bills.Never {
			out.DueDay = v.Schedule.DueDay()
		}
	}
	if v.Place == accounts.PlaceOlder {
		out.LastDueOn = dateOf(v.LastDue)
	}
	if sp := v.Split; sp != nil {
		out.Split = &billSplitOut{GroupID: sp.GroupID, GroupName: v.GroupName, BillTypeID: sp.BillTypeID, PayerID: int64(sp.Payer),
			PayerName: n[sp.Payer], Portions: portionsOut(sp.Portions, n), FromOn: sp.FromOn.Format(dateOnly)}
	}
	if v.Next != nil {
		next := toBillDueOut(*v.Next, n)
		out.Next = &next
	}
	if v.SharedOverdue != 0 {
		out.SharedOverdue = money.FormatDollars(v.SharedOverdue)
	}
	if v.SharedLeft != 0 {
		out.SharedLeft = money.FormatDollars(v.SharedLeft)
	}
	for _, a := range v.MoveTo {
		out.MoveTo = append(out.MoveTo, moveChoiceOut{AccountID: a.ID, Name: a.ShownName()})
	}
	return out
}

type listBillsIn struct {
	PaidMonth string `json:"paid_month,omitempty" jsonschema:"a month, YYYY-MM: to list what was paid in it instead"`
}

type listBillsOut struct {
	Bills []billOut     `json:"bills,omitzero" jsonschema:"by the date of next, then those with nothing left to pay, by name"`
	Paid  *paidMonthOut `json:"paid,omitempty" jsonschema:"with paid_month: what was paid"`
}

// paidMonthOut is what was paid of the due dates of a month.
type paidMonthOut struct {
	Month        string            `json:"month"`
	FirstMonth   string            `json:"first_month" jsonschema:"the first month with something paid, and at most this month"`
	LastMonth    string            `json:"last_month" jsonschema:"the last month with something paid, and at least this month"`
	BillsPaid    map[string]string `json:"bills_paid" jsonschema:"what the bills came to, loans and promotions included, by currency"`
	CardPayments map[string]string `json:"card_payments,omitempty" jsonschema:"what the rows of kind card came to, by currency; do not add it to bills_paid: a card payment can hold bills charged to that card"`
	Bills        []paidBillOut     `json:"bills" jsonschema:"the paid due dates, by date and then by name"`
}

type paidBillOut struct {
	BillID        int64        `json:"bill_id"`
	Kind          string       `json:"kind" jsonschema:"bill, loan, card or promotion"`
	Name          string       `json:"name"`
	NameHidden    bool         `json:"name_hidden,omitempty" jsonschema:"as in list_bills"`
	ScheduledOn   string       `json:"scheduled_on" jsonschema:"with bill_id it names the due date, YYYY-MM-DD"`
	DueOn         string       `json:"due_on" jsonschema:"the day it was due, YYYY-MM-DD"`
	Status        string       `json:"status" jsonschema:"paid, or handled (paid another way)"`
	Paid          string       `json:"paid,omitempty" jsonschema:"what was paid; for handled without an amount of its own, what was due; missing when not known"`
	Currency      string       `json:"currency"`
	Predicted     bool         `json:"predicted,omitempty" jsonschema:"true when paid is an amount due that myFi estimates"`
	Payoff        bool         `json:"payoff,omitempty" jsonschema:"true for a 0% promotion's payoff"`
	NoDueDate     bool         `json:"no_due_date,omitempty" jsonschema:"true for a payment of a card that counts toward no due date, such as an extra payment or the part above the amount due; scheduled_on and due_on are then the date of the payment"`
	PromotionName string       `json:"promotion_name,omitempty" jsonschema:"the promotion inside the card whose payoff it is"`
	GroupName     string       `json:"group_name,omitempty" jsonschema:"the group that split it"`
	Portions      []portionOut `json:"portions,omitempty" jsonschema:"how that group split it"`
}

func toPaidMonthOut(v accounts.PaidMonth) *paidMonthOut {
	totals := func(t accounts.PaidTotal) map[string]string {
		out := map[string]string{}
		for currency, c := range t {
			out[currency] = money.FormatDollars(c)
		}
		return out
	}
	out := &paidMonthOut{Month: v.Month.String(), FirstMonth: v.First.String(), LastMonth: v.Last.String(),
		BillsPaid: totals(v.BillsPaid), CardPayments: totals(v.CardPayments), Bills: make([]paidBillOut, 0, len(v.Bills))}
	for _, p := range v.Bills {
		amount, predicted := p.Amount()
		row := paidBillOut{BillID: p.Bill.ID, Kind: p.Bill.Kind, Name: p.Bill.Name, NameHidden: p.Bill.Rights.Anonymous,
			ScheduledOn: p.Due.ScheduledOn.Format(dateOnly), DueOn: p.Due.On.Format(dateOnly), Status: billStatus(p.Due.Status),
			Paid: dollarsOf(amount), Currency: p.Due.Currency, Predicted: predicted, Payoff: p.Due.Payoff, NoDueDate: p.Due.PaymentNumber > 0, GroupName: p.GroupName}
		if a := p.Due.AmountDue; a != nil {
			row.PromotionName = a.PromotionName
		}
		if len(p.Portions) > 0 {
			row.Portions = portionsOut(p.Portions, namesOf(p.Bill.People))
		}
		out.Bills = append(out.Bills, row)
	}
	return out
}

var listBillsTool = Tool{Name: "list_bills", Ops: []string{"listBills", "listPaidBills"}, Register: registerListBills}

func registerListBills(s *sdk.Server, e env, t Tool) {
	readTool(s, e, t, &sdk.Tool{
		Title: "Bills",
		Description: "Lists every bill you can see: your own, those paid from an account you can see, those a group of yours " +
			"splits, and the payment of each card, loan and 0% promotion account you can see. Each gives its bill_id (id), its " +
			"oldest unpaid due date (next), what is overdue, who splits it, and what you may do (can). Give paid_month to list " +
			"instead the due dates of that month that are paid, for about the last 12 months. Its two totals, bills_paid and " +
			"card_payments, must not be added up. A card payment that counts toward no due date is in the month it was paid. Amounts are positive " +
			"text such as \"138.40\", in the bill's currency: add up only those in one currency. " +
			"get_bill shows all due dates of one.",
	}, e.listBills)
}

func (e env) listBills(ctx context.Context, in listBillsIn) (listBillsOut, error) {
	if in.PaidMonth != "" {
		month, err := monthArg("paid_month", in.PaidMonth)
		if err != nil {
			return listBillsOut{}, err
		}
		v, err := e.d.Accounts.PaidBills(ctx, e.p.PersonID, &month)
		if err != nil {
			return listBillsOut{}, err
		}
		return listBillsOut{Paid: toPaidMonthOut(v)}, nil
	}
	list, err := e.d.Accounts.ListBills(ctx, e.p.PersonID)
	if err != nil {
		return listBillsOut{}, err
	}
	out := listBillsOut{Bills: make([]billOut, 0, len(list))}
	for _, v := range list {
		out.Bills = append(out.Bills, *toBillOut(v))
	}
	return out, nil
}

type getBillIn struct {
	BillID  int64  `json:"bill_id" jsonschema:"the bill, from list_bills"`
	History bool   `json:"history,omitempty" jsonschema:"true to list the bill's recorded changes instead"`
	Before  *int64 `json:"before,omitempty" jsonschema:"history: next_before of the page before"`
	Limit   *int   `json:"limit,omitempty" jsonschema:"history: entries per page, 1 to 100, default 50"`
}

type getBillOut struct {
	Bill       *billOut          `json:"bill,omitempty"`
	History    []historyEntryOut `json:"history,omitzero" jsonschema:"with history: the bill's changes that you may read, newest first"`
	People     []personOut       `json:"people,omitzero" jsonschema:"with history: everyone the changes name"`
	NextBefore *int64            `json:"next_before,omitempty" jsonschema:"history: pass as before for the next page; missing on the last page"`
}

var getBillTool = Tool{Name: "get_bill", Ops: []string{"readBill", "listBillHistory"}, Register: registerGetBill}

func registerGetBill(s *sdk.Server, e env, t Tool) {
	readTool(s, e, t, &sdk.Tool{
		Title: "One bill",
		Description: "Shows one bill (bill_id from list_bills): what it costs, when it is due, who splits it, and every due date so " +
			"far and the next, with what was paid and by which transactions. Of a bill that a group of yours splits you see " +
			"what the split covers. Read it before you change a bill: save_bill needs its revision. Give history true to list " +
			"its changes instead. Amounts are positive text such as \"138.40\", in the currency beside them.",
	}, e.getBill)
}

func (e env) getBill(ctx context.Context, in getBillIn) (getBillOut, error) {
	me := e.p.PersonID
	v, dues, err := e.d.Accounts.GetBill(ctx, me, in.BillID)
	if err != nil {
		return getBillOut{}, err
	}
	if !in.History {
		out, n := toBillOut(v), namesOf(v.People)
		out.Dues = make([]billDueOut, 0, len(dues))
		for _, d := range dues {
			out.Dues = append(out.Dues, toBillDueOut(d, n))
		}
		return getBillOut{Bill: out}, nil
	}
	var before int64
	if in.Before != nil {
		before = *in.Before
	}
	limit := historyLimit
	if in.Limit != nil {
		limit = *in.Limit
	}
	hs, err := e.d.Accounts.BillHistory(ctx, me, in.BillID, before, limit)
	if err != nil {
		return getBillOut{}, err
	}
	people, err := e.d.Accounts.HistoryPeople(ctx, hs)
	if err != nil {
		return getBillOut{}, err
	}
	out := getBillOut{People: namedPeople(people)}
	if out.History, err = accountEntries(hs); err != nil {
		return getBillOut{}, err
	}
	for i := range out.History {
		out.History[i].BillID = &v.ID
	}
	if len(hs) == limit {
		out.NextBefore = &hs[len(hs)-1].ID
	}
	return out, nil
}

type saveBillIn struct {
	Action            string      `json:"action" jsonschema:"add, change, change_due, remove_due, stop, delete, or move_to_account"`
	BillID            int64       `json:"bill_id,omitempty" jsonschema:"every action but add: the bill, from list_bills"`
	Revision          *int64      `json:"revision,omitempty" jsonschema:"change: the bill's revision, from get_bill or list_bills"`
	TransactionID     int64       `json:"transaction_id,omitempty" jsonschema:"add: a transaction that pays the first due date, from list_transactions; it sets the actual amount, and its account pays the bill unless you give another"`
	Name              string      `json:"name,omitempty" jsonschema:"add and change: 1 to 80 characters, such as City Utilities"`
	Expected          string      `json:"expected,omitempty" jsonschema:"add and change: the expected amount, positive, such as 138.40, in the bill's currency; change_due: in the due date's own currency, which get_bill gives beside it"`
	FirstOn           string      `json:"first_on,omitempty" jsonschema:"add and change: the first due date, YYYY-MM-DD; the bill repeats on its day, but keeps its due_day when this is the first_on it has, or one of its due dates with a new repeat"`
	Repeat            string      `json:"repeat,omitempty" jsonschema:"add and change: never, monthly, or yearly"`
	PaidFromAccountID *int64      `json:"paid_from_account_id,omitempty" jsonschema:"add and change: an account you can edit, which pays the bill; 0 for none"`
	GroupID           int64       `json:"group_id,omitempty" jsonschema:"add: a group of yours, from get_group, that splits the new bill from its first due date on"`
	BillTypeID        *int64      `json:"bill_type_id,omitempty" jsonschema:"add with group_id, and change_due: a bill type of the group, from get_group; another type brings its percentages unless you give portions"`
	PayerID           *int64      `json:"payer_id,omitempty" jsonschema:"add with group_id: the member who pays; change_due: the member who paid"`
	Portions          []portionIn `json:"portions,omitempty" jsonschema:"add with group_id, and change_due: each member's percentage; every member once, adding up to 100"`
	Actual            string      `json:"actual,omitempty" jsonschema:"add without transaction_id: what was paid already on the first due date, positive, in the bill's currency; change_due: what was paid, in the due date's own currency, which get_bill gives beside it"`
	ScheduledOn       string      `json:"scheduled_on,omitempty" jsonschema:"change_due and remove_due: the due date, by its scheduled_on, YYYY-MM-DD"`
	DueOn             string      `json:"due_on,omitempty" jsonschema:"change_due: the new day it is due, YYYY-MM-DD"`
	ClearActual       *bool       `json:"clear_actual,omitempty" jsonschema:"change_due: true removes the actual amount, and paid another way with it"`
	Handled           *bool       `json:"handled,omitempty" jsonschema:"change_due: true marks it paid another way, without a transaction myFi can link; false makes it unpaid again"`
	Comment           *string     `json:"comment,omitempty" jsonschema:"change_due: up to 500 characters; empty removes it"`
	AccountID         int64       `json:"account_id,omitempty" jsonschema:"move_to_account: the loan or promotion, from move_to in get_bill"`
}

type saveBillOut struct {
	Bill       *billOut    `json:"bill,omitempty" jsonschema:"add and change: the bill now; move_to_account: the account's bill, which has another id. get_bill has its due dates"`
	Due        *billDueOut `json:"due,omitempty" jsonschema:"change_due: the due date now"`
	OutOfSight bool        `json:"out_of_sight,omitempty" jsonschema:"true when the change was made and you do not see the bill any longer"`
	Removed    bool        `json:"removed,omitempty" jsonschema:"true after remove_due"`
	Stopped    bool        `json:"stopped,omitempty" jsonschema:"true after stop"`
	Deleted    bool        `json:"deleted,omitempty" jsonschema:"true after delete"`
}

var saveBillActions = actionsOf[saveBillIn](
	action{"add", "transaction_id name expected first_on repeat paid_from_account_id group_id bill_type_id payer_id portions actual"},
	action{"change", "bill_id revision name expected first_on repeat paid_from_account_id"},
	action{"change_due", "bill_id scheduled_on due_on expected actual clear_actual handled comment bill_type_id payer_id portions"},
	action{"remove_due", "bill_id scheduled_on"},
	action{"stop", "bill_id"},
	action{"delete", "bill_id"},
	action{"move_to_account", "bill_id account_id"},
).pointing("change", "group_id bill_type_id payer_id portions", "To change the running split, use save_split with split_bill.")

var saveBillSchema = saveBillActions.schema(map[string][]string{
	"repeat": {string(bills.Never), string(bills.Monthly), string(bills.Yearly)},
})

var saveBillTool = Tool{Name: "save_bill",
	Ops: []string{"addBill", "addBillFromTransaction", "changeBill", "changeBillDue", "removeBillDue", "stopBill", "removeBill",
		"moveBillToAccount"},
	Write: true, Register: registerSaveBill}

func registerSaveBill(s *sdk.Server, e env, t Tool) {
	actionTool(s, e, t, &sdk.Tool{
		Title:       "Save a bill",
		InputSchema: saveBillSchema,
		Description: "Adds, changes or ends a bill: something you pay once or on a repeat. Amounts are positive text such as " +
			"\"138.40\". In add and change they are in the bill's currency: that of the account it is paid from, else the one it " +
			"has, and US dollars for a new one without an account. In change_due they are in the due date's own currency, which " +
			"get_bill gives beside it: a due date from a split that ended can stay in US dollars. " +
			"action add needs name, expected, first_on and repeat. Give transaction_id to make the bill from a transaction that " +
			"pays its first due date, or actual when that is paid already. Give group_id, bill_type_id and payer_id, and portions " +
			"for other percentages than the bill type's, to split it with a group at once, in US dollars only. " +
			"action change needs bill_id and revision; what you leave out stays as it is. The split changes with save_split. A new amount, first_on or repeat " +
			"applies to unpaid due dates of today or later. An account in another currency changes the bill's currency: give " +
			"expected in that currency, and every unpaid due date takes it, overdue ones too. " +
			"action change_due changes one due date alone (bill_id and scheduled_on), and what you leave out stays. A bill with " +
			"repeat never changes with its due date, and its split too. Of the payment of a card, loan or promotion only the bill " +
			"type, payer and percentages change here. " +
			"These cannot be undone, so ask the person first. " +
			"action remove_due takes one unpaid due date out of a bill that repeats, and its payment out of the group's month; it does " +
			"not come back. action stop ends a bill today: unpaid due dates from today on go, with their payments in the group's " +
			"month, and paid and overdue ones stay. action delete deletes a bill with nothing paid and no month shared with a " +
			"group, with its history; a bill with repeat never takes its unpaid payment out of the group's month with it. A paid " +
			"bill with repeat never can be deleted once its payment is undone. A refusal says what to undo first, or that the bill can " +
			"only be stopped. action move_to_account makes a bill the payment of a loan or promotion (account_id), " +
			"which then sets its amount and due dates: the bill stops, its unpaid due dates go, and a split goes on with the " +
			"account's bill. It needs an account in move_to of get_bill: with none there, the bill cannot move. For the months that " +
			"stay on the stopped bill, such as paid ones, the account's own due dates are marked paid another way, " +
			"also ones still to come: they have moved true in get_account, and unmark_handled is refused for them. Once no bill " +
			"that moved there has the month, moved is gone and unmark_handled makes the account's due date due.",
	}, saveBillActions, e.saveBill)
}

func (e env) saveBill(ctx context.Context, in saveBillIn) (saveBillOut, error) {
	me := e.p.PersonID
	var v accounts.BillView
	var err error
	switch in.Action {
	case "add":
		v, err = e.addBill(ctx, in)
	case "change":
		v, err = e.changeBill(ctx, in)
	case "move_to_account":
		v, err = e.d.Accounts.MoveBillToAccount(ctx, me, in.BillID, in.AccountID)
	case "change_due":
		return e.changeBillDue(ctx, in)
	case "remove_due":
		on, err := in.scheduledOn()
		if err != nil {
			return saveBillOut{}, err
		}
		if err := e.d.Accounts.RemoveDue(ctx, me, in.BillID, on); err != nil {
			return saveBillOut{}, err
		}
		return saveBillOut{Removed: true}, nil
	case "stop":
		if err := e.d.Accounts.StopBill(ctx, me, in.BillID); err != nil {
			return saveBillOut{}, err
		}
		return saveBillOut{Stopped: true}, nil
	case "delete":
		if err := e.d.Accounts.DeleteBill(ctx, me, in.BillID); err != nil {
			return saveBillOut{}, err
		}
		return saveBillOut{Deleted: true}, nil
	}
	if err != nil {
		return saveBillOut{}, err
	}
	if !v.Rights.See {
		return saveBillOut{OutOfSight: true}, nil
	}
	return saveBillOut{Bill: toBillOut(v)}, nil
}

// scheduledOn is the due date that change_due and remove_due name.
func (in saveBillIn) scheduledOn() (time.Time, error) {
	if in.ScheduledOn == "" {
		return time.Time{}, toolMessage("scheduled_on: Choose the due date.")
	}
	return dateArg("scheduled_on", in.ScheduledOn)
}

// billInput reads the fields of a bill over cur, the bill as it is.
func (in saveBillIn) billInput(cur accounts.BillInput) (accounts.BillInput, error) {
	out := cur
	out.Name, out.Repeat = cmp.Or(in.Name, cur.Name), cmp.Or(bills.Repeat(in.Repeat), cur.Repeat)
	expected, err := optDollarsArg("expected", in.Expected)
	if err != nil {
		return out, err
	}
	if expected != nil {
		out.Expected = *expected
	}
	if out.Actual, err = optDollarsArg("actual", in.Actual); err != nil {
		return out, err
	}
	if in.FirstOn != "" {
		if out.FirstOn, err = dateArg("first_on", in.FirstOn); err != nil {
			return out, err
		}
	}
	if id := in.PaidFromAccountID; id != nil {
		out.PaidFrom = accountOrNone(*id)
	}
	return out, nil
}

// accountOrNone reads an account argument for which 0 is no account.
func accountOrNone(id int64) *int64 {
	if id == 0 {
		return nil
	}
	return &id
}

// splits reports whether in says how a group splits the bill.
func (in saveBillIn) splits() bool {
	return in.GroupID != 0 || in.BillTypeID != nil || in.PayerID != nil || in.Portions != nil
}

func (e env) addBill(ctx context.Context, in saveBillIn) (accounts.BillView, error) {
	bi, err := in.billInput(accounts.BillInput{})
	if err != nil {
		return accounts.BillView{}, err
	}
	if in.splits() {
		portions, err := portionsArg(in.Portions)
		if err != nil {
			return accounts.BillView{}, err
		}
		bi.Split = &splits.SplitInput{GroupID: in.GroupID, Portions: portions}
		if in.BillTypeID != nil {
			bi.Split.BillTypeID = *in.BillTypeID
		}
		if in.PayerID != nil {
			bi.Split.Payer = money.PersonID(*in.PayerID)
		}
	}
	if in.TransactionID != 0 {
		if bi.Actual != nil {
			return accounts.BillView{}, toolMessage("actual: The transaction sets what was paid. Leave it out.")
		}
		return e.d.Accounts.CreateBillFromTransaction(ctx, e.p.PersonID, in.TransactionID, bi)
	}
	return e.d.Accounts.CreateBill(ctx, e.p.PersonID, bi)
}

// changeBill changes what in gives of a bill. The revision in the arguments is that
// of the bill the person was shown, so the service refuses the change when the bill
// is another one by now.
func (e env) changeBill(ctx context.Context, in saveBillIn) (accounts.BillView, error) {
	me := e.p.PersonID
	if in.Revision == nil {
		return accounts.BillView{}, toolMessage("revision: Send the revision of the bill you were shown.")
	}
	v, _, err := e.d.Accounts.GetBill(ctx, me, in.BillID)
	if err != nil {
		return accounts.BillView{}, err
	}
	cur := accounts.BillInput{Name: v.Name, FirstOn: v.Schedule.First, Repeat: v.Schedule.Repeat, PaidFrom: v.PaidFrom, Revision: *in.Revision}
	if v.Expected != nil {
		cur.Expected = *v.Expected
	}
	bi, err := in.billInput(cur)
	if err != nil {
		return accounts.BillView{}, err
	}
	// The amount that the bill has is not one in the new account's currency. An account
	// the person cannot see is for the service to refuse.
	if v.Can.PickPaidFrom && v.Split == nil && in.Expected == "" && bi.PaidFrom != nil {
		if a, err := e.d.Accounts.GetAccount(ctx, me, *bi.PaidFrom); err == nil && a.Currency != v.Currency {
			return accounts.BillView{}, toolMessage(fmt.Sprintf("expected: The bill is in %s and this account in %s. Give the amount in %s.",
				v.Currency, a.Currency, a.Currency))
		}
	}
	return e.d.Accounts.UpdateBill(ctx, me, in.BillID, bi)
}

func (e env) changeBillDue(ctx context.Context, in saveBillIn) (saveBillOut, error) {
	on, err := in.scheduledOn()
	if err != nil {
		return saveBillOut{}, err
	}
	d := accounts.DueInput{ClearActual: in.ClearActual, Closed: in.Handled, Comment: in.Comment}
	if d.On, err = optDateArg("due_on", in.DueOn); err != nil {
		return saveBillOut{}, err
	}
	if d.Expected, err = optDollarsArg("expected", in.Expected); err != nil {
		return saveBillOut{}, err
	}
	if d.Actual, err = optDollarsArg("actual", in.Actual); err != nil {
		return saveBillOut{}, err
	}
	if d.Split, err = entryChangeArg(in.BillTypeID, in.PayerID, in.Portions); err != nil {
		return saveBillOut{}, err
	}
	got, err := e.d.Accounts.UpdateDue(ctx, e.p.PersonID, in.BillID, on, d)
	if err != nil {
		return saveBillOut{}, err
	}
	out := toBillDueOut(got, namesOf(got.People))
	return saveBillOut{Due: &out}, nil
}

// entryChangeArg reads how one payment of a group's month is split.
func entryChangeArg(billTypeID, payerID *int64, in []portionIn) (splits.EntryChange, error) {
	portions, err := portionsArg(in)
	out := splits.EntryChange{BillTypeID: billTypeID, Portions: portions}
	if payerID != nil {
		payer := money.PersonID(*payerID)
		out.Payer = &payer
	}
	return out, err
}
