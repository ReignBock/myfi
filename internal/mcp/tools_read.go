package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/api"
	"github.com/ReignBock/myfi/internal/auth"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
	"github.com/ReignBock/myfi/internal/splits"
)

// dateOnly is how tools write a date.
const dateOnly = time.DateOnly

// personOut is a person, by ID and name.
type personOut struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// accountOut is an account in a list. Amounts are dollar strings.
type accountOut struct {
	ID           int64      `json:"id"`
	Name         string     `json:"name" jsonschema:"the name people see"`
	Kind         string     `json:"kind" jsonschema:"checking, savings, card, loan, or promotion"`
	LoanType     string     `json:"loan_type,omitempty" jsonschema:"a loan's type: mortgage, auto, student, personal or other; missing until chosen"`
	OwnerID      int64      `json:"owner_id"`
	OwnerName    string     `json:"owner_name"`
	BankName     string     `json:"bank_name,omitempty"`
	BankSite     string     `json:"bank_site,omitempty" jsonschema:"the bank's website from SimpleFIN"`
	LoginLink    string     `json:"login_link,omitempty" jsonschema:"the login page someone saved for the account"`
	Currency     string     `json:"currency"`
	Manual       bool       `json:"manual" jsonschema:"true for a manual account, false for one synced from a bank"`
	Hidden       bool       `json:"hidden"`
	Balance      string     `json:"balance" jsonschema:"dollars, such as 1234.56; positive is money in the account, negative is owed"`
	BalanceOn    string     `json:"balance_on,omitempty" jsonschema:"the date of the balance, YYYY-MM-DD"`
	Predicted    bool       `json:"predicted" jsonschema:"true when the balance is a prediction, not a bank figure"`
	Starting     string     `json:"starting_balance,omitempty" jsonschema:"the balance a manual account was added with, in dollars; missing on a synced account"`
	StartingOn   string     `json:"starting_on,omitempty" jsonschema:"the date of starting_balance, YYYY-MM-DD"`
	Earlier      string     `json:"earlier_balance,omitempty" jsonschema:"a synced account's balance in dollars before the transactions myFi holds; missing when they make the whole balance"`
	EarlierOn    string     `json:"earlier_on,omitempty" jsonschema:"the date of the earliest transaction, YYYY-MM-DD"`
	Available    string     `json:"available,omitempty" jsonschema:"dollars the bank says are available"`
	LastSyncedAt *time.Time `json:"last_synced_at,omitempty"`
	Rights       string     `json:"rights" jsonschema:"your rights on the account: owner, edit, or view"`
}

// dueOut is an amount due on the overview.
type dueOut struct {
	AccountID     int64  `json:"account_id"`
	AccountName   string `json:"account_name"`
	Kind          string `json:"kind"`
	DueOn         string `json:"due_on" jsonschema:"YYYY-MM-DD"`
	FinanceDay    string `json:"finance_day,omitempty" jsonschema:"the finance day the payment belongs to, YYYY-MM-DD"`
	Amount        string `json:"amount" jsonschema:"dollars due, positive"`
	Paid          string `json:"paid" jsonschema:"dollars paid toward it so far, positive"`
	Planned       string `json:"planned,omitempty" jsonschema:"dollars the person plans to pay on a card"`
	Covered       bool   `json:"covered" jsonschema:"true when the payments made cover the amount"`
	Overdue       bool   `json:"overdue"`
	Handled       bool   `json:"handled" jsonschema:"true when someone marked a past due date paid another way"`
	Settled       bool   `json:"settled,omitempty" jsonschema:"true when a group shares it and has settled its month: unmark_handled is refused until the month is reopened"`
	Moved         bool   `json:"moved,omitempty" jsonschema:"true when handled came with a bill that moved to this account and such a bill still has this month: unmark_handled is refused"`
	Movable       bool   `json:"movable,omitempty" jsonschema:"get_account: true when it is past and paid, and mark_handled takes its payment off it, so that the payment can count for another due date"`
	OverdueSince  string `json:"overdue_since,omitempty" jsonschema:"the oldest due date this item holds, YYYY-MM-DD: the open past ones of a card whose full balance goes out are one item, the newest, with what is left of them all"`
	SinceOn       string `json:"since_on" jsonschema:"where the item's transactions start: the newest linked payment on or before due_on, else the due date before it, YYYY-MM-DD"`
	Predicted     bool   `json:"predicted" jsonschema:"true when the amount is a prediction"`
	Payoff        bool   `json:"payoff,omitempty" jsonschema:"true for a 0% promotion's payoff: due_on is its payoff date and amount what is left to pay off then"`
	PromotionID   *int64 `json:"promotion_id,omitempty" jsonschema:"the promotion inside a card that a payoff is for"`
	PromotionName string `json:"promotion_name,omitempty" jsonschema:"the name of the promotion inside a card that a payoff is for"`
	OnFinanceDay  bool   `json:"on_finance_day,omitempty" jsonschema:"true for the extra payment of a card whose full balance goes out every finance day: due_on is that finance day, and it is never overdue"`
}

// connectionOut is a bank connection. It never holds a credential.
type connectionOut struct {
	ID              int64      `json:"id"`
	Connected       bool       `json:"connected"`
	LastSyncedAt    *time.Time `json:"last_synced_at,omitempty"`
	HistoryComplete bool       `json:"history_complete"`
}

// attentionOut is one item that needs the person's attention.
type attentionOut struct {
	Kind         string    `json:"kind" jsonschema:"error, kind, disconnected, promotion (a 0% promotion near its payoff or end date, or ended, with a balance left), rate (the newest interest payment on a synced savings account suggests its rate changed), or shortfall (a savings account does not hold every 0% promotion it pays off, other than those with their own promotion warning and those a depositRaise covers; it names the first short payoff in promotion_name, amount and payoff_on; dismiss it with save_savings dismiss_shortfall_warning), due (a past amount due is not covered), difference (a matched charge differs from its expected amount and has no answer), predictions (estimated balances to confirm), details (a card, loan or promotion has no details), latePay (pay has not arrived), link (a transaction may be a transfer or pay a bill, and has no suggestion), or bill (a due date of a bill passed and it is not paid; for a split bill only its payer gets it), depositRaise (a larger savings deposit covers the promotions of a savings account) or depositCorrect (the same amount went into a savings account in each of the last finance-day periods, and it is not the savings deposit); for these two, set amount with set_savings_deposit, or hide it with its action dismiss. Links with a suggestion are not here"`
	Level        string    `json:"level" jsonschema:"alert: something went wrong or a date passed; warning: anything else that waits on the person"`
	ConnectionID *int64    `json:"connection_id,omitempty"`
	AccountID    *int64    `json:"account_id,omitempty"`
	AccountName  string    `json:"account_name,omitempty"`
	Code         string    `json:"code"`
	Message      string    `json:"message"`
	At           time.Time `json:"at"`

	PromotionName string `json:"promotion_name,omitempty" jsonschema:"promotion and shortfall (its first short payoff): the promotion's name"`
	PromotionID   *int64 `json:"promotion_id,omitempty" jsonschema:"promotion and shortfall (its first short payoff): the promotion inside a card; missing for a promotion account"`
	Amount        string `json:"amount,omitempty" jsonschema:"promotion: dollars left to pay, the payoff and the overdue payments or, without a payoff date, the remaining balance; missing when not known. shortfall: dollars the payoff account lacks for its first short payoff. depositRaise and depositCorrect: dollars of the savings deposit to set"`
	Overdue       string `json:"overdue,omitempty" jsonschema:"promotion: dollars of amount in overdue payments; missing when none are"`
	OverdueSince  string `json:"overdue_since,omitempty" jsonschema:"due: the oldest due date this item holds, YYYY-MM-DD: the open past ones of a card whose full balance goes out are one item, the newest, with what is left of them all"`
	Currency      string `json:"currency,omitempty" jsonschema:"due, difference, latePay, link and bill: the currency of amount and expected; they are dollars only when it is USD"`
	AmountUnknown bool   `json:"amount_unknown,omitempty" jsonschema:"promotion: true when the promotion has neither a balance nor a purchase amount, so amount is not known"`
	Predicted     bool   `json:"predicted,omitempty" jsonschema:"promotion: true when amount is an estimate. shortfall: true when the first short payoff's result rests on a predicted figure. depositRaise and depositCorrect: true when amount rests on one, or on an amount not known"`
	PayoffOn      string `json:"payoff_on,omitempty" jsonschema:"promotion: the payoff date, YYYY-MM-DD. shortfall: the first short payoff's payoff date, else its end date"`
	EndOn         string `json:"end_on,omitempty" jsonschema:"promotion: the day the 0% rate ends, YYYY-MM-DD"`
	BackInterest  string `json:"back_interest,omitempty" jsonschema:"promotion: dollars of interest charged back to the purchase date if a balance is left at the end"`
	Ended         bool   `json:"ended,omitempty" jsonschema:"promotion: true when the end date has passed; dismiss it with plan_payment"`

	TransactionID *int64 `json:"transaction_id,omitempty" jsonschema:"rate: the interest payment; dismiss its warning with save_savings dismiss_rate_warning"`
	InterestOn    string `json:"interest_on,omitempty" jsonschema:"rate: the interest payment's date, YYYY-MM-DD"`
	ImpliedRate   string `json:"implied_rate,omitempty" jsonschema:"rate: the APY in percent the interest suggests, an estimate"`
	Estimated     bool   `json:"estimated,omitempty" jsonschema:"rate: always true; implied_rate is myFi's estimate, not the bank's figure"`
	TypedRate     string `json:"typed_rate,omitempty" jsonschema:"rate: the typed APY in percent over the period, each rate weighted by its days"`
	RateFrom      string `json:"rate_from,omitempty" jsonschema:"rate: the day after the previous interest payment; a rate set from this date covers the period and clears the warning"`
	CanEdit       bool   `json:"can_edit,omitempty" jsonschema:"rate: true when the caller has edit rights on the account, so may set the rate with save_savings"`

	TotalShort          string `json:"total_short,omitempty" jsonschema:"shortfall: dollars the payoff accounts lack across every short payoff the warning counts"`
	ShortCount          int    `json:"short_count,omitempty" jsonschema:"shortfall: how many short payoffs the warning counts"`
	TotalShortPredicted bool   `json:"total_short_predicted,omitempty" jsonschema:"shortfall: true when the result of a short payoff is predicted"`
	SavingsAccountID    *int64 `json:"savings_account_id,omitempty" jsonschema:"the payoff account: for shortfall of its first short payoff, for promotion with savings_checked; get_savings with coverage true lists every payoff"`
	SavingsAccountName  string `json:"savings_account_name,omitempty" jsonschema:"the name of savings_account_id"`
	SavingsChecked      bool   `json:"savings_checked,omitempty" jsonschema:"promotion: true when you see the payoff account and the payoff's amount is known; savings_short then says what that account lacks for it"`
	SavingsShort        string `json:"savings_short,omitempty" jsonschema:"promotion, with savings_checked: dollars the payoff account lacks for this payoff; 0.00 when it covers it"`

	Name          string `json:"name,omitempty" jsonschema:"due (a payoff inside a card), difference, latePay, link and bill: what it is about"`
	On            string `json:"on,omitempty" jsonschema:"due, latePay and bill: when it was due; difference and link: when the transaction posted, YYYY-MM-DD"`
	Expected      string `json:"expected,omitempty" jsonschema:"difference: the amount expected, in currency; amount is what the charge was. depositRaise and depositCorrect: dollars of the savings deposit as it is now; missing without one"`
	FromAccountID *int64 `json:"from_account_id,omitempty" jsonschema:"depositRaise and depositCorrect: the checking account the savings deposit comes from, or without a deposit the one the money came from; missing when that is not known"`
	Payoff        bool   `json:"payoff,omitempty" jsonschema:"due: true for a 0% promotion's payoff"`
	Count         int    `json:"count,omitempty" jsonschema:"predictions: how many balances to confirm. depositRaise: how many promotions the larger deposit covers"`
	BillID        *int64 `json:"bill_id,omitempty" jsonschema:"bill: the bill"`
	ScheduledOn   string `json:"scheduled_on,omitempty" jsonschema:"bill: the due date's date on the bill's schedule, YYYY-MM-DD, which link_transaction takes"`
	GroupID       *int64 `json:"group_id,omitempty" jsonschema:"bill: the group that splits it, missing when none does"`
	EntryID       *int64 `json:"entry_id,omitempty" jsonschema:"bill: the split of this due date in its group, which get_month takes; missing when no group splits it or it is not made yet"`
}

