package api

import (
	"context"
	"maps"
	"slices"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/api/gen"
	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
	"github.com/ReignBock/myfi/internal/splits"
)

func toPortions(in []money.Portion) []gen.Portion {
	out := make([]gen.Portion, 0, len(in))
	for _, p := range in {
		out = append(out, gen.Portion{PersonId: int64(p.Person), Bp: int(p.BP)})
	}
	return out
}

// textPtr returns nil for no text.
func textPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func toSplitEntry(b splits.Entry) gen.SplitEntry {
	return gen.SplitEntry{EntryId: b.ID, GroupId: b.GroupID, BillTypeId: b.BillTypeID, BillTypeName: b.BillTypeName, Name: b.Payee,
		PayerId: int64(b.Payer), Date: date(b.Date), Month: b.Month.String(), ExpectedCents: centsPtr(b.Expected),
		ActualCents: centsPtr(b.Actual), Portions: toPortions(b.Portions), Comment: b.Comment, Overdue: b.Overdue}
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
		Can: gen.BillDueCan{Change: d.Can.Change, Portions: d.Can.Percentages, Payer: d.Can.Payer, Handled: d.Can.Handle, Remove: d.Can.Remove}}
	if d.Entry != nil {
		e := toSplitEntry(*d.Entry)
		out.Entry = &e
	}
	if d.Payoff {
		out.Payoff = &d.Payoff
	}
	if d.PaymentNumber > 0 {
		out.PaymentNumber = &d.PaymentNumber
	}
	if a := d.AmountDue; a != nil {
		if a.Predicted {
			out.Predicted = &a.Predicted
		}
		out.PromotionId, out.PromotionName, out.OverdueSince = a.PromotionID, textPtr(a.PromotionName), datePtr(a.OverdueSince)
	}
	return out
}

