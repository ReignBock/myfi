package accounts

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/origin"
	"github.com/ReignBock/myfi/internal/splits"
)

// History actions.
const (
	ActionCreated            = "account.created"
	ActionRenamed            = "account.renamed"
	ActionKind               = "account.kind"
	ActionHidden             = "account.hidden"
	ActionLoginLink          = "account.loginlink"
	ActionShareSet           = "share.set"
	ActionShareRemoved       = "share.removed"
	ActionAutoConfirmSet     = "autoconfirm.set"
	ActionCommentAdded       = "comment.added"
	ActionSuggestionRejected = "suggestion.rejected"
	ActionFinanceDaysSet     = "financedays.set"
	ActionAIAccessSet        = "aiaccess.set"
	ActionPayoffAccount      = "promotion.payoffaccount"
	ActionDepositSet         = "deposit.set"
	ActionDepositRemoved     = "deposit.removed"
)

// Budget history actions. They go to a panel's history, budget_history, not to
// an account's history.
const (
	ActionBudgetAmount  = "budget.amount"
	ActionBudgetDefault = "budget.default"
	ActionPayAdded      = "pay.added"
	ActionPayUpdated    = "pay.updated"
	ActionPayRemoved    = "pay.removed"
	// ActionBillPaidFrom is a new paying account of a split bill. Its name is
	// recurring.paidfrom, as in older rows.
	ActionBillPaidFrom = "recurring.paidfrom"
)

// HistoryEntry is one recorded change. ActorID is nil for a change no person
// made, such as a sync. Before and After are stored JSON, nil when absent.
type HistoryEntry struct {
	ID            int64
	At            time.Time
	ActorID       *money.PersonID
	ActorName     string
	Action        string
	ViaAI         bool
	Before, After json.RawMessage
}

// record writes a history row in tx, so the change and its record commit
// together. before and after are stored as JSON; nil stores null. A record with an
// amount that names no currency gets the one the account has now, so a record whose
// amount is not the account's own names it: a bill's, or pay's.
func record(ctx context.Context, tx pgx.Tx, accountID int64, actor *money.PersonID, action string, before, after any) error {
	var actorID *int64
	if actor != nil {
		a := int64(*actor)
		actorID = &a
	}
	b, err := jsonOrNull(before)
	if err != nil {
		return err
	}
	a, err := jsonOrNull(after)
	if err != nil {
		return err
	}
	if err := inCurrencyOf(ctx, tx, accountID, b, a); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `insert into account_history (account_id, actor_id, action, before, after, via_ai)
		values ($1, $2, $3, $4::jsonb, $5::jsonb, $6)`, accountID, actorID, action, b, a, origin.IsAI(ctx)); err != nil {
		return fmt.Errorf("record %s: %w", action, err)
	}
	return nil
}

// inCurrencyOf gives the records that hold an amount and name no currency that of an
// account. Each is JSON, or nil.
func inCurrencyOf(ctx context.Context, q querier, accountID int64, records ...*string) error {
	var currency string
	for _, r := range records {
		if r == nil || !splits.HasAmount(json.RawMessage(*r)) {
			continue
		}
		if currency == "" {
			if err := q.QueryRow(ctx, `select currency from accounts where id = $1`, accountID).Scan(&currency); err != nil {
				return fmt.Errorf("read the currency of account %d: %w", accountID, err)
			}
		}
		raw, err := splits.WithCurrency(json.RawMessage(*r), currency)
		if err != nil {
			return err
		}
		*r = string(raw)
	}
	return nil
}

// inDollarsOnly gives the records of a group's or a panel's history that name no
// currency for their amounts US dollars: neither ever has another.
func inDollarsOnly(records ...*json.RawMessage) error {
	for _, r := range records {
		raw, err := splits.WithCurrency(*r, usd)
		if err != nil {
			return err
		}
		*r = raw
	}
	return nil
}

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