func toAttentionOut(a accounts.Attention) attentionOut {
	out := attentionOut{Kind: a.Kind, ConnectionID: a.ConnectionID, AccountID: a.AccountID, AccountName: a.AccountName,
		Code: a.Code, Message: a.Message, At: a.At, Level: a.Level, SavingsAccountID: a.SavingsAccountID, SavingsAccountName: a.SavingsAccountName}
	switch a.Kind {
	case accounts.KindAttentionDue, accounts.KindAttentionDifference, accounts.KindAttentionLatePay, accounts.KindAttentionLink,
		accounts.KindAttentionBill:
		out.Name, out.On, out.Amount, out.Currency = a.Name, dateOf(a.On), money.FormatDollars(a.Amount), a.Currency
		out.TransactionID, out.PromotionID, out.Payoff, out.Predicted = a.TransactionID, a.PromotionID, a.Payoff, a.Predicted
		out.BillID, out.ScheduledOn, out.GroupID, out.EntryID = a.BillID, dateOf(a.ScheduledOn), a.GroupID, a.EntryID
		out.OverdueSince = dateOf(a.OverdueSince)
		if a.Kind == accounts.KindAttentionDifference {
			out.Expected = money.FormatDollars(a.Expected)
		}
		return out
	case accounts.KindAttentionPredictions:
		out.Count = a.Count
		return out
	case accounts.KindAttentionDepositRaise, accounts.KindAttentionDepositCorrect:
		out.Amount, out.Count, out.Predicted, out.FromAccountID = money.FormatDollars(a.Amount), a.Count, a.Predicted, a.FromAccountID
		if a.Expected > 0 { // 0 without a deposit
			out.Expected = money.FormatDollars(a.Expected)
		}
		return out
	}
	if a.Kind == accounts.KindAttentionRate {
		out.TransactionID, out.InterestOn, out.RateFrom = a.TransactionID, dateOf(a.InterestOn), dateOf(a.RateFrom)
		out.ImpliedRate, out.TypedRate = money.FormatPercent(a.ImpliedBP), money.FormatPercent(a.TypedBP)
		out.CanEdit, out.Estimated = a.CanEdit, true
		return out
	}
	if a.Kind == accounts.KindAttentionShortfall {
		// The service carries the first short payoff's promotion name in Message
		// and what its payoff account lacks for it in Amount.
		out.PromotionName, out.PromotionID, out.Predicted = a.Message, a.PromotionID, a.Predicted
		out.Amount, out.PayoffOn = money.FormatDollars(a.Amount), dateOf(a.PayoffOn)
		out.TotalShort, out.ShortCount = money.FormatDollars(a.TotalShort), a.ShortCount
		out.TotalShortPredicted = a.TotalShortPredicted
		return out
	}
	if a.Kind != accounts.KindAttentionPromotion {
		return out
	}
	if a.SavingsChecked {
		out.SavingsChecked, out.SavingsShort = true, money.FormatDollars(a.SavingsShort)
	}
	// The service carries the promotion's name in Message.
	out.PromotionName, out.PromotionID, out.Predicted = a.Message, a.PromotionID, a.Predicted
	out.PayoffOn, out.EndOn, out.BackInterest = dateOf(a.PayoffOn), dateOf(a.EndOn), dollarsOf(a.BackInterest)
	out.Ended, out.AmountUnknown = a.Ended, a.AmountUnknown
	if !a.AmountUnknown {
		out.Amount = money.FormatDollars(a.Amount)
	}
	if a.Overdue > 0 {
		out.Overdue = money.FormatDollars(a.Overdue)
	}
	return out
}

type overviewIn struct {
	View string `json:"view,omitempty" jsonschema:"ours (the default): every account you can see; mine: only your own accounts"`
}

type overviewOut struct {
	You                personOut        `json:"you"`
	Today              string           `json:"today" jsonschema:"today in myFi's time zone, YYYY-MM-DD"`
	TimeZone           string           `json:"time_zone"`
	People             []personOut      `json:"people" jsonschema:"everyone who can be added to a split group"`
	View               string           `json:"view"`
	Cash               string           `json:"cash" jsonschema:"dollars in checking and savings, US dollar accounts only"`
	Due                []dueOut         `json:"due" jsonschema:"what is due by the current finance day, and everything overdue"`
	Deposits           []depositStepOut `json:"deposits" jsonschema:"your own savings deposits on the current finance day, from an account in the view; empty without finance days"`
	LeftAfterDue       string           `json:"left_after_due" jsonschema:"dollars of cash left after paying what is due, also by a payment typed for a later day, and setting aside what is left of deposits"`
	LeftAfterPredicted bool             `json:"left_after_due_predicted" jsonschema:"true when a predicted amount is part of left_after_due"`
	CriticalDebt       debtGroupOut     `json:"critical_debt" jsonschema:"cards, and 0% promotions (accounts or inside a card) that end within 3 months or have ended"`
	LongTermDebt       debtGroupOut     `json:"long_term_debt" jsonschema:"loans, and 0% promotions that end more than 3 months from today or have no end date"`
	Accounts           []accountOut     `json:"accounts"`
	FinanceDays        []int            `json:"finance_days" jsonschema:"days of the month the person sits down and does their finances, not paydays; empty when not set"`
	Connections        []connectionOut  `json:"connections" jsonschema:"your own bank connections"`
	NeedsAttention     []attentionOut   `json:"needs_attention"`
	AttentionPartial   bool             `json:"needs_attention_incomplete" jsonschema:"true when what the finance day asks could not be worked out: an empty needs_attention does not mean that nothing waits"`
}

type debtGroupOut struct {
	Total     string        `json:"total" jsonschema:"dollars the US dollar items owe; one in credit or with an amount not known adds nothing"`
	Predicted bool          `json:"predicted" jsonschema:"true when a predicted amount is part of total, or a US dollar promotion's amount is not known"`
	Items     []debtItemOut `json:"items"`
}

type debtItemOut struct {
	AccountID   int64  `json:"account_id" jsonschema:"the account; for a promotion inside a card, the card"`
	PromotionID *int64 `json:"promotion_id,omitempty" jsonschema:"card_promotion only: the promotion inside the card"`
	Name        string `json:"name" jsonschema:"the account's name, or for a promotion inside a card \"<promotion> on <card>\""`
	Kind        string `json:"kind" jsonschema:"card, loan, promotion (a 0% promotion account) or card_promotion (a 0% promotion inside a card)"`
	Owed        string `json:"owed,omitempty" jsonschema:"dollars owed today, positive; 0.00 when in credit; a card owes what it owes outside its promotions; left out when a promotion's amount is not known"`
	Predicted   bool   `json:"predicted" jsonschema:"true when a predicted amount is part of owed"`
	EndOn       string `json:"end_on,omitempty" jsonschema:"a promotion's end date, YYYY-MM-DD"`
	Currency    string `json:"currency" jsonschema:"only US dollar items count in total"`
	Rights      string `json:"rights"`
	OwnerName   string `json:"owner_name"`
}

func toDebtGroupOut(g accounts.DebtGroup) debtGroupOut {
	out := debtGroupOut{Total: money.FormatDollars(g.Total), Predicted: g.Predicted, Items: make([]debtItemOut, 0, len(g.Items))}
	for _, d := range g.Items {
		kind := d.Kind
		if kind == accounts.DebtCardPromotion {
			kind = "card_promotion"
		}
		item := debtItemOut{AccountID: d.AccountID, PromotionID: d.PromotionID, Name: d.Name, Kind: kind,
			Predicted: d.Predicted, EndOn: dateOf(d.EndOn), Currency: d.Currency, Rights: string(d.Rights), OwnerName: d.OwnerName}
		if d.Known {
			item.Owed = money.FormatDollars(d.Owed)
		}
		out.Items = append(out.Items, item)
	}
	return out
}

var overviewTool = Tool{
	Name:     "overview",
	Ops:      []string{"getMe", "listPeople", "getOverview", "listAccounts", "getFinanceDays", "listConnections", "listAttention"},
	Register: registerOverview,
}

func registerOverview(s *sdk.Server, e env, t Tool) {
	readTool(s, e, t, &sdk.Tool{
		Title: "Overview",
		Description: "Start here. Shows who you are, today's date, the people in the family, cash on hand, " +
			"what is due by the current finance day, your savings deposits to set aside, critical and long term debt, every account you can see with its ID and balance, " +
			"your finance days, your bank connections, and what needs attention. " +
			"Amounts are dollar strings such as \"1234.56\". Balances keep the bank's sign: " +
			"positive is money in the account, negative is owed on a card or loan. Due amounts are positive.",
	}, e.overview)
}

func (e env) overview(ctx context.Context, in overviewIn) (overviewOut, error) {
	me := e.p.PersonID
	view := accounts.ViewOurs
	if in.View != "" {
		view = accounts.View(in.View)
	}
	o, err := e.d.Accounts.Overview(ctx, me, view)
	if err != nil {
		return overviewOut{}, err
	}
	you, err := e.d.Splits.Me(ctx, me)
	if err != nil {
		return overviewOut{}, err
	}
	people, err := e.d.Splits.ListPeople(ctx, me)
	if err != nil {
		return overviewOut{}, err
	}
	// The account list holds hidden accounts for their owner, which the
	// overview's totals leave out.
	accts, err := e.d.Accounts.ListAccounts(ctx, me, view)
	if err != nil {
		return overviewOut{}, err
	}
	days, err := e.d.Accounts.FinanceDays(ctx, me)
	if err != nil {
		return overviewOut{}, err
	}
	conns, err := e.d.Accounts.Connections(ctx, me)
	if err != nil {
		return overviewOut{}, err
	}

	loc := e.d.Splits.Location()
	out := overviewOut{
		You:                personOut{ID: int64(you.ID), Name: you.Name},
		Today:              e.d.Splits.Now().In(loc).Format(dateOnly),
		TimeZone:           loc.String(),
		People:             make([]personOut, 0, len(people)),
		View:               string(view),
		Cash:               money.FormatDollars(o.Cash),
		Due:                make([]dueOut, 0, len(o.Due)),
		Deposits:           toDepositStepsOut(o.Deposits),
		LeftAfterDue:       money.FormatDollars(o.LeftAfter),
		LeftAfterPredicted: o.LeftAfterPredicted,
		CriticalDebt:       toDebtGroupOut(o.CriticalDebt),
		LongTermDebt:       toDebtGroupOut(o.LongTermDebt),
		Accounts:           make([]accountOut, 0, len(accts)),
		FinanceDays:        append([]int{}, days...),
		Connections:        make([]connectionOut, 0, len(conns)),
		NeedsAttention:     make([]attentionOut, 0, len(o.Attention.Items)),
		AttentionPartial:   o.Attention.Incomplete,
	}
	for _, p := range people {
		out.People = append(out.People, personOut{ID: int64(p.ID), Name: p.Name})
	}
	for _, d := range o.Due {
		out.Due = append(out.Due, toDueOut(d))
	}
	for _, a := range accts {
		out.Accounts = append(out.Accounts, toAccountOut(a))
	}
	for _, c := range conns {
		out.Connections = append(out.Connections, connectionOut{ID: c.ID, Connected: c.Connected,
			LastSyncedAt: c.LastSyncedAt, HistoryComplete: c.BackfillDone})
	}
	for _, a := range o.Attention.Items {
		out.NeedsAttention = append(out.NeedsAttention, toAttentionOut(a))
	}
	return out, nil
}

func toAccountOut(a accounts.Account) accountOut {
	out := accountOut{ID: a.ID, Name: a.ShownName(), Kind: a.Kind, OwnerID: int64(a.OwnerID), OwnerName: a.OwnerName,
		BankName: a.BankName, Currency: a.Currency, Manual: a.Manual, Hidden: a.Hidden,
		Balance: money.FormatDollars(a.Balance), Predicted: a.Predicted, LastSyncedAt: a.LastSyncedAt,
		Rights: string(a.Rights)}
	if a.LoanType != nil {
		out.LoanType = *a.LoanType
	}
	if a.BankSite != nil {
		out.BankSite = *a.BankSite
	}
	if a.LoginLink != nil {
		out.LoginLink = *a.LoginLink
	}
	if !a.BalanceOn.IsZero() {
		out.BalanceOn = a.BalanceOn.Format(dateOnly)
	}
	if !a.StartingOn.IsZero() {
		out.Starting, out.StartingOn = money.FormatDollars(a.StartingBalance), a.StartingOn.Format(dateOnly)
	}
	if !a.EarlierOn.IsZero() {
		out.Earlier, out.EarlierOn = money.FormatDollars(a.EarlierBalance), a.EarlierOn.Format(dateOnly)
	}
	if a.Available != nil {
		out.Available = money.FormatDollars(*a.Available)
	}
	return out
}

