package api

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/api/gen"
	"github.com/ReignBock/myfi/internal/budget"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

// The finance day, budget panels and pay sources. Amounts are cents: money
// in and out of the look-ahead keeps the bank's sign, and totals, amounts to
// pay and pay are positive. Every value that has not happened yet goes out
// with expected: true, and every one worked out from a predicted balance
// with predicted: true.

func idOrNil(id int64) *int64 {
	if id == 0 {
		return nil
	}
	return &id
}

func toPrediction(p accounts.Prediction) gen.Prediction {
	return gen.Prediction{AccountId: p.AccountID, PromotionId: p.PromotionID, OnDay: date(p.OnDay),
		BalanceCents: int64(p.Balance), Predicted: true, LastConfirmedCents: int64(p.LastConfirmed),
		LastConfirmedOn: date(p.LastConfirmedOn)}
}

func toTransactions(ts []accounts.Transaction) []gen.Transaction {
	out := make([]gen.Transaction, 0, len(ts))
	for _, t := range ts {
		out = append(out, toTransaction(t))
	}
	return out
}

func toPaySource(p accounts.PaySource) gen.PaySource {
	out := gen.PaySource{Id: p.ID, AccountId: p.AccountID, Name: p.Name, AmountCents: int64(p.Amount),
		Schedule: gen.PaySchedule(p.Schedule), StartOn: date(p.StartOn), StoppedOn: datePtr(p.StoppedOn),
		ClosedDay: gen.ClosedDay(p.ClosedDay)}
	if p.Day1 != 0 {
		out.Day1 = &p.Day1
	}
	if p.Day2 != 0 {
		out.Day2 = &p.Day2
	}
	return out
}

func fromPaySourceInput(in *gen.PaySourceInput) accounts.PaySourceInput {
	out := accounts.PaySourceInput{Name: in.Name, Amount: money.Cents(in.AmountCents), Schedule: string(in.Schedule),
		StartOn: in.StartOn.Time, StoppedOn: timePtr(in.StoppedOn)}
	if in.Day1 != nil {
		out.Day1 = *in.Day1
	}
	if in.Day2 != nil {
		out.Day2 = *in.Day2
	}
	if in.ClosedDay != nil {
		out.ClosedDay = string(*in.ClosedDay)
	}
	return out
}

// toBudgetBill shows a split bill as the budget does. A bill not made yet
// has no ID.
func toBudgetBill(b splits.Bill) gen.BudgetBill {
	return gen.BudgetBill{Id: idOrNil(b.ID), GroupId: b.GroupID, BillTypeName: b.BillTypeName, Payee: b.Payee,
		PayerId: int64(b.Payer), Date: date(b.Date), ExpectedCents: centsPtr(b.Expected), ActualCents: centsPtr(b.Actual),
		RecurringBillId: b.RecurringBillID, Expected: b.Actual == nil}
}

func toPayItem(it accounts.PayItem) gen.PayItem {
	out := gen.PayItem{Kind: gen.PayItemKind(it.Kind), On: date(it.On), Name: it.Name, AmountCents: int64(it.Amount), AmountUnknown: it.AmountUnknown,
		Covered: it.Covered, Overdue: it.Overdue, Predicted: it.Predicted, Expected: it.Expected,
		RefKind: refKindOrNil(it.RefKind), RefId: idOrNil(it.RefID), RecurringBillId: idOrNil(it.RecurringBillID),
		BillId: it.BillID, AccountId: idOrNil(it.AccountID),
		Match: toExpectedMatch(it.Match)}
	if it.Due != nil {
		d := toDue(*it.Due)
		out.Due = &d
	}
	if it.Bill != nil {
		b := toBudgetBill(*it.Bill)
		share := int64(it.Share)
		out.Bill, out.ShareCents = &b, &share
	}
	if it.Transaction != nil {
		t := toTransaction(*it.Transaction)
		out.Transaction = &t
	}
	return out
}

func toPoint(p budget.Point) gen.LookAheadPoint {
	out := gen.LookAheadPoint{On: date(p.On), BalanceCents: int64(p.Balance), Expected: p.Expected, Predicted: p.Predicted}
	if p.Cause != "" {
		cause := p.Cause
		out.Cause = &cause
	}
	return out
}

func toPoints(pts []budget.Point) []gen.LookAheadPoint {
	out := make([]gen.LookAheadPoint, 0, len(pts))
	for _, p := range pts {
		out = append(out, toPoint(p))
	}
	return out
}

