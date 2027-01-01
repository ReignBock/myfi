package api

import (
	"context"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/api/gen"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
	"github.com/ReignBock/myfi/internal/splits"
)

func toTransfers(t []money.Transfer) []gen.Transfer {
	out := make([]gen.Transfer, 0, len(t))
	for _, x := range t {
		out = append(out, gen.Transfer{FromPersonId: int64(x.From), ToPersonId: int64(x.To), Cents: int64(x.Amount)})
	}
	return out
}

// readMonth returns a month and what each of its rows opens for the caller.
func (s *Server) readMonth(ctx context.Context, me money.PersonID, group int64, month string) (splits.MonthView, map[int64]accounts.EntryTarget, error) {
	v, err := s.Splits.GetMonth(ctx, me, group, parseMonth(month))
	if err != nil {
		return splits.MonthView{}, nil, err
	}
	ids := make([]int64, 0, len(v.Bills))
	for _, e := range v.Bills {
		ids = append(ids, e.ID)
	}
	targets, err := s.Accounts.EntryTargets(ctx, me, ids)
	return v, targets, err
}

// monthView returns a month as the caller sees it, each row with the bill or the
// transaction it opens, from targets.
func monthView(v splits.MonthView, targets map[int64]accounts.EntryTarget) gen.MonthView {
	bills := make([]gen.SplitEntry, 0, len(v.Bills))
	for _, e := range v.Bills {
		bills = append(bills, toOpenedEntry(e, targets[e.ID]))
	}
	balances := make([]gen.Balance, 0, len(v.Balances))
	for _, b := range v.Balances {
		balances = append(balances, gen.Balance{PersonId: int64(b.Person), PaidCents: int64(b.Paid),
			ShareCents: int64(b.Share), BalanceCents: int64(b.Net)})
	}
	out := gen.MonthView{Month: v.Month.String(), Bills: bills, Balances: balances, Transfers: toTransfers(v.Transfers),
		Version: v.Version, CanSettle: v.CanSettle, SettleBlocker: gen.MonthViewSettleBlocker(v.SettleBlocker), CanReopen: v.CanReopen,
		People: toPeople(v.People)}
	if v.MoveTo != nil {
		to := v.MoveTo.String()
		out.MoveTo = &to
	}
	if v.Settled != nil {
		out.Settled = &gen.Settlement{At: v.Settled.At, By: toPerson(v.Settled.By), Transfers: toTransfers(v.Settled.Transfers)}
	}
	return out
}

// GetMonth shows one month of a group.
func (s *Server) GetMonth(ctx context.Context, req gen.GetMonthRequestObject) (gen.GetMonthResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	v, targets, err := s.readMonth(ctx, me, req.GroupId, req.Month)
	if err != nil {
		return nil, err
	}
	return gen.GetMonth200JSONResponse(monthView(v, targets)), nil
}

// ListMonths lists the months of a group that have bills or are settled.
func (s *Server) ListMonths(ctx context.Context, req gen.ListMonthsRequestObject) (gen.ListMonthsResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	list, err := s.Splits.ListMonths(ctx, me, req.GroupId)
	if err != nil {
		return nil, err
	}
	out := make(gen.ListMonths200JSONResponse, 0, len(list))
	for _, x := range list {
		sum := gen.MonthSummary{Month: x.Month.String(), Settled: x.Settled, BillCount: x.BillCount, OverdueCount: x.OverdueCount}
		if st := x.Settlement; st != nil {
			at, by := st.At, int64(st.By)
			transfers, people := toTransfers(st.Transfers), toPeople(x.People)
			sum.SettledAt, sum.SettledBy, sum.Transfers, sum.People = &at, &by, &transfers, &people
		}
		out = append(out, sum)
	}
	return out, nil
}

// parseMonth reads a month of a request. One that is not YYYY-MM becomes the zero
// month, which the service rejects after its membership check, so a
// non-member still gets 404.
func parseMonth(s string) months.Month {
	m, err := months.Parse(s)
	if err != nil {
		return months.Month{}
	}
	return m
}

// SettleMonth settles a month of a group, checked against the version the
// caller reviewed.
func (s *Server) SettleMonth(ctx context.Context, req gen.SettleMonthRequestObject) (gen.SettleMonthResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	// Read first: once the month is saved, nothing may fail.
	_, targets, err := s.readMonth(ctx, me, req.GroupId, req.Month)
	if err != nil {
		return nil, err
	}
	v, err := s.Splits.SettleMonth(ctx, me, req.GroupId, parseMonth(req.Month), req.Body.Version)
	if err != nil {
		return nil, err
	}
	return gen.SettleMonth200JSONResponse(monthView(v, targets)), nil
}

// ReopenMonth reopens the latest settled month of a group.
func (s *Server) ReopenMonth(ctx context.Context, req gen.ReopenMonthRequestObject) (gen.ReopenMonthResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	// Read first: once the month is saved, nothing may fail.
	_, targets, err := s.readMonth(ctx, me, req.GroupId, req.Month)
	if err != nil {
		return nil, err
	}
	v, err := s.Splits.ReopenMonth(ctx, me, req.GroupId, parseMonth(req.Month))
	if err != nil {
		return nil, err
	}
	return gen.ReopenMonth200JSONResponse(monthView(v, targets)), nil
}