func toDueOut(d accounts.Due) dueOut {
	out := dueOut{AccountID: d.AccountID, AccountName: d.AccountName, Kind: d.Kind, DueOn: d.DueOn.Format(dateOnly),
		Amount: money.FormatDollars(d.Amount), Paid: money.FormatDollars(d.Paid), Covered: d.Covered,
		Overdue: d.Overdue, Handled: d.Handled, Settled: d.Settled, Moved: d.Moved, Movable: d.Movable, Predicted: d.Predicted, SinceOn: d.SinceOn.Format(dateOnly), OverdueSince: dateOf(d.OverdueSince),
		Payoff: d.Payoff, PromotionID: d.PromotionID, PromotionName: d.PromotionName, OnFinanceDay: d.OnFinanceDay}
	if d.HasFinanceDay {
		out.FinanceDay = d.FinanceDay.Format(dateOnly)
	}
	if d.Planned != nil {
		out.Planned = money.FormatDollars(*d.Planned)
	}
	return out
}

// names maps person IDs to names.
type names map[money.PersonID]string

func namesOf(ms []splits.Member) names {
	out := names{}
	for _, m := range ms {
		out[m.ID] = m.Name
	}
	return out
}

func peopleOut(ms []splits.Member) []personOut {
	out := make([]personOut, 0, len(ms))
	for _, m := range ms {
		out = append(out, personOut{ID: int64(m.ID), Name: m.Name})
	}
	return out
}

// portionOut is one person's share of a bill or bill type.
type portionOut struct {
	PersonID   int64  `json:"person_id"`
	PersonName string `json:"person_name,omitempty"`
	Percent    string `json:"percent" jsonschema:"the person's share in percent, such as 50.00"`
}

func portionsOut(ps []money.Portion, n names) []portionOut {
	out := make([]portionOut, 0, len(ps))
	for _, p := range ps {
		out = append(out, portionOut{PersonID: int64(p.Person), PersonName: n[p.Person],
			Percent: money.FormatPercent(money.RateBP(p.BP))})
	}
	return out
}

// groupOut is a split group.
type groupOut struct {
	ID           int64       `json:"id"`
	Name         string      `json:"name"`
	Members      []personOut `json:"members"`
	CurrentMonth string      `json:"current_month" jsonschema:"the month to work on, YYYY-MM: the earliest unsettled month with bills"`
}

func toGroupOut(g splits.Group) groupOut {
	return groupOut{ID: g.ID, Name: g.Name, Members: peopleOut(g.Members), CurrentMonth: g.CurrentMonth.String()}
}

type billTypeOut struct {
	ID       int64        `json:"id"`
	Name     string       `json:"name"`
	Portions []portionOut `json:"portions" jsonschema:"the default split of a new bill of this type"`
	Archived bool         `json:"archived"`
	UseCount int          `json:"use_count" jsonschema:"how many splits use this type; the split of a bill that repeats counts once"`
}

type getGroupIn struct {
	GroupID *int64 `json:"group_id,omitempty" jsonschema:"the group to show; leave out to list your groups"`
}

type getGroupOut struct {
	Groups    []groupOut    `json:"groups,omitzero" jsonschema:"your groups, when no group_id is given"`
	Group     *groupOut     `json:"group,omitempty"`
	BillTypes []billTypeOut `json:"bill_types,omitzero"`
}

var getGroupTool = Tool{
	Name:     "get_group",
	Ops:      []string{"listGroups", "getGroup", "listBillTypes"},
	Register: registerGetGroup,
}

func registerGetGroup(s *sdk.Server, e env, t Tool) {
	readTool(s, e, t, &sdk.Tool{
		Title: "Split groups",
		Description: "Without group_id, lists your bill splitting groups with their IDs, members and current month. " +
			"With group_id, shows that group with its bill types (each with its default split in percent). " +
			"Amounts are positive dollar strings such as \"45.50\".",
	}, e.getGroup)
}

func (e env) getGroup(ctx context.Context, in getGroupIn) (getGroupOut, error) {
	me := e.p.PersonID
	if in.GroupID == nil {
		gs, err := e.d.Splits.ListGroups(ctx, me)
		if err != nil {
			return getGroupOut{}, err
		}
		out := getGroupOut{Groups: make([]groupOut, 0, len(gs))}
		for _, g := range gs {
			out.Groups = append(out.Groups, toGroupOut(g))
		}
		return out, nil
	}
	id := *in.GroupID
	g, err := e.d.Splits.GetGroup(ctx, me, id)
	if err != nil {
		return getGroupOut{}, err
	}
	types, err := e.d.Splits.ListBillTypes(ctx, me, id)
	if err != nil {
		return getGroupOut{}, err
	}
	n := namesOf(g.Members)
	group := toGroupOut(g)
	out := getGroupOut{Group: &group, BillTypes: make([]billTypeOut, 0, len(types))}
	for _, bt := range types {
		out.BillTypes = append(out.BillTypes, billTypeOut{ID: bt.ID, Name: bt.Name, Portions: portionsOut(bt.Portions, n),
			Archived: bt.Archived, UseCount: bt.UseCount})
	}
	return out, nil
}

type transferOut struct {
	FromPersonID   int64  `json:"from_person_id"`
	FromPersonName string `json:"from_person_name,omitempty"`
	ToPersonID     int64  `json:"to_person_id"`
	ToPersonName   string `json:"to_person_name,omitempty"`
	Amount         string `json:"amount" jsonschema:"dollars to pay, positive"`
}

func transfersOut(ts []money.Transfer, n names) []transferOut {
	out := make([]transferOut, 0, len(ts))
	for _, t := range ts {
		out = append(out, transferOut{FromPersonID: int64(t.From), FromPersonName: n[t.From], ToPersonID: int64(t.To),
			ToPersonName: n[t.To], Amount: money.FormatDollars(t.Amount)})
	}
	return out
}

type monthSummaryOut struct {
	Month         string        `json:"month" jsonschema:"YYYY-MM"`
	Settled       bool          `json:"settled"`
	BillCount     int           `json:"bill_count"`
	OverdueCount  int           `json:"overdue_count"`
	SettledAt     *time.Time    `json:"settled_at,omitempty"`
	SettledByID   *int64        `json:"settled_by_id,omitempty"`
	SettledByName string        `json:"settled_by_name,omitempty"`
	Transfers     []transferOut `json:"transfers,omitzero" jsonschema:"the transfers recorded when the month was settled"`
}

type billLinkOut struct {
	TransactionID *int64 `json:"transaction_id,omitempty"`
	PostedOn      string `json:"posted_on" jsonschema:"YYYY-MM-DD"`
	Amount        string `json:"amount" jsonschema:"what the transaction spent, positive, in the currency of what it pays"`
	Description   string `json:"description"`
	AccountName   string `json:"account_name"`
	Automatic     bool   `json:"automatic" jsonschema:"true when auto-confirm made the link"`
}

// entryOut is a payment in a group's month: a due date of a split bill, or a
// transaction split alone.
type entryOut struct {
	EntryID       int64         `json:"entry_id" jsonschema:"the payment's ID in the group's month; not a bill's ID"`
	GroupID       int64         `json:"group_id"`
	BillID        *int64        `json:"bill_id,omitempty" jsonschema:"the bill it is a due date of; missing for a transaction split alone and for a bill you cannot see"`
	ScheduledOn   string        `json:"scheduled_on,omitempty" jsonschema:"with bill_id: the due date's date on the bill's schedule, YYYY-MM-DD, which link_transaction takes"`
	TransactionID *int64        `json:"transaction_id,omitempty" jsonschema:"the transaction split alone, when you can see its account"`
	AccountID     *int64        `json:"account_id,omitempty" jsonschema:"the account of transaction_id"`
	Name          string        `json:"name"`
	BillTypeID    int64         `json:"bill_type_id"`
	BillTypeName  string        `json:"bill_type_name"`
	PayerID       int64         `json:"payer_id"`
	PayerName     string        `json:"payer_name,omitempty"`
	Date          string        `json:"date" jsonschema:"when it is due, YYYY-MM-DD"`
	Month         string        `json:"month" jsonschema:"the month it counts in, YYYY-MM"`
	Expected      string        `json:"expected,omitempty" jsonschema:"dollars expected, positive"`
	Actual        string        `json:"actual,omitempty" jsonschema:"dollars paid, positive; missing until it is paid"`
	Comment       string        `json:"comment,omitempty"`
	Portions      []portionOut  `json:"portions"`
	Overdue       bool          `json:"overdue"`
	Links         []billLinkOut `json:"links,omitzero" jsonschema:"the transactions that pay it"`
	Settled       bool          `json:"settled,omitempty" jsonschema:"with entry_id: true when its month is settled"`
	Can           []string      `json:"can,omitzero" jsonschema:"with entry_id: what save_split_entry may do now: change (bill_type_id and portions), payer (payer_id), text (name and comment), amount (date, actual and clear_actual), remove. Empty for a due date of a running split, which changes with save_bill change_due"`
}

func toEntryOut(b splits.Entry, t accounts.EntryTarget, n names) entryOut {
	return entryOut{EntryID: b.ID, GroupID: b.GroupID, BillID: t.BillID, ScheduledOn: dateOf(t.ScheduledOn), TransactionID: t.TransactionID, AccountID: t.AccountID,
		Name: b.Payee, BillTypeID: b.BillTypeID, BillTypeName: b.BillTypeName,
		PayerID: int64(b.Payer), PayerName: n[b.Payer], Date: b.Date.Format(dateOnly), Month: b.Month.String(),
		Expected: dollarsOf(b.Expected), Actual: dollarsOf(b.Actual),
		Comment: b.Comment, Portions: portionsOut(b.Portions, n), Overdue: b.Overdue}
}

// toEntryViewOut is one payment read by itself, with its transactions and what the
// person may change.
func toEntryViewOut(v accounts.EntryView) *entryOut {
	out := toEntryOut(v.Entry, v.Opens, namesOf(v.People))
	out.Links, out.Settled = toBillLinkOuts(v.Links), v.Settled
	out.Can = allowed([]string{"change", "payer", "text", "amount", "remove"}, v.Can.Change, v.Can.Payer, v.Can.Text, v.Can.Amount, v.Can.Remove)
	return &out
}

type balanceOut struct {
	PersonID   int64  `json:"person_id"`
	PersonName string `json:"person_name,omitempty"`
	Paid       string `json:"paid" jsonschema:"dollars the person paid this month"`
	Share      string `json:"share" jsonschema:"dollars of the month's bills that are the person's share"`
	Balance    string `json:"balance" jsonschema:"paid minus share: positive is owed to the person, negative is owed by them"`
}

type settledOut struct {
	At        time.Time     `json:"at"`
	ByID      int64         `json:"by_id"`
	ByName    string        `json:"by_name"`
	Transfers []transferOut `json:"transfers"`
}

type monthOut struct {
	Month         string        `json:"month" jsonschema:"YYYY-MM"`
	Settled       *settledOut   `json:"settled,omitempty" jsonschema:"who settled the month and the transfers then; missing while open"`
	Bills         []entryOut    `json:"bills"`
	Balances      []balanceOut  `json:"balances" jsonschema:"bills with an actual amount only"`
	Transfers     []transferOut `json:"transfers" jsonschema:"the fewest payments that settle the month"`
	Version       string        `json:"version" jsonschema:"changes whenever the month changes; settling needs the version you reviewed"`
	CanSettle     bool          `json:"can_settle"`
	SettleBlocker string        `json:"settle_blocker,omitempty" jsonschema:"why the month cannot be settled"`
	CanReopen     bool          `json:"can_reopen"`
	MoveTo        string        `json:"move_to,omitempty" jsonschema:"while open: the month, YYYY-MM, that its bills without an actual amount move to when it is settled"`
}

