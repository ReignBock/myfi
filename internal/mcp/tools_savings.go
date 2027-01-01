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
	AccountID int64 `json:"account_id,omitempty" jsonschema:"the savings account; leave out with coverage"`
	Year      int   `json:"year,omitempty" jsonschema:"the calendar year of the interest earned, from 2000 to this year; leave out for this year"`
	Coverage  bool  `json:"coverage,omitempty" jsonschema:"true to check that savings cover the 0% payoffs; account_id may then be left out"`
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

// getSavingsOut is a savings account's rate and interest, with coverage when
// asked. With coverage and no account_id only coverage is set: the account
// fields are left out, not zero.
type getSavingsOut struct {
	AccountID *int64              `json:"account_id,omitempty" jsonschema:"the savings account; missing when only coverage was asked for"`
	Manual    *bool               `json:"manual,omitempty" jsonschema:"true for a manual account; missing when only coverage was asked for"`
	Rate      string              `json:"rate,omitempty" jsonschema:"the current rate, an APY in percent; missing before the first rate row"`
	RateFrom  string              `json:"rate_from,omitempty" jsonschema:"the date the current rate took effect, YYYY-MM-DD"`
	Rates     *[]savingsRateOut   `json:"rates,omitempty" jsonschema:"every rate row, newest first; a future row is a change the bank announced"`
	Pick      *interestPickOut    `json:"pick,omitempty" jsonschema:"a synced account's interest pick; missing on a manual account and before a pick"`
	Year      *int                `json:"year,omitempty" jsonschema:"the calendar year of months"`
	Months    *[]interestMonthOut `json:"months,omitempty" jsonschema:"the 12 months of year, January first"`
	YearTotal *string             `json:"year_total,omitempty" jsonschema:"dollars of interest earned in year"`
	Years     *[]int              `json:"years,omitempty" jsonschema:"every year with interest, newest first, always with this year"`
	Check     *rateCheckOut       `json:"check,omitempty" jsonschema:"the check of the newest interest payment against the typed rate"`
	Coverage  *coverageOut        `json:"coverage,omitempty" jsonschema:"with coverage true: whether savings cover the 0% payoffs"`
}

func toGetSavingsOut(s accounts.Savings) getSavingsOut {
	id, manual, year, yearTotal := s.AccountID, s.Manual, s.Year, money.FormatDollars(s.YearTotal)
	rates, months, years := make([]savingsRateOut, 0, len(s.Rates)), make([]interestMonthOut, 0, len(s.Months)), append([]int{}, s.Years...)
	out := getSavingsOut{AccountID: &id, Manual: &manual, Year: &year, YearTotal: &yearTotal, Rates: &rates, Months: &months, Years: &years}
	for _, r := range s.Rates {
		rates = append(rates, savingsRateOut{FromOn: r.FromOn.Format(dateOnly), Rate: money.FormatPercent(r.RateBP)})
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
		months = append(months, interestMonthOut{Month: fmt.Sprintf("%04d-%02d", s.Year, int(m.Month)),
			Amount: money.FormatDollars(m.Amount), Pending: m.Pending, Future: m.Future})
	}
	c := s.Check
	out.Check = &rateCheckOut{Ran: c.Ran, Estimated: c.Ran, Reason: c.Reason, TransactionID: c.TransactionID,
		InterestOn: dayIfSet(c.InterestOn), PeriodFrom: dayIfSet(c.PeriodFrom), RateFrom: dayIfSet(c.RateFrom),
		Days: c.Days, MissingDays: c.MissingDays, Interest: money.FormatDollars(c.Interest),
		BalanceDays: money.FormatDollars(c.BalanceDays), ImpliedRate: money.FormatPercent(c.ImpliedBP),
		TypedRate: money.FormatPercent(c.TypedBP), Differs: c.Differs, ChangedInPeriod: c.ChangedInPeriod}
	return out
}

