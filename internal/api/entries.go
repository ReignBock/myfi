package api

import (
	"context"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/api/gen"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

func toPersonPtr(id *int64) *money.PersonID {
	if id == nil {
		return nil
	}
	p := money.PersonID(*id)
	return &p
}

// toOpenedEntry shows a payment of a month with what it opens for the caller.
func toOpenedEntry(e splits.Entry, t accounts.EntryTarget) gen.SplitEntry {
	out := toSplitEntry(e)
	out.BillId, out.ScheduledOn, out.TransactionId, out.AccountId = t.BillID, datePtr(t.ScheduledOn), t.TransactionID, t.AccountID
	return out
}

func toSplitEntryDetail(v accounts.EntryView) gen.SplitEntryDetail {
	return gen.SplitEntryDetail{Entry: toOpenedEntry(v.Entry, v.Opens), Transactions: toBillPayments(v.Links), People: toPeople(v.People),
		Settled: v.Settled, Can: gen.SplitEntryCan{Change: v.Can.Change, Payer: v.Can.Payer, Text: v.Can.Text, Amount: v.Can.Amount, Remove: v.Can.Remove}}
}

// GetSplitEntry shows a payment of a group's month.
func (s *Server) GetSplitEntry(ctx context.Context, req gen.GetSplitEntryRequestObject) (gen.GetSplitEntryResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	v, err := s.Accounts.ReadEntry(ctx, me, req.GroupId, req.EntryId)
	if err != nil {
		return nil, err
	}
	return gen.GetSplitEntry200JSONResponse(toSplitEntryDetail(v)), nil
}

// ChangeSplitEntry changes a payment that no running split covers.
func (s *Server) ChangeSplitEntry(ctx context.Context, req gen.ChangeSplitEntryRequestObject) (gen.ChangeSplitEntryResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	b := req.Body
	in := accounts.EntryUpdate{On: timePtr(b.Date), Actual: toCentsPtr(b.ActualCents), ClearActual: b.ClearActual != nil && *b.ClearActual,
		EntryChange: splits.EntryChange{BillTypeID: b.BillTypeId, Payer: toPersonPtr(b.PayerId), Name: b.Name, Comment: b.Comment}}
	if b.Portions != nil {
		in.Portions = fromPortions(*b.Portions)
	}
	v, err := s.Accounts.ChangeEntry(ctx, me, req.GroupId, req.EntryId, in)
	if err != nil {
		return nil, err
	}
	return gen.ChangeSplitEntry200JSONResponse(toSplitEntryDetail(v)), nil
}

// RemoveSplitEntry takes a payment that no running split covers out of the
// group's month.
func (s *Server) RemoveSplitEntry(ctx context.Context, req gen.RemoveSplitEntryRequestObject) (gen.RemoveSplitEntryResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Accounts.RemoveEntry(ctx, me, req.GroupId, req.EntryId); err != nil {
		return nil, err
	}
	return gen.RemoveSplitEntry204Response{}, nil
}

// ListEntriesToLink lists the payments a member links a transaction to by themselves.
func (s *Server) ListEntriesToLink(ctx context.Context, _ gen.ListEntriesToLinkRequestObject) (gen.ListEntriesToLinkResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	got, err := s.Accounts.EntriesToLink(ctx, me)
	if err != nil {
		return nil, err
	}
	out := make(gen.ListEntriesToLink200JSONResponse, 0, len(got))
	for _, e := range got {
		out = append(out, gen.EntryToLink{GroupId: e.GroupID, GroupName: e.GroupName, EntryId: e.EntryID, Name: e.Name, Date: date(e.On), ExpectedCents: centsPtr(e.Expected)})
	}
	return out, nil
}
