package api

import (
	"context"
	"errors"

	"github.com/ReignBock/myfi/internal/admin"
	"github.com/ReignBock/myfi/internal/api/gen"
	"github.com/ReignBock/myfi/internal/auth"
	"github.com/ReignBock/myfi/internal/money"
)

// defaultLogLimit is the admin log page size when the request gives no limit.
const defaultLogLimit = 50

// adminActor returns the administrator in the context. The route guard lets
// only an administrator session reach these operations.
func adminActor(ctx context.Context) (admin.Actor, error) {
	p, ok := auth.FromContext(ctx)
	if !ok || p.Kind != auth.KindAdmin || p.Via != auth.ViaSession {
		return admin.Actor{}, errors.New("no administrator session in context")
	}
	return admin.Actor{Sub: p.Sub, Name: p.Name}, nil
}

// AdminListPeople lists every person without their finances.
func (s *Server) AdminListPeople(ctx context.Context, _ gen.AdminListPeopleRequestObject) (gen.AdminListPeopleResponseObject, error) {
	if _, err := adminActor(ctx); err != nil {
		return nil, err
	}
	list, err := s.Admin.ListPeople(ctx)
	if err != nil {
		return nil, err
	}
	out := make(gen.AdminListPeople200JSONResponse, 0, len(list))
	for _, p := range list {
		groups := p.Groups
		if groups == nil {
			groups = []string{}
		}
		out = append(out, gen.AdminPerson{Id: int64(p.ID), Name: p.Name, Sub: p.Sub, LastSignInAt: p.LastSignIn,
			Groups: groups, AccessRemoved: p.AccessRemoved})
	}
	return out, nil
}

// AdminRelinkPerson gives a person a new sign-in ID.
func (s *Server) AdminRelinkPerson(ctx context.Context, req gen.AdminRelinkPersonRequestObject) (gen.AdminRelinkPersonResponseObject, error) {
	by, err := adminActor(ctx)
	if err != nil {
		return nil, err
	}
	var sub string
	if req.Body != nil {
		sub = req.Body.Sub
	}
	if err := s.Admin.Relink(ctx, by, money.PersonID(req.PersonId), sub); err != nil {
		return nil, err
	}
	return gen.AdminRelinkPerson204Response{}, nil
}

// AdminRemoveAccess removes a person's access.
func (s *Server) AdminRemoveAccess(ctx context.Context, req gen.AdminRemoveAccessRequestObject) (gen.AdminRemoveAccessResponseObject, error) {
	by, err := adminActor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Admin.RemoveAccess(ctx, by, money.PersonID(req.PersonId)); err != nil {
		return nil, err
	}
	return gen.AdminRemoveAccess204Response{}, nil
}

// AdminRestoreAccess restores a person's access.
func (s *Server) AdminRestoreAccess(ctx context.Context, req gen.AdminRestoreAccessRequestObject) (gen.AdminRestoreAccessResponseObject, error) {
	by, err := adminActor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Admin.RestoreAccess(ctx, by, money.PersonID(req.PersonId)); err != nil {
		return nil, err
	}
	return gen.AdminRestoreAccess204Response{}, nil
}

// AdminGetHealth reports the version and the database state.
func (s *Server) AdminGetHealth(ctx context.Context, _ gen.AdminGetHealthRequestObject) (gen.AdminGetHealthResponseObject, error) {
	if _, err := adminActor(ctx); err != nil {
		return nil, err
	}
	h := s.Admin.Health(ctx)
	return gen.AdminGetHealth200JSONResponse{Version: h.Version, DatabaseOk: h.DatabaseOK, SchemaVersion: h.SchemaVersion}, nil
}

// AdminListLog lists the admin log, newest first.
func (s *Server) AdminListLog(ctx context.Context, req gen.AdminListLogRequestObject) (gen.AdminListLogResponseObject, error) {
	if _, err := adminActor(ctx); err != nil {
		return nil, err
	}
	var before int64
	if req.Params.Before != nil {
		before = *req.Params.Before
	}
	limit := defaultLogLimit
	if req.Params.Limit != nil {
		limit = *req.Params.Limit
	}
	list, err := s.Admin.Log(ctx, before, limit)
	if err != nil {
		return nil, err
	}
	page := gen.AdminLogPage{Entries: make([]gen.AdminLogEntry, 0, len(list))}
	for _, e := range list {
		detail, err := toRecord(e.Detail)
		if err != nil {
			return nil, err
		}
		x := gen.AdminLogEntry{Id: e.ID, At: e.At, AdminSub: e.Admin.Sub, AdminName: e.Admin.Name,
			Action: gen.AdminLogEntryAction(e.Action), Detail: detail}
		if e.Target != nil {
			t := int64(*e.Target)
			x.TargetPersonId = &t
		}
		page.Entries = append(page.Entries, x)
	}
	if len(list) == limit {
		next := list[len(list)-1].ID
		page.NextBefore = &next
	}
	return gen.AdminListLog200JSONResponse(page), nil
}
