package api

import (
	"context"

	"github.com/ReignBock/myfi/internal/api/gen"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

func toBillType(bt splits.BillType) gen.BillType {
	portions := make([]gen.BillTypePortion, 0, len(bt.Portions))
	for _, p := range bt.Portions {
		portions = append(portions, gen.BillTypePortion{PersonId: int64(p.Person), Bp: int(p.BP)})
	}
	return gen.BillType{Id: bt.ID, GroupId: bt.GroupID, Name: bt.Name, Portions: portions,
		Archived: bt.Archived, UseCount: bt.UseCount}
}

func fromPortions(in []gen.BillTypePortion) []money.Portion {
	out := make([]money.Portion, 0, len(in))
	for _, p := range in {
		// A value outside 0 to 10000 becomes -1, which ValidatePortions refuses,
		// so a huge number cannot wrap into a valid one.
		bp := money.BasisPoints(-1)
		if p.Bp >= 0 && p.Bp <= int(money.Whole) {
			bp = money.BasisPoints(p.Bp)
		}
		out = append(out, money.Portion{Person: money.PersonID(p.PersonId), BP: bp})
	}
	return out
}

// inGroup reports ErrNotFound unless the bill type belongs to the group in
// the path. The list also checks that the caller is a member.
func (s *Server) inGroup(ctx context.Context, me money.PersonID, groupID, billTypeID int64) error {
	list, err := s.Splits.ListBillTypes(ctx, me, groupID)
	if err != nil {
		return err
	}
	for _, bt := range list {
		if bt.ID == billTypeID {
			return nil
		}
	}
	return splits.ErrNotFound
}

// ListBillTypes lists a group's bill types.
func (s *Server) ListBillTypes(ctx context.Context, req gen.ListBillTypesRequestObject) (gen.ListBillTypesResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	list, err := s.Splits.ListBillTypes(ctx, me, req.GroupId)
	if err != nil {
		return nil, err
	}
	out := make(gen.ListBillTypes200JSONResponse, 0, len(list))
	for _, bt := range list {
		out = append(out, toBillType(bt))
	}
	return out, nil
}

// CreateBillType creates a bill type in a group.
func (s *Server) CreateBillType(ctx context.Context, req gen.CreateBillTypeRequestObject) (gen.CreateBillTypeResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	bt, err := s.Splits.CreateBillType(ctx, me, req.GroupId, req.Body.Name, fromPortions(req.Body.Portions))
	if err != nil {
		return nil, err
	}
	return gen.CreateBillType201JSONResponse(toBillType(bt)), nil
}

// UpdateBillType changes a bill type's name and default percentages.
func (s *Server) UpdateBillType(ctx context.Context, req gen.UpdateBillTypeRequestObject) (gen.UpdateBillTypeResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.inGroup(ctx, me, req.GroupId, req.BillTypeId); err != nil {
		return nil, err
	}
	bt, err := s.Splits.UpdateBillType(ctx, me, req.BillTypeId, req.Body.Name, fromPortions(req.Body.Portions))
	if err != nil {
		return nil, err
	}
	return gen.UpdateBillType200JSONResponse(toBillType(bt)), nil
}

// ArchiveBillType archives a bill type.
func (s *Server) ArchiveBillType(ctx context.Context, req gen.ArchiveBillTypeRequestObject) (gen.ArchiveBillTypeResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.inGroup(ctx, me, req.GroupId, req.BillTypeId); err != nil {
		return nil, err
	}
	if err := s.Splits.ArchiveBillType(ctx, me, req.BillTypeId); err != nil {
		return nil, err
	}
	return gen.ArchiveBillType204Response{}, nil
}
