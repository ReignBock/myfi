package mcp

import (
	"context"
	"fmt"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

type getSavingsIn struct {
	AccountID int64 `json:"account_id" jsonschema:"the savings account"`
	Year      int   `json:"year,omitempty" jsonschema:"the calendar year of the interest earned, from 2000 to this year; leave out for this year"`
}

// savingsRateOut is one rate row of a savings account.
type savingsRateOut struct {
	FromOn string `json:"from_on" jsonschema:"the date the rate took effect, YYYY-MM-DD"`
	Rate   string `json:"rate" jsonschema:"the APY in percent"`
}

// interestPaymentOut is one interest payment.
type interestPaymentOut struct {
	TransactionID int64  `json:"transaction_id"`
	On            string `json:"on" jsonschema:"YYYY-MM-DD"`
	Amount        string `json:"amount" jsonschema:"dollars, positive"`
	Description   string `json:"description"`
}

// interestPickOut is a synced savings account's interest pick.
type interestPickOut struct {
	Description   string              `json:"description" jsonschema:"the picked transaction's description; transactions with the same words in the same order count as interest"`
	TransactionID *int64              `json:"transaction_id,omitempty" jsonschema:"the picked transaction; missing once it is gone"`
	Latest        *interestPaymentOut `json:"latest,omitempty" jsonschema:"the newest interest payment"`
}

// interestMonthOut is the interest earned in one calendar month.
type interestMonthOut struct {
	Month   string `json:"month" jsonschema:"YYYY-MM"`
	Amount  string `json:"amount" jsonschema:"dollars of interest earned"`
	Pending bool   `json:"pending,omitempty" jsonschema:"true for this month while its interest has not come and myFi knows what to look for"`
	Future  bool   `json:"future,omitempty" jsonschema:"true for a month after this one"`
}

// rateCheckOut is the check of the newest interest payment against the
// typed rate.
type rateCheckOut struct {
	Ran             bool   `json:"ran" jsonschema:"true when the check ran; reason says why it did not"`
	Estimated       bool   `json:"estimated" jsonschema:"true when the check ran: implied_rate is myFi's estimate"`
	Reason          string `json:"reason,omitempty" jsonschema:"why the check did not run: manual (a manual account is not checked), no-interest, no-earlier-payment, period (shorter than 20 days or longer than 45), no-rate (a day of the period has no typed rate), missing-balances (more than 3 days without a balance), or no-balance"`
	TransactionID   int64  `json:"transaction_id,omitempty" jsonschema:"the newest interest payment"`
	InterestOn      string `json:"interest_on,omitempty" jsonschema:"the newest interest payment's date, YYYY-MM-DD"`
	PeriodFrom      string `json:"period_from,omitempty" jsonschema:"the previous interest payment's date, the first day of the period, YYYY-MM-DD"`
	RateFrom        string `json:"rate_from,omitempty" jsonschema:"the day after the previous payment; a rate set from this date covers the period"`
	Days            int    `json:"days" jsonschema:"days in the period, from period_from to the day before interest_on"`
	MissingDays     int    `json:"missing_days" jsonschema:"days of the period without a balance, filled from an earlier day"`
	Interest        string `json:"interest" jsonschema:"dollars of the newest payment, same-day payments added together"`
	BalanceDays     string `json:"balance_days" jsonschema:"the period's daily balances added together, in dollars"`
	ImpliedRate     string `json:"implied_rate" jsonschema:"the APY in percent the interest suggests, an estimate"`
	TypedRate       string `json:"typed_rate" jsonschema:"the typed APY in percent over the period, each rate weighted by its days"`
	Differs         bool   `json:"differs" jsonschema:"true when implied_rate and typed_rate are more than 0.10 percentage points apart"`
	ChangedInPeriod bool   `json:"changed_in_period" jsonschema:"true when a rate row starts inside the period; there is no warning then"`
}

type getSavingsOut struct {
	AccountID int64              `json:"account_id"`
	Manual    bool               `json:"manual"`
	Rate      string             `json:"rate,omitempty" jsonschema:"the current rate, an APY in percent; missing before the first rate row"`
	RateFrom  string             `json:"rate_from,omitempty" jsonschema:"the date the current rate took effect, YYYY-MM-DD"`
	Rates     []savingsRateOut   `json:"rates" jsonschema:"every rate row, newest first; a future row is a change the bank announced"`
	Pick      *interestPickOut   `json:"pick,omitempty" jsonschema:"a synced account's interest pick; missing on a manual account and before a pick"`
	Year      int                `json:"year"`
	Months    []interestMonthOut `json:"months" jsonschema:"the 12 months of year, January first"`
	YearTotal string             `json:"year_total" jsonschema:"dollars of interest earned in year"`
	Years     []int              `json:"years" jsonschema:"every year with interest, newest first, always with this year"`
	Check     rateCheckOut       `json:"check" jsonschema:"the check of the newest interest payment against the typed rate"`
}

func toGetSavingsOut(s accounts.Savings) getSavingsOut {
	out := getSavingsOut{AccountID: s.AccountID, Manual: s.Manual, Year: s.Year, YearTotal: money.FormatDollars(s.YearTotal),
		Rates: make([]savingsRateOut, 0, len(s.Rates)), Months: make([]interestMonthOut, 0, len(s.Months)),
		Years: append([]int{}, s.Years...)}
	for _, r := range s.Rates {
		out.Rates = append(out.Rates, savingsRateOut{FromOn: r.FromOn.Format(dateOnly), Rate: money.FormatPercent(r.RateBP)})
	}
	if c := s.Current; c != nil {
		out.Rate, out.RateFrom = money.FormatPercent(c.RateBP), c.FromOn.Format(dateOnly)
	}
	if p := s.Pick; p != nil {
		out.Pick = &interestPickOut{Description: p.Description, TransactionID: p.TransactionID}
		if l := p.Latest; l != nil {
			out.Pick.Latest = &interestPaymentOut{TransactionID: l.TransactionID, On: l.On.Format(dateOnly),
				Amount: money.FormatDollars(l.Amount), Description: l.Description}
		}
	}
	for _, m := range s.Months {
		out.Months = append(out.Months, interestMonthOut{Month: fmt.Sprintf("%04d-%02d", s.Year, int(m.Month)),
			Amount: money.FormatDollars(m.Amount), Pending: m.Pending, Future: m.Future})
	}
	c := s.Check
	out.Check = rateCheckOut{Ran: c.Ran, Estimated: c.Ran, Reason: c.Reason, TransactionID: c.TransactionID,
		InterestOn: dayIfSet(c.InterestOn), PeriodFrom: dayIfSet(c.PeriodFrom), RateFrom: dayIfSet(c.RateFrom),
		Days: c.Days, MissingDays: c.MissingDays, Interest: money.FormatDollars(c.Interest),
		BalanceDays: money.FormatDollars(c.BalanceDays), ImpliedRate: money.FormatPercent(c.ImpliedBP),
		TypedRate: money.FormatPercent(c.TypedBP), Differs: c.Differs, ChangedInPeriod: c.ChangedInPeriod}
	return out
}

// dayIfSet writes a date as YYYY-MM-DD, or "" for the zero time.
func dayIfSet(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(dateOnly)
}

var getSavingsTool = Tool{
	Name:     "get_savings",
	Ops:      []string{"getSavings"},
	Register: registerGetSavings,
}

func registerGetSavings(s *sdk.Server, e env, t Tool) {
	readTool(s, e, t, &sdk.Tool{
		Title: "Savings rate and interest",
		Description: "Shows a savings account's rate and interest (account_id from overview). rate is the current " +
			"rate, an APY in percent such as \"4.10\", and rates lists every rate row, newest first. pick is the " +
			"interest payment the person picked on a synced account: transactions with the same words in the same " +
			"order count as interest. months gives the interest earned each month of year (this year when left " +
			"out), with year_total and the years that have interest. check compares the newest interest payment " +
			"with the typed rate: implied_rate is myFi's estimate, and reason says why the check did not run. " +
			"Amounts are dollar strings such as \"62.10\".",
	}, func(ctx context.Context, in getSavingsIn) (getSavingsOut, error) {
		v, err := e.d.Accounts.SavingsFor(ctx, e.p.PersonID, in.AccountID, in.Year)
		if err != nil {
			return getSavingsOut{}, err
		}
		return toGetSavingsOut(v), nil
	})
}

type saveSavingsIn struct {
	Action        string `json:"action" jsonschema:"set_rate, remove_rate, set_interest_pick, clear_interest_pick, mark_interest, clear_interest_mark, or dismiss_rate_warning"`
	AccountID     int64  `json:"account_id,omitempty" jsonschema:"set_rate, remove_rate, set_interest_pick, clear_interest_pick and dismiss_rate_warning: the savings account"`
	TransactionID int64  `json:"transaction_id,omitempty" jsonschema:"set_interest_pick, mark_interest and clear_interest_mark: the transaction; dismiss_rate_warning: the interest payment, from overview's needs_attention"`
	FromOn        string `json:"from_on,omitempty" jsonschema:"set_rate and remove_rate: the date the rate took effect, YYYY-MM-DD"`
	Rate          string `json:"rate,omitempty" jsonschema:"set_rate: the APY in percent, such as 4.10"`
	Interest      *bool  `json:"interest,omitempty" jsonschema:"mark_interest: true marks the transaction as interest, false keeps it out"`
}

type saveSavingsOut struct {
	Action string `json:"action"`
	Done   bool   `json:"done" jsonschema:"true when the action is done"`
}

var saveSavingsActions = []string{"set_rate", "remove_rate", "set_interest_pick", "clear_interest_pick", "mark_interest",
	"clear_interest_mark", "dismiss_rate_warning"}

var saveSavingsSchema = enumSchema[saveSavingsIn](map[string][]string{"action": saveSavingsActions})

var saveSavingsTool = Tool{Name: "save_savings",
	Ops: []string{"setSavingsRate", "removeSavingsRate", "setInterestPick", "clearInterestPick", "markInterest",
		"clearInterestMark", "dismissRateWarning"},
	Write: true, Register: registerSaveSavings}

func registerSaveSavings(s *sdk.Server, e env, t Tool) {
	writeTool(s, e, t, &sdk.Tool{
		Title:       "Change a savings account's rate or interest",
		InputSchema: saveSavingsSchema,
		Description: "Changes a savings account (account_id from overview). action set_rate sets the rate from " +
			"from_on: rate is the APY in percent, such as \"4.10\"; a row on the same date is replaced, and a " +
			"future date is allowed. action remove_rate removes the row from from_on. action set_interest_pick " +
			"picks the bank's interest payment on a synced account (transaction_id from list_transactions): " +
			"transactions with the same words in the same order then count as interest. action " +
			"clear_interest_pick clears it. action mark_interest marks one transaction (transaction_id) as interest " +
			"(interest true) or not interest (false), whatever the pick matches; on a manual account it is the " +
			"only way. action clear_interest_mark removes the mark. action dismiss_rate_warning hides the rate " +
			"warning of one interest payment (transaction_id) from overview's needs_attention, for you only.",
	}, func(ctx context.Context, in saveSavingsIn) (saveSavingsOut, error) {
		me, id := e.p.PersonID, in.AccountID
		var err error
		switch in.Action {
		case "set_rate", "remove_rate":
			from, ferr := dateArg("from_on", in.FromOn)
			if ferr != nil {
				return saveSavingsOut{}, ferr
			}
			if in.Action == "remove_rate" {
				if from.IsZero() {
					return saveSavingsOut{}, toolMessage("from_on: Enter the date the rate took effect.")
				}
				err = e.d.Accounts.RemoveSavingsRate(ctx, me, id, from)
				break
			}
			rate, rerr := percentArg("rate", in.Rate)
			if rerr != nil {
				return saveSavingsOut{}, rerr
			}
			err = e.d.Accounts.SetSavingsRate(ctx, me, id, from, rate)
		case "set_interest_pick":
			err = e.d.Accounts.SetInterestPick(ctx, me, id, in.TransactionID)
		case "clear_interest_pick":
			err = e.d.Accounts.ClearInterestPick(ctx, me, id)
		case "mark_interest":
			if in.Interest == nil {
				return saveSavingsOut{}, toolMessage("interest: Choose true or false.")
			}
			err = e.d.Accounts.MarkInterest(ctx, me, in.TransactionID, *in.Interest)
		case "clear_interest_mark":
			err = e.d.Accounts.ClearInterestMark(ctx, me, in.TransactionID)
		case "dismiss_rate_warning":
			err = e.d.Accounts.DismissRateWarning(ctx, me, id, in.TransactionID)
		default:
			return saveSavingsOut{}, badAction("set_rate, remove_rate, set_interest_pick, clear_interest_pick, " +
				"mark_interest, clear_interest_mark, or dismiss_rate_warning")
		}
		if err != nil {
			return saveSavingsOut{}, err
		}
		return saveSavingsOut{Action: in.Action, Done: true}, nil
	})
}
