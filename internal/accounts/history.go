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
)

// Budget history actions. They go to a panel's history, budget_history, not to
// an account's history.
const (
	ActionBudgetAmount      = "budget.amount"
	ActionBudgetDefault     = "budget.default"
	ActionPayAdded          = "pay.added"
	ActionPayUpdated        = "pay.updated"
	ActionPayRemoved        = "pay.removed"
	ActionRecurringPaidFrom = "recurring.paidfrom"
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
// together. before and after are stored as JSON; nil stores null.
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
	if _, err := tx.Exec(ctx, `insert into account_history (account_id, actor_id, action, before, after, via_ai)
		values ($1, $2, $3, $4::jsonb, $5::jsonb, $6)`, accountID, actorID, action, b, a, origin.IsAI(ctx)); err != nil {
		return fmt.Errorf("record %s: %w", action, err)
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
		return hideHistoryDetails(ctx, tx, actor, out)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// recordBudget writes a record into the history of the panel whose members
// are members, in tx, creating the panel's budgets row when it has none. The
// AI mark comes from the context, as in record.
func recordBudget(ctx context.Context, tx pgx.Tx, members []money.PersonID, actor money.PersonID, action string, before, after any) error {
	id, err := ensureBudget(ctx, tx, members)
	if err != nil {
		return err
	}
	b, err := jsonOrNull(before)
	if err != nil {
		return err
	}
	a, err := jsonOrNull(after)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `insert into budget_history (budget_id, actor_id, action, before, after, via_ai)
		values ($1, $2, $3, $4::jsonb, $5::jsonb, $6)`, id, int64(actor), action, b, a, origin.IsAI(ctx)); err != nil {
		return fmt.Errorf("record %s: %w", action, err)
	}
	return nil
}

// billState is a bill with its running split, as history compares them.
type billState struct {
	bill  bills.Bill
	split *splits.Split
}

// billRecord is a bill as its history stores it. PaidFromAccountID and Split
// are only for people who may see that account and that group.
type billRecord struct {
	ID                int64        `json:"id"`
	Name              string       `json:"name"`
	ExpectedCents     *money.Cents `json:"expectedCents"`
	Repeat            bills.Repeat `json:"repeat"`
	FirstOn           string       `json:"firstOn"`
	Stopped           bool         `json:"stopped"`
	PaidFromAccountID *int64       `json:"paidFromAccountId,omitempty"`
	Split             *splitRecord `json:"split,omitempty"`
}

// splitRecord is a split, or the split entry of one due date, inside a bill's
// record. BillTypeID and PayerID are a split's.
type splitRecord struct {
	GroupID    int64           `json:"groupId"`
	BillTypeID int64           `json:"billTypeId,omitempty"`
	PayerID    int64           `json:"payerId,omitempty"`
	Portions   []portionRecord `json:"portions"`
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
	r := &billRecord{ID: b.ID, Name: b.Name, ExpectedCents: b.Expected, Repeat: b.Schedule.Repeat,
		FirstOn: b.Schedule.First.Format("2006-01-02"), Stopped: b.Schedule.StoppedOn != nil, PaidFromAccountID: payingAccount(b, st.split)}
	if sp := st.split; sp != nil {
		r.Split = &splitRecord{GroupID: sp.GroupID, BillTypeID: sp.BillTypeID, PayerID: int64(sp.Payer), Portions: portionRecords(sp.Portions)}
	}
	return r
}

// recordBill records a change to a bill in its history, and in that of the
// group that splits it. before is nil for a new bill. A change that leaves the
// record as it was is not recorded.
func (s *Service) recordBill(ctx context.Context, tx pgx.Tx, actor money.PersonID, action string, before, after *billState) error {
	if err := recordBillHistory(ctx, tx, after.bill.ID, actor, action, before.record(), after.record()); err != nil {
		return err
	}
	if after.split == nil {
		return nil
	}
	var old *bills.Bill
	if before != nil {
		old = &before.bill
	}
	return s.splits.RecordBill(ctx, tx, actor, action, *after.split, old, &after.bill)
}

// dueRecord is a due date as its bill's history stores it.
type dueRecord struct {
	splits.DueRecord
	Split *splitRecord `json:"split,omitempty"`
	// linked says a transaction pays it.
	linked bool
}

// dueState reads what the history and the rules of UpdateDue need to know
// about the due date d.
func (s *Service) dueState(ctx context.Context, tx pgx.Tx, b bills.Bill, d bills.Due) (dueRecord, error) {
	r := dueRecord{DueRecord: splits.DueRecordOf(b, d)}
	if err := tx.QueryRow(ctx, `select exists (select 1 from bill_links where bill_due_id = $1)`, d.ID).Scan(&r.linked); err != nil {
		return dueRecord{}, fmt.Errorf("check links of due date %d: %w", d.ID, err)
	}
	entries, err := s.splits.EntriesOf(ctx, tx, b.ID)
	if err != nil {
		return dueRecord{}, err
	}
	if e, ok := entries[d.ID]; ok {
		r.Split = &splitRecord{GroupID: e.GroupID, Portions: portionRecords(e.Portions)}
	}
	return r, nil
}

// recordDue records the change of a due date of b from before to d in the
// bill's history, and in that of the group whose running split sp covers it.
func (s *Service) recordDue(ctx context.Context, tx pgx.Tx, actor money.PersonID, b bills.Bill, sp *splits.Split, before dueRecord, d bills.Due) error {
	after, err := s.dueState(ctx, tx, b, d)
	if err != nil {
		return err
	}
	if err := recordBillHistory(ctx, tx, b.ID, actor, splits.KindSharedDue, before, after); err != nil {
		return err
	}
	if sp == nil || d.ScheduledOn.Before(sp.FromOn) || before.DueRecord == after.DueRecord {
		return nil
	}
	return s.splits.RecordDue(ctx, tx, actor, *sp, before.DueRecord, after.DueRecord)
}

// recordBillHistory writes a record into a bill's history in tx, unless before
// and after are the same.
func recordBillHistory(ctx context.Context, tx pgx.Tx, billID int64, actor money.PersonID, action string, before, after any) error {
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
		values ($1, $2, $3, $4::jsonb, $5::jsonb, $6)`, billID, int64(actor), action, b, a, origin.IsAI(ctx)); err != nil {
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

// BillHistory returns a bill's changes, newest first. A member of the group
// that splits it, who does not own it, reads those made while the group did.
// Someone who sees the bill without names gets ErrForbidden, and a person who
// does not see it ErrNotFound. before and limit page as in ProfileHistory.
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
			return ErrForbidden
		}
		rows, err := tx.Query(ctx, `select h.id, h.at, h.actor_id, coalesce(p.display_name, ''), h.action, h.via_ai, h.before, h.after
			from bill_history h left join people p on p.id = h.actor_id
			where h.bill_id = $2 and ($3 = 0 or h.id < $3) and ($5 or `+inGroupHistory+`)
			order by h.id desc limit $4`, int64(actor), id, before, limit, sp == nil || actor == b.Owner)
		if err != nil {
			return fmt.Errorf("list bill history: %w", err)
		}
		if out, err = scanHistory(rows, out); err != nil {
			return err
		}
		return hideHistoryDetails(ctx, tx, actor, out)
	})
	if err != nil {
		return nil, fromBills(err)
	}
	return out, nil
}

// recordGroup writes a change record into a split group's history in tx. The
// accounts service uses it for the one group change it makes: a recurring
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
