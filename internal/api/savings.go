package api

import (
	"context"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/api/gen"
	"github.com/ReignBock/myfi/internal/money"
)

func toSavingsRate(r accounts.SavingsRate) gen.SavingsRate {
	return gen.SavingsRate{FromOn: date(r.FromOn), RateBp: int(r.RateBP)}
}

// dateIfSet is t as a date, or nil for the zero time: a field the rate
// check did not reach.
func dateIfSet(t time.Time) *openapi_types.Date {
	if t.IsZero() {
		return nil
	}
	return datePtr(&t)
}

func toRateCheck(c accounts.RateCheck) gen.RateCheck {
	out := gen.RateCheck{Ran: c.Ran, Estimated: c.Ran, Days: c.Days, MissingDays: c.MissingDays,
		InterestCents: int64(c.Interest), BalanceDaysCents: int64(c.BalanceDays), ImpliedBp: int(c.ImpliedBP),
		TypedBp: int(c.TypedBP), Differs: c.Differs, ChangedInPeriod: c.ChangedInPeriod}
	if c.Reason != "" {
		r := gen.RateCheckReason(c.Reason)
		out.Reason = &r
	}
	if c.TransactionID != 0 {
		id := c.TransactionID
		out.TransactionId = &id
	}
	out.InterestOn, out.PeriodFrom, out.RateFrom = dateIfSet(c.InterestOn), dateIfSet(c.PeriodFrom), dateIfSet(c.RateFrom)
	return out
}

func toSavings(me money.PersonID, s accounts.Savings) gen.Savings {
	out := gen.Savings{AccountId: s.AccountID, Manual: s.Manual, Year: s.Year, YearTotalCents: int64(s.YearTotal),
		Rates: make([]gen.SavingsRate, 0, len(s.Rates)), Months: make([]gen.InterestMonth, 0, len(s.Months)),
		Years: append([]int{}, s.Years...), Check: toRateCheck(s.Check),
		Deposit: toSavingsDeposit(me, s.Deposit)}
	for _, r := range s.Rates {
		out.Rates = append(out.Rates, toSavingsRate(r))
	}
	if s.Current != nil {
		r := toSavingsRate(*s.Current)
		out.Current = &r
	}
	if p := s.Pick; p != nil {
		out.Pick = &gen.InterestPick{Description: p.Description, TransactionId: p.TransactionID}
		if l := p.Latest; l != nil {
			out.Pick.Latest = &gen.InterestPayment{TransactionId: l.TransactionID, On: date(l.On), AmountCents: int64(l.Amount),
				Description: l.Description}
		}
	}
	for _, m := range s.Months {
		out.Months = append(out.Months, gen.InterestMonth{Month: int(m.Month), AmountCents: int64(m.Amount), Pending: m.Pending,
			Future: m.Future})
	}
	return out
}

func toSavingsChoices(cs []accounts.SavingsChoice) []gen.SavingsChoice {
	out := make([]gen.SavingsChoice, 0, len(cs))
	for _, c := range cs {
		out = append(out, gen.SavingsChoice{AccountId: c.AccountID, Name: c.Name, BalanceCents: int64(c.Balance), RateBp: int(c.RateBP)})
	}
	return out
}

// GetSavings shows a savings account's rate, deposit, interest and rate check.
func (s *Server) GetSavings(ctx context.Context, req gen.GetSavingsRequestObject) (gen.GetSavingsResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	year := 0
	if req.Params.Year != nil {
		year = *req.Params.Year
	}
	v, err := s.Accounts.SavingsFor(ctx, me, req.AccountId, year)
	if err != nil {
		return nil, err
	}
	return gen.GetSavings200JSONResponse(toSavings(me, v)), nil
}

// SetSavingsRate sets a savings account's rate from a date.
func (s *Server) SetSavingsRate(ctx context.Context, req gen.SetSavingsRateRequestObject) (gen.SetSavingsRateResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Accounts.SetSavingsRate(ctx, me, req.AccountId, req.FromOn.Time, rateOf(req.Body.RateBp)); err != nil {
		return nil, err
	}
	return gen.SetSavingsRate204Response{}, nil
}

