package api

import (
	"context"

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

func toMonthView(v splits.MonthView) gen.MonthView {
	bills := make([]gen.Bill, 0, len(v.Bills))
	for _, b := range v.Bills {
		bills = append(bills, toBill(b))
	}
	balances := make([]gen.Balance, 0, len(v.Balances))
	for _, b := range v.Balances {
		balances = append(balances, gen.Balance{PersonId: int64(b.Person), PaidCents: int64(b.Paid),
			ShareCents: int64(b.Share), BalanceCents: int64(b.Net)})
	}
	out := gen.MonthView{Month: v.Month.String(), Bills: bills, Balances: balances, Transfers: toTransfers(v.Transfers),
		Version: v.Version, CanSettle: v.CanSettle, SettleBlocker: v.SettleBlocker, CanReopen: v.CanReopen}
	if v.Settled != nil {
		out.Settled = &gen.Settlement{At: v.Settled.At, By: toPerson(v.Settled.By), Transfers: toTransfers(v.Settled.Transfers)}
	}
	return out
}

// GetMonth shows one month of a group. A month that is not YYYY-MM becomes
// the zero month, which the service rejects after its membership check, so a
// non-member still gets 404.
func (s *Server) GetMonth(ctx context.Context, req gen.GetMonthRequestObject) (gen.GetMonthResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	m, err := months.Parse(req.Month)
	if err != nil {
		m = months.Month{}
	}
	v, err := s.Splits.GetMonth(ctx, me, req.GroupId, m)
	if err != nil {
		return nil, err
	}
	return gen.GetMonth200JSONResponse(toMonthView(v)), nil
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
		out = append(out, gen.MonthSummary{Month: x.Month.String(), Settled: x.Settled, BillCount: x.BillCount, OverdueCount: x.OverdueCount})
	}
	return out, nil
}
