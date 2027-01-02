package api

import (
	"context"

	"github.com/ReignBock/myfi/internal/accounts"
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
	return gen.GetOverview200JSONResponse(gen.Overview{CashCents: int64(o.Cash), Due: toDues(o.Due), Deposits: toDepositSteps(o.Deposits),
		LeftAfterCents: int64(o.LeftAfter), LeftAfterPredicted: o.LeftAfterPredicted,
		CriticalDebt: toDebtGroup(o.CriticalDebt), LongTermDebt: toDebtGroup(o.LongTermDebt), Accounts: toAccounts(o.Accounts),
		Attention: toAttention(o.Attention.Items), AttentionIncomplete: o.Attention.Incomplete, FinanceDaysSet: o.FinanceDaysSet}), nil
}

func toDebtGroup(g accounts.DebtGroup) gen.DebtGroup {
	out := gen.DebtGroup{TotalCents: int64(g.Total), Predicted: g.Predicted, Items: make([]gen.DebtItem, 0, len(g.Items))}
	for _, d := range g.Items {
		item := gen.DebtItem{AccountId: d.AccountID, PromotionId: d.PromotionID, Name: d.Name, Kind: gen.DebtItemKind(d.Kind),
			Predicted: d.Predicted, EndOn: datePtr(d.EndOn), Currency: d.Currency, Rights: gen.Rights(d.Rights),
			OwnerName: d.OwnerName}
		if d.Known {
			owed := int64(d.Owed)
			item.OwedCents = &owed
		}
		out.Items = append(out.Items, item)
	}
	return out
}