// RemoveSavingsRate removes a savings account's rate row.
func (s *Server) RemoveSavingsRate(ctx context.Context, req gen.RemoveSavingsRateRequestObject) (gen.RemoveSavingsRateResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Accounts.RemoveSavingsRate(ctx, me, req.AccountId, req.FromOn.Time); err != nil {
		return nil, err
	}
	return gen.RemoveSavingsRate204Response{}, nil
}

// SetInterestPick picks a synced savings account's interest payment.
func (s *Server) SetInterestPick(ctx context.Context, req gen.SetInterestPickRequestObject) (gen.SetInterestPickResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Accounts.SetInterestPick(ctx, me, req.AccountId, req.Body.TransactionId); err != nil {
		return nil, err
	}
	return gen.SetInterestPick204Response{}, nil
}

// ClearInterestPick clears a savings account's interest pick.
func (s *Server) ClearInterestPick(ctx context.Context, req gen.ClearInterestPickRequestObject) (gen.ClearInterestPickResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Accounts.ClearInterestPick(ctx, me, req.AccountId); err != nil {
		return nil, err
	}
	return gen.ClearInterestPick204Response{}, nil
}

// MarkInterest marks a transaction as interest or not. interest is required: an omitted one
// answers 400, so it never reads as false.
func (s *Server) MarkInterest(ctx context.Context, req gen.MarkInterestRequestObject) (gen.MarkInterestResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if req.Body.Interest == nil {
		return gen.MarkInterest400ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: badRequest("Send interest, true or false.")}, nil
	}
	if err := s.Accounts.MarkInterest(ctx, me, req.TransactionId, *req.Body.Interest); err != nil {
		return nil, err
	}
	return gen.MarkInterest204Response{}, nil
}

// ClearInterestMark clears a transaction's interest mark.
func (s *Server) ClearInterestMark(ctx context.Context, req gen.ClearInterestMarkRequestObject) (gen.ClearInterestMarkResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Accounts.ClearInterestMark(ctx, me, req.TransactionId); err != nil {
		return nil, err
	}
	return gen.ClearInterestMark204Response{}, nil
}

// DismissRateWarning hides one interest payment's rate warning from the caller.
func (s *Server) DismissRateWarning(ctx context.Context, req gen.DismissRateWarningRequestObject) (gen.DismissRateWarningResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Accounts.DismissRateWarning(ctx, me, req.AccountId, req.Body.TransactionId); err != nil {
		return nil, err
	}
	return gen.DismissRateWarning204Response{}, nil
}

func toSavingsCoverage(c accounts.Coverage) gen.SavingsCoverage {
	out := gen.SavingsCoverage{Accounts: make([]gen.CoverageAccount, 0, len(c.Accounts)), Pick: toCoveragePayoffs(c.Pick)}
	for _, a := range c.Accounts {
		out.Accounts = append(out.Accounts, gen.CoverageAccount{AccountId: a.ID, Name: a.Name, BalanceCents: int64(a.Balance), Predicted: a.Predicted,
			DepositCents: centsPtr(a.Deposit), DepositStopped: a.DepositStopped, DepositUnknown: a.DepositUnknown, Payoffs: toCoveragePayoffs(a.Payoffs), ShortCents: int64(a.Short), ShortCount: a.ShortCount,
			ShortPredicted: a.ShortPredicted})
	}
	return out
}

func toCoveragePayoffs(payoffs []accounts.CoveragePayoff) []gen.CoveragePayoff {
	out := make([]gen.CoveragePayoff, 0, len(payoffs))
	for _, p := range payoffs {
		g := gen.CoveragePayoff{Anonymous: p.Anonymous, PromotionId: p.PromotionID, On: date(p.On), AmountCents: int64(p.Amount),
			AmountUnknown: p.AmountUnknown, Predicted: p.Predicted, ResultPredicted: p.ResultPredicted, Covered: p.Covered, LeftCents: int64(p.Left),
			ShortCents: int64(p.Short), PayoffAccountId: p.PayoffAccountID}
		if !p.Anonymous {
			g.Key, g.AccountId, g.AccountName, g.Name = &p.Key, &p.AccountID, &p.AccountName, &p.Name
		}
		out = append(out, g)
	}
	return out
}

