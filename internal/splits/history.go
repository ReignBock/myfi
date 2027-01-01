package splits

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
	"github.com/ReignBock/myfi/internal/origin"
)

// History kinds.
const (
	KindBillCreated   = "bill.created"
	KindBillPaid      = "bill.paid" // an entry made from a due date that is paid
	KindBillUpdated   = "bill.updated"
	KindBillDeleted   = "bill.deleted"
	KindMonthSettled  = "month.settled"
	KindMonthReopened = "month.reopened"

	KindGroupCreated     = "group.created"
	KindGroupRenamed     = "group.renamed"
	KindMemberAdded      = "member.added"
	KindMemberRemoved    = "member.removed"
	KindBillTypeCreated  = "billtype.created"
	KindBillTypeUpdated  = "billtype.updated"
	KindBillTypeArchived = "billtype.archived"
	// KindAutoConfirmSet is written by the accounts service, in the group of
	// the bill whose switch changed.
	KindAutoConfirmSet = "autoconfirm.set"

	// These are changes to a bill while the group splits it. A bill's own
	// history uses the same words.
	KindSharedAdded   = "bill.added"
	KindSharedChanged = "bill.changed"
	KindSharedStopped = "bill.stopped"
	KindSharedRemoved = "bill.removed"
	KindSharedDue     = "bill.due"
	// KindSharedDueRemoved is one due date taken out of a bill.
	KindSharedDueRemoved = "bill.dueremoved"
)

// Event is one change record. Actor is nil for a change no person made, such
// as a scheduled job. Before and After are stored as JSON; nil, including a
// nil pointer, slice, or map, stores null.
type Event struct {
	GroupID       int64
	Actor         *money.PersonID
	Kind          string
	EntryID       *int64
	Month         *months.Month
	Before, After any
}

// record writes e to the history in tx, so the change and its record commit
// together.
func (s *Service) record(ctx context.Context, tx pgx.Tx, e Event) error {
	before, err := storedRecord(e.Before)
	if err != nil {
		return err
	}
	after, err := storedRecord(e.After)
	if err != nil {
		return err
	}
	var actor *int64
	if e.Actor != nil {
		a := int64(*e.Actor)
		actor = &a
	}
	var month any
	if e.Month != nil {
		month = e.Month.FirstDay()
	}
	if _, err := tx.Exec(ctx, `insert into history (group_id, actor_id, kind, entry_id, month, before, after, via_ai)
		values ($1, $2, $3, $4, $5, $6::jsonb, $7::jsonb, $8)`,
		e.GroupID, actor, e.Kind, e.EntryID, month, before, after, origin.IsAI(ctx)); err != nil {
		return fmt.Errorf("record %s: %w", e.Kind, err)
	}
	return nil
}

// storedRecord returns a record as history stores it. A group counts in US dollars.
func storedRecord(v any) (*string, error) {
	s, err := jsonOrNull(v)
	if s == nil || err != nil {
		return nil, err
	}
	raw, err := WithCurrency(json.RawMessage(*s), "USD")
	if err != nil {
		return nil, err
	}
	out := string(raw)
	return &out, nil
}

// WithCurrency returns a history record that holds an amount with the currency of its
// amounts, unless it names one. A record without an amount stays as it is.
func WithCurrency(raw json.RawMessage, currency string) (json.RawMessage, error) {
	if !HasAmount(raw) {
		return raw, nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("read history value: %w", err)
	}
	if _, ok := m["currency"]; ok {
		return raw, nil
	}
	b, err := json.Marshal(currency)
	if err != nil {
		return nil, fmt.Errorf("write history value: %w", err)
	}
	m["currency"] = b
	if raw, err = json.Marshal(m); err != nil {
		return nil, fmt.Errorf("write history value: %w", err)
	}
	return raw, nil
}

// HasAmount reports whether a history record is an object with an amount in it, at any
// depth: a number under cents, or under a name that ends in Cents.
func HasAmount(raw json.RawMessage) bool {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return false
	}
	return hasCents(m)
}

func hasCents(v any) bool {
	switch v := v.(type) {
	case map[string]any:
		for k, x := range v {
			if _, number := x.(float64); number && (k == "cents" || strings.HasSuffix(k, "Cents")) || hasCents(x) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(v, hasCents)
	}
	return false
}

// jsonOrNull returns v as JSON text, or nil (SQL null) when v is nil or is
// a nil pointer, slice, or map. An empty, non-nil slice gives "[]".
func jsonOrNull(v any) (*string, error) {
	if v == nil {
		return nil, nil
	}
	switch r := reflect.ValueOf(v); r.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Map:
		if r.IsNil() {
			return nil, nil
		}
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("history value: %w", err)
	}
	s := string(b)
	return &s, nil
}

