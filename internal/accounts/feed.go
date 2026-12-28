package accounts

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
	"github.com/ReignBock/myfi/internal/splits"
)

// FeedSource says which history an entry of the whole feed belongs to. The
// numbers break ties between entries of one instant.
type FeedSource int

// The histories a feed is made of.
const (
	FeedProfile FeedSource = 1
	FeedBudget  FeedSource = 2
	FeedAccount FeedSource = 3
	FeedGroup   FeedSource = 4
	FeedBill    FeedSource = 5
)

// FeedEntry is one recorded change with the place it belongs to: the group,
// the account, the panel's members, or the bill, as Source says. A profile
// entry has none. EntryID, a split entry, Month and Opens, what the change opens for
// the reader, are a group entry's. BillID and BillName are a bill entry's. Currency
// is that of the amounts of an account or bill entry.
type FeedEntry struct {
	HistoryEntry
	Source      FeedSource
	GroupID     int64
	GroupName   string
	AccountID   int64
	AccountName string
	AccountKind string
	Currency    string
	Members     []money.PersonID
	EntryID     *int64
	Month       *months.Month
	Opens       EntryTarget
	BillID      int64
	BillName    string
}

// FeedCursor is a place in the feed: the last entry already read.
type FeedCursor struct {
	At     time.Time
	Source FeedSource
	ID     int64
}

// FeedPage is one page of the feed. People names everyone its entries refer
// to, including people who left. Next is nil on the last page.
type FeedPage struct {
	Entries []FeedEntry
	People  map[money.PersonID]string
	Next    *FeedCursor
}

// billCurrency is the SQL for what the amounts of bill bi are in, null without a
// bill: US dollars while a group splits it, else what its account is in.
const billCurrency = `case when bi.account_id is null and exists (select 1 from bill_splits sp where sp.bill_id = bi.id and sp.ended_on is null) then 'USD'
	when bi.id is not null then coalesce((select ba.currency from accounts ba where ba.id = coalesce(bi.account_id, bi.paid_from_account_id)), 'USD') end`

// MaxFeedLimit is the most entries Feed returns in one call.
const MaxFeedLimit = 100

// Feed returns every recorded change the actor may read, newest first: the
// groups they are in, the accounts they can see, the finance day panels they
// see now with their own Personal one, the bills they can see, and their
// profile. A change to a bill that a group of theirs split is in the group's
// history, and not here twice. Each entry holds what its own history shows them
// and no more. includeAIAccess is as in
// ProfileHistory.
func (s *Service) Feed(ctx context.Context, actor money.PersonID, after *FeedCursor, limit int, includeAIAccess bool) (FeedPage, error) {
	page := FeedPage{Entries: []FeedEntry{}, People: map[money.PersonID]string{}}
	if limit < 1 || limit > MaxFeedLimit {
		return page, &ValidationError{Field: "limit", Message: "The limit must be from 1 to 100."}
	}
	err := s.snapshot(ctx, func(tx pgx.Tx) error {
		if err := requirePerson(ctx, tx, actor); err != nil {
			return err
		}
		budgets, err := s.visibleBudgets(ctx, tx, actor)
		if err != nil {
			return err
		}
		var at *time.Time
		var source, id int64
		if after != nil {
			at, source, id = &after.At, int64(after.Source), after.ID
		}
		rows, err := tx.Query(ctx, `
			select h.source, h.id, h.at, h.actor_id, coalesce(p.display_name, ''), h.action, h.via_ai, h.before, h.after,
				coalesce(h.group_id, 0), coalesce(g.name, ''), coalesce(h.account_id, 0),
				coalesce(a.display_name, a.name, ''), coalesce(a.kind, ''),
				coalesce(a.currency, case when h.source = 5 then coalesce(h.after->>'currency', h.before->>'currency') end, `+billCurrency+`, ''),
				coalesce(b.members, '{}'), h.entry_id, h.month, coalesce(h.bill_id, 0), coalesce(bi.name, '')
			from (
				select 1 source, id, at, actor_id, action, via_ai, before, after,
					null::bigint group_id, null::bigint account_id, null::bigint budget_id, null::bigint entry_id, null::date as month,
					null::bigint bill_id
				from person_history where person_id = $1 and ($2 or action <> 'aiaccess.set')
				union all
				select 2, id, at, actor_id, action, via_ai, before, after, null, null, budget_id, null, null, null
				from budget_history where budget_id = any($3)
				union all
				select 3, h.id, h.at, h.actor_id, h.action, h.via_ai, h.before, h.after, null, h.account_id, null, null, null, null
				from account_history h join accounts a on a.id = h.account_id
				where a.removed_at is null and (a.owner_id = $1 or (not a.hidden and exists (
					select 1 from account_shares s where s.account_id = a.id and s.person_id = $1)))
				union all
				select 4, h.id, h.at, h.actor_id, h.kind, h.via_ai, h.before, h.after, h.group_id, null, null, h.entry_id, h.month, null
				from history h join group_members m on m.group_id = h.group_id and m.person_id = $1
				union all
				select 5, h.id, h.at, h.actor_id, h.action, h.via_ai, h.before, h.after, null, null, null, null, null, h.bill_id
				from bill_history h join bills b on b.id = h.bill_id
				where (b.owner_id = $1 or (
						not exists (select 1 from bill_splits sp where sp.bill_id = b.id and sp.ended_on is null)
						and exists (select 1 from accounts a where a.id = b.paid_from_account_id and `+seenAccount+`)
						and `+tellsOutsiders+`))
				  and not `+hiddenPick+` and not `+inGroupHistory+`
			) h
			left join people p on p.id = h.actor_id
			left join split_groups g on g.id = h.group_id
			left join accounts a on a.id = h.account_id
			left join budgets b on b.id = h.budget_id
			left join bills bi on bi.id = h.bill_id
			where $4::timestamptz is null or (h.at, h.source, h.id) < ($4, $5, $6)
			order by h.at desc, h.source desc, h.id desc limit $7`,
			int64(actor), includeAIAccess, budgets, at, source, id, limit+1)
		if err != nil {
			return fmt.Errorf("list history feed: %w", err)
		}
		entries, err := pgx.CollectRows(rows, scanFeedEntry)
		if err != nil {
			return fmt.Errorf("list history feed: %w", err)
		}
		if len(entries) > limit {
			entries = entries[:limit]
			last := entries[limit-1]
			page.Next = &FeedCursor{At: last.At, Source: last.Source, ID: last.ID}
		}
		plain := make([]HistoryEntry, len(entries))
		for i, e := range entries {
			plain[i] = e.HistoryEntry
		}
		if err := s.hideHistoryDetails(ctx, tx, actor, plain); err != nil {
			return err
		}
		for i := range entries {
			entries[i].HistoryEntry = plain[i]
		}
		var group []groupChange
		for i := range entries {
			if e := &entries[i]; e.Source == FeedGroup {
				group = append(group, groupChange{action: e.Action, entry: e.EntryID, before: &e.Before, after: &e.After, opens: &e.Opens})
			}
		}
		if err := s.fillOpens(ctx, tx, actor, group); err != nil {
			return err
		}
		page.Entries = append(page.Entries, entries...)
		return namePeople(ctx, tx, page)
	})
	if err != nil {
		return FeedPage{}, err
	}
	return page, nil
}

