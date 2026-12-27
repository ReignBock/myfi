package api

import (
	"context"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/api/gen"
)

// GetIncome lists the caller's income.
func (s *Server) GetIncome(ctx context.Context, _ gen.GetIncomeRequestObject) (gen.GetIncomeResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	in, err := s.Accounts.Income(ctx, me)
	if err != nil {
		return nil, err
	}
	out := gen.Income{MonthCents: int64(in.MonthTotal), MonthCount: in.MonthCount, Sources: make([]gen.IncomeSource, 0, len(in.Sources))}
	for _, src := range in.Sources {
		o := gen.IncomeSource{PaySource: toPaySource(src.PaySource), AccountName: src.AccountName, CanEdit: src.CanEdit}
		if src.NextOn != nil {
			o.Next = &gen.PayDate{On: date(*src.NextOn), PlannedOn: datePtr(src.NextPlanned)}
		}
		out.Sources = append(out.Sources, o)
	}
	return gen.GetIncome200JSONResponse(out), nil
}

// ListIncomeHistory lists the changes to the caller's income, newest first.
func (s *Server) ListIncomeHistory(ctx context.Context, req gen.ListIncomeHistoryRequestObject) (gen.ListIncomeHistoryResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	before, limit := historyPage(req.Params.Before, req.Params.Limit)
	list, err := s.Accounts.IncomeHistory(ctx, me, before, limit)
	if err != nil {
		return nil, err
	}
	page, err := toBudgetHistoryPage(list, limit)
	if err != nil {
		return nil, err
	}
	return gen.ListIncomeHistory200JSONResponse(page), nil
}

// PreviewPayDates shows the next dates of a schedule that is not saved.
func (s *Server) PreviewPayDates(ctx context.Context, req gen.PreviewPayDatesRequestObject) (gen.PreviewPayDatesResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	q := req.Params
	in := accounts.PaySourceInput{Schedule: string(q.Schedule), StartOn: q.StartOn.Time, StoppedOn: timePtr(q.StoppedOn)}
	if q.Day1 != nil {
		in.Day1 = *q.Day1
	}
	if q.Day2 != nil {
		in.Day2 = *q.Day2
	}
	if q.ClosedDay != nil {
		in.ClosedDay = string(*q.ClosedDay)
	}
	pays, err := s.Accounts.PreviewPay(ctx, me, in)
	if err != nil {
		return nil, err
	}
	out := make(gen.PreviewPayDates200JSONResponse, 0, len(pays))
	for _, p := range pays {
		d := gen.PayDate{On: date(p.On)}
		if !p.Planned.Equal(p.On) {
			d.PlannedOn = datePtr(&p.Planned)
		}
		out = append(out, d)
	}
	return out, nil
}