// MaxHistoryLimit is the most entries ListHistory returns in one call.
const MaxHistoryLimit = 100

// HistoryEntry is one recorded change as ListHistory returns it. Actor is nil
// for a change no person made, such as a payment myFi added to a month.
// Actor is set even when that person later left the group. EntryID and Month
// are nil when the change has none. ViaAI is true when the change came
// through the AI endpoint. Before and After are the stored JSON, nil
// when the record has none: a bill as entryRecord shows it, or a settlement as
// settlementRecord shows it.
type HistoryEntry struct {
	ID            int64
	At            time.Time
	Actor         *Member
	Kind          string
	EntryID       *int64
	Month         *months.Month
	ViaAI         bool
	Before, After json.RawMessage
}

// HistoryPage is one page of history. People names every person the entries
// refer to: the actors, and the people inside the records (a bill's payer
// and portions, a settlement's settler and transfers), including people who
// have left the group. It is ordered by ID.
type HistoryPage struct {
	Entries []HistoryEntry
	People  []Member
}

// recordPeople holds the person IDs a stored record can name. A bill record
// fills PayerID and Portions; a settlement record fills SettledBy and
// Transfers.
type recordPeople struct {
	PayerID  *int64 `json:"payerId"`
	Portions []struct {
		PersonID int64 `json:"personId"`
	} `json:"portions"`
	SettledBy *int64 `json:"settledBy"`
	Transfers []struct {
		From int64 `json:"fromPersonId"`
		To   int64 `json:"toPersonId"`
	} `json:"transfers"`
}

// peopleIn returns the person IDs in a stored record. A null record has none.
func peopleIn(raw json.RawMessage) ([]money.PersonID, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var r *recordPeople
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("read history record: %w", err)
	}
	if r == nil {
		return nil, nil
	}
	var out []money.PersonID
	if r.PayerID != nil {
		out = append(out, money.PersonID(*r.PayerID))
	}
	for _, p := range r.Portions {
		out = append(out, money.PersonID(p.PersonID))
	}
	if r.SettledBy != nil {
		out = append(out, money.PersonID(*r.SettledBy))
	}
	for _, t := range r.Transfers {
		out = append(out, money.PersonID(t.From), money.PersonID(t.To))
	}
	return out, nil
}

// ListHistory returns a page of the group's recorded changes, newest first,
// with the people they refer to, read in one snapshot. before is the ID of
// the last entry already seen: 0 starts at the newest, any other value
// returns only entries with a smaller ID. limit must be 1 to
// MaxHistoryLimit. A value outside these bounds is a ValidationError.
func (s *Service) ListHistory(ctx context.Context, actor money.PersonID, groupID int64, before int64, limit int) (HistoryPage, error) {
	page := HistoryPage{Entries: []HistoryEntry{}, People: []Member{}}
	err := s.read(ctx, actor, groupID, func(tx pgx.Tx) error {
		out, err := listHistory(ctx, tx, groupID, before, limit)
		if err != nil {
			return err
		}
		var ids []money.PersonID
		for _, e := range out {
			if e.Actor != nil {
				ids = append(ids, e.Actor.ID)
			}
			for _, raw := range []json.RawMessage{e.Before, e.After} {
				in, err := peopleIn(raw)
				if err != nil {
					return err
				}
				ids = append(ids, in...)
			}
		}
		people, err := LoadPeople(ctx, tx, ids)
		if err != nil {
			return err
		}
		page = HistoryPage{Entries: out, People: people}
		return nil
	})
	return page, err
}

