package mcp

import (
	"context"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

// savingsDepositOut is the savings deposit of an account. Arrived, left, done and
// marked_done are missing when it does not count.
type savingsDepositOut struct {
	Amount          string    `json:"amount" jsonschema:"dollars that go in on each finance day of person"`
	FromAccountID   *int64    `json:"from_account_id,omitempty" jsonschema:"the checking account it comes from; missing when you cannot see that account"`
	FromAccountName string    `json:"from_account_name,omitempty"`
	Person          personOut `json:"person" jsonschema:"who makes the deposit"`
	Mine            bool      `json:"mine" jsonschema:"true when the deposit is yours"`
	Counts          bool      `json:"counts" jsonschema:"false when the deposit counts nothing for now; reason says why, when you can see the checking account"`
	Reason          string    `json:"reason,omitempty" jsonschema:"no-finance-days (person has none), other-currency (one of the accounts is not in US dollars any more), hidden (one of the accounts is hidden) or no-access (person lost access to myFi); missing when the deposit counts, and when you cannot see the checking account"`
	Arrived         string    `json:"arrived,omitempty" jsonschema:"dollars in so far that count toward it, in the finance-day period that holds today"`
	Left            string    `json:"left,omitempty" jsonschema:"dollars still to set aside in that period"`
	Done            *bool     `json:"done,omitempty" jsonschema:"true when the money of that period arrived or is on its way, or marked_done"`
	MarkedDone      *bool     `json:"marked_done,omitempty" jsonschema:"true when person marked that period done"`
}

func toSavingsDepositOut(me money.PersonID, d *accounts.DepositDetails) *savingsDepositOut {
	if d == nil {
		return nil
	}
	out := &savingsDepositOut{Amount: money.FormatDollars(d.Amount), FromAccountID: d.FromAccountID, FromAccountName: d.FromName,
		Person: personOut{ID: int64(d.Person), Name: d.PersonName}, Mine: d.Person == me, Counts: d.Counts, Reason: d.Reason}
	if out.Counts {
		out.Arrived, out.Left = money.FormatDollars(d.Arrived), money.FormatDollars(d.Left)
		out.Done, out.MarkedDone = &d.Done, &d.Ticked
	}
	return out
}

// depositStepOut is one of the person's own savings deposits on a finance day.
type depositStepOut struct {
	AccountID       int64  `json:"account_id" jsonschema:"the savings account"`
	AccountName     string `json:"account_name"`
	FromAccountID   int64  `json:"from_account_id" jsonschema:"the checking account it comes from"`
	FromAccountName string `json:"from_account_name"`
	Amount          string `json:"amount" jsonschema:"dollars of the whole savings deposit"`
	Left            string `json:"left" jsonschema:"dollars still to set aside"`
	Done            bool   `json:"done" jsonschema:"true when the money arrived or is on its way, or marked_done"`
	MarkedDone      bool   `json:"marked_done" jsonschema:"true when you marked it done with set_savings_deposit"`
	Arrived         bool   `json:"arrived" jsonschema:"true when the whole savings deposit is in the savings account, so taking marked_done back changes nothing"`
}

func toDepositStepsOut(ds []accounts.DepositStep) []depositStepOut {
	out := make([]depositStepOut, 0, len(ds))
	for _, d := range ds {
		out = append(out, depositStepOut{AccountID: d.AccountID, AccountName: d.AccountName, FromAccountID: d.FromAccountID, FromAccountName: d.FromName,
			Amount: money.FormatDollars(d.Amount), Left: money.FormatDollars(d.Left), Done: d.Done, MarkedDone: d.Ticked, Arrived: d.Arrived})
	}
	return out
}

type setSavingsDepositIn struct {
	AccountID     int64  `json:"account_id" jsonschema:"the savings account, from overview"`
	Action        string `json:"action" jsonschema:"set, remove, done, or dismiss"`
	Amount        string `json:"amount,omitempty" jsonschema:"set: dollars to move in on each finance day, such as 200.00"`
	FromAccountID int64  `json:"from_account_id,omitempty" jsonschema:"set: the US dollar checking account the money comes from, one you can see"`
	Done          *bool  `json:"done,omitempty" jsonschema:"done: true marks this finance-day period done before the money arrives; false takes that back"`
	Kind          string `json:"kind,omitempty" jsonschema:"dismiss: raise for a depositRaise of overview's needs_attention, or correct for a depositCorrect"`
}

type setSavingsDepositOut struct {
	Action string `json:"action"`
	Done   bool   `json:"done" jsonschema:"true when the action is done"`
}

var setSavingsDepositActions = actionsOf[setSavingsDepositIn](
	action{"set", "amount from_account_id"},
	action{"remove", ""},
	action{"done", "done"},
	action{"dismiss", "kind"},
)

var setSavingsDepositSchema = setSavingsDepositActions.schema(map[string][]string{"kind": {"raise", "correct"}})

var setSavingsDepositTool = Tool{Name: "set_savings_deposit",
	Ops:   []string{"setSavingsDeposit", "removeSavingsDeposit", "tickSavingsDeposit", "dismissDepositSuggestion"},
	Write: true, Register: registerSetSavingsDeposit}

func registerSetSavingsDeposit(s *sdk.Server, e env, t Tool) {
	actionTool(s, e, t, &sdk.Tool{
		Title:       "Change a savings deposit",
		InputSchema: setSavingsDepositSchema,
		Description: "Changes the savings deposit of a savings account (account_id): what you move into it on each of your finance days. " +
			"It is a plan and a reminder. myFi never moves money, so the person makes the transfer at their bank. " +
			"action set sets amount (dollars, such as \"200.00\") and from_account_id, the checking account it comes from. It needs edit " +
			"rights, and the deposit becomes yours, whoever set it before. action remove removes it. action done " +
			"marks the current finance-day period done (done true) before the money arrives, or takes that back (done false); only " +
			"the person whose deposit it is can. action dismiss hides a suggestion to change the deposit (kind raise or correct) " +
			"from overview's needs_attention, for you only. It shows again when more is short or the amount that goes in changes.",
	}, setSavingsDepositActions, func(ctx context.Context, in setSavingsDepositIn) (setSavingsDepositOut, error) {
		me, id := e.p.PersonID, in.AccountID
		var err error
		switch in.Action {
		case "set":
			amount, aerr := dollarsArg("amount", in.Amount)
			if aerr != nil {
				return setSavingsDepositOut{}, aerr
			}
			err = e.d.Accounts.SetSavingsDeposit(ctx, me, id, amount, in.FromAccountID)
		case "remove":
			err = e.d.Accounts.RemoveSavingsDeposit(ctx, me, id)
		case "done":
			if in.Done == nil {
				return setSavingsDepositOut{}, toolMessage("done: Choose true or false.")
			}
			err = e.d.Accounts.TickSavingsDeposit(ctx, me, id, *in.Done)
		case "dismiss":
			err = e.d.Accounts.DismissDepositSuggestion(ctx, me, id, accounts.DepositSuggestionKind(in.Kind))
		}
		if err != nil {
			return setSavingsDepositOut{}, err
		}
		return setSavingsDepositOut{Action: in.Action, Done: true}, nil
	})
}

type setPayoffAccountIn struct {
	AccountID       int64  `json:"account_id" jsonschema:"the promotion account, or the card with the promotion"`
	PromotionID     *int64 `json:"promotion_id,omitempty" jsonschema:"the promotion inside a card, from get_account; leave it out for a promotion account"`
	PayoffAccountID *int64 `json:"payoff_account_id,omitempty" jsonschema:"the US dollar savings account that pays it off, one that you and the promotion's owner can see"`
	Clear           bool   `json:"clear,omitempty" jsonschema:"true takes the choice back; leave payoff_account_id out then"`
}

type setPayoffAccountOut struct {
	Done bool `json:"done" jsonschema:"true when the choice is stored"`
}

var setPayoffAccountTool = Tool{Name: "set_payoff_account", Ops: []string{"setPayoffAccount"}, Write: true,
	Register: registerSetPayoffAccount}

func registerSetPayoffAccount(s *sdk.Server, e env, t Tool) {
	writeTool(s, e, t, &sdk.Tool{
		Title: "Choose a payoff account",
		Description: "Chooses the payoff account of a 0% promotion: the one savings account that pays it off. " +
			"account_id is the promotion account, or a card with promotion_id for a promotion inside it. Give payoff_account_id, or clear true to " +
			"take the choice back. It needs edit rights on the promotion. get_savings with coverage true then says whether that " +
			"account covers the payoff. myFi never moves money, so the person pays the promotion off themselves.",
	}, func(ctx context.Context, in setPayoffAccountIn) (setPayoffAccountOut, error) {
		switch {
		case in.PayoffAccountID == nil && !in.Clear:
			return setPayoffAccountOut{}, toolMessage("payoff_account_id: Give the savings account, or clear true.")
		case in.PayoffAccountID != nil && in.Clear:
			return setPayoffAccountOut{}, toolMessage("clear: Give payoff_account_id or clear, not both.")
		}
		if err := e.d.Accounts.SetPayoffAccount(ctx, e.p.PersonID, in.AccountID, in.PromotionID, in.PayoffAccountID); err != nil {
			return setPayoffAccountOut{}, err
		}
		return setPayoffAccountOut{Done: true}, nil
	})
}