// coveragePayoffOut is one 0% payoff in the coverage check.
type coveragePayoffOut struct {
	Key             string `json:"key" jsonschema:"a<account ID> for a promotion account, p<promotion ID> for a promotion inside a card"`
	AccountID       int64  `json:"account_id"`
	AccountName     string `json:"account_name"`
	PromotionID     *int64 `json:"promotion_id,omitempty" jsonschema:"the promotion inside a card; missing for a promotion account"`
	Name            string `json:"name" jsonschema:"the promotion's name"`
	On              string `json:"on" jsonschema:"the payoff date, else the end date, YYYY-MM-DD"`
	Amount          string `json:"amount" jsonschema:"dollars left to pay, the payoff and the overdue payments, positive; 0.00 when amount_unknown"`
	AmountUnknown   bool   `json:"amount_unknown" jsonschema:"true when the amount is not known: the payoff takes nothing and is neither covered nor short"`
	Predicted       bool   `json:"predicted" jsonschema:"true when amount is an estimate"`
	ResultPredicted bool   `json:"result_predicted" jsonschema:"true when covered, left and short depend on a predicted amount, on predicted savings, or on an earlier amount not known"`
	Covered         bool   `json:"covered" jsonschema:"true when the savings left held the amount"`
	Left            string `json:"left" jsonschema:"dollars the savings hold after this payoff; 0.00 unless covered"`
	Short           string `json:"short" jsonschema:"dollars the savings lack for this payoff; 0.00 unless short"`
}

// coverageSavingOut is one savings account the check counts.
type coverageSavingOut struct {
	AccountID int64  `json:"account_id"`
	Name      string `json:"name"`
}

// coverageOut is the check that savings cover the 0% payoffs.
type coverageOut struct {
	Ran                 bool                `json:"ran" jsonschema:"false when you see no US dollar savings account that is not hidden; nothing else is set then"`
	Savings             string              `json:"savings" jsonschema:"dollars in those savings accounts now"`
	SavingsPredicted    bool                `json:"savings_predicted" jsonschema:"true when any of those balances is predicted"`
	Payoffs             []coveragePayoffOut `json:"payoffs" jsonschema:"in date order, each taking what the savings still hold"`
	Total               string              `json:"total" jsonschema:"dollars of every known amount added"`
	TotalShort          string              `json:"total_short" jsonschema:"dollars the savings lack across the short payoffs"`
	ShortCount          int                 `json:"short_count" jsonschema:"how many payoffs are short"`
	SavingsAccounts     []coverageSavingOut `json:"savings_accounts" jsonschema:"the savings accounts in savings, in Accounts order"`
	TotalShortPredicted bool                `json:"total_short_predicted" jsonschema:"true when total_short rests on a predicted figure: a predicted or unknown amount up to the last short payoff, or predicted savings; false when nothing is short"`
}

func toCoverageOut(c accounts.Coverage) *coverageOut {
	out := &coverageOut{Ran: c.Ran, Savings: money.FormatDollars(c.Savings), SavingsPredicted: c.SavingsPredicted,
		Payoffs: make([]coveragePayoffOut, 0, len(c.Payoffs)), Total: money.FormatDollars(c.Total),
		TotalShort: money.FormatDollars(c.TotalShort), ShortCount: c.ShortCount, TotalShortPredicted: c.TotalShortPredicted,
		SavingsAccounts: make([]coverageSavingOut, 0, len(c.SavingsAccounts))}
	for _, a := range c.SavingsAccounts {
		out.SavingsAccounts = append(out.SavingsAccounts, coverageSavingOut{AccountID: a.ID, Name: a.Name})
	}
	for _, p := range c.Payoffs {
		out.Payoffs = append(out.Payoffs, coveragePayoffOut{Key: p.Key, AccountID: p.AccountID, AccountName: p.AccountName,
			PromotionID: p.PromotionID, Name: p.Name, On: p.On.Format(dateOnly), Amount: money.FormatDollars(p.Amount),
			AmountUnknown: p.AmountUnknown, Predicted: p.Predicted, ResultPredicted: p.ResultPredicted, Covered: p.Covered,
			Left: money.FormatDollars(p.Left), Short: money.FormatDollars(p.Short)})
	}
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
	Ops:      []string{"getSavings", "getSavingsCoverage"},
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
			"coverage true adds coverage, whether the savings you see cover the 0% payoffs: each payoff, in " +
			"date order, takes what is left; covered says it fits and short what it lacks. A payoff with an " +
			"unknown amount takes nothing, and result_predicted flags a result that rests on a predicted " +
			"figure. With coverage true, account_id may be left out: only coverage comes back then, and the account fields are missing. total_short_predicted flags a total_short that rests on a predicted figure. " +
			"Amounts are dollar strings such as \"62.10\".",
	}, func(ctx context.Context, in getSavingsIn) (getSavingsOut, error) {
		var cov *coverageOut
		if in.Coverage {
			c, err := e.d.Accounts.SavingsCoverage(ctx, e.p.PersonID)
			if err != nil {
				return getSavingsOut{}, err
			}
			cov = toCoverageOut(c)
			if in.AccountID == 0 {
				return getSavingsOut{Coverage: cov}, nil
			}
		}
		v, err := e.d.Accounts.SavingsFor(ctx, e.p.PersonID, in.AccountID, in.Year)
		if err != nil {
			return getSavingsOut{}, err
		}
		out := toGetSavingsOut(v)
		out.Coverage = cov
		return out, nil
	})
}

