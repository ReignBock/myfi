package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"github.com/ReignBock/myfi/internal/api/gen"
	"github.com/ReignBock/myfi/internal/splits"
)

// defaultHistoryLimit is the page size when the request gives no limit.
const defaultHistoryLimit = 50

// toRecord decodes a stored history or admin log record into the map the
// generated type holds. Numbers decode as json.Number, which encodes back
// to the same digits, so cents and IDs never pass through float64. SQL null
// and JSON null both give nil.
func toRecord(raw json.RawMessage) (*map[string]any, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("read history record: %w", err)
	}
	if m == nil {
		return nil, nil
	}
	return &m, nil
}

func toHistoryEntry(e splits.HistoryEntry) (gen.HistoryEntry, error) {
	before, err := toRecord(e.Before)
	if err != nil {
		return gen.HistoryEntry{}, err
	}
	after, err := toRecord(e.After)
	if err != nil {
		return gen.HistoryEntry{}, err
	}
	out := gen.HistoryEntry{Id: e.ID, At: e.At, ViaAi: e.ViaAI, Kind: gen.HistoryEntryKind(e.Kind), BillId: e.BillID,
		Before: before, After: after}
	if e.Actor != nil {
		p := toPerson(*e.Actor)
		out.Actor = &p
	}
	if e.Month != nil {
		m := e.Month.String()
		out.Month = &m
	}
	return out, nil
}

// ListHistory lists the recorded changes of a group, newest first.
func (s *Server) ListHistory(ctx context.Context, req gen.ListHistoryRequestObject) (gen.ListHistoryResponseObject, error) {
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
	got, err := s.Splits.ListHistory(ctx, me, req.GroupId, before, limit)
	if err != nil {
		return nil, err
	}
	list := got.Entries
	page := gen.HistoryPage{Entries: make([]gen.HistoryEntry, 0, len(list)), People: toPeople(got.People)}
	for _, e := range list {
		x, err := toHistoryEntry(e)
		if err != nil {
			return nil, err
		}
		page.Entries = append(page.Entries, x)
	}
	if len(list) == limit {
		next := list[len(list)-1].ID
		page.NextBefore = &next
	}
	return gen.ListHistory200JSONResponse(page), nil
}