type getMonthIn struct {
	GroupID int64  `json:"group_id,omitempty" jsonschema:"the group, from get_group; needed without to_link"`
	Month   string `json:"month,omitempty" jsonschema:"the month to show, YYYY-MM"`
	EntryID *int64 `json:"entry_id,omitempty" jsonschema:"one payment of a month to show, with its linked transactions"`
	ToLink  bool   `json:"to_link,omitempty" jsonschema:"true alone: list the unpaid payments, of all your groups, that link_transaction action entry takes"`
}

// toLinkOut is an unpaid payment that a transaction links to by itself.
type toLinkOut struct {
	GroupID   int64  `json:"group_id"`
	GroupName string `json:"group_name"`
	EntryID   int64  `json:"entry_id"`
	Name      string `json:"name" jsonschema:"its name in the group"`
	Date      string `json:"date" jsonschema:"when it is due, YYYY-MM-DD"`
	Expected  string `json:"expected,omitempty" jsonschema:"dollars expected, positive"`
}

type getMonthOut struct {
	Months    []monthSummaryOut `json:"months,omitzero" jsonschema:"the group's months with bills or settled, when neither month nor entry_id is given"`
	MonthView *monthOut         `json:"month_view,omitempty"`
	Entry     *entryOut         `json:"entry,omitempty"`
	ToLink    []toLinkOut       `json:"to_link,omitzero" jsonschema:"with to_link: due dates of splits that ended, on bills you cannot see, by date"`
}

var getMonthTool = Tool{
	Name:     "get_month",
	Ops:      []string{"listMonths", "getMonth", "getSplitEntry", "listEntriesToLink"},
	Register: registerGetMonth,
}

func registerGetMonth(s *sdk.Server, e env, t Tool) {
	readTool(s, e, t, &sdk.Tool{
		Title: "Months and bills",
		Description: "Bill splitting months of one group. With only group_id, lists the months that have bills or " +
			"are settled. With month (YYYY-MM), shows that month: its bills, what each person paid and owes, " +
			"the transfers that settle it, and whether it can be settled. With entry_id, from a month's bills, shows one of them with " +
			"its linked transactions. Give month or entry_id, not both. With to_link true alone, lists the unpaid payments of splits that " +
			"ended that a transaction of yours can pay by link_transaction action entry. " +
			"Amounts are dollar strings such as \"123.45\"; percent strings such as \"50.00\" are shares of a bill.",
	}, e.getMonth)
}

func (e env) getMonth(ctx context.Context, in getMonthIn) (getMonthOut, error) {
	me := e.p.PersonID
	switch {
	case in.ToLink && (in.GroupID != 0 || in.Month != "" || in.EntryID != nil):
		return getMonthOut{}, toolMessage("Give to_link alone.")
	case in.ToLink:
		list, err := e.d.Accounts.EntriesToLink(ctx, me)
		if err != nil {
			return getMonthOut{}, err
		}
		out := getMonthOut{ToLink: make([]toLinkOut, 0, len(list))}
		for _, x := range list {
			out.ToLink = append(out.ToLink, toLinkOut{GroupID: x.GroupID, GroupName: x.GroupName, EntryID: x.EntryID, Name: x.Name,
				Date: x.On.Format(dateOnly), Expected: dollarsOf(x.Expected)})
		}
		return out, nil
	case in.GroupID == 0:
		return getMonthOut{}, toolMessage("group_id: Choose the group.")
	case in.Month != "" && in.EntryID != nil:
		return getMonthOut{}, toolMessage("Give month or entry_id, not both.")
	case in.EntryID != nil:
		v, err := e.d.Accounts.ReadEntry(ctx, me, in.GroupID, *in.EntryID)
		if err != nil {
			return getMonthOut{}, err
		}
		return getMonthOut{Entry: toEntryViewOut(v)}, nil
	case in.Month != "":
		// A month that is not YYYY-MM goes on as the zero month, which the
		// service refuses after its membership check, as the API does.
		m, err := months.Parse(in.Month)
		if err != nil {
			m = months.Month{}
		}
		v, err := e.d.Splits.GetMonth(ctx, me, in.GroupID, m)
		if err != nil {
			return getMonthOut{}, err
		}
		targets, err := e.entryTargets(ctx, v)
		if err != nil {
			return getMonthOut{}, err
		}
		return getMonthOut{MonthView: toMonthOut(v, targets)}, nil
	}
	list, err := e.d.Splits.ListMonths(ctx, me, in.GroupID)
	if err != nil {
		return getMonthOut{}, err
	}
	out := getMonthOut{Months: make([]monthSummaryOut, 0, len(list))}
	for _, x := range list {
		sum := monthSummaryOut{Month: x.Month.String(), Settled: x.Settled, BillCount: x.BillCount, OverdueCount: x.OverdueCount}
		if st := x.Settlement; st != nil {
			n := namesOf(x.People)
			at, by := st.At, int64(st.By)
			sum.SettledAt, sum.SettledByID, sum.SettledByName = &at, &by, n[st.By]
			sum.Transfers = transfersOut(st.Transfers, n)
		}
		out.Months = append(out.Months, sum)
	}
	return out, nil
}

// entryTargets returns what each payment of a month opens for the person.
func (e env) entryTargets(ctx context.Context, v splits.MonthView) (map[int64]accounts.EntryTarget, error) {
	ids := make([]int64, 0, len(v.Bills))
	for _, b := range v.Bills {
		ids = append(ids, b.ID)
	}
	return e.d.Accounts.EntryTargets(ctx, e.p.PersonID, ids)
}

func toMonthOut(v splits.MonthView, targets map[int64]accounts.EntryTarget) *monthOut {
	n := namesOf(v.People)
	out := &monthOut{Month: v.Month.String(), Bills: make([]entryOut, 0, len(v.Bills)),
		Balances: make([]balanceOut, 0, len(v.Balances)), Transfers: transfersOut(v.Transfers, n), Version: v.Version,
		CanSettle: v.CanSettle, SettleBlocker: v.SettleBlocker, CanReopen: v.CanReopen}
	if v.MoveTo != nil {
		out.MoveTo = v.MoveTo.String()
	}
	for _, b := range v.Bills {
		out.Bills = append(out.Bills, toEntryOut(b, targets[b.ID], n))
	}
	for _, b := range v.Balances {
		out.Balances = append(out.Balances, balanceOut{PersonID: int64(b.Person), PersonName: n[b.Person],
			Paid: money.FormatDollars(b.Paid), Share: money.FormatDollars(b.Share), Balance: money.FormatDollars(b.Net)})
	}
	if st := v.Settled; st != nil {
		out.Settled = &settledOut{At: st.At, ByID: int64(st.By.ID), ByName: st.By.Name, Transfers: transfersOut(st.Transfers, n)}
	}
	return out
}

type detailsOut struct {
	DueDay            int    `json:"due_day" jsonschema:"the day of the month a payment is due"`
	Rate              string `json:"rate" jsonschema:"yearly interest rate in percent, such as 6.00"`
	MinPayment        string `json:"min_payment,omitempty" jsonschema:"a card's minimum payment in dollars"`
	MinPaymentPercent string `json:"min_payment_percent,omitempty" jsonschema:"a card's minimum payment as a percent of the balance"`
	MinPaymentFloor   string `json:"min_payment_floor,omitempty" jsonschema:"dollars the percent minimum payment never goes below"`
	Payment           string `json:"payment,omitempty" jsonschema:"a loan or promotion's monthly payment in dollars, or a card's when card_payment is amount"`
	CardPayment       string `json:"card_payment,omitempty" jsonschema:"what each payment on a card covers: due_date (the full balance by each due date), finance_day (the full balance on every finance day) or amount (payment each due date); missing means due_date"`
	TermMonths        *int   `json:"term_months,omitempty"`
	PayoffOn          string `json:"payoff_on,omitempty" jsonschema:"YYYY-MM-DD"`
	PromoEndOn        string `json:"promo_end_on,omitempty" jsonschema:"YYYY-MM-DD"`
	PostPromoRate     string `json:"post_promo_rate,omitempty" jsonschema:"percent rate after the promotion ends"`
	PurchaseOn        string `json:"purchase_on,omitempty" jsonschema:"a promotion's purchase date, YYYY-MM-DD"`
	Purchase          string `json:"purchase,omitempty" jsonschema:"a promotion's purchase amount in dollars"`
	PayoffDays        *int   `json:"payoff_days,omitempty" jsonschema:"how many days before promo_end_on to pay a promotion off; missing to pay it off by the end date"`
	Original          string `json:"original,omitempty" jsonschema:"the amount a loan borrowed in dollars"`
	FirstPaymentOn    string `json:"first_payment_on,omitempty" jsonschema:"a loan's first payment date, YYYY-MM-DD"`
	LoanType          string `json:"loan_type,omitempty" jsonschema:"a loan's type: mortgage, auto, student, personal or other; missing until chosen"`
	PaidFromAccountID *int64 `json:"paid_from_account_id,omitempty" jsonschema:"the checking or savings account the payments come from; missing when none is chosen or you cannot see it"`
}

func toDetailsOut(d accounts.Details) *detailsOut {
	out := &detailsOut{DueDay: d.DueDay, Rate: money.FormatPercent(d.RateBP), MinPayment: dollarsOf(d.MinPaymentCents),
		MinPaymentFloor: dollarsOf(d.MinPaymentFloorCents), Payment: dollarsOf(d.PaymentCents), TermMonths: d.TermMonths,
		PayoffOn: dateOf(d.PayoffOn), PromoEndOn: dateOf(d.PromoEndOn), PurchaseOn: dateOf(d.PurchaseOn),
		Purchase: dollarsOf(d.PurchaseCents), PayoffDays: d.PayoffDays,
		Original: dollarsOf(d.OriginalCents), FirstPaymentOn: dateOf(d.FirstPaymentOn), PaidFromAccountID: d.PaidFromAccountID, CardPayment: d.CardPayment}
	if d.LoanType != nil {
		out.LoanType = *d.LoanType
	}
	if d.MinPaymentBP != nil {
		out.MinPaymentPercent = money.FormatPercent(money.RateBP(*d.MinPaymentBP))
	}
	if d.PostPromoRateBP != nil {
		out.PostPromoRate = money.FormatPercent(*d.PostPromoRateBP)
	}
	return out
}

// dollarsOf is c as a dollar string, "" when nil.
func dollarsOf(c *money.Cents) string {
	if c == nil {
		return ""
	}
	return money.FormatDollars(*c)
}

// dateOf is d as YYYY-MM-DD, "" when nil.
func dateOf(d *time.Time) string {
	if d == nil {
		return ""
	}
	return d.Format(dateOnly)
}

type promotionOut struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	PurchaseOn    string `json:"purchase_on" jsonschema:"YYYY-MM-DD"`
	EndOn         string `json:"end_on" jsonschema:"YYYY-MM-DD"`
	Payment       string `json:"payment" jsonschema:"monthly payment in dollars"`
	PostPromoRate string `json:"post_promo_rate" jsonschema:"percent rate after the promotion ends"`
	Balance       string `json:"balance" jsonschema:"latest confirmed remaining balance in dollars, negative when owed"`
	BalanceOn     string `json:"balance_on" jsonschema:"YYYY-MM-DD"`
	Purchase      string `json:"purchase,omitempty" jsonschema:"the purchase amount in dollars; missing for a promotion added before purchase amounts were asked for"`
	PayoffDays    *int   `json:"payoff_days,omitempty" jsonschema:"how many days before end_on to pay it off; missing to pay it off by the end date"`
	TransactionID *int64 `json:"transaction_id,omitempty" jsonschema:"the card charge the promotion was made from; missing when it was typed in"`
}

func toPromotionOut(p accounts.Promotion) promotionOut {
	out := promotionOut{ID: p.ID, Name: p.Name, PurchaseOn: p.PurchaseOn.Format(dateOnly),
		EndOn: p.EndOn.Format(dateOnly), Payment: money.FormatDollars(p.PaymentCents),
		PostPromoRate: money.FormatPercent(p.PostPromoRateBP), Balance: money.FormatDollars(p.Balance),
		BalanceOn: p.BalanceOn.Format(dateOnly), PayoffDays: p.PayoffDays,
		TransactionID: p.TransactionID}
	// 0 means the promotion was added before purchase amounts were asked for.
	if p.PurchaseCents > 0 {
		out.Purchase = money.FormatDollars(p.PurchaseCents)
	}
	return out
}

