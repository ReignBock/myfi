package mcp

import (
	"context"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

// paySourceOut is a pay source.
type paySourceOut struct {
	ID        int64  `json:"id"`
	AccountID int64  `json:"account_id"`
	Name      string `json:"name"`
	Amount    string `json:"amount" jsonschema:"dollars each time, positive"`
	Schedule  string `json:"schedule" jsonschema:"weekly, biweekly, semimonthly, or monthly"`
	Day1      int    `json:"day1,omitempty" jsonschema:"monthly and semimonthly: the day of the month"`
	Day2      int    `json:"day2,omitempty" jsonschema:"semimonthly: the second day of the month"`
	StartOn   string `json:"start_on" jsonschema:"the first pay date, YYYY-MM-DD"`
	StoppedOn string `json:"stopped_on,omitempty" jsonschema:"the first day without pay, YYYY-MM-DD"`
	ClosedDay string `json:"closed_day" jsonschema:"when a pay date is a weekend or a Federal Reserve holiday: before pays the business day before, after the business day after, keep the date itself"`
}

func toPaySourceOut(p accounts.PaySource) paySourceOut {
	return paySourceOut{ID: p.ID, AccountID: p.AccountID, Name: p.Name, Amount: money.FormatDollars(p.Amount),
		Schedule: p.Schedule, Day1: p.Day1, Day2: p.Day2, StartOn: p.StartOn.Format(dateOnly), StoppedOn: dateOf(p.StoppedOn),
		ClosedDay: p.ClosedDay}
}

// incomeSourceOut is a pay source with its next date.
type incomeSourceOut struct {
	paySourceOut
	AccountName string `json:"account_name"`
	CanEdit     bool   `json:"can_edit" jsonschema:"true when you may change it"`
	NextOn      string `json:"next_on,omitempty" jsonschema:"the next pay date, YYYY-MM-DD; missing when the pay has ended"`
	PlannedOn   string `json:"next_planned_on,omitempty" jsonschema:"the weekend or holiday next_on moved from, YYYY-MM-DD; missing when it did not move"`
}

type getIncomeIn struct {
	History bool   `json:"history,omitempty" jsonschema:"true to list the recorded changes to pay sources instead"`
	Before  *int64 `json:"before,omitempty" jsonschema:"history: next_before of the page before"`
	Limit   *int   `json:"limit,omitempty" jsonschema:"history: most entries, 1 to 100; 50 when left out"`
}

type getIncomeOut struct {
	Sources    []incomeSourceOut `json:"sources,omitzero" jsonschema:"the next to pay first, those that ended last"`
	Month      string            `json:"month_amount,omitempty" jsonschema:"dollars the schedules pay in the current calendar month, arrived or not, positive"`
	MonthCount *int              `json:"month_count,omitempty" jsonschema:"how many payments month_amount holds"`
	History    []historyEntryOut `json:"history,omitzero" jsonschema:"with history: the changes, newest first"`
	NextBefore *int64            `json:"next_before,omitempty" jsonschema:"history: pass as before for the next page; missing on the last page"`
}

var getIncomeTool = Tool{
	Name:     "get_income",
	Ops:      []string{"getIncome", "listIncomeHistory"},
	Register: registerGetIncome,
}

func registerGetIncome(s *sdk.Server, e env, t Tool) {
	readTool(s, e, t, &sdk.Tool{
		Title: "Income",
		Description: "Lists your income: each pay source on the checking and savings accounts you can see, with its " +
			"schedule, its next pay date and the account it arrives in, and what the schedules pay this calendar " +
			"month. Pay due on a weekend or a Federal Reserve holiday moves as its closed_day says. Give history " +
			"true instead to list the changes to pay sources. Change pay with save_budget. Amounts are dollar strings.",
	}, e.getIncome)
}

func (e env) getIncome(ctx context.Context, in getIncomeIn) (getIncomeOut, error) {
	if in.History {
		return e.incomeHistory(ctx, in)
	}
	inc, err := e.d.Accounts.Income(ctx, e.p.PersonID)
	if err != nil {
		return getIncomeOut{}, err
	}
	out := getIncomeOut{Sources: make([]incomeSourceOut, 0, len(inc.Sources)), Month: money.FormatDollars(inc.MonthTotal),
		MonthCount: &inc.MonthCount}
	for _, src := range inc.Sources {
		out.Sources = append(out.Sources, incomeSourceOut{paySourceOut: toPaySourceOut(src.PaySource), AccountName: src.AccountName,
			CanEdit: src.CanEdit, NextOn: dateOf(src.NextOn), PlannedOn: dateOf(src.NextPlanned)})
	}
	return out, nil
}

func (e env) incomeHistory(ctx context.Context, in getIncomeIn) (getIncomeOut, error) {
	var before int64
	if in.Before != nil {
		before = *in.Before
	}
	limit := historyLimit
	if in.Limit != nil {
		limit = *in.Limit
	}
	hs, err := e.d.Accounts.IncomeHistory(ctx, e.p.PersonID, before, limit)
	if err != nil {
		return getIncomeOut{}, err
	}
	out := getIncomeOut{}
	if out.History, err = accountEntries(hs, ""); err != nil {
		return getIncomeOut{}, err
	}
	if len(hs) == limit {
		last := hs[len(hs)-1].ID
		out.NextBefore = &last
	}
	return out, nil
}
