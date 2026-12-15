package mcp

import (
	"context"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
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
	OwnerID      int64      `json:"owner_id"`
	OwnerName    string     `json:"owner_name"`
	BankName     string     `json:"bank_name,omitempty"`
	Currency     string     `json:"currency"`
	Manual       bool       `json:"manual" jsonschema:"true for an account the person keeps by hand, false for one synced from a bank"`
	Hidden       bool       `json:"hidden"`
	Balance      string     `json:"balance" jsonschema:"dollars, such as 1234.56; positive is money in the account, negative is owed"`
	BalanceOn    string     `json:"balance_on,omitempty" jsonschema:"the date of the balance, YYYY-MM-DD"`
	Predicted    bool       `json:"predicted" jsonschema:"true when the balance is a prediction, not a bank figure"`
	Available    string     `json:"available,omitempty" jsonschema:"dollars the bank says are available"`
	LastSyncedAt *time.Time `json:"last_synced_at,omitempty"`
	Rights       string     `json:"rights" jsonschema:"your rights on the account: owner, edit, or view"`
}

// dueOut is an amount due on the overview.
type dueOut struct {
	AccountID   int64  `json:"account_id"`
	AccountName string `json:"account_name"`
	Kind        string `json:"kind"`
	DueOn       string `json:"due_on" jsonschema:"YYYY-MM-DD"`
	FinanceDay  string `json:"finance_day,omitempty" jsonschema:"the finance day the payment belongs to, YYYY-MM-DD"`
	Amount      string `json:"amount" jsonschema:"dollars due, positive"`
	Paid        string `json:"paid" jsonschema:"dollars paid toward it so far, positive"`
	Planned     string `json:"planned,omitempty" jsonschema:"dollars the person plans to pay on a card"`
	Covered     bool   `json:"covered" jsonschema:"true when the payments made cover the amount"`
	Overdue     bool   `json:"overdue"`
	Predicted   bool   `json:"predicted" jsonschema:"true when the amount is a prediction"`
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
	Kind         string    `json:"kind"`
	ConnectionID *int64    `json:"connection_id,omitempty"`
	AccountID    *int64    `json:"account_id,omitempty"`
	AccountName  string    `json:"account_name,omitempty"`
	Code         string    `json:"code"`
	Message      string    `json:"message"`
	At           time.Time `json:"at"`
}

type overviewIn struct {
	View string `json:"view,omitempty" jsonschema:"ours (the default): every account you can see; mine: only your own accounts"`
}

type overviewOut struct {
	You                personOut       `json:"you"`
	Today              string          `json:"today" jsonschema:"today in myFi's time zone, YYYY-MM-DD"`
	TimeZone           string          `json:"time_zone"`
	People             []personOut     `json:"people" jsonschema:"everyone who can be added to a split group"`
	View               string          `json:"view"`
	Cash               string          `json:"cash" jsonschema:"dollars in checking and savings, US dollar accounts only"`
	Due                []dueOut        `json:"due" jsonschema:"what is due by the current finance day, and everything overdue"`
	LeftAfterDue       string          `json:"left_after_due" jsonschema:"dollars of cash left after paying what is due and not covered"`
	LeftAfterPredicted bool            `json:"left_after_due_predicted" jsonschema:"true when a predicted amount is part of left_after_due"`
	Accounts           []accountOut    `json:"accounts"`
	FinanceDays        []int           `json:"finance_days" jsonschema:"days of the month the person is paid; empty when not set"`
	Connections        []connectionOut `json:"connections" jsonschema:"your own bank connections"`
	NeedsAttention     []attentionOut  `json:"needs_attention"`
}

var overviewTool = Tool{
	Name:     "overview",
	Ops:      []string{"getMe", "listPeople", "getOverview", "listAccounts", "getFinanceDays", "listConnections", "listAttention"},
	Register: registerOverview,
}

func registerOverview(s *sdk.Server, e env) {
	addTool(s, e, &sdk.Tool{
		Name:  "overview",
		Title: "Overview",
		Description: "Start here. Shows who you are, today's date, the people in the family, cash on hand, " +
			"what is due by the current finance day, every account you can see with its ID and balance, " +
			"your finance days, your bank connections, and what needs attention. " +
			"Amounts are dollar strings such as \"1234.56\". Balances keep the bank's sign: " +
			"positive is money in the account, negative is owed on a card or loan. Due amounts are positive.",
		Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true},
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
		LeftAfterDue:       money.FormatDollars(o.LeftAfter),
		LeftAfterPredicted: o.LeftAfterPredicted,
		Accounts:           make([]accountOut, 0, len(accts)),
		FinanceDays:        append([]int{}, days...),
		Connections:        make([]connectionOut, 0, len(conns)),
		NeedsAttention:     make([]attentionOut, 0, len(o.Attention)),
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
	for _, a := range o.Attention {
		out.NeedsAttention = append(out.NeedsAttention, attentionOut{Kind: a.Kind, ConnectionID: a.ConnectionID,
			AccountID: a.AccountID, AccountName: a.AccountName, Code: a.Code, Message: a.Message, At: a.At})
	}
	return out, nil
}

func toAccountOut(a accounts.Account) accountOut {
	out := accountOut{ID: a.ID, Name: a.ShownName(), Kind: a.Kind, OwnerID: int64(a.OwnerID), OwnerName: a.OwnerName,
		BankName: a.BankName, Currency: a.Currency, Manual: a.Manual, Hidden: a.Hidden,
		Balance: money.FormatDollars(a.Balance), Predicted: a.Predicted, LastSyncedAt: a.LastSyncedAt,
		Rights: string(a.Rights)}
	if !a.BalanceOn.IsZero() {
		out.BalanceOn = a.BalanceOn.Format(dateOnly)
	}
	if a.Available != nil {
		out.Available = money.FormatDollars(*a.Available)
	}
	return out
}

func toDueOut(d accounts.Due) dueOut {
	out := dueOut{AccountID: d.AccountID, AccountName: d.AccountName, Kind: d.Kind, DueOn: d.DueOn.Format(dateOnly),
		Amount: money.FormatDollars(d.Amount), Paid: money.FormatDollars(d.Paid), Covered: d.Covered,
		Overdue: d.Overdue, Predicted: d.Predicted}
	if d.HasFinanceDay {
		out.FinanceDay = d.FinanceDay.Format(dateOnly)
	}
	if d.Planned != nil {
		out.Planned = money.FormatDollars(*d.Planned)
	}
	return out
}