// GetSavingsCoverage checks that each of the caller's savings accounts covers its 0% payoffs.
func (s *Server) GetSavingsCoverage(ctx context.Context, _ gen.GetSavingsCoverageRequestObject) (gen.GetSavingsCoverageResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	c, err := s.Accounts.SavingsCoverage(ctx, me)
	if err != nil {
		return nil, err
	}
	return gen.GetSavingsCoverage200JSONResponse(toSavingsCoverage(c)), nil
}

// DismissShortfallWarning hides the shortfall warning from the caller.
func (s *Server) DismissShortfallWarning(ctx context.Context, _ gen.DismissShortfallWarningRequestObject) (gen.DismissShortfallWarningResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Accounts.DismissShortfallWarning(ctx, me); err != nil {
		return nil, err
	}
	return gen.DismissShortfallWarning204Response{}, nil
}

func toSavingsDeposit(me money.PersonID, d *accounts.DepositDetails) *gen.SavingsDeposit {
	if d == nil {
		return nil
	}
	out := &gen.SavingsDeposit{AmountCents: int64(d.Amount), FromAccountId: d.FromAccountID, Person: gen.Person{Id: int64(d.Person), Name: d.PersonName},
		Mine: d.Person == me, Counts: d.Counts}
	if d.FromAccountID != nil {
		out.FromAccountName = &d.FromName
	}
	if d.Reason != "" {
		reason := gen.SavingsDepositReason(d.Reason)
		out.Reason = &reason
	}
	if !d.Counts {
		return out
	}
	out.Period = &gen.SavingsDepositPeriod{ArrivedCents: int64(d.Arrived), LeftCents: int64(d.Left), Done: d.Done, Ticked: d.Ticked}
	return out
}

func toDepositSteps(ds []accounts.DepositStep) []gen.DepositStep {
	out := make([]gen.DepositStep, 0, len(ds))
	for _, d := range ds {
		out = append(out, gen.DepositStep{AccountId: d.AccountID, AccountName: d.AccountName, FromAccountId: d.FromAccountID, FromAccountName: d.FromName,
			AmountCents: int64(d.Amount), LeftCents: int64(d.Left), Done: d.Done, Ticked: d.Ticked, Arrived: d.Arrived})
	}
	return out
}

// SetSavingsDeposit sets what goes into a savings account on each of the caller's finance days.
func (s *Server) SetSavingsDeposit(ctx context.Context, req gen.SetSavingsDepositRequestObject) (gen.SetSavingsDepositResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Accounts.SetSavingsDeposit(ctx, me, req.AccountId, money.Cents(req.Body.AmountCents), req.Body.FromAccountId); err != nil {
		return nil, err
	}
	return gen.SetSavingsDeposit204Response{}, nil
}

// RemoveSavingsDeposit removes the deposit into a savings account.
func (s *Server) RemoveSavingsDeposit(ctx context.Context, req gen.RemoveSavingsDepositRequestObject) (gen.RemoveSavingsDepositResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Accounts.RemoveSavingsDeposit(ctx, me, req.AccountId); err != nil {
		return nil, err
	}
	return gen.RemoveSavingsDeposit204Response{}, nil
}

// TickSavingsDeposit marks the caller's deposit done for the current period, or takes that back.
// done is required: an omitted one answers 400, so it never takes the mark back.
func (s *Server) TickSavingsDeposit(ctx context.Context, req gen.TickSavingsDepositRequestObject) (gen.TickSavingsDepositResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if req.Body.Done == nil {
		return gen.TickSavingsDeposit400ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: badRequest("Send done, true or false.")}, nil
	}
	if err := s.Accounts.TickSavingsDeposit(ctx, me, req.AccountId, *req.Body.Done); err != nil {
		return nil, err
	}
	return gen.TickSavingsDeposit204Response{}, nil
}

// DismissDepositSuggestion hides a suggestion to change a deposit from the caller.
func (s *Server) DismissDepositSuggestion(ctx context.Context, req gen.DismissDepositSuggestionRequestObject) (gen.DismissDepositSuggestionResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Accounts.DismissDepositSuggestion(ctx, me, req.AccountId, accounts.DepositSuggestionKind(string(req.Body.Kind))); err != nil {
		return nil, err
	}
	return gen.DismissDepositSuggestion204Response{}, nil
}
