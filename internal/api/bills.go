package api

import (
	"context"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/api/gen"
	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

func toPortions(in []money.Portion) []gen.Portion {
	out := make([]gen.Portion, 0, len(in))
	for _, p := range in {
		out = append(out, gen.Portion{PersonId: int64(p.Person), Bp: int(p.BP)})
	}
	return out
}

func toBill(b splits.Bill) gen.Bill {
	out := gen.Bill{Id: b.ID, GroupId: b.GroupID, BillTypeId: b.BillTypeID, BillTypeName: b.BillTypeName,
		Payee: b.Payee, PayerId: int64(b.Payer), Date: openapi_types.Date{Time: b.Date}, Month: b.Month.String(),
		Comment: b.Comment, RecurringBillId: b.RecurringBillID, Portions: toPortions(b.Portions), Overdue: b.Overdue,
		Revision: b.Revision, UpdatedAt: b.UpdatedAt}
	if b.Expected != nil {
		e := int64(*b.Expected)
		out.ExpectedCents = &e
	}
	if b.Actual != nil {
		a := int64(*b.Actual)
		out.ActualCents = &a
	}
	return out
}

func fromBillInput(in *gen.SharedBillInput) splits.BillInput {
	out := splits.BillInput{BillTypeID: in.BillTypeId, Payee: in.Payee, Payer: money.PersonID(in.PayerId),
		Date: in.Date.Time}
	if in.ActualCents != nil {
		a := money.Cents(*in.ActualCents)
		out.Actual = &a
	}
	if in.Comment != nil {
		out.Comment = *in.Comment
	}
	if in.Portions != nil {
		out.Portions = fromPortions(*in.Portions)
	}
	return out
}

// CreateBill enters a bill in a group.
func (s *Server) CreateBill(ctx context.Context, req gen.CreateBillRequestObject) (gen.CreateBillResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	b, err := s.Splits.CreateBill(ctx, me, req.GroupId, fromBillInput(req.Body))
	if err != nil {
		return nil, err
	}
	return gen.CreateBill201JSONResponse(toBill(b)), nil
}

// UpdateBill changes a bill.
func (s *Server) UpdateBill(ctx context.Context, req gen.UpdateBillRequestObject) (gen.UpdateBillResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	b, err := s.Splits.UpdateBill(ctx, me, req.GroupId, req.BillId, fromBillInput(req.Body))
	if err != nil {
		return nil, err
	}
	return gen.UpdateBill200JSONResponse(toBill(b)), nil
}

// DeleteBill deletes a bill.
func (s *Server) DeleteBill(ctx context.Context, req gen.DeleteBillRequestObject) (gen.DeleteBillResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Splits.DeleteBill(ctx, me, req.GroupId, req.BillId); err != nil {
		return nil, err
	}
	return gen.DeleteBill204Response{}, nil
}

// textPtr returns nil for no text.
func textPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func toSplitEntry(b splits.Bill) gen.SplitEntry {
	return gen.SplitEntry{EntryId: b.ID, GroupId: b.GroupID, BillTypeId: b.BillTypeID, BillTypeName: b.BillTypeName, Name: b.Payee,
		PayerId: int64(b.Payer), Date: date(b.Date), Month: b.Month.String(), ExpectedCents: centsPtr(b.Expected),
		ActualCents: centsPtr(b.Actual), Portions: toPortions(b.Portions)}
}

// toBillPayments gives each amount as what it spent, positive.
func toBillPayments(links []splits.BillLink) []gen.BillPayment {
	out := make([]gen.BillPayment, 0, len(links))
	for _, l := range links {
		out = append(out, gen.BillPayment{PostedOn: date(l.PostedOn), AmountCents: -int64(l.Amount), Description: textPtr(l.Description),
			AccountName: textPtr(l.AccountName), Automatic: l.Automatic, TransactionId: l.TransactionID})
	}
	return out
}

func toBillDueStatus(s accounts.BillStatus) gen.BillDueStatus {
	if s == accounts.BillClosed {
		return gen.BillDueStatusHandled
	}
	return gen.BillDueStatus(s)
}

func toBillDue(d accounts.BillDue) gen.BillDue {
	out := gen.BillDue{ScheduledOn: date(d.ScheduledOn), DueOn: date(d.On), ExpectedCents: centsPtr(d.Expected), ActualCents: centsPtr(d.Actual),
		LeftCents: int64(d.Left), Currency: d.Currency, Status: toBillDueStatus(d.Status), Comment: d.Comment, Transactions: toBillPayments(d.Links), Settled: d.Settled,
		Can: gen.BillDueCan{Change: d.Can.Change, Portions: d.Can.Percentages, Handled: d.Can.Handle}}
	if d.Entry != nil {
		e := toSplitEntry(*d.Entry)
		out.Entry = &e
	}
	if d.Payoff {
		out.Payoff = &d.Payoff
	}
	if a := d.AmountDue; a != nil {
		if a.Predicted {
			out.Predicted = &a.Predicted
		}
		out.PromotionId, out.PromotionName = a.PromotionID, textPtr(a.PromotionName)
	}
	return out
}

func toBillSummary(v accounts.BillView) gen.BillSummary {
	out := gen.BillSummary{Id: v.ID, Revision: v.Revision, Kind: gen.BillSummaryKind(v.Kind), Name: v.Name, NameHidden: v.Rights.Anonymous,
		Currency: v.Currency, Past: v.Past, ExpectedCents: centsPtr(v.Expected), AccountId: v.AccountID, PaidFromAccountId: v.PaidFrom, PaidFromName: textPtr(v.PaidFromName),
		OwnerName:    textPtr(v.OwnerName),
		OverdueCount: v.OverdueCount, OverdueCents: int64(v.Overdue), LeftThisMonthCents: int64(v.LeftThisMonth),
		Can: gen.BillCan{Change: v.Can.Change, PickPaidFrom: v.Can.PickPaidFrom, Stop: v.Can.Stop, Remove: v.Can.Delete, Split: v.Can.Split,
			EndSplit: v.Can.EndSplit, MoveToAccount: v.Can.MoveToAccount, AutoConfirm: v.Can.AutoConfirm, History: v.Can.History}}
	if !v.Rights.Anonymous {
		repeat := gen.BillRepeat(v.Schedule.Repeat)
		out.Repeat, out.FirstOn, out.StoppedOn = &repeat, datePtr(&v.Schedule.First), datePtr(v.Schedule.StoppedOn)
	}
	if sp := v.Split; sp != nil {
		out.Split = &gen.BillSplit{GroupId: sp.GroupID, GroupName: v.GroupName, BillTypeId: sp.BillTypeID, PayerId: int64(sp.Payer),
			Portions: toPortions(sp.Portions), FromOn: date(sp.FromOn)}
	}
	if v.Next != nil {
		next := toBillDue(*v.Next)
		out.Next = &next
	}
	if v.Last != nil {
		status := gen.BillSummaryLastStatus(toBillDueStatus(v.Last.Status))
		out.LastStatus, out.LastPaidCents, out.LastCurrency = &status, centsPtr(v.Last.PaidAmount()), &v.Last.Currency
	}
	if v.SharedOverdue != 0 {
		out.SharedOverdueCents = centsPtr(&v.SharedOverdue)
	}
	if v.SharedLeft != 0 {
		out.SharedLeftThisMonthCents = centsPtr(&v.SharedLeft)
	}
	return out
}

func toBillDetail(v accounts.BillView, dues []accounts.BillDue) gen.BillDetail {
	b := toBillSummary(v)
	out := gen.BillDetail{Id: b.Id, Revision: b.Revision, Kind: gen.BillDetailKind(b.Kind), Name: b.Name, NameHidden: b.NameHidden,
		Currency: b.Currency, Past: b.Past, ExpectedCents: b.ExpectedCents, Repeat: b.Repeat, FirstOn: b.FirstOn, StoppedOn: b.StoppedOn, AccountId: b.AccountId,
		PaidFromAccountId: b.PaidFromAccountId, PaidFromName: b.PaidFromName, OwnerName: b.OwnerName, Split: b.Split, Next: b.Next, LastPaidCents: b.LastPaidCents, LastCurrency: b.LastCurrency,
		SharedOverdueCents: b.SharedOverdueCents, SharedLeftThisMonthCents: b.SharedLeftThisMonthCents, OverdueCount: b.OverdueCount,
		OverdueCents: b.OverdueCents, LeftThisMonthCents: b.LeftThisMonthCents, Can: b.Can,
		Dues: make([]gen.BillDue, 0, len(dues)), People: toPeople(v.People),
		MoveTo: make([]gen.BillAccountChoice, 0, len(v.MoveTo))}
	for _, a := range v.MoveTo {
		out.MoveTo = append(out.MoveTo, gen.BillAccountChoice{Id: a.ID, ShownName: a.ShownName()})
	}
	if b.LastStatus != nil {
		status := gen.BillDetailLastStatus(*b.LastStatus)
		out.LastStatus = &status
	}
	for _, d := range dues {
		out.Dues = append(out.Dues, toBillDue(d))
	}
	return out
}

func fromBillSplitInput(in *gen.BillSplitInput) splits.SplitInput {
	out := splits.SplitInput{GroupID: in.GroupId, BillTypeID: in.BillTypeId, Payer: money.PersonID(in.PayerId)}
	if in.Portions != nil {
		out.Portions = fromPortions(*in.Portions)
	}
	if in.FromOn != nil {
		out.FromOn = in.FromOn.Time
	}
	return out
}

func fromBill(in *gen.BillInput) accounts.BillInput {
	out := accounts.BillInput{Name: in.Name, Expected: money.Cents(in.ExpectedCents), FirstOn: in.FirstOn.Time,
		Repeat: bills.Repeat(in.Repeat), PaidFrom: in.PaidFromAccountId, Actual: toCentsPtr(in.ActualCents)}
	if in.Split != nil {
		sp := fromBillSplitInput(in.Split)
		out.Split = &sp
	}
	if in.Revision != nil {
		out.Revision = *in.Revision
	}
	return out
}

// ListBills lists the bills the caller can see.
func (s *Server) ListBills(ctx context.Context, _ gen.ListBillsRequestObject) (gen.ListBillsResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	list, err := s.Accounts.ListBills(ctx, me)
	if err != nil {
		return nil, err
	}
	out := make(gen.ListBills200JSONResponse, 0, len(list))
	for _, v := range list {
		out = append(out, toBillSummary(v))
	}
	return out, nil
}

// AddBill adds a bill of the caller's.
func (s *Server) AddBill(ctx context.Context, req gen.AddBillRequestObject) (gen.AddBillResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	v, err := s.Accounts.CreateBill(ctx, me, fromBill(req.Body))
	if err != nil {
		return nil, err
	}
	return gen.AddBill201JSONResponse(toBillSummary(v)), nil
}

// AddBillFromTransaction adds a bill whose first due date a transaction pays.
func (s *Server) AddBillFromTransaction(ctx context.Context, req gen.AddBillFromTransactionRequestObject) (gen.AddBillFromTransactionResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	v, err := s.Accounts.CreateBillFromTransaction(ctx, me, req.TransactionId, fromBill(req.Body))
	if err != nil {
		return nil, err
	}
	return gen.AddBillFromTransaction201JSONResponse(toBillSummary(v)), nil
}

// ReadBill shows a bill with its due dates.
func (s *Server) ReadBill(ctx context.Context, req gen.ReadBillRequestObject) (gen.ReadBillResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	v, dues, err := s.Accounts.GetBill(ctx, me, req.BillId)
	if err != nil {
		return nil, err
	}
	return gen.ReadBill200JSONResponse(toBillDetail(v, dues)), nil
}

// ChangeBill changes a bill. It answers 204 when the caller sees it no longer.
func (s *Server) ChangeBill(ctx context.Context, req gen.ChangeBillRequestObject) (gen.ChangeBillResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if req.Body.Revision == nil {
		return nil, &accounts.ValidationError{Field: "revision", Message: "Send the revision of the bill you were shown."}
	}
	v, err := s.Accounts.UpdateBill(ctx, me, req.BillId, fromBill(req.Body))
	if err != nil {
		return nil, err
	}
	if !v.Rights.See {
		return gen.ChangeBill204Response{}, nil
	}
	return gen.ChangeBill200JSONResponse(toBillSummary(v)), nil
}

// RemoveBill deletes a bill that holds nothing.
func (s *Server) RemoveBill(ctx context.Context, req gen.RemoveBillRequestObject) (gen.RemoveBillResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Accounts.DeleteBill(ctx, me, req.BillId); err != nil {
		return nil, err
	}
	return gen.RemoveBill204Response{}, nil
}

// StopBill stops a bill today.
func (s *Server) StopBill(ctx context.Context, req gen.StopBillRequestObject) (gen.StopBillResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Accounts.StopBill(ctx, me, req.BillId); err != nil {
		return nil, err
	}
	return gen.StopBill204Response{}, nil
}

// ChangeBillDue changes one due date of a bill.
func (s *Server) ChangeBillDue(ctx context.Context, req gen.ChangeBillDueRequestObject) (gen.ChangeBillDueResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	b := req.Body
	in := accounts.DueInput{On: timePtr(b.DueOn), Expected: toCentsPtr(b.ExpectedCents), Actual: toCentsPtr(b.ActualCents),
		ClearActual: b.ClearActual, Closed: b.Handled, Comment: b.Comment}
	if b.Portions != nil {
		in.Portions = fromPortions(*b.Portions)
	}
	d, err := s.Accounts.UpdateDue(ctx, me, req.BillId, req.ScheduledOn.Time, in)
	if err != nil {
		return nil, err
	}
	return gen.ChangeBillDue200JSONResponse(toBillDue(d)), nil
}

// SplitBill splits a bill with a group, or changes its split.
func (s *Server) SplitBill(ctx context.Context, req gen.SplitBillRequestObject) (gen.SplitBillResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	v, err := s.Accounts.SplitBill(ctx, me, req.BillId, fromBillSplitInput(req.Body))
	if err != nil {
		return nil, err
	}
	return gen.SplitBill200JSONResponse(toBillSummary(v)), nil
}

// EndBillSplit ends a bill's split. It answers 204 when the caller sees the bill
// no longer.
func (s *Server) EndBillSplit(ctx context.Context, req gen.EndBillSplitRequestObject) (gen.EndBillSplitResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	v, err := s.Accounts.EndBillSplit(ctx, me, req.BillId)
	if err != nil {
		return nil, err
	}
	if !v.Rights.See {
		return gen.EndBillSplit204Response{}, nil
	}
	return gen.EndBillSplit200JSONResponse(toBillSummary(v)), nil
}

// SetSplitPaidFrom sets the account the caller pays a split bill from.
func (s *Server) SetSplitPaidFrom(ctx context.Context, req gen.SetSplitPaidFromRequestObject) (gen.SetSplitPaidFromResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if !req.Body.PaidFromAccountId.Present {
		return gen.SetSplitPaidFrom400ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: badRequest("Send paidFromAccountId, or null for none.")}, nil
	}
	if err := s.Accounts.SetSplitPaidFrom(ctx, me, req.BillId, req.Body.PaidFromAccountId.Value); err != nil {
		return nil, err
	}
	return gen.SetSplitPaidFrom204Response{}, nil
}

