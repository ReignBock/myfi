package accounts

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/origin"
)

// AIAccess is a person's two AI switches. Access lets their AI client read.
// Changes lets it also make changes. Turning Access off keeps Changes, so
// turning Access on again restores the earlier choice.
type AIAccess struct {
	Access, Changes bool
}

// aiAccessRecord is what an aiaccess.set record shows.
type aiAccessRecord struct {
	Access  bool `json:"access"`
	Changes bool `json:"changes"`
}

// financeDaysRecord is what a financedays.set record shows.
type financeDaysRecord struct {
	Days []int `json:"days"`
}

// AIAccess returns the actor's AI switches. Both are off until the person
// turns them on.
func (s *Service) AIAccess(ctx context.Context, actor money.PersonID) (AIAccess, error) {
	if err := requirePerson(ctx, s.db, actor); err != nil {
		return AIAccess{}, err
	}
	return aiAccessOf(ctx, s.db, actor)
}

func aiAccessOf(ctx context.Context, q querier, actor money.PersonID) (AIAccess, error) {
	var a AIAccess
	if err := q.QueryRow(ctx, `select ai_access, ai_changes from people where id = $1`, int64(actor)).Scan(&a.Access, &a.Changes); err != nil {
		return AIAccess{}, fmt.Errorf("read AI access: %w", err)
	}
	return a, nil
}

// SetAIAccess sets the actor's AI switches and records the change in the
// person's history. Setting the values they already have changes and records
// nothing.
func (s *Service) SetAIAccess(ctx context.Context, actor money.PersonID, in AIAccess) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := requirePerson(ctx, tx, actor); err != nil {
			return err
		}
		// Lock the person, so two saves at once record what each replaced.
		if _, err := tx.Exec(ctx, `select 1 from people where id = $1 for update`, int64(actor)); err != nil {
			return fmt.Errorf("lock person: %w", err)
		}
		cur, err := aiAccessOf(ctx, tx, actor)
		if err != nil || cur == in {
			return err
		}
		if _, err := tx.Exec(ctx, `update people set ai_access = $2, ai_changes = $3 where id = $1`,
			int64(actor), in.Access, in.Changes); err != nil {
			return fmt.Errorf("set AI access: %w", err)
		}
		return recordPerson(ctx, tx, actor, ActionAIAccessSet, aiAccessRecord(cur), aiAccessRecord(in))
	})
}

// recordPerson writes a record into the person's own history in tx, so the
// change and its record commit together. The person is also the actor: these
// are changes people make to themselves.
func recordPerson(ctx context.Context, tx pgx.Tx, person money.PersonID, action string, before, after any) error {
	b, err := jsonOrNull(before)
	if err != nil {
		return err
	}
	a, err := jsonOrNull(after)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `insert into person_history (person_id, actor_id, via_ai, action, before, after)
		values ($1, $1, $2, $3, $4::jsonb, $5::jsonb)`, int64(person), origin.IsAI(ctx), action, b, a); err != nil {
		return fmt.Errorf("record %s: %w", action, err)
	}
	return nil
}

// MaxProfileHistoryLimit is the most entries ProfileHistory returns in one
// call.
const MaxProfileHistoryLimit = 100

// ProfileHistory returns the actor's own history, newest first: finance days,
// AI switches, and the changes to their Mine panel's budget (plan decision
// B13). It never returns another person's rows. before is the ID of the last
// entry already seen: 0 starts at the newest, any other value returns only
// smaller IDs. Budget records take their IDs from the same sequence, so one
// ID pages through both. limit must be 1 to MaxProfileHistoryLimit, else it
// is a ValidationError. Without includeAIAccess the result leaves out
// aiaccess.set rows (filtered in SQL, so paging stays right): only an app
// session may read the AI switch state.
func (s *Service) ProfileHistory(ctx context.Context, actor money.PersonID, before int64, limit int, includeAIAccess bool) ([]HistoryEntry, error) {
	if before < 0 {
		return nil, &ValidationError{Field: "before", Message: "The before value cannot be negative."}
	}
	if limit < 1 || limit > MaxProfileHistoryLimit {
		return nil, &ValidationError{Field: "limit", Message: "The limit must be from 1 to 100."}
	}
	if err := requirePerson(ctx, s.db, actor); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(ctx, `select h.id, h.at, h.actor_id, coalesce(p.display_name, ''), h.action, h.via_ai, h.before, h.after
		from (
			select id, at, actor_id, action, via_ai, before, after from person_history
			where person_id = $1 and ($4 or action <> 'aiaccess.set')
			union all
			select h.id, h.at, h.actor_id, h.action, h.via_ai, h.before, h.after
			from budget_history h join budgets b on b.id = h.budget_id
			where b.members = array[$1::bigint]
		) h left join people p on p.id = h.actor_id
		where ($2 = 0 or h.id < $2)
		order by h.id desc limit $3`, int64(actor), before, limit, includeAIAccess)
	if err != nil {
		return nil, fmt.Errorf("list profile history: %w", err)
	}
	out, err := scanHistory(rows, []HistoryEntry{})
	if err != nil {
		return nil, err
	}
	if err := hideHistoryDetails(ctx, s.db, actor, out); err != nil {
		return nil, err
	}
	return out, nil
}
