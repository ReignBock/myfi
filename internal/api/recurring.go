package api

import (
	"context"

	"github.com/ReignBock/myfi/internal/api/gen"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
	"github.com/ReignBock/myfi/internal/splits"
)

func toRecurringBill(r splits.RecurringBill) gen.RecurringBill {
	return gen.RecurringBill{Id: r.ID, GroupId: r.GroupID, BillTypeId: r.BillTypeID, Payee: r.Payee,
		PayerId: int64(r.Payer), ExpectedCents: int64(r.Expected), DayOfMonth: r.DayOfMonth,
		StartMonth: r.StartMonth.String(), Stopped: r.Stopped}
}

// fromRecurringInput translates the request body. A start month that is not
// YYYY-MM becomes the zero month, which the service rejects after its
// membership check, so a non-member still gets 404.
func fromRecurringInput(in *gen.RecurringBillInput) splits.RecurringInput {
	start, err := months.Parse(in.StartMonth)
	if err != nil {
		start = months.Month{}
	}
	return splits.RecurringInput{BillTypeID: in.BillTypeId, Payee: in.Payee, Payer: money.PersonID(in.PayerId),
		Expected: money.Cents(in.ExpectedCents), DayOfMonth: in.DayOfMonth, StartMonth: start}
}

// ListRecurringBills lists a group's recurring bills.
func (s *Server) ListRecurringBills(ctx context.Context, req gen.ListRecurringBillsRequestObject) (gen.ListRecurringBillsResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	list, err := s.Splits.ListRecurring(ctx, me, req.GroupId)
	if err != nil {
		return nil, err
	}
	out := make(gen.ListRecurringBills200JSONResponse, 0, len(list))
	for _, r := range list {
		out = append(out, toRecurringBill(r))
	}
	return out, nil
}

// CreateRecurringBill creates a recurring bill.
func (s *Server) CreateRecurringBill(ctx context.Context, req gen.CreateRecurringBillRequestObject) (gen.CreateRecurringBillResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	r, err := s.Splits.CreateRecurring(ctx, me, req.GroupId, fromRecurringInput(req.Body))
	if err != nil {
		return nil, err
	}
	return gen.CreateRecurringBill201JSONResponse(toRecurringBill(r)), nil
}

// UpdateRecurringBill changes a recurring bill.
func (s *Server) UpdateRecurringBill(ctx context.Context, req gen.UpdateRecurringBillRequestObject) (gen.UpdateRecurringBillResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	r, err := s.Splits.UpdateRecurring(ctx, me, req.GroupId, req.RecurringBillId, fromRecurringInput(req.Body))
	if err != nil {
		return nil, err
	}
	return gen.UpdateRecurringBill200JSONResponse(toRecurringBill(r)), nil
}

// StopRecurringBill stops a recurring bill.
func (s *Server) StopRecurringBill(ctx context.Context, req gen.StopRecurringBillRequestObject) (gen.StopRecurringBillResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Splits.StopRecurring(ctx, me, req.GroupId, req.RecurringBillId); err != nil {
		return nil, err
	}
	return gen.StopRecurringBill204Response{}, nil
}