type predictionOut struct {
	PromotionID     *int64 `json:"promotion_id,omitempty" jsonschema:"set when the prediction is of a promotion inside a card"`
	OnDay           string `json:"on_day" jsonschema:"the due date, YYYY-MM-DD"`
	Balance         string `json:"balance" jsonschema:"predicted balance in dollars, negative when owed"`
	Predicted       bool   `json:"predicted" jsonschema:"always true: this is a prediction, not a bank figure"`
	LastConfirmed   string `json:"last_confirmed" jsonschema:"the confirmed balance the prediction starts from, in dollars"`
	LastConfirmedOn string `json:"last_confirmed_on" jsonschema:"YYYY-MM-DD"`
}

type paymentOut struct {
	TransactionID *int64 `json:"transaction_id,omitempty"`
	PostedOn      string `json:"posted_on" jsonschema:"YYYY-MM-DD"`
	Amount        string `json:"amount" jsonschema:"what arrived, positive, in this account's currency"`
	Description   string `json:"description"`
	AccountName   string `json:"account_name" jsonschema:"the account the payment came from"`
	Automatic     bool   `json:"automatic" jsonschema:"true when auto-confirm made the link"`
	InBalance     bool   `json:"in_balance" jsonschema:"true when the payment changes this manual account's balance as a row of its own; it is not in get_transactions. False on a synced account, whose bank sends its own payment row, and when a manually added payment on this account counts in its place"`
}

type shareOut struct {
	PersonID   int64  `json:"person_id"`
	PersonName string `json:"person_name"`
	Rights     string `json:"rights" jsonschema:"view or edit"`
}

type autoConfirmOut struct {
	On      bool `json:"on"`
	Streak  int  `json:"streak" jsonschema:"suggestions for this account you accepted in a row"`
	Offered bool `json:"offered" jsonschema:"true once the switch may be turned on"`
}

type getAccountIn struct {
	AccountID *int64 `json:"account_id,omitempty" jsonschema:"the account to show"`
	BillID    *int64 `json:"bill_id,omitempty" jsonschema:"instead of account_id: show only your auto-confirm switch for this split bill that repeats"`
}

type getAccountOut struct {
	Account     *accountOut     `json:"account,omitempty"`
	Details     *detailsOut     `json:"details,omitempty" jsonschema:"a card, loan or promotion's terms; missing when not set"`
	Promotions  []promotionOut  `json:"promotions,omitzero" jsonschema:"0% promotions inside a card"`
	Due         []dueOut        `json:"due,omitzero" jsonschema:"amounts due, oldest first"`
	Predictions []predictionOut `json:"predictions,omitzero"`
	Payments    []paymentOut    `json:"payments,omitzero" jsonschema:"payments linked to this account, newest first"`
	Shares      []shareOut      `json:"shares,omitzero" jsonschema:"who the account is shared with; only its owner sees this"`
	AutoConfirm *autoConfirmOut `json:"auto_confirm,omitempty" jsonschema:"your auto-confirm switch: for payments to a card, loan or promotion you can edit, or for the bill given"`
}

var getAccountTool = Tool{
	Name: "get_account",
	Ops: []string{"getAccount", "getAccountDetails", "listPromotions", "listAccountDue", "listPredictions",
		"listAccountPayments", "listAccountShares", "getAutoConfirm"},
	Register: registerGetAccount,
}

func registerGetAccount(s *sdk.Server, e env, t Tool) {
	readTool(s, e, t, &sdk.Tool{
		Title: "Account",
		Description: "Shows one account by its ID (from overview): its balance, its details (due day, rate, payments), " +
			"promotions inside a card, amounts due, predicted balances, linked payments, who it is shared with, " +
			"and your auto-confirm switch. Amounts are text such as \"334.30\", in the account's currency; rates are percent " +
			"strings such as \"6.00\". Balances keep the bank's sign: negative is owed. Due and payment amounts " +
			"are positive. A value marked predicted is myFi's estimate, not a bank figure. " +
			"Give bill_id (from list_bills) instead of account_id to see only your auto-confirm switch " +
			"for that split bill, which must repeat. Give exactly one of the two.",
	}, e.getAccount)
}

func toAutoConfirmOut(a accounts.AutoConfirm) *autoConfirmOut {
	return &autoConfirmOut{On: a.On, Streak: a.Streak, Offered: a.Offered}
}

func (e env) getAccount(ctx context.Context, in getAccountIn) (getAccountOut, error) {
	me := e.p.PersonID
	switch {
	case (in.AccountID == nil) == (in.BillID == nil):
		return getAccountOut{}, toolMessage("Give account_id or bill_id, exactly one.")
	case in.BillID != nil:
		ac, err := e.d.Accounts.AutoConfirmOf(ctx, me, accounts.AutoBill, *in.BillID)
		if err != nil {
			return getAccountOut{}, err
		}
		return getAccountOut{AutoConfirm: toAutoConfirmOut(ac)}, nil
	}
	id := *in.AccountID
	a, err := e.d.Accounts.GetAccount(ctx, me, id)
	if err != nil {
		return getAccountOut{}, err
	}
	det, err := e.d.Accounts.Details(ctx, me, id)
	if err != nil {
		return getAccountOut{}, err
	}
	promos, err := e.d.Accounts.Promotions(ctx, me, id)
	if err != nil {
		return getAccountOut{}, err
	}
	due, err := e.d.Accounts.DueFor(ctx, me, id)
	if err != nil {
		return getAccountOut{}, err
	}
	preds, err := e.d.Accounts.Predictions(ctx, me, id)
	if err != nil {
		return getAccountOut{}, err
	}
	pays, err := e.d.Accounts.PaymentLinks(ctx, me, id)
	if err != nil {
		return getAccountOut{}, err
	}
	acct := toAccountOut(a)
	out := getAccountOut{Account: &acct, Promotions: make([]promotionOut, 0, len(promos)),
		Due: make([]dueOut, 0, len(due)), Predictions: make([]predictionOut, 0, len(preds)),
		Payments: make([]paymentOut, 0, len(pays))}
	if det != nil {
		out.Details = toDetailsOut(*det)
	}
	for _, p := range promos {
		out.Promotions = append(out.Promotions, toPromotionOut(p))
	}
	for _, d := range due {
		out.Due = append(out.Due, toDueOut(d))
	}
	for _, p := range preds {
		out.Predictions = append(out.Predictions, predictionOut{PromotionID: p.PromotionID, OnDay: p.OnDay.Format(dateOnly),
			Balance: money.FormatDollars(p.Balance), Predicted: true, LastConfirmed: money.FormatDollars(p.LastConfirmed),
			LastConfirmedOn: p.LastConfirmedOn.Format(dateOnly)})
	}
	for _, p := range pays {
		out.Payments = append(out.Payments, paymentOut{TransactionID: p.TransactionID, PostedOn: p.PostedOn.Format(dateOnly),
			Amount: money.FormatDollars(p.Amount), Description: p.Description, AccountName: p.AccountName,
			Automatic: p.Automatic, InBalance: p.InBalance})
	}
	// Only the owner may read the shares; anyone else would get a refusal.
	if a.Rights == accounts.RightsOwner {
		shares, err := e.d.Accounts.Shares(ctx, me, id)
		if err != nil {
			return getAccountOut{}, err
		}
		out.Shares = make([]shareOut, 0, len(shares))
		for _, sh := range shares {
			out.Shares = append(out.Shares, shareOut{PersonID: int64(sh.PersonID), PersonName: sh.PersonName, Rights: string(sh.Rights)})
		}
	}
	// The switch exists for a card, loan or promotion the person can edit.
	payable := a.Kind == accounts.KindCard || a.Kind == accounts.KindLoan || a.Kind == accounts.KindPromotion
	if payable && a.Rights != accounts.RightsView {
		ac, err := e.d.Accounts.AutoConfirmOf(ctx, me, accounts.AutoAccount, id)
		if err != nil {
			return getAccountOut{}, err
		}
		out.AutoConfirm = toAutoConfirmOut(ac)
	}
	return out, nil
}

type linkOut struct {
	Kind            string `json:"kind" jsonschema:"bill, payment, transfer, split (a transaction that a group splits by itself), expected (a match to an expected transaction; see match), or pay (a deposit matched to a pay date; see match)"`
	TargetName      string `json:"target_name,omitempty" jsonschema:"the bill's name or the other account's name, when you can see it; the expected transaction's description, or the pay's name"`
	Automatic       bool   `json:"automatic"`
	GroupID         *int64 `json:"group_id,omitempty" jsonschema:"the group that splits it, when you are in it"`
	EntryID         *int64 `json:"entry_id,omitempty" jsonschema:"with group_id: the payment in the group's month, which get_month takes"`
	BillID          *int64 `json:"bill_id,omitempty" jsonschema:"the bill it pays, also the one of a card, loan or promotion; missing for a transaction split alone and for a bill you cannot see"`
	ScheduledOn     string `json:"scheduled_on,omitempty" jsonschema:"with bill_id: the due date it pays, YYYY-MM-DD; missing when a payment covers no one due date"`
	TargetAccountID *int64 `json:"target_account_id,omitempty"`
}

type commentOut struct {
	ID         int64     `json:"id"`
	PersonID   int64     `json:"person_id"`
	PersonName string    `json:"person_name"`
	Body       string    `json:"body"`
	At         time.Time `json:"at"`
}

type transactionOut struct {
	ID          int64        `json:"id" jsonschema:"0 for a bill's unpaid due date (bill_due), which bill_id and scheduled_on name"`
	BillDue     bool         `json:"bill_due,omitempty" jsonschema:"true for an unpaid due date of a bill paid from the account; it changes only on its bill"`
	BillID      *int64       `json:"bill_id,omitempty" jsonschema:"with bill_due: the bill; missing when you cannot open it, and the description is then Split bill"`
	ScheduledOn string       `json:"scheduled_on,omitempty" jsonschema:"with bill_due and bill_id: its date on the bill's schedule, YYYY-MM-DD; posted_on is the day it is due"`
	AccountID   int64        `json:"account_id"`
	PostedOn    string       `json:"posted_on" jsonschema:"YYYY-MM-DD"`
	Amount      string       `json:"amount" jsonschema:"in currency, with the bank's sign: negative is money out, positive is money in"`
	Currency    string       `json:"currency,omitempty" jsonschema:"the currency of its account"`
	Description string       `json:"description"`
	Source      string       `json:"source" jsonschema:"synced (from the bank), manual (added manually), or expected"`
	Pending     bool         `json:"pending"`
	Repeat      string       `json:"repeat,omitempty" jsonschema:"an expected transaction that repeats: monthly or yearly"`
	Links       []linkOut    `json:"links"`
	Match       *matchOut    `json:"match,omitempty" jsonschema:"its match to an expected transaction or a pay date, if any"`
	Interest    bool         `json:"interest,omitempty" jsonschema:"true on a savings account when it counts as interest: it matches the interest pick, or is marked as interest. Only list_transactions fills it in; save_entry answers leave it out"`
	Comments    []commentOut `json:"comments,omitzero" jsonschema:"present when include_comments is true"`
}

type listTransactionsIn struct {
	AccountID       int64  `json:"account_id"`
	Since           string `json:"since,omitempty" jsonschema:"only transactions on or after this date, YYYY-MM-DD"`
	Until           string `json:"until,omitempty" jsonschema:"only transactions on or before this date, YYYY-MM-DD"`
	Cursor          string `json:"cursor,omitempty" jsonschema:"next_cursor from the previous page"`
	IncludeComments bool   `json:"include_comments,omitempty" jsonschema:"true to add each transaction's comments"`
}

type listTransactionsOut struct {
	Transactions []transactionOut `json:"transactions" jsonschema:"newest first, up to 100"`
	NextCursor   string           `json:"next_cursor,omitempty" jsonschema:"pass as cursor for the next page; missing on the last page"`
}

var listTransactionsTool = Tool{
	Name:     "list_transactions",
	Ops:      []string{"listTransactions", "listComments"},
	Register: registerListTransactions,
}

// transactionPage is the page size, as the API's.
const transactionPage = 100