// GroupHistoryPage is a page of a group's history, with what each change opens
// for the reader, in the order of its entries.
type GroupHistoryPage struct {
	splits.HistoryPage
	Opens []EntryTarget
}

// GroupHistory is splits.ListHistory with what each change opens for the actor. The
// records name no bill that they cannot open.
func (s *Service) GroupHistory(ctx context.Context, actor money.PersonID, groupID, before int64, limit int) (GroupHistoryPage, error) {
	if s.splits == nil {
		return GroupHistoryPage{}, errNoSplits
	}
	got, err := s.splits.ListHistory(ctx, actor, groupID, before, limit)
	if err != nil {
		return GroupHistoryPage{}, fromSplits(err)
	}
	page := GroupHistoryPage{HistoryPage: got, Opens: make([]EntryTarget, len(got.Entries))}
	changes := make([]groupChange, len(got.Entries))
	for i := range got.Entries {
		e := &got.Entries[i]
		changes[i] = groupChange{action: e.Kind, entry: e.EntryID, before: &e.Before, after: &e.After, opens: &page.Opens[i]}
	}
	err = s.snapshot(ctx, func(tx pgx.Tx) error { return s.fillOpens(ctx, tx, actor, changes) })
	return page, err
}

// groupChange is one row of a group's history, for fillOpens to complete.
type groupChange struct {
	action        string
	entry         *int64
	before, after *json.RawMessage
	opens         *EntryTarget
}

// billKeys are the names under which the records of a group's history have the
// bill they are about, by the kind of change.
var billKeys = map[string]string{
	splits.KindSharedAdded: "id", splits.KindSharedChanged: "id", splits.KindSharedStopped: "id", splits.KindSharedRemoved: "id",
	splits.KindSharedDue: "billId", splits.KindSharedDueRemoved: "billId",
	splits.KindAutoConfirmSet: "recurringBillId", // the name that older rows have too
	// Rows from before a bill could be private. The bill has kept its ID.
	"recurring.created": "id", "recurring.updated": "id", "recurring.stopped": "id",
}

