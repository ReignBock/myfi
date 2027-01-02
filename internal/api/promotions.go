package api

import (
	"context"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/api/gen"
)

// UpdatePromotion changes a promotion's payoff settings.
func (s *Server) UpdatePromotion(ctx context.Context, req gen.UpdatePromotionRequestObject) (gen.UpdatePromotionResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	b := req.Body
	in := accounts.PromotionUpdate{Name: b.Name, PurchaseCents: toCentsPtr(b.PurchaseCents), PayoffDays: b.PayoffDays,
		ClearPayoffDays: b.ClearPayoffDays != nil && *b.ClearPayoffDays}
	if err := s.Accounts.UpdatePromotion(ctx, me, req.AccountId, req.PromotionId, in); err != nil {
		return nil, err
	}
	return gen.UpdatePromotion204Response{}, nil
}

func toPromoPlan(p accounts.PromoPlan) gen.PromoPlan {
	out := gen.PromoPlan{AccountId: p.AccountID, PromotionId: p.PromotionID, Name: p.Name, EndOn: date(p.EndOn),
		PayoffOn: datePtr(p.PayoffOn), PayoffDays: p.PayoffDays, RemainingCents: int64(p.Remaining),
		PayoffCents: int64(p.PayoffAmount), OverdueCents: int64(p.Overdue), AmountUnknown: p.AmountUnknown, RemainingPredicted: p.RemainingPredicted, PayoffPredicted: p.PayoffPredicted,
		NeedsPayoff: p.NeedsPayoff, PayoffPaid: p.PayoffPaid, Ended: p.Ended, BackInterestCents: centsPtr(p.BackInterest),
		WarnFrom: date(p.WarnFrom), PickPayoffAccount: trueOrNil(p.PickPayoffAccount)}
	if a := p.PayoffAccount; a != nil {
		out.PayoffAccount = &gen.PayoffAccount{AccountId: a.ID, Name: a.Name, Chosen: a.Chosen}
	}
	// A promotion account may have no purchase date.
	if !p.PurchaseOn.IsZero() {
		d := date(p.PurchaseOn)
		out.PurchaseOn = &d
	}
	return out
}

// ListPromotionPlans lists an account's promotion payoff plans.
func (s *Server) ListPromotionPlans(ctx context.Context, req gen.ListPromotionPlansRequestObject) (gen.ListPromotionPlansResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	ps, err := s.Accounts.PromotionPlans(ctx, me, req.AccountId)
	if err != nil {
		return nil, err
	}
	out := make(gen.ListPromotionPlans200JSONResponse, 0, len(ps))
	for _, p := range ps {
		out = append(out, toPromoPlan(p))
	}
	return out, nil
}

// DismissPromotionWarning hides an ended promotion's warning for the caller.
func (s *Server) DismissPromotionWarning(ctx context.Context, req gen.DismissPromotionWarningRequestObject) (gen.DismissPromotionWarningResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	var promo *int64
	if req.Body != nil {
		promo = req.Body.PromotionId
	}
	if err := s.Accounts.DismissPromotionWarning(ctx, me, req.AccountId, promo); err != nil {
		return nil, err
	}
	return gen.DismissPromotionWarning204Response{}, nil
}

// SetPayoffAccount chooses the savings account that pays off a promotion. The account is
// required: an omitted one answers 400, so it never clears. Null clears it.
func (s *Server) SetPayoffAccount(ctx context.Context, req gen.SetPayoffAccountRequestObject) (gen.SetPayoffAccountResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if !req.Body.PayoffAccountId.Present {
		return gen.SetPayoffAccount400ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: badRequest("Send payoffAccountId, or null for none.")}, nil
	}
	if err := s.Accounts.SetPayoffAccount(ctx, me, req.AccountId, req.Body.PromotionId, req.Body.PayoffAccountId.Value); err != nil {
		return nil, err
	}
	return gen.SetPayoffAccount204Response{}, nil
}