// MoveBillToAccount makes a bill the payment of a loan or promotion account.
func (s *Server) MoveBillToAccount(ctx context.Context, req gen.MoveBillToAccountRequestObject) (gen.MoveBillToAccountResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	v, err := s.Accounts.MoveBillToAccount(ctx, me, req.BillId, req.Body.AccountId)
	if err != nil {
		return nil, err
	}
	return gen.MoveBillToAccount200JSONResponse(toBillSummary(v)), nil
}

// ListBillHistory lists a bill's changes, newest first.
func (s *Server) ListBillHistory(ctx context.Context, req gen.ListBillHistoryRequestObject) (gen.ListBillHistoryResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	var before int64
	if req.Params.Before != nil {
		before = *req.Params.Before
	}
	limit := defaultHistoryLimit
	if req.Params.Limit != nil {
		limit = *req.Params.Limit
	}
	list, err := s.Accounts.BillHistory(ctx, me, req.BillId, before, limit)
	if err != nil {
		return nil, err
	}
	people, err := s.Accounts.HistoryPeople(ctx, list)
	if err != nil {
		return nil, err
	}
	page := gen.BillHistoryPage{Entries: make([]gen.AccountHistoryEntry, 0, len(list)), People: namedPeople(people)}
	for _, e := range list {
		x, err := toAccountHistoryEntry(e)
		if err != nil {
			return nil, err
		}
		page.Entries = append(page.Entries, x)
	}
	if len(list) == limit {
		page.NextBefore = &list[len(list)-1].ID
	}
	return gen.ListBillHistory200JSONResponse(page), nil
}

// SplitTransaction splits a transaction that pays no bill.
func (s *Server) SplitTransaction(ctx context.Context, req gen.SplitTransactionRequestObject) (gen.SplitTransactionResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	b := req.Body
	in := splits.SplitInput{GroupID: b.GroupId, BillTypeID: b.BillTypeId}
	if b.PayerId != nil {
		in.Payer = money.PersonID(*b.PayerId)
	}
	if b.Portions != nil {
		in.Portions = fromPortions(*b.Portions)
	}
	e, err := s.Accounts.SplitTransaction(ctx, me, req.TransactionId, in)
	if err != nil {
		return nil, err
	}
	return gen.SplitTransaction200JSONResponse(toSplitEntry(e)), nil
}

// UnsplitTransaction deletes the split of a transaction.
func (s *Server) UnsplitTransaction(ctx context.Context, req gen.UnsplitTransactionRequestObject) (gen.UnsplitTransactionResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Accounts.UnsplitTransaction(ctx, me, req.TransactionId); err != nil {
		return nil, err
	}
	return gen.UnsplitTransaction204Response{}, nil
}