func toBillSummary(v accounts.BillView) gen.BillSummary {
	out := gen.BillSummary{Id: v.ID, Revision: v.Revision, Kind: gen.BillSummaryKind(v.Kind), Name: v.Name, NameHidden: v.Rights.Anonymous,
		Currency: v.Currency, DueCurrencies: append([]string{}, v.DueCurrencies...), Place: gen.BillSummaryPlace(v.Place), ExpectedCents: centsPtr(v.Expected), AccountId: v.AccountID, PaidFromAccountId: v.PaidFrom, PaidFromName: textPtr(v.PaidFromName),
		OwnerName:    textPtr(v.OwnerName),
		OverdueCount: v.OverdueCount, OverdueCents: int64(v.Overdue), LeftThisMonthCents: int64(v.LeftThisMonth),
		Can: gen.BillCan{Change: v.Can.Change, PickPaidFrom: v.Can.PickPaidFrom, Stop: v.Can.Stop, Remove: v.Can.Delete, Split: v.Can.Split,
			EndSplit: v.Can.EndSplit, MoveToAccount: v.Can.MoveToAccount, AutoConfirm: v.Can.AutoConfirm, History: v.Can.History}}
	if !v.Rights.Anonymous {
		repeat := gen.BillRepeat(v.Schedule.Repeat)
		out.Repeat, out.FirstOn, out.StoppedOn = &repeat, datePtr(&v.Schedule.First), datePtr(v.Schedule.StoppedOn)
		if day := v.Schedule.DueDay(); v.Schedule.Repeat != bills.Never {
			out.DueDay = &day
		}
	}
	if v.Place == accounts.PlaceOlder {
		out.LastDueOn = datePtr(v.LastDue)
	}
	if sp := v.Split; sp != nil {
		out.Split = &gen.BillSplit{GroupId: sp.GroupID, GroupName: v.GroupName, BillTypeId: sp.BillTypeID, PayerId: int64(sp.Payer),
			Portions: toPortions(sp.Portions), FromOn: date(sp.FromOn)}
	}
	if v.Next != nil {
		next := toBillDue(*v.Next)
		out.Next = &next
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
		Currency: b.Currency, DueCurrencies: b.DueCurrencies, Place: gen.BillDetailPlace(b.Place), LastDueOn: b.LastDueOn, ExpectedCents: b.ExpectedCents, Repeat: b.Repeat, FirstOn: b.FirstOn, DueDay: b.DueDay, StoppedOn: b.StoppedOn, AccountId: b.AccountId,
		PaidFromAccountId: b.PaidFromAccountId, PaidFromName: b.PaidFromName, OwnerName: b.OwnerName, Split: b.Split, Next: b.Next,
		SharedOverdueCents: b.SharedOverdueCents, SharedLeftThisMonthCents: b.SharedLeftThisMonthCents, OverdueCount: b.OverdueCount,
		OverdueCents: b.OverdueCents, LeftThisMonthCents: b.LeftThisMonthCents, Can: b.Can,
		Dues: make([]gen.BillDue, 0, len(dues)), People: toPeople(v.People),
		MoveTo: make([]gen.BillAccountChoice, 0, len(v.MoveTo))}
	for _, a := range v.MoveTo {
		out.MoveTo = append(out.MoveTo, gen.BillAccountChoice{Id: a.ID, ShownName: a.ShownName()})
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

func toPaidTotal(t accounts.PaidTotal) gen.PaidTotal {
	out := gen.PaidTotal{TotalCents: int64(t["USD"]), OtherCurrencies: []gen.PaidCurrency{}}
	for _, currency := range slices.Sorted(maps.Keys(t)) {
		if currency != "USD" {
			out.OtherCurrencies = append(out.OtherCurrencies, gen.PaidCurrency{Currency: currency, TotalCents: int64(t[currency])})
		}
	}
	return out
}

func toPaidBill(p accounts.PaidBill) gen.PaidBill {
	amount, predicted := p.Amount()
	out := gen.PaidBill{BillId: p.Bill.ID, Kind: gen.PaidBillKind(p.Bill.Kind), Name: p.Bill.Name, NameHidden: p.Bill.Rights.Anonymous,
		ScheduledOn: date(p.Due.ScheduledOn), DueOn: date(p.Due.On), Status: gen.PaidBillStatus(toBillDueStatus(p.Due.Status)),
		Currency: p.Due.Currency, PaidCents: centsPtr(amount)}
	if predicted {
		out.Predicted = &predicted
	}
	if p.Due.Payoff {
		out.Payoff = &p.Due.Payoff
	}
	if p.Due.PaymentNumber > 0 {
		out.PaymentNumber = &p.Due.PaymentNumber
	}
	if a := p.Due.AmountDue; a != nil {
		out.PromotionName = textPtr(a.PromotionName)
	}
	if len(p.Portions) > 0 {
		out.Split = &gen.PaidSplit{Portions: toPortions(p.Portions)}
		if p.GroupName != "" {
			out.Split.GroupName = &p.GroupName
		}
	}
	return out
}

// ListPaidBills lists the due dates of a month that are paid.
func (s *Server) ListPaidBills(ctx context.Context, req gen.ListPaidBillsRequestObject) (gen.ListPaidBillsResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	var month *months.Month
	if req.Params.Month != nil {
		m := parseMonth(*req.Params.Month)
		month = &m
	}
	v, err := s.Accounts.PaidBills(ctx, me, month)
	if err != nil {
		return nil, err
	}
	out := gen.ListPaidBills200JSONResponse{Month: v.Month.String(), FirstMonth: v.First.String(), LastMonth: v.Last.String(),
		BillsPaid: toPaidTotal(v.BillsPaid), Bills: make([]gen.PaidBill, 0, len(v.Bills))}
	if v.CardPayments != nil {
		total := toPaidTotal(v.CardPayments)
		out.CardPayments = &total
	}
	for _, p := range v.Bills {
		out.Bills = append(out.Bills, toPaidBill(p))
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
		ClearActual: b.ClearActual, Closed: b.Handled, Comment: b.Comment,
		Split: splits.EntryChange{BillTypeID: b.BillTypeId, Payer: toPersonPtr(b.PayerId)}}
	if b.Portions != nil {
		in.Split.Portions = fromPortions(*b.Portions)
	}
	d, err := s.Accounts.UpdateDue(ctx, me, req.BillId, req.ScheduledOn.Time, in)
	if err != nil {
		return nil, err
	}
	return gen.ChangeBillDue200JSONResponse(toBillDue(d)), nil
}

// RemoveBillDue takes one due date out of a bill.
func (s *Server) RemoveBillDue(ctx context.Context, req gen.RemoveBillDueRequestObject) (gen.RemoveBillDueResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Accounts.RemoveDue(ctx, me, req.BillId, req.ScheduledOn.Time); err != nil {
		return nil, err
	}
	return gen.RemoveBillDue204Response{}, nil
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
	in := accounts.TransactionSplit{GroupID: b.GroupId, BillTypeID: b.BillTypeId, Name: b.Name, Comment: b.Comment}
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
	return gen.SplitTransaction200JSONResponse(toSplitEntry(e.Entry)), nil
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