// fillOpens sets what each change opens for the actor: its split entry, or the
// bill its records name. A record keeps the ID of a bill only while the actor can
// open that bill, and then as id or billId.
func (s *Service) fillOpens(ctx context.Context, q querier, actor money.PersonID, changes []groupChange) error {
	entries := []int64{}
	for _, c := range changes {
		if c.entry != nil {
			entries = append(entries, *c.entry)
		}
	}
	opens := s.billOpener(q, actor)
	targets, err := s.entryTargets(ctx, q, actor, entries, opens)
	if err != nil {
		return err
	}
	for _, c := range changes {
		key, ok := billKeys[c.action]
		if c.entry != nil {
			*c.opens = targets[*c.entry]
			key = "recurringBillId" // older rows name the bill that made the entry
		} else if !ok {
			continue
		}
		for _, raw := range []*json.RawMessage{c.before, c.after} {
			if len(*raw) == 0 || string(*raw) == "null" {
				continue
			}
			var m map[string]json.RawMessage
			if err := json.Unmarshal(*raw, &m); err != nil {
				return fmt.Errorf("read history value: %w", err)
			}
			v, named := m[key]
			if !named {
				continue
			}
			var id int64
			if err := json.Unmarshal(v, &id); err != nil {
				return fmt.Errorf("read history %s: %w", key, err)
			}
			seen, err := opens(ctx, id)
			if err != nil {
				return err
			}
			delete(m, key)
			if seen {
				if c.entry == nil {
					c.opens.BillID = &id
				}
				if key == "id" {
					m[key] = v
				} else {
					m["billId"] = v
				}
			}
			if *raw, err = json.Marshal(m); err != nil {
				return fmt.Errorf("write history value: %w", err)
			}
		}
	}
	return nil
}

func scanFeedEntry(r pgx.CollectableRow) (FeedEntry, error) {
	var e FeedEntry
	var actorID *int64
	var month *time.Time
	var members []int64
	err := r.Scan(&e.Source, &e.ID, &e.At, &actorID, &e.ActorName, &e.Action, &e.ViaAI, &e.Before, &e.After,
		&e.GroupID, &e.GroupName, &e.AccountID, &e.AccountName, &e.AccountKind, &e.Currency, &members, &e.EntryID, &month,
		&e.BillID, &e.BillName)
	if err != nil {
		return FeedEntry{}, err
	}
	if actorID != nil {
		id := money.PersonID(*actorID)
		e.ActorID = &id
	}
	if month != nil {
		m := months.Of(*month)
		e.Month = &m
	}
	for _, m := range members {
		e.Members = append(e.Members, money.PersonID(m))
	}
	return e, nil
}

// visibleBudgets returns the IDs of the panels whose history the actor may
// read, as BudgetHistory decides it: their own Personal panel, and every
// panel they see now.
func (s *Service) visibleBudgets(ctx context.Context, tx pgx.Tx, actor money.PersonID) ([]int64, error) {
	panels, err := panelsOf(ctx, tx, actor, s.today())
	if err != nil {
		return nil, err
	}
	sets := [][]int64{{int64(actor)}}
	for _, p := range panels {
		sets = append(sets, memberIDs(p.Members))
	}
	out := []int64{}
	err = collect(ctx, tx, `select id, members from budgets where $1 = any(members)`, int64(actor), func(r pgx.Rows) error {
		var id int64
		var members []int64
		if err := r.Scan(&id, &members); err != nil {
			return err
		}
		if slices.ContainsFunc(sets, func(set []int64) bool { return slices.Equal(set, members) }) {
			out = append(out, id)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("find panels: %w", err)
	}
	return out, nil
}

// namePeople fills page.People with the actors, the panels' members, and
// the people inside the records.
func namePeople(ctx context.Context, q querier, page FeedPage) error {
	ids := []int64{}
	for _, e := range page.Entries {
		if e.ActorID != nil {
			ids = append(ids, int64(*e.ActorID))
		}
		ids = append(ids, memberIDs(e.Members)...)
		for _, raw := range []json.RawMessage{e.Before, e.After} {
			if len(raw) == 0 {
				continue
			}
			var v any
			if err := json.Unmarshal(raw, &v); err != nil {
				return fmt.Errorf("read history record: %w", err)
			}
			ids = append(ids, peopleInRecord(v)...)
		}
	}
	err := collect(ctx, q, `select id, display_name from people where id = any($1)`, ids, func(r pgx.Rows) error {
		var id int64
		var name string
		if err := r.Scan(&id, &name); err != nil {
			return err
		}
		page.People[money.PersonID(id)] = name
		return nil
	})
	if err != nil {
		return fmt.Errorf("name people: %w", err)
	}
	return nil
}

// peopleInRecord returns the person IDs a stored record names, at any depth.
func peopleInRecord(v any) []int64 {
	var out []int64
	switch v := v.(type) {
	case []any:
		for _, x := range v {
			out = append(out, peopleInRecord(x)...)
		}
	case map[string]any:
		for k, x := range v {
			switch k {
			case "personId", "payerId", "settledBy", "fromPersonId", "toPersonId":
				if n, ok := x.(float64); ok {
					out = append(out, int64(n))
				}
			default:
				out = append(out, peopleInRecord(x)...)
			}
		}
	}
	return out
}
