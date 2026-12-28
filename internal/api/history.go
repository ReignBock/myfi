package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/api/gen"
	"github.com/ReignBock/myfi/internal/auth"
	"github.com/ReignBock/myfi/internal/money"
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

func toHistoryEntry(e splits.HistoryEntry, opens accounts.EntryTarget) (gen.HistoryEntry, error) {
	before, err := toRecord(e.Before)
	if err != nil {
		return gen.HistoryEntry{}, err
	}
	after, err := toRecord(e.After)
	if err != nil {
		return gen.HistoryEntry{}, err
	}
	out := gen.HistoryEntry{Id: e.ID, At: e.At, ViaAi: e.ViaAI, Kind: gen.HistoryEntryKind(e.Kind), EntryId: e.EntryID,
		BillId: opens.BillID, TransactionId: opens.TransactionID, AccountId: opens.AccountID,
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
	got, err := s.Accounts.GroupHistory(ctx, me, req.GroupId, before, limit)
	if err != nil {
		return nil, err
	}
	list := got.Entries
	page := gen.HistoryPage{Entries: make([]gen.HistoryEntry, 0, len(list)), People: toPeople(got.People)}
	for i, e := range list {
		x, err := toHistoryEntry(e, got.Opens[i])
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

// EncodeFeedCursor writes a place in the feed. Nil gives nil.
func EncodeFeedCursor(c *accounts.FeedCursor) *string {
	if c == nil {
		return nil
	}
	s := base64.RawURLEncoding.EncodeToString(fmt.Appendf(nil, "%d.%d.%d", c.At.UnixMicro(), c.Source, c.ID))
	return &s
}

// DecodeFeedCursor reads a place in the feed. Nil gives nil; one that is not
// valid is a validation error on "cursor".
func DecodeFeedCursor(s *string) (*accounts.FeedCursor, error) {
	if s == nil {
		return nil, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(*s)
	if err != nil {
		return nil, errBadCursor
	}
	parts := strings.Split(string(raw), ".")
	if len(parts) != 3 {
		return nil, errBadCursor
	}
	at, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || at <= 0 {
		return nil, errBadCursor
	}
	source, err := strconv.Atoi(parts[1])
	if err != nil || source < int(accounts.FeedProfile) || source > int(accounts.FeedBill) {
		return nil, errBadCursor
	}
	id, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil || id <= 0 {
		return nil, errBadCursor
	}
	return &accounts.FeedCursor{At: time.UnixMicro(at), Source: accounts.FeedSource(source), ID: id}, nil
}

// ListAllHistory lists every recorded change the caller can read, newest
// first.
func (s *Server) ListAllHistory(ctx context.Context, req gen.ListAllHistoryRequestObject) (gen.ListAllHistoryResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	after, err := DecodeFeedCursor(req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	limit := defaultHistoryLimit
	if req.Params.Limit != nil {
		limit = *req.Params.Limit
	}
	// Only an app session reads the AI switch state; a token never does.
	p, _ := auth.FromContext(ctx)
	got, err := s.Accounts.Feed(ctx, me, after, limit, p.Via == auth.ViaSession)
	if err != nil {
		return nil, err
	}
	page := gen.AllHistoryPage{Entries: make([]gen.AllHistoryEntry, 0, len(got.Entries)), People: namedPeople(got.People),
		NextCursor: EncodeFeedCursor(got.Next)}
	for _, e := range got.Entries {
		x, err := toAllHistoryEntry(e, got.People)
		if err != nil {
			return nil, err
		}
		page.Entries = append(page.Entries, x)
	}
	return gen.ListAllHistory200JSONResponse(page), nil
}

// namedPeople returns the people named, by person ID.
func namedPeople(names map[money.PersonID]string) []gen.Person {
	out := make([]gen.Person, 0, len(names))
	for _, id := range slices.Sorted(maps.Keys(names)) {
		out = append(out, gen.Person{Id: int64(id), Name: names[id]})
	}
	return out
}

func toAllHistoryEntry(e accounts.FeedEntry, people map[money.PersonID]string) (gen.AllHistoryEntry, error) {
	h, err := toAccountHistoryEntry(e.HistoryEntry)
	if err != nil {
		return gen.AllHistoryEntry{}, err
	}
	out := gen.AllHistoryEntry{Id: h.Id, At: h.At, ViaAi: h.ViaAi, Actor: h.Actor, Action: h.Action, Before: h.Before,
		After: h.After, EntryId: e.EntryID, BillId: e.Opens.BillID, TransactionId: e.Opens.TransactionID, AccountId: e.Opens.AccountID}
	if e.Month != nil {
		m := e.Month.String()
		out.Month = &m
	}
	switch e.Source {
	case accounts.FeedGroup:
		out.Source = gen.AllHistoryEntrySourceGroup
		out.Group = &gen.HistoryGroup{Id: e.GroupID, Name: e.GroupName}
	case accounts.FeedAccount:
		out.Source = gen.AllHistoryEntrySourceAccount
		out.Account = &gen.HistoryAccount{Id: e.AccountID, ShownName: e.AccountName, Kind: gen.AccountKind(e.AccountKind),
			Currency: e.Currency}
	case accounts.FeedBudget:
		out.Source = gen.AllHistoryEntrySourcePanel
		members := make([]gen.Person, 0, len(e.Members))
		for _, m := range e.Members {
			members = append(members, gen.Person{Id: int64(m), Name: people[m]})
		}
		out.Members = &members
	case accounts.FeedBill:
		out.Source = gen.AllHistoryEntrySourceBill
		out.Bill = &gen.HistoryBill{Id: e.BillID, Name: e.BillName, Currency: e.Currency}
	default:
		out.Source = gen.AllHistoryEntrySourceProfile
	}
	return out, nil
}
