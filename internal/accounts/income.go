package accounts

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/budget"
	"github.com/ReignBock/myfi/internal/money"
)

// IncomeSource is a pay source as the Income screen lists it. NextOn is its
// next pay date from today on that has no answer yet, nil when it has ended.
// NextPlanned is the date NextOn was planned for, nil when it did not move.
type IncomeSource struct {
	PaySource
	AccountName string
	CanEdit     bool
	NextOn      *time.Time
	NextPlanned *time.Time
}

// Income is every pay source on the accounts the actor's panels hold, the next
// to pay first and those that ended last. MonthTotal is what the schedules pay
// in the current calendar month, arrived or not, in MonthCount payments.
type Income struct {
	Sources    []IncomeSource
	MonthTotal money.Cents
	MonthCount int
}

// nextPayDays is how far ahead a pay date is looked for: more than two months,
// so a monthly date that is answered already still has a next one.
const nextPayDays = 70

// Income returns the actor's income.
func (s *Service) Income(ctx context.Context, actor money.PersonID) (Income, error) {
	out := Income{Sources: []IncomeSource{}}
	if err := requirePerson(ctx, s.db, actor); err != nil {
		return out, err
	}
	today := s.today()
	monthStart := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, time.UTC)
	monthEnd := monthStart.AddDate(0, 1, -1)
	err := s.snapshot(ctx, func(tx pgx.Tx) error {
		panels, err := panelsOf(ctx, tx, actor, today)
		if err != nil {
			return err
		}
		for _, p := range panels {
			accts := map[int64]Account{}
			for _, a := range p.Accounts {
				accts[a.ID] = a
			}
			for _, ps := range p.PaySources {
				a := accts[ps.AccountID]
				src := IncomeSource{PaySource: ps, AccountName: a.ShownName(), CanEdit: a.Rights.atLeast(RightsEdit)}
				if src.NextOn, src.NextPlanned, err = nextPayOf(ctx, tx, ps, today); err != nil {
					return err
				}
				n := len(ps.PayDates().Dates(monthStart, monthEnd))
				out.MonthCount += n
				out.MonthTotal += ps.Amount * money.Cents(n)
				out.Sources = append(out.Sources, src)
			}
		}
		return nil
	})
	if err != nil {
		return Income{}, err
	}
	slices.SortStableFunc(out.Sources, func(a, b IncomeSource) int {
		switch {
		case (a.NextOn == nil) != (b.NextOn == nil):
			if a.NextOn == nil {
				return 1
			}
			return -1
		case a.NextOn != nil && !a.NextOn.Equal(*b.NextOn):
			return a.NextOn.Compare(*b.NextOn)
		}
		return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}

// nextPayOf returns the first date from today on that is neither matched nor
// marked not coming, and the date it was planned for when it moved.
func nextPayOf(ctx context.Context, q querier, p PaySource, today time.Time) (on, planned *time.Time, err error) {
	// Pay that starts later has its first date around its start.
	until := today
	if p.StartOn.After(until) {
		until = p.StartOn
	}
	open, err := openPayOf(ctx, q, []PaySource{p}, today, until.AddDate(0, 0, nextPayDays))
	if err != nil {
		return nil, nil, err
	}
	for _, d := range open {
		if d.missed {
			continue
		}
		for _, pay := range p.PayDates().Pays(d.on, d.on) {
			if !pay.Planned.Equal(d.on) {
				planned = &pay.Planned
			}
		}
		return &d.on, planned, nil
	}
	return nil, nil, nil
}

// maxPayPreview is how many dates PreviewPay returns.
const maxPayPreview = 3

// PreviewPay returns the next pay dates of a schedule that is not saved, from
// today on, at most maxPayPreview. The input's name and amount are not read.
func (s *Service) PreviewPay(ctx context.Context, actor money.PersonID, in PaySourceInput) ([]budget.Pay, error) {
	if err := requirePerson(ctx, s.db, actor); err != nil {
		return nil, err
	}
	in.Name, in.Amount = "Pay", 1
	v, err := in.validate()
	if err != nil {
		return nil, err
	}
	from := s.today()
	until := from
	if v.StartOn.After(until) {
		until = v.StartOn
	}
	p := PaySource{Schedule: v.Schedule, Day1: v.Day1, Day2: v.Day2, StartOn: v.StartOn, StoppedOn: v.StoppedOn, ClosedDay: v.ClosedDay}
	pays := p.PayDates().Pays(from, until.AddDate(0, 0, maxPayPreview*31+nextPayDays))
	return pays[:min(len(pays), maxPayPreview)], nil
}

// incomeActions are the budget history actions IncomeHistory lists and
// BudgetHistory leaves out.
var incomeActions = []string{ActionPayAdded, ActionPayUpdated, ActionPayRemoved}

// IncomeHistory returns the changes to pay sources in every panel the actor
// sees, newest first. before and limit work as in BudgetHistory.
func (s *Service) IncomeHistory(ctx context.Context, actor money.PersonID, before int64, limit int) ([]HistoryEntry, error) {
	if err := checkHistoryPage(before, limit); err != nil {
		return nil, err
	}
	if err := requirePerson(ctx, s.db, actor); err != nil {
		return nil, err
	}
	out := []HistoryEntry{}
	err := s.snapshot(ctx, func(tx pgx.Tx) error {
		budgets, err := s.visibleBudgets(ctx, tx, actor)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `select h.id, h.at, h.actor_id, coalesce(p.display_name, ''), h.action, h.via_ai, h.before, h.after
			from budget_history h left join people p on p.id = h.actor_id
			where h.budget_id = any($1) and h.action = any($2) and ($3 = 0 or h.id < $3)
			order by h.id desc limit $4`, budgets, incomeActions, before, limit)
		if err != nil {
			return fmt.Errorf("list income history: %w", err)
		}
		if out, err = scanHistory(rows, out); err != nil {
			return err
		}
		for i := range out {
			if err := inDollarsOnly(&out[i].Before, &out[i].After); err != nil {
				return err
			}
		}
		return s.hideHistoryDetails(ctx, tx, actor, out)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
