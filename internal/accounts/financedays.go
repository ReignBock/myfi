package accounts

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/financeday"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
)

// SetFinanceDays replaces the actor's finance days. Each is 1 to 31 and
// listed once. An empty list clears them. The split loan and promotion payments
// they pay follow at once.
func (s *Service) SetFinanceDays(ctx context.Context, actor money.PersonID, days []int) error {
	d, err := financeday.Parse(days)
	if err != nil {
		return &ValidationError{Field: "days", Message: "Choose days from 1 to 31, each once."}
	}
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := requirePerson(ctx, tx, actor); err != nil {
			return err
		}
		// Lock the person, so two saves at once do not mix their days.
		if _, err := tx.Exec(ctx, `select 1 from people where id = $1 for update`, int64(actor)); err != nil {
			return fmt.Errorf("lock person: %w", err)
		}
		old, err := financeDaysOf(ctx, tx, actor)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `delete from finance_days where person_id = $1`, int64(actor)); err != nil {
			return fmt.Errorf("clear finance days: %w", err)
		}
		if _, err := tx.Exec(ctx, `insert into finance_days (person_id, day) select $1, unnest($2::int[])`, int64(actor), []int(d)); err != nil {
			return fmt.Errorf("store finance days: %w", err)
		}
		if slices.Equal(old, d) {
			return nil
		}
		return recordPerson(ctx, tx, actor, ActionFinanceDaysSet, financeDaysRecord{Days: old}, financeDaysRecord{Days: d})
	})
	if err == nil {
		s.followSplitsQuietly(ctx, ofPayer, int64(actor))
	}
	return err
}

// FinanceDays returns the actor's finance days, sorted. It is empty, not nil,
// when none are set.
func (s *Service) FinanceDays(ctx context.Context, actor money.PersonID) ([]int, error) {
	if err := requirePerson(ctx, s.db, actor); err != nil {
		return nil, err
	}
	d, err := financeDaysOf(ctx, s.db, actor)
	if err != nil {
		return nil, err
	}
	return []int(d), nil
}

// financeDaysSetOn returns the day a person last changed their finance days, in the install
// time zone, or the zero time when they never did.
func (s *Service) financeDaysSetOn(ctx context.Context, q querier, person money.PersonID) (time.Time, error) {
	var at time.Time
	err := q.QueryRow(ctx, `select at from person_history where person_id = $1 and action = $2 order by id desc limit 1`,
		int64(person), ActionFinanceDaysSet).Scan(&at)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("read when finance days changed: %w", err)
	}
	return months.DateOf(at.In(s.loc)), nil
}

func financeDaysOf(ctx context.Context, q querier, actor money.PersonID) (financeday.Days, error) {
	rows, err := q.Query(ctx, `select day from finance_days where person_id = $1 order by day`, int64(actor))
	if err != nil {
		return nil, fmt.Errorf("read finance days: %w", err)
	}
	days, err := pgx.CollectRows(rows, pgx.RowTo[int])
	if err != nil {
		return nil, fmt.Errorf("read finance days: %w", err)
	}
	if days == nil {
		days = []int{}
	}
	return financeday.Days(days), nil
}