func registerListTransactions(s *sdk.Server, e env, t Tool) {
	readTool(s, e, t, &sdk.Tool{
		Title: "Transactions",
		Description: "Lists an account's transactions, newest first, 100 at a time, with what each is linked to. " +
			"The unpaid due dates of bills that are paid from the account are among them, with id 0 and bill_due true. " +
			"Pass next_cursor back as cursor for the next page. Amounts are text such as \"-45.99\", in the currency beside them, with the bank's sign: " +
			"negative is money out, positive is money in. Set include_comments to add comments.",
	}, e.listTransactions)
}

func (e env) listTransactions(ctx context.Context, in listTransactionsIn) (listTransactionsOut, error) {
	me := e.p.PersonID
	var since *time.Time
	if in.Since != "" {
		d, err := time.Parse(dateOnly, in.Since)
		if err != nil {
			return listTransactionsOut{}, toolMessage("since: Enter a date as YYYY-MM-DD.")
		}
		since = &d
	}
	var until *time.Time
	if in.Until != "" {
		d, err := time.Parse(dateOnly, in.Until)
		if err != nil {
			return listTransactionsOut{}, toolMessage("until: Enter a date as YYYY-MM-DD.")
		}
		until = &d
	}
	var cursor *string
	if in.Cursor != "" {
		cursor = &in.Cursor
	}
	after, err := api.DecodeCursor(cursor)
	if err != nil {
		return listTransactionsOut{}, err
	}
	page, next, err := e.d.Accounts.TransactionPage(ctx, me, in.AccountID, since, until, after, transactionPage)
	if err != nil {
		return listTransactionsOut{}, err
	}
	acct, err := e.d.Accounts.GetAccount(ctx, me, in.AccountID)
	if err != nil {
		return listTransactionsOut{}, err
	}
	out := listTransactionsOut{Transactions: make([]transactionOut, 0, len(page))}
	if c := api.EncodeCursor(next); c != nil {
		out.NextCursor = *c
	}
	for _, t := range page {
		x := toTransactionOut(t, acct.Currency)
		if in.IncludeComments && !t.BillDue {
			cs, err := e.d.Accounts.Comments(ctx, me, t.ID)
			if err != nil {
				return listTransactionsOut{}, err
			}
			x.Comments = make([]commentOut, 0, len(cs))
			for _, c := range cs {
				x.Comments = append(x.Comments, commentOut{ID: c.ID, PersonID: int64(c.PersonID), PersonName: c.PersonName,
					Body: c.Body, At: c.At})
			}
		}
		out.Transactions = append(out.Transactions, x)
	}
	return out, nil
}

// toTransactionOut shows a transaction of an account in currency.
func toTransactionOut(t accounts.Transaction, currency string) transactionOut {
	x := transactionOut{ID: t.ID, AccountID: t.AccountID, Currency: currency, PostedOn: t.PostedOn.Format(dateOnly),
		Amount: money.FormatDollars(t.Amount), Description: t.Description, Source: t.Source, Pending: t.Pending,
		BillDue: t.BillDue, BillID: t.BillID, ScheduledOn: dateOf(t.ScheduledOn),
		Links: make([]linkOut, 0, len(t.Links))}
	if t.Repeat != accounts.RepeatNone {
		x.Repeat = t.Repeat
	}
	for _, l := range t.Links {
		x.Links = append(x.Links, linkOut{Kind: l.Kind, TargetName: l.TargetName, Automatic: l.Automatic,
			GroupID: l.GroupID, EntryID: l.EntryID, BillID: l.BillID, ScheduledOn: dateOf(l.ScheduledOn), TargetAccountID: l.TargetAccountID})
	}
	x.Match = toMatchOut(t.Match)
	x.Interest = t.Interest
	return x
}

// matchOut is a transaction's match to an expected transaction, or to the due
// date it pays of a bill that no group splits.
type matchOut struct {
	Description string `json:"description" jsonschema:"the bill's name, or the expected transaction's description when it matched"`
	ExpectedOn  string `json:"expected_on" jsonschema:"the expected date, YYYY-MM-DD"`
	Expected    string `json:"expected" jsonschema:"the expected amount in the currency of the transaction's account, with the bank's sign"`
	Difference  string `json:"difference" jsonschema:"the actual minus the expected amount, with the bank's sign: on money out, negative means it cost more"`
	Repeat      string `json:"repeat" jsonschema:"none, monthly, or yearly"`
	Automatic   bool   `json:"automatic" jsonschema:"true when myFi made the match by itself"`
	State       string `json:"state" jsonschema:"paid (within 1%), different (more than 1% off, not acknowledged), offer (acknowledged; answer change or keep with link_transaction action match), or done"`
	Undoable    bool   `json:"undoable" jsonschema:"true when link_transaction action unlink can undo the match: every payment of a bill, a one-off match, or the newest match of a repeating expected transaction"`
	AmountOffer bool   `json:"amount_offer" jsonschema:"true when the match offers change or keep for its repeating bill's expected amount; while state is different, link_transaction action match may send acknowledge and the amount together"`
	Pay         bool   `json:"pay,omitempty" jsonschema:"true for a deposit matched to a pay date: description is the pay's name, expected_on the pay date"`
}

func toMatchOut(m *accounts.ExpectedMatch) *matchOut {
	if m == nil {
		return nil
	}
	return &matchOut{Description: m.Description, ExpectedOn: m.ExpectedOn.Format(dateOnly),
		Expected: money.FormatDollars(m.Expected), Difference: money.FormatDollars(m.Difference), Repeat: m.Repeat,
		Automatic: m.Automatic, State: m.State, Undoable: m.Undoable, AmountOffer: m.AmountOffer, Pay: m.Pay}
}

type suggestionOut struct {
	ID            int64  `json:"id"`
	TransactionID int64  `json:"transaction_id"`
	AccountID     int64  `json:"account_id"`
	AccountName   string `json:"account_name"`
	PostedOn      string `json:"posted_on" jsonschema:"YYYY-MM-DD"`
	Amount        string `json:"amount" jsonschema:"in currency, with the bank's sign: negative is money out"`
	Currency      string `json:"currency" jsonschema:"the currency of every amount here, that of the transaction's account"`
	Description   string `json:"description"`
	TargetKind    string `json:"target_kind" jsonschema:"bill, payment, transfer, or expected"`
	TargetID      int64  `json:"target_id,omitempty" jsonschema:"missing for a bill, which bill_id or entry_id names: the account paid, the money in of a transfer, the expected transaction, or the pay source"`
	BillID        *int64 `json:"bill_id,omitempty" jsonschema:"the bill whose due date is suggested; missing when you cannot see that bill"`
	ScheduledOn   string `json:"scheduled_on,omitempty" jsonschema:"with bill_id: the due date's date on the bill's schedule, YYYY-MM-DD"`
	EntryID       *int64 `json:"entry_id,omitempty" jsonschema:"the due date's payment in its group's month, which get_month takes; missing until it has one"`
	TargetName    string `json:"target_name"`
	OtherSide     bool   `json:"other_side,omitempty" jsonschema:"true for the expected other side of a transaction added manually on another account; accept it instead of linking a payment, so the money counts once"`
	Linked        bool   `json:"linked,omitempty" jsonschema:"true when the transaction is already linked as a payment, and the target is that payment as someone added it manually; accept it so the money counts once"`
	GroupID       *int64 `json:"group_id,omitempty" jsonschema:"the bill's group"`
	GroupName     string `json:"group_name,omitempty" jsonschema:"the bill's group's name"`
	TargetOn      string `json:"target_on,omitempty" jsonschema:"YYYY-MM-DD: the bill's date, the due date the payment would count toward, the money in's date, or the expected transaction's date; missing for a payment whose account has no open amount due"`
	TargetAmount  string `json:"target_amount,omitempty" jsonschema:"positive, in currency: the bill's total (actual when known, else expected), the amount due on target_on, the money in, or the expected amount"`
	Share         string `json:"share,omitempty" jsonschema:"positive, in currency: your share of the bill's total"`
	Paid          string `json:"paid,omitempty" jsonschema:"positive, in currency: how much of the amount due on target_on is paid already"`
	Score         int    `json:"score" jsonschema:"how well the transaction fits, higher is better"`
}

type listSuggestionsOut struct {
	Suggestions []suggestionOut `json:"suggestions"`
}

var listSuggestionsTool = Tool{
	Name:     "list_suggestions",
	Ops:      []string{"listSuggestions"},
	Register: registerListSuggestions,
}

func registerListSuggestions(s *sdk.Server, e env, t Tool) {
	readTool(s, e, t, &sdk.Tool{
		Title: "Link suggestions",
		Description: "Lists your open suggestions, newest transaction first. A suggestion is myFi's guess that a bank " +
			"transaction is a bill, split or not (target_kind bill), a payment on one of your cards, loans or " +
			"promotions (payment), the money out of a transfer between your accounts (transfer), or an expected " +
			"transaction you entered (expected). One already linked as a payment is listed when it can be the other side of a payment you added manually. Each gives the transaction and what it would link to: the target's " +
			"date and amount, and for a split bill its group and your share. Amounts are text such as \"138.40\", in the " +
			"currency beside them. amount has the bank's sign: negative is money out. target_amount, share and paid are positive; for a payment, paid is how much of the amount due is paid already. Accept or reject one with " +
			"answer_suggestion.",
	}, e.listSuggestions)
}

func (e env) listSuggestions(ctx context.Context, _ struct{}) (listSuggestionsOut, error) {
	gs, err := e.d.Accounts.Suggestions(ctx, e.p.PersonID)
	if err != nil {
		return listSuggestionsOut{}, err
	}
	out := listSuggestionsOut{Suggestions: make([]suggestionOut, 0, len(gs))}
	for _, g := range gs {
		s := suggestionOut{ID: g.ID, TransactionID: g.TransactionID,
			AccountID: g.AccountID, AccountName: g.AccountName, PostedOn: g.PostedOn.Format(dateOnly),
			Amount: money.FormatDollars(g.Amount), Currency: g.Currency, Description: g.Description, TargetKind: g.TargetKind, OtherSide: g.OtherSide, Linked: g.Linked,
			TargetID: g.TargetID, TargetName: g.TargetName, BillID: g.BillID, ScheduledOn: dateOf(g.ScheduledOn), EntryID: g.EntryID, GroupID: g.GroupID, TargetOn: dateOf(g.TargetOn),
			TargetAmount: dollarsOf(g.TargetAmount), Share: dollarsOf(g.Share), Paid: dollarsOf(g.Paid), Score: g.Score}
		if g.TargetKind == accounts.TargetBill {
			s.TargetID = 0 // a due date, which no tool takes by ID
		}
		if g.GroupName != nil {
			s.GroupName = *g.GroupName
		}
		out.Suggestions = append(out.Suggestions, s)
	}
	return out, nil
}

type historyEntryOut struct {
	ID        int64          `json:"id"`
	Where     string         `json:"where,omitempty" jsonschema:"with everything: the group, account, bill or finance day panel changed, or Profile"`
	At        time.Time      `json:"at"`
	Action    string         `json:"action" jsonschema:"what changed, such as bill.created or details.set"`
	ActorID   *int64         `json:"actor_id,omitempty" jsonschema:"the person who made the change; missing when myFi made it"`
	ActorName string         `json:"actor_name,omitempty"`
	ViaAI     bool           `json:"via_ai" jsonschema:"true when an AI app made the change"`
	GroupID   *int64         `json:"group_id,omitempty" jsonschema:"the group whose history it is in"`
	EntryID   *int64         `json:"entry_id,omitempty" jsonschema:"with group_id: the payment of a group's month that changed, which get_month takes"`
	BillID    *int64         `json:"bill_id,omitempty" jsonschema:"the bill it is about, when you can see that bill"`
	Month     string         `json:"month,omitempty" jsonschema:"YYYY-MM"`
	Before    map[string]any `json:"before,omitempty" jsonschema:"the record before the change. Its amounts are in the currency beside them. An older record can have currency \"not known\": say so, and never guess it"`
	After     map[string]any `json:"after,omitempty" jsonschema:"the record after the change, with amounts as in before: say when a currency is \"not known\", and never guess it"`
}

