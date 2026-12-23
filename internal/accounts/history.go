package accounts

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/origin"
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

// Budget history actions (plan decision B13). They go to a panel's history,
// budget_history, not to an account's history.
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
