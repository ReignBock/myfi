package api

import (
	"context"
	"errors"

	"github.com/ReignBock/myfi/internal/api/gen"
	"github.com/ReignBock/myfi/internal/auth"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

// actor returns the person the request acts as. The route guard lets only
// people reach these operations, so a missing person is a server fault.
func actor(ctx context.Context) (money.PersonID, error) {
	p, ok := auth.FromContext(ctx)
	if !ok || p.Kind != auth.KindPerson {
		return 0, errors.New("no person in context")
	}
	return p.PersonID, nil
}

func toPerson(m splits.Member) gen.Person {
	p := gen.Person{Id: int64(m.ID), Name: m.Name}
	if m.PictureURL != "" {
		pic := m.PictureURL
		p.PictureUrl = &pic
	}
	return p
}

// toPeople returns ms as API people. It never returns nil.
func toPeople(ms []splits.Member) []gen.Person {
	out := make([]gen.Person, 0, len(ms))
	for _, m := range ms {
		out = append(out, toPerson(m))
	}
	return out
}

func toGroup(g splits.Group) gen.Group {
	return gen.Group{Id: g.ID, Name: g.Name, Members: toPeople(g.Members), CurrentMonth: g.CurrentMonth.String()}
}

// ListPeople lists the people who can be added to a group.
func (s *Server) ListPeople(ctx context.Context, _ gen.ListPeopleRequestObject) (gen.ListPeopleResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	people, err := s.Splits.ListPeople(ctx, me)
	if err != nil {
		return nil, err
	}
	out := make(gen.ListPeople200JSONResponse, 0, len(people))
	for _, p := range people {
		out = append(out, toPerson(p))
	}
	return out, nil
}

// ListGroups lists the caller's groups.
func (s *Server) ListGroups(ctx context.Context, _ gen.ListGroupsRequestObject) (gen.ListGroupsResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	groups, err := s.Splits.ListGroups(ctx, me)
	if err != nil {
		return nil, err
	}
	out := make(gen.ListGroups200JSONResponse, 0, len(groups))
	for _, g := range groups {
		out = append(out, toGroup(g))
	}
	return out, nil
}

// CreateGroup creates a group with the caller as its member.
func (s *Server) CreateGroup(ctx context.Context, req gen.CreateGroupRequestObject) (gen.CreateGroupResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	g, err := s.Splits.CreateGroup(ctx, me, req.Body.Name)
	if err != nil {
		return nil, err
	}
	return gen.CreateGroup201JSONResponse(toGroup(g)), nil
}

// GetGroup shows one of the caller's groups.
func (s *Server) GetGroup(ctx context.Context, req gen.GetGroupRequestObject) (gen.GetGroupResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	g, err := s.Splits.GetGroup(ctx, me, req.GroupId)
	if err != nil {
		return nil, err
	}
	return gen.GetGroup200JSONResponse(toGroup(g)), nil
}

// RenameGroup renames one of the caller's groups.
func (s *Server) RenameGroup(ctx context.Context, req gen.RenameGroupRequestObject) (gen.RenameGroupResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	g, err := s.Splits.RenameGroup(ctx, me, req.GroupId, req.Body.Name)
	if err != nil {
		return nil, err
	}
	return gen.RenameGroup200JSONResponse(toGroup(g)), nil
}

// AddGroupMember adds a person to one of the caller's groups.
func (s *Server) AddGroupMember(ctx context.Context, req gen.AddGroupMemberRequestObject) (gen.AddGroupMemberResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	g, err := s.Splits.AddMember(ctx, me, req.GroupId, money.PersonID(req.Body.PersonId))
	if err != nil {
		return nil, err
	}
	return gen.AddGroupMember200JSONResponse(toGroup(g)), nil
}

// RemoveGroupMember removes a member from one of the caller's groups.
func (s *Server) RemoveGroupMember(ctx context.Context, req gen.RemoveGroupMemberRequestObject) (gen.RemoveGroupMemberResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	g, err := s.Splits.RemoveMember(ctx, me, req.GroupId, money.PersonID(req.PersonId))
	if err != nil {
		return nil, err
	}
	return gen.RemoveGroupMember200JSONResponse(toGroup(g)), nil
}
