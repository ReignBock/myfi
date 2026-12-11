package api

import (
	"context"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/ReignBock/myfi/internal/api/gen"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

func toBill(b splits.Bill) gen.Bill {
	portions := make([]gen.Portion, 0, len(b.Portions))
	for _, p := range b.Portions {
		portions = append(portions, gen.Portion{PersonId: int64(p.Person), Bp: int(p.BP)})
	}
	out := gen.Bill{Id: b.ID, GroupId: b.GroupID, BillTypeId: b.BillTypeID, BillTypeName: b.BillTypeName,
		Payee: b.Payee, PayerId: int64(b.Payer), Date: openapi_types.Date{Time: b.Date}, Month: b.Month.String(),
		Comment: b.Comment, RecurringBillId: b.RecurringBillID, Portions: portions, Overdue: b.Overdue,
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

func fromBillInput(in *gen.BillInput) splits.BillInput {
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
