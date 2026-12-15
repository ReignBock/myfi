package api

import (
	"context"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/api/gen"
	"github.com/ReignBock/myfi/internal/auth"
)

// ListProfileHistory lists the caller's own recorded changes, newest first.
func (s *Server) ListProfileHistory(ctx context.Context, req gen.ListProfileHistoryRequestObject) (gen.ListProfileHistoryResponseObject, error) {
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
	// Only an app session reads the AI switch state; a token never does.
	p, _ := auth.FromContext(ctx)
	includeAI := p.Via == auth.ViaSession
	list, err := s.Accounts.ProfileHistory(ctx, me, before, limit, includeAI)
	if err != nil {
		return nil, err
	}
	page := gen.ProfileHistoryPage{Entries: make([]gen.AccountHistoryEntry, 0, len(list))}
	for _, h := range list {
		e, err := toAccountHistoryEntry(h)
		if err != nil {
			return nil, err
		}
		page.Entries = append(page.Entries, e)
	}
	if len(list) == limit {
		next := list[len(list)-1].ID
		page.NextBefore = &next
	}
	return gen.ListProfileHistory200JSONResponse(page), nil
}

// GetAiAccess shows the caller's AI switches.
func (s *Server) GetAiAccess(ctx context.Context, _ gen.GetAiAccessRequestObject) (gen.GetAiAccessResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	a, err := s.Accounts.AIAccess(ctx, me)
	if err != nil {
		return nil, err
	}
	return gen.GetAiAccess200JSONResponse(gen.AiAccess{Access: a.Access, Changes: a.Changes}), nil
}

// SetAiAccess sets the caller's AI switches.
func (s *Server) SetAiAccess(ctx context.Context, req gen.SetAiAccessRequestObject) (gen.SetAiAccessResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	in := accounts.AIAccess{Access: req.Body.Access, Changes: req.Body.Changes}
	if err := s.Accounts.SetAIAccess(ctx, me, in); err != nil {
		return nil, err
	}
	return gen.SetAiAccess200JSONResponse(gen.AiAccess{Access: in.Access, Changes: in.Changes}), nil
}