type getHistoryIn struct {
	GroupID    *int64 `json:"group_id,omitempty" jsonschema:"a group's history"`
	AccountID  *int64 `json:"account_id,omitempty" jsonschema:"an account's history"`
	Everything bool   `json:"everything,omitempty" jsonschema:"true for every change you can see, in every group, account and finance day panel and your profile"`
	Before     *int64 `json:"before,omitempty" jsonschema:"group and profile history: only entries with a smaller ID; pass next_before for the next page"`
	Cursor     string `json:"cursor,omitempty" jsonschema:"with everything: pass next_cursor for the next page"`
	Limit      *int   `json:"limit,omitempty" jsonschema:"entries per page, 1 to 100, default 50; an account's history comes whole"`
}

type getHistoryOut struct {
	Entries    []historyEntryOut `json:"entries" jsonschema:"newest first"`
	People     []personOut       `json:"people,omitzero" jsonschema:"group history and everything: everyone the entries name, including people who left"`
	NextBefore *int64            `json:"next_before,omitempty" jsonschema:"pass as before for the next page; missing on the last page"`
	NextCursor *string           `json:"next_cursor,omitempty" jsonschema:"with everything: pass as cursor for the next page; missing on the last page"`
}

var getHistoryTool = Tool{
	Name:     "get_history",
	Ops:      []string{"listHistory", "listAccountHistory", "listProfileHistory", "listAllHistory"},
	Register: registerGetHistory,
}

// historyLimit is the page size when no limit is given, as the API's.
const historyLimit = 50

func registerGetHistory(s *sdk.Server, e env, t Tool) {
	readTool(s, e, t, &sdk.Tool{
		Title: "Change history",
		Description: "Lists recorded changes, newest first: a group's with group_id, an account's with account_id, " +
			"every change you can see with everything, or your own profile changes (finance days) with none of them. " +
			"Give only one of them. " +
			"Each entry says who made the change, whether an AI app made it, and the record before and after. " +
			"In records, amounts are text such as \"138.40\", in the currency that the record names, and rates and shares are percent " +
			"strings in fields ending in Percent. A bill's own changes are in get_bill with history.",
	}, e.getHistory)
}

func (e env) getHistory(ctx context.Context, in getHistoryIn) (getHistoryOut, error) {
	me := e.p.PersonID
	var before int64
	if in.Before != nil {
		before = *in.Before
	}
	limit := historyLimit
	if in.Limit != nil {
		limit = *in.Limit
	}
	out := getHistoryOut{}
	var lastID int64
	var n int
	switch {
	case in.GroupID != nil && in.AccountID != nil, in.Everything && (in.GroupID != nil || in.AccountID != nil):
		return getHistoryOut{}, toolMessage("Give only one of group_id, account_id and everything.")
	case in.Everything:
		return e.allHistory(ctx, in.Cursor, limit)
	case in.GroupID != nil:
		page, err := e.d.Accounts.GroupHistory(ctx, me, *in.GroupID, before, limit)
		if err != nil {
			return getHistoryOut{}, err
		}
		out.People = peopleOut(page.People)
		out.Entries = make([]historyEntryOut, 0, len(page.Entries))
		for i, h := range page.Entries {
			x := historyEntryOut{ID: h.ID, At: h.At, Action: h.Kind, ViaAI: h.ViaAI, GroupID: in.GroupID, EntryID: h.EntryID, BillID: page.Opens[i].BillID}
			if h.Actor != nil {
				id := int64(h.Actor.ID)
				x.ActorID, x.ActorName = &id, h.Actor.Name
			}
			if h.Month != nil {
				x.Month = h.Month.String()
			}
			var err error
			if x.Before, x.After, err = records(h.Before, h.After); err != nil {
				return getHistoryOut{}, err
			}
			out.Entries = append(out.Entries, x)
			lastID = h.ID
		}
		n = len(page.Entries)
	case in.AccountID != nil:
		hs, err := e.d.Accounts.History(ctx, me, *in.AccountID)
		if err != nil {
			return getHistoryOut{}, err
		}
		// The service gives account history oldest first; every path here is
		// newest first.
		slices.Reverse(hs)
		if out.Entries, err = accountEntries(hs); err != nil {
			return getHistoryOut{}, err
		}
		return out, nil
	default:
		// Only an app session reads AI access changes. An MCP request never is
		// one.
		includeAI := e.p.Via == auth.ViaSession
		hs, err := e.d.Accounts.ProfileHistory(ctx, me, before, limit, includeAI)
		if err != nil {
			return getHistoryOut{}, err
		}
		if out.Entries, err = accountEntries(hs); err != nil {
			return getHistoryOut{}, err
		}
		if len(hs) > 0 {
			lastID = hs[len(hs)-1].ID
		}
		n = len(hs)
	}
	if n == limit {
		out.NextBefore = &lastID
	}
	return out, nil
}

// allHistory is a page of every change the person can see.
func (e env) allHistory(ctx context.Context, cursor string, limit int) (getHistoryOut, error) {
	var c *string
	if cursor != "" {
		c = &cursor
	}
	after, err := api.DecodeFeedCursor(c)
	if err != nil {
		return getHistoryOut{}, err
	}
	page, err := e.d.Accounts.Feed(ctx, e.p.PersonID, after, limit, e.p.Via == auth.ViaSession)
	if err != nil {
		return getHistoryOut{}, err
	}
	hs := make([]accounts.HistoryEntry, len(page.Entries))
	for i, x := range page.Entries {
		hs[i] = x.HistoryEntry
	}
	out := getHistoryOut{NextCursor: api.EncodeFeedCursor(page.Next)}
	if out.Entries, err = accountEntries(hs); err != nil {
		return getHistoryOut{}, err
	}
	for i, x := range page.Entries {
		o := &out.Entries[i]
		o.EntryID, o.BillID = x.EntryID, x.Opens.BillID
		if x.Month != nil {
			o.Month = x.Month.String()
		}
		switch x.Source {
		case accounts.FeedGroup:
			o.Where, o.GroupID = x.GroupName, &x.GroupID
		case accounts.FeedAccount:
			o.Where = x.AccountName
		case accounts.FeedBudget:
			who := make([]string, len(x.Members))
			for j, m := range x.Members {
				who[j] = page.People[m]
			}
			o.Where = "Finance day: " + strings.Join(who, ", ")
		case accounts.FeedBill:
			o.Where, o.BillID = x.BillName, &x.BillID
		default:
			o.Where = "Profile"
		}
	}
	out.People = namedPeople(page.People)
	return out, nil
}

// namedPeople lists people by their IDs.
func namedPeople(people map[money.PersonID]string) []personOut {
	out := make([]personOut, 0, len(people))
	for _, id := range slices.Sorted(maps.Keys(people)) {
		out = append(out, personOut{ID: int64(id), Name: people[id]})
	}
	return out
}

// accountEntries shows entries of any history but a group's.
func accountEntries(hs []accounts.HistoryEntry) ([]historyEntryOut, error) {
	out := make([]historyEntryOut, 0, len(hs))
	for _, h := range hs {
		x := historyEntryOut{ID: h.ID, At: h.At, Action: h.Action, ViaAI: h.ViaAI}
		if h.ActorID != nil {
			id := int64(*h.ActorID)
			x.ActorID, x.ActorName = &id, h.ActorName
		}
		var err error
		if x.Before, x.After, err = records(h.Before, h.After); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, nil
}

// records reads a history entry's stored before and after records for a
// model: see record.
func records(before, after json.RawMessage) (map[string]any, map[string]any, error) {
	b, err := record(before)
	if err != nil {
		return nil, nil, err
	}
	a, err := record(after)
	if err != nil {
		return nil, nil, err
	}
	return b, a, nil
}

// record reads a stored history record. Null or empty is nil. Amounts are
// stored in cents under keys ending in Cents (or "cents"), and rates and
// shares in basis points under keys ending in Bp (or "bp"). Those become amounts
// such as "138.40" under the key without Cents (or "amount") and percent strings
// under ...Percent, so a model never reads cents as an amount. A record with an amount
// that does not say its currency says that it is not known. Numbers are read exactly.
func record(raw json.RawMessage) (map[string]any, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("read history record: %w", err)
	}
	if m == nil {
		return nil, nil
	}
	out := convertRecord(m).(map[string]any)
	if _, ok := out["currency"]; !ok && splits.HasAmount(raw) {
		out["currency"] = "not known"
	}
	return out, nil
}

func convertRecord(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			val = convertRecord(val)
			key, format := recordKey(k)
			if format == nil {
				out[k] = val
				continue
			}
			if num, ok := val.(json.Number); ok {
				i, err := num.Int64()
				s, ok := format(i)
				if err != nil || !ok {
					// Not a value this key holds: keep it as stored.
					out[k] = val
					continue
				}
				val = s
			}
			out[key] = val
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = convertRecord(val)
		}
		return out
	}
	return v
}

// recordKey names a record key for a model, with the formatter for its
// value when the value is cents or basis points. A formatter reports false
// for a number it cannot hold.
func recordKey(k string) (string, func(int64) (string, bool)) {
	switch {
	case k == "cents":
		return "amount", dollarString
	case strings.HasSuffix(k, "Cents"):
		return strings.TrimSuffix(k, "Cents"), dollarString
	case k == "bp":
		return "percent", percentString
	case strings.HasSuffix(k, "Bp"):
		return strings.TrimSuffix(k, "Bp") + "Percent", percentString
	}
	return k, nil
}

func dollarString(i int64) (string, bool) { return money.FormatDollars(money.Cents(i)), true }

// percentString formats basis points from 0 to 100%, the only rates and
// shares myFi stores.
func percentString(i int64) (string, bool) {
	if i < 0 || i > int64(money.Whole) {
		return "", false
	}
	return money.FormatPercent(money.RateBP(i)), true
}

// promoPlanOut is a 0% promotion's payoff plan.
type promoPlanOut struct {
	AccountID          int64             `json:"account_id"`
	PromotionID        *int64            `json:"promotion_id,omitempty" jsonschema:"the promotion inside a card; missing for a promotion account"`
	Name               string            `json:"name"`
	PurchaseOn         string            `json:"purchase_on,omitempty" jsonschema:"YYYY-MM-DD; missing when a promotion account has none"`
	EndOn              string            `json:"end_on" jsonschema:"the day the 0% rate ends, YYYY-MM-DD"`
	PayoffOn           string            `json:"payoff_on,omitempty" jsonschema:"the end date less payoff_days, YYYY-MM-DD; missing to pay it off by the end date"`
	PayoffDays         *int              `json:"payoff_days,omitempty"`
	Remaining          string            `json:"remaining" jsonschema:"dollars owed today, positive"`
	PayoffAmount       string            `json:"payoff_amount" jsonschema:"dollars left to pay on the payoff date after the amounts due before it, which on a promotion account include overdue ones, positive"`
	Overdue            string            `json:"overdue" jsonschema:"dollars of remaining in overdue payments; 0.00 for a promotion inside a card"`
	AmountUnknown      bool              `json:"amount_unknown" jsonschema:"true when the promotion has neither a balance nor a purchase amount: remaining and payoff_amount are 0 and not known"`
	RemainingPredicted bool              `json:"remaining_predicted" jsonschema:"true when remaining is an estimate: from a predicted balance, or the purchase less the payments since"`
	PayoffPredicted    bool              `json:"payoff_predicted" jsonschema:"true when payoff_amount is an estimate: scheduled payments were taken off, or remaining is an estimate"`
	NeedsPayoff        bool              `json:"needs_payoff" jsonschema:"true when payoff_on is set and a payoff is left after the regular payments, or the amount is not known"`
	PayoffPaid         bool              `json:"payoff_paid" jsonschema:"true when a promotion inside a card has its payoff item marked paid another way (linked payments that cover it do not count): payoff_amount is 0, and from the payoff date remaining is 0 until a balance confirmed on or after it says otherwise"`
	Ended              bool              `json:"ended" jsonschema:"true when the end date has passed"`
	BackInterest       string            `json:"back_interest,omitempty" jsonschema:"dollars of interest charged back to the purchase date if a balance is left at the end; missing without a purchase amount"`
	WarnFrom           string            `json:"warn_from" jsonschema:"the day the warning under needs_attention starts, YYYY-MM-DD"`
	PayoffAccount      *payoffAccountOut `json:"payoff_account,omitempty" jsonschema:"the payoff account: the savings account that pays it off; missing without one, and when you cannot see it"`
	PickPayoffAccount  bool              `json:"pick_payoff_account,omitempty" jsonschema:"true when it waits for a choice of payoff account that you can make with set_payoff_account"`
}