func toLookAheadItem(it budget.Item) gen.LookAheadItem {
	return gen.LookAheadItem{On: date(it.On), AccountId: it.AccountID, AmountCents: int64(it.Amount), Label: it.Label,
		Kind: gen.LookAheadItemKind(it.Kind), RefId: idOrNil(it.RefID), RecurringBillId: idOrNil(it.RecurringBillID),
		BillId: idOrNil(it.BillID), Expected: it.Expected, Predicted: it.Predicted}
}

// toLookAhead shows a panel's look-ahead. The combined points carry the
// items behind them. Account lines follow the panel's account order; a line
// of an account outside it, the account-0 line, comes last.
func toLookAhead(p accounts.PanelDay) *gen.LookAhead {
	out := gen.LookAhead{Points: toPoints(p.LookAhead.Points), Lowest: toPoint(p.LookAhead.Lowest),
		After:    gen.AfterFinanceDay{BalanceCents: int64(p.After.Balance), Expected: p.After.Expected, Predicted: p.After.Predicted},
		Accounts: make([]gen.AccountLookAhead, 0, len(p.LookAhead.ByAccount))}
	for k := range out.Points {
		items := []gen.LookAheadItem{}
		if k < len(p.LookAheadItems) {
			for _, it := range p.LookAheadItems[k] {
				items = append(items, toLookAheadItem(it))
			}
		}
		out.Points[k].Items = &items
	}
	order := map[int64]int{}
	for i, a := range p.Accounts {
		order[a.ID] = i
	}
	ids := make([]int64, 0, len(p.LookAhead.ByAccount))
	for id := range p.LookAhead.ByAccount {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b int64) int {
		ia, oka := order[a]
		ib, okb := order[b]
		switch {
		case oka && okb:
			return cmp.Compare(ia, ib)
		case oka != okb:
			if oka {
				return -1
			}
			return 1
		}
		return cmp.Compare(a, b)
	})
	for _, id := range ids {
		out.Accounts = append(out.Accounts, gen.AccountLookAhead{AccountId: id, Points: toPoints(p.LookAhead.ByAccount[id]),
			Lowest: toPoint(p.LookAhead.LowestByAccount[id])})
	}
	return &out
}

func toBudgetPanel(me money.PersonID, p accounts.PanelDay, lookAhead bool) gen.BudgetPanel {
	out := gen.BudgetPanel{Members: make([]gen.Person, 0, len(p.Members)),
		Mine: len(p.Members) == 1 && p.Members[0] == me, CanEdit: p.CanEdit, Accounts: toAccounts(p.Accounts),
		SpendingAmountCents: centsPtr(p.Panel.SpendingAmount), PeriodSpendingAmountCents: centsPtr(p.SpendingAmount),
		DefaultAccountId:  p.DefaultAccountID,
		Confirm:           make([]gen.Prediction, 0, len(p.Confirm)),
		PossibleTransfers: make([]gen.PossibleTransfer, 0, len(p.PossibleTransfers)), PossibleBillPayments: make([]gen.PossibleBillPayment, 0, len(p.PossibleBillPayments)),
		ToPay: make([]gen.PayItem, 0, len(p.ToPay))}
	for i, m := range p.Members {
		out.Members = append(out.Members, gen.Person{Id: int64(m), Name: p.MemberNames[i]})
	}
	out.LatePay = make([]gen.LatePay, 0, len(p.LatePay))
	for _, l := range p.LatePay {
		out.LatePay = append(out.LatePay, gen.LatePay{PaySourceId: l.Source.ID, AccountId: l.Source.AccountID, Name: l.Source.Name,
			On: date(l.On), AmountCents: int64(l.Source.Amount), Expected: l.Expected, Deposits: toTransactions(l.Deposits)})
	}
	for _, c := range p.Confirm {
		out.Confirm = append(out.Confirm, toPrediction(c))
	}
	si := p.SummaryItems
	out.Summary = gen.BudgetSummary{InCents: int64(p.Summary.In), OutCents: int64(p.Summary.Out),
		SpendingCents: int64(p.Summary.Spending), BillsCents: int64(p.Summary.Bills), In: toTransactions(si.In),
		Out: toTransactions(si.Out), Spending: toTransactions(si.Spending), Bills: make([]gen.BillShare, 0, len(si.Bills)),
		BillTransactions: toTransactions(si.BillTransactions)}
	for _, b := range si.Bills {
		out.Summary.Bills = append(out.Summary.Bills, gen.BillShare{Bill: toBudgetBill(b.Bill), ShareCents: int64(b.Share)})
	}
	for _, t := range p.PossibleTransfers {
		out.PossibleTransfers = append(out.PossibleTransfers, gen.PossibleTransfer{Out: toTransaction(t.Out), In: toTransaction(t.In)})
	}
	for _, c := range p.PossibleBillPayments {
		out.PossibleBillPayments = append(out.PossibleBillPayments,
			gen.PossibleBillPayment{Transaction: toTransaction(c.Transaction), Bill: toBudgetBill(c.Bill)})
	}
	for _, it := range p.ToPay {
		out.ToPay = append(out.ToPay, toPayItem(it))
	}
	if lookAhead {
		out.LookAhead = toLookAhead(p)
	}
	if u := p.Upcoming; u != nil {
		out.Upcoming = &gen.UpcomingDay{Balance: toPoint(u.Balance), ToPayCents: int64(u.ToPay), UnknownCount: u.Unknown,
			Expected: u.Expected, Predicted: u.Predicted, PayCents: int64(u.PayTotal), Pay: make([]gen.LookAheadItem, 0, len(u.Pay))}
		for _, it := range u.Pay {
			out.Upcoming.Pay = append(out.Upcoming.Pay, toLookAheadItem(it))
		}
	}
	return out
}