// listHistory reads the entries of one page in tx.
func listHistory(ctx context.Context, tx pgx.Tx, groupID, before int64, limit int) ([]HistoryEntry, error) {
	if before < 0 {
		return nil, &ValidationError{Field: "before", Message: "The before value cannot be negative."}
	}
	if limit < 1 || limit > MaxHistoryLimit {
		return nil, &ValidationError{Field: "limit", Message: "The limit must be from 1 to 100."}
	}
	rows, err := tx.Query(ctx, `
		select h.id, h.at, h.kind, h.entry_id, h.month, h.via_ai, h.before, h.after,
			p.id, p.display_name, coalesce(p.picture_url, '')
		from history h left join people p on p.id = h.actor_id
		where h.group_id = $1 and ($2 = 0 or h.id < $2)
		order by h.id desc limit $3`, groupID, before, limit)
	if err != nil {
		return nil, fmt.Errorf("list history: %w", err)
	}
	defer rows.Close()
	out := []HistoryEntry{}
	for rows.Next() {
		var (
			e         HistoryEntry
			month     *time.Time
			pid       *int64
			name, pic *string
		)
		if err := rows.Scan(&e.ID, &e.At, &e.Kind, &e.EntryID, &month, &e.ViaAI, &e.Before, &e.After, &pid, &name, &pic); err != nil {
			return nil, fmt.Errorf("list history: %w", err)
		}
		if month != nil {
			m := months.Of(*month)
			e.Month = &m
		}
		if pid != nil {
			e.Actor = &Member{ID: money.PersonID(*pid), Name: *name, PictureURL: *pic}
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list history: %w", err)
	}
	return out, nil
}

// groupRecord is what a group record shows.
type groupRecord struct {
	Name string `json:"name"`
}

// memberRecord is what a member record shows.
type memberRecord struct {
	PersonID int64  `json:"personId"`
	Name     string `json:"name"`
}

// billTypeRecord is what a bill type record shows.
type billTypeRecord struct {
	ID       int64          `json:"id"`
	Name     string         `json:"name"`
	Portions []portionEntry `json:"portions"`
	Archived bool           `json:"archived"`
}

func billTypeRecordOf(bt BillType) billTypeRecord {
	r := billTypeRecord{ID: bt.ID, Name: bt.Name, Archived: bt.Archived, Portions: make([]portionEntry, 0, len(bt.Portions))}
	for _, p := range bt.Portions {
		r.Portions = append(r.Portions, portionEntry{PersonID: int64(p.Person), BP: int(p.BP)})
	}
	return r
}

// sharedRecord is what a change to a bill shows the group that splits it. It
// has no paying account, which only people who can see that account may know.
type sharedRecord struct {
	ID            int64          `json:"id"`
	Name          string         `json:"name"`
	ExpectedCents *money.Cents   `json:"expectedCents"`
	Repeat        bills.Repeat   `json:"repeat"`
	FirstOn       string         `json:"firstOn"`
	Stopped       bool           `json:"stopped"`
	BillTypeID    int64          `json:"billTypeId"`
	PayerID       int64          `json:"payerId"`
	Portions      []portionEntry `json:"portions"`
}

// SharedBill is a bill with the split that a group shares it by.
type SharedBill struct {
	Bill  bills.Bill
	Split Split
}

func sharedRecordOf(s *SharedBill) *sharedRecord {
	if s == nil {
		return nil
	}
	b, sp := s.Bill, s.Split
	r := &sharedRecord{ID: b.ID, Name: b.Name, ExpectedCents: b.Expected, Repeat: b.Schedule.Repeat,
		FirstOn: b.Schedule.First.Format(time.DateOnly), Stopped: b.Schedule.StoppedOn != nil,
		BillTypeID: sp.BillTypeID, PayerID: int64(sp.Payer), Portions: make([]portionEntry, 0, len(sp.Portions))}
	for _, p := range sp.Portions {
		r.Portions = append(r.Portions, portionEntry{PersonID: int64(p.Person), BP: int(p.BP)})
	}
	return r
}

// RecordBill records a change to a bill in the history of a group that splits
// it. before is nil when the group starts to and after when it no longer does. A
// change the group may not see, to the paying account, is not recorded. actor is nil when no person made it.
func (s *Service) RecordBill(ctx context.Context, tx pgx.Tx, actor *money.PersonID, kind string, groupID int64, before, after *SharedBill) error {
	b, a := sharedRecordOf(before), sharedRecordOf(after)
	if same, err := sameJSON(b, a); err != nil || same {
		return err
	}
	return s.record(ctx, tx, Event{GroupID: groupID, Actor: actor, Kind: kind, Before: b, After: a})
}

// DueRecord is what a change to one due date shows, in the history of its bill
// and of the group that splits it.
type DueRecord struct {
	BillID        int64        `json:"billId"`
	Name          string       `json:"name"`
	ScheduledOn   string       `json:"scheduledOn"`
	DueOn         string       `json:"dueOn"`
	ExpectedCents *money.Cents `json:"expectedCents"`
	ActualCents   *money.Cents `json:"actualCents"`
	Closed        bool         `json:"closed"`
	Comment       string       `json:"comment"`
}

// DueRecordOf returns the record of due date d of the bill b.
func DueRecordOf(b bills.Bill, d bills.Due) DueRecord {
	return DueRecord{BillID: b.ID, Name: b.Name, ScheduledOn: d.ScheduledOn.Format(time.DateOnly), DueOn: d.On.Format(time.DateOnly),
		ExpectedCents: d.Expected, ActualCents: d.Actual, Closed: d.Closed, Comment: d.Comment}
}

// RecordDue records a change to a due date in the history of the group that
// splits it, unless tx already recorded there what it did to the entry.
// after is nil for a due date taken out of the bill.
func (s *Service) RecordDue(ctx context.Context, tx pgx.Tx, actor money.PersonID, kind string, groupID int64, before, after *DueRecord) error {
	var done bool
	if err := tx.QueryRow(ctx, `select exists (select 1 from history where group_id = $1 and at = now())`, groupID).Scan(&done); err != nil {
		return fmt.Errorf("check history: %w", err)
	}
	if done {
		return nil
	}
	return s.record(ctx, tx, Event{GroupID: groupID, Actor: &actor, Kind: kind, Before: before, After: after})
}

// entryLines are what tx recorded of one entry: the records before the first line and after
// the last one.
type entryLines struct {
	entry         int64
	ids           []int64
	actor         *int64
	before, after map[string]any
}

// JoinHistory makes one line of what tx recorded in a group's history when it made an entry
// anew. An added entry has the values that tx left it with. A removed entry and an added one
// of the same date are one change, and have no line when everything is as it was.
func (s *Service) JoinHistory(ctx context.Context, tx pgx.Tx, groupID int64) error {
	rows, err := tx.Query(ctx, `select entry_id, array_agg(id order by id), (array_agg(actor_id order by id))[1],
			(array_agg(before order by id))[1], (array_agg(after order by id desc))[1]
		from history where group_id = $1 and at = now() and entry_id is not null group by entry_id order by min(id)`, groupID)
	if err != nil {
		return fmt.Errorf("read the new history: %w", err)
	}
	entries, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (entryLines, error) {
		var e entryLines
		err := r.Scan(&e.entry, &e.ids, &e.actor, &e.before, &e.after)
		return e, err
	})
	if err != nil {
		return fmt.Errorf("read the new history: %w", err)
	}
	var drop []int64
	removed := map[any]entryLines{} // by date
	for _, e := range entries {
		switch {
		case e.before == nil && e.after == nil:
			drop = append(drop, e.ids...)
		case e.after == nil:
			removed[e.before["date"]] = e
		}
	}
	for _, e := range entries {
		if e.before != nil || e.after == nil {
			continue
		}
		line, last := e.ids[0], e.ids[len(e.ids)-1]
		drop = append(drop, e.ids[1:]...)
		if _, err := tx.Exec(ctx, `update history h set after = now.after, month = now.month from history now where h.id = $1 and now.id = $2`, line, last); err != nil {
			return fmt.Errorf("join the history of entry %d: %w", e.entry, err)
		}
		was, ok := removed[e.after["date"]]
		if !ok {
			continue
		}
		delete(removed, e.after["date"])
		drop = append(drop, was.ids...)
		// The older lines then open the entry that is there.
		if _, err := tx.Exec(ctx, `update history set entry_id = $2 where entry_id = $1`, was.entry, e.entry); err != nil {
			return fmt.Errorf("join the history of entry %d: %w", e.entry, err)
		}
		was.before["id"] = e.after["id"]
		if reflect.DeepEqual(was.before, e.after) {
			drop = append(drop, line)
			continue
		}
		if _, err := tx.Exec(ctx, `update history h set kind = $2, actor_id = $3, before = was.before from history was where h.id = $1 and was.id = $4`,
			line, KindBillUpdated, was.actor, was.ids[0]); err != nil {
			return fmt.Errorf("join the history of entry %d: %w", e.entry, err)
		}
	}
	if _, err := tx.Exec(ctx, `delete from history where id = any($1)`, drop); err != nil {
		return fmt.Errorf("join the new history: %w", err)
	}
	return nil
}

// WasMember reports whether a person was in a group at a time, by the group's
// history.
func WasMember(ctx context.Context, q querier, groupID int64, p money.PersonID, at time.Time) (bool, error) {
	var in bool
	if err := q.QueryRow(ctx, `select coalesce((select kind <> 'member.removed' from history
		where group_id = $1 and at <= $3 and (kind = 'group.created' and actor_id = $2
			or kind = 'member.added' and (after->>'personId')::bigint = $2
			or kind = 'member.removed' and (before->>'personId')::bigint = $2)
		order by id desc limit 1), false)`, groupID, int64(p), at).Scan(&in); err != nil {
		return false, fmt.Errorf("check who was in group %d: %w", groupID, err)
	}
	return in, nil
}

// memberRecordOf reads a person's name for a member record.
func memberRecordOf(ctx context.Context, q querier, p money.PersonID) (memberRecord, error) {
	r := memberRecord{PersonID: int64(p)}
	if err := q.QueryRow(ctx, `select display_name from people where id = $1`, int64(p)).Scan(&r.Name); err != nil {
		return memberRecord{}, fmt.Errorf("read person %d: %w", p, err)
	}
	return r, nil
}
