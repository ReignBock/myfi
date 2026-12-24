package api

import (
	"context"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/api/gen"
	"github.com/ReignBock/myfi/internal/money"
)

func toLoan(l accounts.LoanSummary) gen.Loan {
	out := gen.Loan{AccountId: l.AccountID, BalanceCents: int64(l.Balance), BalancePredicted: l.BalancePredicted,
		RateBp: int(l.RateBP), PaymentCents: int64(l.Payment), EscrowCents: int64(l.Escrow),
		Payments: make([]gen.LoanPayment, 0, len(l.Payments)), InterestPaidCents: int64(l.InterestPaid),
		InterestToComeCents: int64(l.InterestToCome), PaidCount: l.PaidCount, EstimatedCount: l.EstimatedCount,
		EndOnEstimated: l.EndOnEstimated, Escrow: make([]gen.EscrowEntry, 0, len(l.EscrowEntries)),
		StatedEndOn: datePtr(l.StatedEndOn), StartKnown: l.StartKnown, NeverPaid: l.NeverPaid,
		SavingsChoices: toSavingsChoices(l.SavingsChoices)}
	for _, e := range l.EscrowEntries {
		out.Escrow = append(out.Escrow, gen.EscrowEntry{FromOn: date(e.FromOn), AmountCents: int64(e.Amount)})
	}
	for _, p := range l.Payments {
		out.Payments = append(out.Payments, gen.LoanPayment{On: date(p.On), PaidCents: int64(p.Paid),
			PrincipalCents: int64(p.Split.Principal), InterestCents: int64(p.Split.Interest), EscrowCents: int64(p.Split.Escrow),
			ExtraCents: int64(p.Extra), Estimated: p.Estimated, Future: p.Future})
	}
	if !l.EndOn.IsZero() {
		d := date(l.EndOn)
		out.EndOn = &d
	}
	if c := l.Comparison; c != nil {
		out.Comparison = &gen.LoanComparison{BaseMonths: c.BaseMonths, FastMonths: c.FastMonths,
			InterestSavedCents: int64(c.InterestSaved), FastSavingsCents: int64(c.FastSavings), SaveSavingsCents: int64(c.SaveSavings),
			SaveOwedCents: int64(c.SaveOwed), InterestEarnedCents: int64(c.InterestEarned)}
	}
	return out
}

// GetLoan shows a loan's payments and payoff.
func (s *Server) GetLoan(ctx context.Context, req gen.GetLoanRequestObject) (gen.GetLoanResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	var rate *money.RateBP
	if req.Params.SavingsRateBp != nil {
		r := rateOf(*req.Params.SavingsRateBp)
		rate = &r
	}
	l, err := s.Accounts.LoanFor(ctx, me, req.AccountId, toCentsPtr(req.Params.ExtraCents), rate)
	if err != nil {
		return nil, err
	}
	return gen.GetLoan200JSONResponse(toLoan(l)), nil
}

// SetEscrow sets a loan's escrow from a date.
func (s *Server) SetEscrow(ctx context.Context, req gen.SetEscrowRequestObject) (gen.SetEscrowResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Accounts.SetEscrow(ctx, me, req.AccountId, req.FromOn.Time, money.Cents(req.Body.AmountCents)); err != nil {
		return nil, err
	}
	return gen.SetEscrow204Response{}, nil
}

// RemoveEscrow removes a loan's escrow entry.
func (s *Server) RemoveEscrow(ctx context.Context, req gen.RemoveEscrowRequestObject) (gen.RemoveEscrowResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Accounts.RemoveEscrow(ctx, me, req.AccountId, req.FromOn.Time); err != nil {
		return nil, err
	}
	return gen.RemoveEscrow204Response{}, nil
}