// History returns the account's change history, oldest first. Anyone who can
// see the account can read it. A link record names its group and bill only
// to members of that group, and another account or its transaction only to
// someone who can see that account.
func (s *Service) History(ctx context.Context, actor money.PersonID, accountID int64) ([]HistoryEntry, error) {
	var out []HistoryEntry
	err := s.readAccount(ctx, actor, accountID, RightsView, func(tx pgx.Tx, _ Rights) error {
		rows, err := tx.Query(ctx, `select h.id, h.at, h.actor_id, coalesce(p.display_name, ''), h.action, h.via_ai, h.before, h.after
			from account_history h left join people p on p.id = h.actor_id
			where h.account_id = $1 order by h.id`, accountID)
		if err != nil {
			return fmt.Errorf("list history: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var e HistoryEntry
			var actorID *int64
			if err := rows.Scan(&e.ID, &e.At, &actorID, &e.ActorName, &e.Action, &e.ViaAI, &e.Before, &e.After); err != nil {
				return fmt.Errorf("scan history: %w", err)
			}
			if actorID != nil {
				id := money.PersonID(*actorID)
				e.ActorID = &id
			}
			out = append(out, e)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		rows.Close()
		return s.hideHistoryDetails(ctx, tx, actor, out)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// recordBudget writes a record into the history of the panel whose members
// are members, in tx, creating the panel's budgets row when it has none. The
// AI mark comes from the context, as in record. A panel counts in US dollars.
func recordBudget(ctx context.Context, tx pgx.Tx, members []money.PersonID, actor money.PersonID, action string, before, after any) error {
	id, err := ensureBudget(ctx, tx, members)
	if err != nil {
		return err
	}
	var rows [2]json.RawMessage
	for i, v := range []any{before, after} {
		if r, err := jsonOrNull(v); err != nil {
			return err
		} else if r != nil {
			rows[i] = json.RawMessage(*r)
		}
	}
	if err := inDollarsOnly(&rows[0], &rows[1]); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `insert into budget_history (budget_id, actor_id, action, before, after, via_ai)
		values ($1, $2, $3, $4::jsonb, $5::jsonb, $6)`, id, int64(actor), action, rows[0], rows[1], origin.IsAI(ctx)); err != nil {
		return fmt.Errorf("record %s: %w", action, err)
	}
	return nil
}

// billState is a bill with its running split, as history compares them. first is
// the first date the split covers, and group and billType the names of what splits
// it, all empty without a split. currency is that of the bill's amount.
type billState struct {
	bill            bills.Bill
	split           *splits.Split
	first           time.Time
	group, billType string
	currency        string
}

// billState returns the state of a bill in tx.
func (s *Service) billState(ctx context.Context, tx pgx.Tx, b bills.Bill, sp *splits.Split) (*billState, error) {
	st := &billState{bill: b, split: sp}
	var err error
	if st.currency, err = currencyOf(ctx, tx, b, sp); err != nil {
		return nil, err
	}
	if sp != nil {
		if err := tx.QueryRow(ctx, `select g.name, t.name from split_groups g join bill_types t on t.group_id = g.id
			where g.id = $1 and t.id = $2`, sp.GroupID, sp.BillTypeID).Scan(&st.group, &st.billType); err != nil {
			return nil, fmt.Errorf("read the names of group %d: %w", sp.GroupID, err)
		}
	}
	if b.AccountID != nil {
		if st.bill, err = s.withFirst(ctx, tx, b); err == nil && sp != nil {
			st.first = sp.FromOn
		}
		return st, err
	}
	if sp == nil {
		return st, nil
	}
	st.first, err = s.firstCovered(ctx, tx, b, *sp)
	return st, err
}

// billRecord is a bill as its history stores it. PaidFromAccountID is the bill's
// own pick: the panel of an account has the history of a split's. It and Split
// are only for people who may see that account and that group.
type billRecord struct {
	ID                int64        `json:"id"`
	Name              string       `json:"name"`
	ExpectedCents     *money.Cents `json:"expectedCents"`
	Currency          string       `json:"currency"`
	Repeat            bills.Repeat `json:"repeat"`
	FirstOn           string       `json:"firstOn"`
	Stopped           bool         `json:"stopped"`
	PaidFromAccountID *int64       `json:"paidFromAccountId,omitempty"`
	Split             *splitRecord `json:"split,omitempty"`
}

// splitRecord is a split, or the split entry of one due date, inside a bill's
// record. A record has one when a group split the bill then. The names are those of
// that day. FirstOn, the first date the split covers, is a split's alone.
type splitRecord struct {
	GroupID      int64           `json:"groupId"`
	GroupName    string          `json:"groupName,omitempty"`
	FirstOn      string          `json:"firstOn,omitempty"`
	BillTypeID   int64           `json:"billTypeId,omitempty"`
	BillTypeName string          `json:"billTypeName,omitempty"`
	PayerID      int64           `json:"payerId,omitempty"`
	Portions     []portionRecord `json:"portions,omitempty"`
}

type portionRecord struct {
	PersonID int64 `json:"personId"`
	BP       int   `json:"bp"`
}

func portionRecords(p []money.Portion) []portionRecord {
	out := make([]portionRecord, 0, len(p))
	for _, x := range p {
		out = append(out, portionRecord{PersonID: int64(x.Person), BP: int(x.BP)})
	}
	return out
}

func (st *billState) record() *billRecord {
	if st == nil {
		return nil
	}
	b := st.bill
	r := &billRecord{ID: b.ID, Name: b.Name, ExpectedCents: b.Expected, Currency: st.currency, Repeat: b.Schedule.Repeat,
		FirstOn: b.Schedule.First.Format(time.DateOnly), Stopped: b.Schedule.StoppedOn != nil, PaidFromAccountID: b.PaidFrom}
	if sp := st.split; sp != nil {
		r.Split = &splitRecord{GroupID: sp.GroupID, GroupName: st.group, FirstOn: st.first.Format(time.DateOnly), BillTypeID: sp.BillTypeID,
			BillTypeName: st.billType, PayerID: int64(sp.Payer), Portions: portionRecords(sp.Portions)}
	}
	return r
}

// recordBill records a change to a bill in its history, and in that of the
// group that splits it, which reads the first date its split covers as the
// bill's. For a group that starts or ends sharing it, it is a bill added or
// removed. before is nil for a new bill. A change that leaves the record as it
// was is not recorded. actor is nil when no person made the change.
func (s *Service) recordBill(ctx context.Context, tx pgx.Tx, actor *money.PersonID, action string, before, after *billState) error {
	if err := recordBillHistory(ctx, tx, after.bill.ID, actor, action, before.record(), after.record()); err != nil {
		return err
	}
	was, is := before.shared(), after.shared()
	if was != nil && (is == nil || is.Split.GroupID != was.Split.GroupID) {
		if err := s.splits.RecordBill(ctx, tx, actor, splits.KindSharedRemoved, was.Split.GroupID, was, nil); err != nil {
			return err
		}
		was = nil
	}
	if is == nil {
		return nil
	}
	if was == nil {
		action = splits.KindSharedAdded
	}
	return s.splits.RecordBill(ctx, tx, actor, action, is.Split.GroupID, was, is)
}

// shared returns the bill as the group that splits it reads it, or nil when none
// does.
func (st *billState) shared() *splits.SharedBill {
	if st == nil || st.split == nil {
		return nil
	}
	b := st.bill
	b.Schedule.First = st.first
	return &splits.SharedBill{Bill: b, Split: *st.split}
}

// dueRecord is a due date as its bill's history stores it.
type dueRecord struct {
	splits.DueRecord
	Currency string       `json:"currency"` // of its amounts
	Split    *splitRecord `json:"split,omitempty"`
	// linked says a transaction pays it, and shared that a group splits it. group
	// is that of its entry, or the one whose running split covers it, or 0.
	linked, shared bool
	group          int64
}

// dueState reads what the history and the rules of UpdateDue need to know
// about the due date d of b, whose running split is sp.
func (s *Service) dueState(ctx context.Context, tx pgx.Tx, b bills.Bill, sp *splits.Split, d bills.Due) (dueRecord, error) {
	r := dueRecord{DueRecord: splits.DueRecordOf(b, d)}
	if err := tx.QueryRow(ctx, `select exists (select 1 from bill_links where bill_due_id = $1)`, d.ID).Scan(&r.linked); err != nil {
		return dueRecord{}, fmt.Errorf("check links of due date %d: %w", d.ID, err)
	}
	entries, err := s.splits.EntriesOf(ctx, tx, b.ID)
	if err != nil {
		return dueRecord{}, err
	}
	if e, ok := entries[d.ID]; ok {
		r.shared, r.group = true, e.GroupID
		r.Split = &splitRecord{GroupID: e.GroupID, BillTypeID: e.BillTypeID, BillTypeName: e.BillTypeName, PayerID: int64(e.Payer), Portions: portionRecords(e.Portions)}
	} else if sp != nil {
		if r.shared = sp.Covers(d); r.shared {
			r.group = sp.GroupID
		}
		r.Split = &splitRecord{GroupID: sp.GroupID}
	}
	if r.Split != nil {
		if err := tx.QueryRow(ctx, `select name from split_groups where id = $1`, r.Split.GroupID).Scan(&r.Split.GroupName); err != nil {
			return dueRecord{}, fmt.Errorf("read the name of group %d: %w", r.Split.GroupID, err)
		}
	}
	ofBill, err := currencyOf(ctx, tx, b, sp)
	r.Currency = dueCurrency(d, r.shared, ofBill)
	return r, err
}

// recordDue records the change of a due date of b from before to d in the
// bill's history, and in that of the group whose entry it has, or else of the
// group whose running split sp covers it.
func (s *Service) recordDue(ctx context.Context, tx pgx.Tx, actor money.PersonID, b bills.Bill, sp *splits.Split, before dueRecord, d bills.Due) error {
	after, err := s.dueState(ctx, tx, b, sp, d)
	if err != nil {
		return err
	}
	if err := recordBillHistory(ctx, tx, b.ID, &actor, splits.KindSharedDue, before, after); err != nil {
		return err
	}
	if after.group == 0 || before.DueRecord == after.DueRecord {
		return nil
	}
	return s.splits.RecordDue(ctx, tx, actor, splits.KindSharedDue, after.group, &before.DueRecord, &after.DueRecord)
}

// recordBillHistory writes a record into a bill's history in tx, unless before
// and after are the same.
func recordBillHistory(ctx context.Context, tx pgx.Tx, billID int64, actor *money.PersonID, action string, before, after any) error {
	b, err := jsonOrNull(before)
	if err != nil {
		return err
	}
	a, err := jsonOrNull(after)
	if err != nil {
		return err
	}
	if equalPtr(b, a) {
		return nil
	}
	if _, err := tx.Exec(ctx, `insert into bill_history (bill_id, actor_id, action, before, after, via_ai)
		values ($1, $2, $3, $4::jsonb, $5::jsonb, $6)`, billID, (*int64)(actor), action, b, a, origin.IsAI(ctx)); err != nil {
		return fmt.Errorf("record %s: %w", action, err)
	}
	return nil
}

// inGroupHistory is the SQL test that a change to a bill, row h of
// bill_history, is also in the history of a group the person $1 is in: the
// group split the bill then, and one database transaction wrote both.
const inGroupHistory = `exists (select 1 from history g
	join bill_splits sp on sp.group_id = g.group_id and sp.bill_id = h.bill_id
	join group_members m on m.group_id = g.group_id and m.person_id = $1
	where g.at = h.at)`

// seenAccount returns the SQL test that the person whom the SQL expression person names sees
// the account a.
func seenAccount(person string) string {
	return `(a.removed_at is null and ` + openTo(person) + `)`
}

// openTo returns the SQL test that the person whom the SQL expression person names sees the
// account a, or saw it until it was removed.
func openTo(person string) string {
	return `(a.owner_id = ` + person + ` or (not a.hidden and exists (
		select 1 from account_shares s where s.account_id = a.id and s.person_id = ` + person + `)))`
}

// tellsOutsiders is the SQL test that row h of bill_history says nothing of a
// split to the person $1: no group split the bill then but one they are in.
const tellsOutsiders = `not exists (select 1 from (values (h.before), (h.after)) v (r)
	where v.r->'split' is not null and not exists (select 1 from group_members m
		where m.person_id = $1 and m.group_id = (v.r->'split'->>'groupId')::bigint))`

// tellsMembers is the SQL test that row h of bill_history says something of the
// bill while a group the person $1 is in split it.
const tellsMembers = `exists (select 1 from (values (h.before), (h.after)) v (r) join group_members m
	on m.person_id = $1 and m.group_id = (v.r->'split'->>'groupId')::bigint)`

// hiddenPick is the SQL test that row h of bill_history is only a new paying
// account, and the person $1 sees neither the old one nor the new one.
var hiddenPick = `((h.before - 'paidFromAccountId') = (h.after - 'paidFromAccountId') and not exists (
	select 1 from accounts a where a.id in ((h.before->>'paidFromAccountId')::bigint, (h.after->>'paidFromAccountId')::bigint) and ` + seenAccount("$1") + `)) is true`

// BillHistory returns a bill's changes, newest first. The owner reads every
// one. A member of the group that splits it reads those made while the group
// did, and of the start or end of a split only the side they shared. Anyone
// else reads those made while no group did but one of theirs. Nobody reads that
// an account they cannot see was picked. An owner who has left a group reads of its
// split only the names it had while they were in it: see leftSplits. Someone who
// sees the bill without names gets ErrBillForbidden, and a person who does not see
// it ErrNotFound. before and limit page as in ProfileHistory.
func (s *Service) BillHistory(ctx context.Context, actor money.PersonID, id, before int64, limit int) ([]HistoryEntry, error) {
	if err := checkHistoryPage(before, limit); err != nil {
		return nil, err
	}
	out := []HistoryEntry{}
	err := s.snapshot(ctx, func(tx pgx.Tx) error {
		b, sp, r, err := s.readBill(ctx, tx, actor, id)
		if err != nil {
			return err
		}
		if !r.See {
			return ErrNotFound
		}
		if r.Anonymous {
			return ErrBillForbidden
		}
		// Someone outside the group can see the bill of an account's payment.
		part := seesPart(actor, b, sp) && r.EditSplit
		rows, err := tx.Query(ctx, `select h.id, h.at, h.actor_id, coalesce(p.display_name, ''), h.action, h.via_ai, h.before, h.after
			from bill_history h left join people p on p.id = h.actor_id
			where h.bill_id = $2 and ($3 = 0 or h.id < $3) and not `+hiddenPick+`
			  and case when $5 then true when $6 then `+inGroupHistory+` and `+tellsMembers+` else `+tellsOutsiders+` end
			order by h.id desc limit $4`, int64(actor), id, before, limit, actor == b.Owner, part)
		if err != nil {
			return fmt.Errorf("list bill history: %w", err)
		}
		if out, err = scanHistory(rows, out); err != nil {
			return err
		}
		left := map[*json.RawMessage]json.RawMessage{}
		if actor == b.Owner {
			if left, err = leftSplits(ctx, tx, actor, out); err != nil {
				return err
			}
		}
		if err := s.hideHistoryDetails(ctx, tx, actor, out); err != nil {
			return err
		}
		if part {
			return showCovered(out)
		}
		return setSplits(left)
	})
	if err != nil {
		return nil, fromBills(err)
	}
	return out, nil
}

// leftSplits returns what the actor may read of the splits, in the records of a
// bill of theirs, with a group they are not in now, by record: groupName and
// billTypeName when they were in it at the time and the record has them, else an
// empty object.
func leftSplits(ctx context.Context, q querier, actor money.PersonID, entries []HistoryEntry) (map[*json.RawMessage]json.RawMessage, error) {
	type names struct {
		GroupID      int64  `json:"groupId,omitempty"`
		GroupName    string `json:"groupName,omitempty"`
		BillTypeName string `json:"billTypeName,omitempty"`
	}
	out := map[*json.RawMessage]json.RawMessage{}
	for i := range entries {
		for _, raw := range []*json.RawMessage{&entries[i].Before, &entries[i].After} {
			var r struct {
				Split *names `json:"split"`
			}
			if len(*raw) > 0 {
				if err := json.Unmarshal(*raw, &r); err != nil {
					return nil, fmt.Errorf("read history split: %w", err)
				}
			}
			if r.Split == nil {
				continue
			}
			if in, err := inGroup(ctx, q, actor, r.Split.GroupID); err != nil {
				return nil, err
			} else if in {
				continue
			}
			was, err := splits.WasMember(ctx, q, r.Split.GroupID, actor, entries[i].At)
			if err != nil {
				return nil, err
			}
			r.Split.GroupID = 0
			if !was {
				r.Split = &names{}
			}
			b, err := json.Marshal(r.Split)
			if err != nil {
				return nil, fmt.Errorf("write history split: %w", err)
			}
			out[raw] = b
		}
	}
	return out, nil
}

// setSplits puts each split into its record.
func setSplits(of map[*json.RawMessage]json.RawMessage) error {
	for raw, split := range of {
		var m map[string]json.RawMessage
		if err := json.Unmarshal(*raw, &m); err != nil {
			return fmt.Errorf("read history value: %w", err)
		}
		m["split"] = split
		b, err := json.Marshal(m)
		if err != nil {
			return fmt.Errorf("write history value: %w", err)
		}
		*raw = b
	}
	return nil
}

// HistoryPeople names the people that history entries, as their history gave them,
// refer to: who made each change and everyone in its records.
func (s *Service) HistoryPeople(ctx context.Context, entries []HistoryEntry) (map[money.PersonID]string, error) {
	page := FeedPage{People: map[money.PersonID]string{}}
	for _, e := range entries {
		page.Entries = append(page.Entries, FeedEntry{HistoryEntry: e})
	}
	if err := namePeople(ctx, s.db, page); err != nil {
		return nil, err
	}
	return page.People, nil
}

// showCovered puts the first date the split covers in place of the bill's own in
// the records of a bill, for a member of the group. It clears a record from when
// no group of theirs split the bill: hideHistoryDetails has left it no split.
func showCovered(entries []HistoryEntry) error {
	for i := range entries {
		for _, raw := range []*json.RawMessage{&entries[i].Before, &entries[i].After} {
			var m map[string]json.RawMessage
			if len(*raw) > 0 {
				if err := json.Unmarshal(*raw, &m); err != nil {
					return fmt.Errorf("read history value: %w", err)
				}
			}
			var sp struct {
				FirstOn json.RawMessage `json:"firstOn"`
			}
			if m["split"] == nil {
				*raw = nil
				continue
			}
			if m["firstOn"] == nil {
				continue
			}
			if err := json.Unmarshal(m["split"], &sp); err != nil {
				return fmt.Errorf("read history split: %w", err)
			}
			m["firstOn"] = sp.FirstOn
			b, err := json.Marshal(m)
			if err != nil {
				return fmt.Errorf("write history value: %w", err)
			}
			*raw = b
		}
	}
	return nil
}

// recordGroup writes a change record into a split group's history in tx. The
// accounts service uses it for the one group change it makes: a
// bill's auto-confirm switch. The mark comes from the context, as in record.
func recordGroup(ctx context.Context, tx pgx.Tx, groupID int64, actor money.PersonID, kind string, before, after any) error {
	b, err := jsonOrNull(before)
	if err != nil {
		return err
	}
	a, err := jsonOrNull(after)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `insert into history (group_id, actor_id, kind, before, after, via_ai)
		values ($1, $2, $3, $4::jsonb, $5::jsonb, $6)`, groupID, int64(actor), kind, b, a, origin.IsAI(ctx)); err != nil {
		return fmt.Errorf("record %s: %w", kind, err)
	}
	return nil
}