type saveSavingsIn struct {
	Action        string `json:"action" jsonschema:"set_rate, remove_rate, set_interest_pick, clear_interest_pick, mark_interest, clear_interest_mark, dismiss_rate_warning, or dismiss_shortfall_warning"`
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

var saveSavingsActions = actionsOf[saveSavingsIn](
	action{"set_rate", "account_id from_on rate"},
	action{"remove_rate", "account_id from_on"},
	action{"set_interest_pick", "account_id transaction_id"},
	action{"clear_interest_pick", "account_id"},
	action{"mark_interest", "transaction_id interest"},
	action{"clear_interest_mark", "transaction_id"},
	action{"dismiss_rate_warning", "account_id transaction_id"},
	action{"dismiss_shortfall_warning", ""},
)

var saveSavingsSchema = saveSavingsActions.schema(nil)

var saveSavingsTool = Tool{Name: "save_savings",
	Ops: []string{"setSavingsRate", "removeSavingsRate", "setInterestPick", "clearInterestPick", "markInterest",
		"clearInterestMark", "dismissRateWarning", "dismissShortfallWarning"},
	Write: true, Register: registerSaveSavings}

func registerSaveSavings(s *sdk.Server, e env, t Tool) {
	actionTool(s, e, t, &sdk.Tool{
		Title:       "Change a savings account's rate or interest",
		InputSchema: saveSavingsSchema,
		Description: "Changes the rate and interest of savings accounts, and hides warnings about savings. set_rate, remove_rate, " +
			"set_interest_pick, clear_interest_pick and dismiss_rate_warning need account_id, from overview. action set_rate sets the rate from " +
			"from_on: rate is the APY in percent, such as \"4.10\"; a row on the same date is replaced, and a " +
			"future date is allowed. action remove_rate removes the row from from_on. action set_interest_pick " +
			"picks the bank's interest payment on a synced account (transaction_id from list_transactions): " +
			"transactions with the same words in the same order then count as interest. action " +
			"clear_interest_pick clears it. action mark_interest marks one transaction (transaction_id) as interest " +
			"(interest true) or not interest (false), whatever the pick matches; on a manual account it is the " +
			"only way. action clear_interest_mark removes the mark. action dismiss_rate_warning hides the rate " +
			"warning of one interest payment (transaction_id) from overview's needs_attention, for you only. action " +
			"dismiss_shortfall_warning hides the shortfall warning (savings do not cover every 0% payoff) for you only; " +
			"it shows again when the total short grows, when another payoff falls short, or after savings covered every payoff (reading overview or get_savings coverage while nothing is short clears it), and it fails when savings cover every payoff.",
	}, saveSavingsActions, func(ctx context.Context, in saveSavingsIn) (saveSavingsOut, error) {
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
		case "dismiss_shortfall_warning":
			err = e.d.Accounts.DismissShortfallWarning(ctx, me)
		case "dismiss_rate_warning":
			err = e.d.Accounts.DismissRateWarning(ctx, me, id, in.TransactionID)
		}
		if err != nil {
			return saveSavingsOut{}, err
		}
		return saveSavingsOut{Action: in.Action, Done: true}, nil
	})
}