// GetFinanceDay shows the caller's finance day.
func (s *Server) GetFinanceDay(ctx context.Context, req gen.GetFinanceDayRequestObject) (gen.GetFinanceDayResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	var on *time.Time
	if req.Params.On != nil {
		on = &req.Params.On.Time
	}
	fd, err := s.Accounts.FinanceDay(ctx, me, on)
	if err != nil {
		return nil, err
	}
	out := gen.FinanceDay{FinanceDaysSet: fd.FinanceDaysSet, LookAheadShown: fd.LookAheadShown, Upcoming: fd.Upcoming,
		Panels: make([]gen.BudgetPanel, 0, len(fd.Panels))}
	if fd.FinanceDaysSet {
		out.On, out.NextOn = datePtr(&fd.On), datePtr(&fd.Next)
		out.PeriodStartOn, out.PeriodEndOn = datePtr(&fd.Period.Start), datePtr(&fd.Period.End)
	}
	for _, p := range fd.Panels {
		out.Panels = append(out.Panels, toBudgetPanel(me, p, fd.LookAheadShown))
	}
	return gen.GetFinanceDay200JSONResponse(out), nil
}

func toMembers(ids []int64) []money.PersonID {
	out := make([]money.PersonID, 0, len(ids))
	for _, id := range ids {
		out = append(out, money.PersonID(id))
	}
	return out
}

// badRequest is a 400 problem naming what to send.
func badRequest(detail string) gen.ProblemApplicationProblemPlusJSONResponse {
	return gen.ProblemApplicationProblemPlusJSONResponse{
		Type: "about:blank", Title: http.StatusText(http.StatusBadRequest), Status: http.StatusBadRequest, Detail: &detail}
}

// SetBudget replaces a panel's spending amount and default paying account. Both
// are required: an omitted spending amount answers 400, so it is never read as
// 0, and an omitted default answers 400, so it never clears. A null default
// clears it.
func (s *Server) SetBudget(ctx context.Context, req gen.SetBudgetRequestObject) (gen.SetBudgetResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if req.Body.SpendingAmountCents == nil {
		return gen.SetBudget400ApplicationProblemPlusJSONResponse{ProblemApplicationProblemPlusJSONResponse: badRequest("Send spendingAmountCents.")}, nil
	}
	if !req.Body.DefaultAccountId.Present {
		return gen.SetBudget400ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: badRequest("Send defaultAccountId, or null for none.")}, nil
	}
	amount := money.Cents(*req.Body.SpendingAmountCents)
	if err := s.Accounts.SetBudget(ctx, me, toMembers(req.Body.Members), &amount, req.Body.DefaultAccountId.Value); err != nil {
		return nil, err
	}
	return gen.SetBudget204Response{}, nil
}

