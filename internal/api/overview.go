package api

import (
	"context"

	"github.com/ReignBock/myfi/internal/api/gen"
)

// GetOverview shows the caller's overview in one view.
func (s *Server) GetOverview(ctx context.Context, req gen.GetOverviewRequestObject) (gen.GetOverviewResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	o, err := s.Accounts.Overview(ctx, me, view((*string)(req.Params.View)))
	if err != nil {
		return nil, err
	}
	return gen.GetOverview200JSONResponse(gen.Overview{CashCents: int64(o.Cash), Due: toDues(o.Due),
		LeftAfterCents: int64(o.LeftAfter), LeftAfterPredicted: o.LeftAfterPredicted,
		DebtCents: int64(o.Debt), DebtPredicted: o.DebtPredicted, Accounts: toAccounts(o.Accounts),
		Attention: toAttention(o.Attention), FinanceDaysSet: o.FinanceDaysSet}), nil
}