type payoffAccountOut struct {
	AccountID int64  `json:"account_id"`
	Name      string `json:"name"`
	Chosen    bool   `json:"chosen" jsonschema:"false for the only savings account there is to use, which nobody had to choose"`
}

func toPromoPlanOut(p accounts.PromoPlan) promoPlanOut {
	out := promoPlanOut{AccountID: p.AccountID, PromotionID: p.PromotionID, Name: p.Name, EndOn: p.EndOn.Format(dateOnly),
		PayoffOn: dateOf(p.PayoffOn), PayoffDays: p.PayoffDays, Remaining: money.FormatDollars(p.Remaining),
		PayoffAmount: money.FormatDollars(p.PayoffAmount), Overdue: money.FormatDollars(p.Overdue), AmountUnknown: p.AmountUnknown, RemainingPredicted: p.RemainingPredicted, PayoffPredicted: p.PayoffPredicted,
		NeedsPayoff: p.NeedsPayoff, PayoffPaid: p.PayoffPaid, Ended: p.Ended, BackInterest: dollarsOf(p.BackInterest),
		WarnFrom: p.WarnFrom.Format(dateOnly), PickPayoffAccount: p.PickPayoffAccount}
	if a := p.PayoffAccount; a != nil {
		out.PayoffAccount = &payoffAccountOut{AccountID: a.ID, Name: a.Name, Chosen: a.Chosen}
	}
	if !p.PurchaseOn.IsZero() {
		out.PurchaseOn = p.PurchaseOn.Format(dateOnly)
	}
	return out
}

// loanPaymentOut is one loan payment, past or future.
type loanPaymentOut struct {
	On        string `json:"on" jsonschema:"the due date, YYYY-MM-DD"`
	Paid      string `json:"paid" jsonschema:"dollars of the whole payment, escrow included; 0.00 for a past due date with no payment"`
	Principal string `json:"principal" jsonschema:"dollars that lowered the loan"`
	Interest  string `json:"interest" jsonschema:"dollars the lender charged"`
	Escrow    string `json:"escrow" jsonschema:"dollars that went to escrow"`
	Extra     string `json:"extra" jsonschema:"dollars of principal above the schedule's for that month"`
	Estimated bool   `json:"estimated" jsonschema:"true when the split is myFi's estimate from the rate, not from the loan's balances; every future payment is estimated"`
	Future    bool   `json:"future" jsonschema:"true for a payment from the schedule, after today"`
}

// loanComparisonOut sets paying a loan faster against saving the extra, on
// the day paying faster ends the loan.
type loanComparisonOut struct {
	BaseMonths     int    `json:"base_months" jsonschema:"months to pay off at the regular payment"`
	FastMonths     int    `json:"fast_months" jsonschema:"months to pay off with the extra amount"`
	InterestSaved  string `json:"interest_saved" jsonschema:"dollars of loan interest the extra amount avoids"`
	FastSavings    string `json:"fast_savings" jsonschema:"paying faster, on the day it ends the loan: dollars the last, smaller payment leaves over; nothing is owed"`
	SaveSavings    string `json:"save_savings" jsonschema:"saving instead, on that day: dollars in savings, interest included"`
	SaveOwed       string `json:"save_owed" jsonschema:"saving instead, on that day: dollars still owed on the regular schedule"`
	InterestEarned string `json:"interest_earned" jsonschema:"saving instead: dollars of savings interest in save_savings"`
}

// escrowEntryOut is one escrow entry of a loan.
type escrowEntryOut struct {
	FromOn string `json:"from_on" jsonschema:"the first payment date the amount applies to, YYYY-MM-DD"`
	Amount string `json:"amount" jsonschema:"dollars of each payment that go to escrow"`
}

// savingsChoiceOut is a savings account the loan comparison can use.
type savingsChoiceOut struct {
	AccountID int64  `json:"account_id"`
	Name      string `json:"name"`
	Balance   string `json:"balance" jsonschema:"today's balance in dollars"`
	Rate      string `json:"rate" jsonschema:"the current rate, an APY in percent"`
}

// loanOut is a loan's summary.
type loanOut struct {
	Balance          string             `json:"balance" jsonschema:"today's balance in dollars, negative when owed"`
	BalancePredicted bool               `json:"balance_predicted" jsonschema:"true when the balance is a manual loan's prediction"`
	Rate             string             `json:"rate" jsonschema:"yearly interest rate in percent"`
	Payment          string             `json:"payment" jsonschema:"dollars of the statement payment, escrow included"`
	Escrow           string             `json:"escrow" jsonschema:"dollars of today's escrow part of each payment"`
	Payments         []loanPaymentOut   `json:"payments" jsonschema:"oldest first, past then future"`
	InterestPaid     string             `json:"interest_paid" jsonschema:"dollars of interest in the past payments"`
	InterestToCome   string             `json:"interest_to_come" jsonschema:"dollars of interest in the future payments, an estimate"`
	PaidCount        int                `json:"paid_count" jsonschema:"past payments with money paid"`
	EstimatedCount   int                `json:"estimated_count" jsonschema:"past payments with money paid whose split is estimated"`
	EndOn            string             `json:"end_on,omitempty" jsonschema:"the last payment's date, YYYY-MM-DD: an estimate when end_on_estimated is true, else the payment that paid the loan off; missing when the loan is never paid off or its balance is not known"`
	EndOnEstimated   bool               `json:"end_on_estimated" jsonschema:"true when end_on is the last future payment of the schedule, an estimate"`
	EscrowEntries    []escrowEntryOut   `json:"escrow_entries" jsonschema:"the loan's escrow entries, oldest first; update_account's remove_escrow takes an entry's from_on"`
	StatedEndOn      string             `json:"stated_end_on,omitempty" jsonschema:"the end the loan's details state, YYYY-MM-DD; given only when it falls in another month than end_on"`
	StartKnown       bool               `json:"start_known" jsonschema:"true when the payments before myFi had the account are estimated from the original amount; false when they are left out"`
	NeverPaid        bool               `json:"never_paid" jsonschema:"true when the regular payment does not cover the interest: there are no future payments and no comparison"`
	Comparison       *loanComparisonOut `json:"comparison,omitempty" jsonschema:"given with both extra and savings_rate; every figure is an estimate"`
	SavingsChoices   []savingsChoiceOut `json:"savings_choices" jsonschema:"savings accounts you can see with a current rate, not hidden, in US dollars, largest balance first; a choice's rate can be savings_rate"`
}

func toLoanOut(l accounts.LoanSummary) *loanOut {
	out := &loanOut{Balance: money.FormatDollars(l.Balance), BalancePredicted: l.BalancePredicted, Rate: money.FormatPercent(l.RateBP),
		Payment: money.FormatDollars(l.Payment), Escrow: money.FormatDollars(l.Escrow), Payments: make([]loanPaymentOut, 0, len(l.Payments)),
		InterestPaid: money.FormatDollars(l.InterestPaid), InterestToCome: money.FormatDollars(l.InterestToCome),
		PaidCount: l.PaidCount, EstimatedCount: l.EstimatedCount, StatedEndOn: dateOf(l.StatedEndOn),
		StartKnown: l.StartKnown, NeverPaid: l.NeverPaid, EndOnEstimated: l.EndOnEstimated,
		EscrowEntries: make([]escrowEntryOut, 0, len(l.EscrowEntries)), SavingsChoices: make([]savingsChoiceOut, 0, len(l.SavingsChoices))}
	for _, c := range l.SavingsChoices {
		out.SavingsChoices = append(out.SavingsChoices, savingsChoiceOut{AccountID: c.AccountID, Name: c.Name,
			Balance: money.FormatDollars(c.Balance), Rate: money.FormatPercent(c.RateBP)})
	}
	for _, e := range l.EscrowEntries {
		out.EscrowEntries = append(out.EscrowEntries, escrowEntryOut{FromOn: e.FromOn.Format(dateOnly), Amount: money.FormatDollars(e.Amount)})
	}
	for _, p := range l.Payments {
		out.Payments = append(out.Payments, loanPaymentOut{On: p.On.Format(dateOnly), Paid: money.FormatDollars(p.Paid),
			Principal: money.FormatDollars(p.Split.Principal), Interest: money.FormatDollars(p.Split.Interest),
			Escrow: money.FormatDollars(p.Split.Escrow), Extra: money.FormatDollars(p.Extra), Estimated: p.Estimated, Future: p.Future})
	}
	if !l.EndOn.IsZero() {
		out.EndOn = l.EndOn.Format(dateOnly)
	}
	if c := l.Comparison; c != nil {
		out.Comparison = &loanComparisonOut{BaseMonths: c.BaseMonths, FastMonths: c.FastMonths,
			InterestSaved: money.FormatDollars(c.InterestSaved), FastSavings: money.FormatDollars(c.FastSavings),
			SaveSavings: money.FormatDollars(c.SaveSavings), SaveOwed: money.FormatDollars(c.SaveOwed),
			InterestEarned: money.FormatDollars(c.InterestEarned)}
	}
	return out
}

type getLoanIn struct {
	AccountID   int64  `json:"account_id" jsonschema:"the loan, promotion, or card with promotions"`
	Extra       string `json:"extra,omitempty" jsonschema:"a loan: dollars more to pay each month, such as 200.00; redraws the future payments"`
	SavingsRate string `json:"savings_rate,omitempty" jsonschema:"a loan, with extra: the APY in percent savings would earn, such as 4.10, for example a rate from savings_choices; adds comparison"`
}

type getLoanOut struct {
	Loan            *loanOut       `json:"loan,omitempty" jsonschema:"a loan's payments and payoff; missing for other accounts and for a loan without details"`
	LoanUnavailable string         `json:"loan_unavailable,omitempty" jsonschema:"why loan is missing: the account is not a loan, or the loan has no details yet"`
	PromotionPlans  []promoPlanOut `json:"promotion_plans" jsonschema:"one payoff plan for a promotion account, or one per promotion inside a card; empty for other accounts"`
}

var getLoanTool = Tool{
	Name:     "get_loan",
	Ops:      []string{"getLoan", "listPromotionPlans"},
	Register: registerGetLoan,
}

func registerGetLoan(s *sdk.Server, e env, t Tool) {
	readTool(s, e, t, &sdk.Tool{
		Title: "Loan and promotion plans",
		Description: "Shows a loan or 0% promotion's payoff (account_id from overview). For a loan with details, " +
			"loan lists each past payment split into principal, interest and escrow, the future payments to " +
			"payoff, and the totals. Give extra (dollars more each month) to redraw the future payments, and " +
			"savings_rate (an APY in percent, such as a rate from savings_choices) as well to compare paying faster against " +
			"saving the extra. For a " +
			"promotion account or a card with promotions, promotion_plans gives each payoff plan: the payoff date, " +
			"what is owed today, what is left to pay off on the payoff date after the regular payments, and the " +
			"back-interest charged if a balance is left at the end, and the payoff account, the savings account that pays it off. Amounts are dollar strings such as \"1250.00\". " +
			"A value marked estimated or predicted is myFi's estimate; back_interest is always myFi's estimate.",
	}, e.getLoan)
}

func (e env) getLoan(ctx context.Context, in getLoanIn) (getLoanOut, error) {
	extra, err := optDollarsArg("extra", in.Extra)
	if err != nil {
		return getLoanOut{}, err
	}
	rate, err := optPercentArg("savings_rate", in.SavingsRate)
	if err != nil {
		return getLoanOut{}, err
	}
	plans, err := e.d.Accounts.PromotionPlans(ctx, e.p.PersonID, in.AccountID)
	if err != nil {
		return getLoanOut{}, err
	}
	out := getLoanOut{PromotionPlans: make([]promoPlanOut, 0, len(plans))}
	for _, p := range plans {
		out.PromotionPlans = append(out.PromotionPlans, toPromoPlanOut(p))
	}
	l, err := e.d.Accounts.LoanFor(ctx, e.p.PersonID, in.AccountID, extra, rate)
	var conflict *accounts.ConflictError
	switch {
	case errors.As(err, &conflict):
		// Not a loan, or a loan without details: no loan summary, and why.
		out.LoanUnavailable = conflict.Reason
	case err != nil:
		return getLoanOut{}, err
	default:
		out.Loan = toLoanOut(l)
	}
	return out, nil
}