// ListBudgetHistory lists a panel's recorded changes, newest first.
func (s *Server) ListBudgetHistory(ctx context.Context, req gen.ListBudgetHistoryRequestObject) (gen.ListBudgetHistoryResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	before, limit := historyPage(req.Params.Before, req.Params.Limit)
	list, err := s.Accounts.BudgetHistory(ctx, me, toMembers(req.Params.Members), before, limit)
	if err != nil {
		return nil, err
	}
	page, err := toBudgetHistoryPage(list, limit)
	if err != nil {
		return nil, err
	}
	return gen.ListBudgetHistory200JSONResponse(page), nil
}

// historyPage reads the paging of a panel's or the income history.
func historyPage(beforeID *int64, most *int) (before int64, limit int) {
	limit = defaultHistoryLimit
	if beforeID != nil {
		before = *beforeID
	}
	if most != nil {
		limit = *most
	}
	return before, limit
}

// toBudgetHistoryPage is a page of at most limit entries: a full one names the
// next.
func toBudgetHistoryPage(list []accounts.HistoryEntry, limit int) (gen.BudgetHistoryPage, error) {
	page := gen.BudgetHistoryPage{Entries: make([]gen.AccountHistoryEntry, 0, len(list))}
	for _, h := range list {
		e, err := toAccountHistoryEntry(h)
		if err != nil {
			return page, err
		}
		page.Entries = append(page.Entries, e)
	}
	if len(list) == limit {
		next := list[len(list)-1].ID
		page.NextBefore = &next
	}
	return page, nil
}

// AddPaySource adds a pay source to a checking or savings account.
func (s *Server) AddPaySource(ctx context.Context, req gen.AddPaySourceRequestObject) (gen.AddPaySourceResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	p, err := s.Accounts.AddPaySource(ctx, me, req.AccountId, fromPaySourceInput(req.Body))
	if err != nil {
		return nil, err
	}
	return gen.AddPaySource201JSONResponse(toPaySource(p)), nil
}

// UpdatePaySource changes a pay source.
func (s *Server) UpdatePaySource(ctx context.Context, req gen.UpdatePaySourceRequestObject) (gen.UpdatePaySourceResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	p, err := s.Accounts.UpdatePaySource(ctx, me, req.PaySourceId, fromPaySourceInput(req.Body))
	if err != nil {
		return nil, err
	}
	return gen.UpdatePaySource200JSONResponse(toPaySource(p)), nil
}

// AnswerPay records what happened to a pay date.
func (s *Server) AnswerPay(ctx context.Context, req gen.AnswerPayRequestObject) (gen.AnswerPayResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Accounts.AnswerPay(ctx, me, req.PaySourceId, accounts.PayAnswer{On: req.Body.On.Time, TransactionID: req.Body.TransactionId}); err != nil {
		return nil, err
	}
	return gen.AnswerPay204Response{}, nil
}

// RemovePaySource removes a pay source.
func (s *Server) RemovePaySource(ctx context.Context, req gen.RemovePaySourceRequestObject) (gen.RemovePaySourceResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Accounts.RemovePaySource(ctx, me, req.PaySourceId); err != nil {
		return nil, err
	}
	return gen.RemovePaySource204Response{}, nil
}

// GetRecurringPaidFrom returns the account the caller pays a recurring bill
// from, or null.
func (s *Server) GetRecurringPaidFrom(ctx context.Context, req gen.GetRecurringPaidFromRequestObject) (gen.GetRecurringPaidFromResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	id, err := s.Accounts.RecurringPaidFrom(ctx, me, req.RecurringBillId)
	if err != nil {
		return nil, err
	}
	return gen.GetRecurringPaidFrom200JSONResponse{AccountId: id}, nil
}

// SetRecurringPaidFrom picks or clears the account the caller pays a recurring
// bill from. An omitted accountId answers 400, so it never clears; null clears.
func (s *Server) SetRecurringPaidFrom(ctx context.Context, req gen.SetRecurringPaidFromRequestObject) (gen.SetRecurringPaidFromResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if !req.Body.AccountId.Present {
		return gen.SetRecurringPaidFrom400ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: badRequest("Send accountId, or null to clear the pick.")}, nil
	}
	if err := s.Accounts.SetRecurringPaidFrom(ctx, me, req.RecurringBillId, req.Body.AccountId.Value); err != nil {
		return nil, err
	}
	return gen.SetRecurringPaidFrom204Response{}, nil
}

// refKindOrNil is the look-ahead kind, nil for none, as with a matched item.
func refKindOrNil(k string) *gen.LookAheadItemKind {
	if k == "" {
		return nil
	}
	v := gen.LookAheadItemKind(k)
	return &v
}
