package accounts

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/financeday"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
)

// paidDue is an amount due that was paid when the details of its account changed
// (paid_dues): what it came to then, and the first day whose payments counted toward it.
// It holds for everyone who sees the account, while its payments are linked.
type paidDue struct {
	handledKey
	amount money.Cents
	from   time.Time
}

// readPaidDues returns the paid amounts due of an account that still hold, oldest first.
// links are its payments, and shared the due dates a group shares.
func readPaidDues(ctx context.Context, q querier, accountID int64, links []paymentLink, shared sharedDues) ([]paidDue, error) {
	var out []paidDue
	month := map[int64]months.Month{} // of each shared due date
	for _, r := range shared.rows {
		month[r.ID] = months.Of(r.was.ScheduledOn)
	}
	left := slices.Clone(links)
	if err := collect(ctx, q, `select due_on, payoff, coalesce(promotion_id, 0), amount_cents, counts_from from paid_dues
		where account_id = $1 order by due_on, payoff, promotion_id`, accountID, func(r pgx.Rows) error {
		var p paidDue
		if err := r.Scan(&p.on, &p.payoff, &p.promotion, &p.amount, &p.from); err != nil {
			return err
		}
		if p.takeFrom(left, month) {
			out = append(out, p)
		}
		return nil
	}); err != nil {
		return nil, fmt.Errorf("read the paid amounts due of account %d: %w", accountID, err)
	}
	return out, nil
}

// takeFrom takes the amount from the payments left and reports true, or leaves them as
// they are when they do not hold all of it. One that pays a due date a group shares counts
// only for that one: month has the months of these.
func (p paidDue) takeFrom(left []paymentLink, month map[int64]months.Month) bool {
	counts := func(l paymentLink) bool {
		own := l.dueID == 0 || !p.payoff && month[l.dueID] == months.Of(p.on)
		return own && l.amount > 0 && !l.on.Before(p.from)
	}
	var sum money.Cents
	for _, l := range left {
		if counts(l) {
			sum += l.amount
		}
	}
	if sum < p.amount {
		return false
	}
	need := p.amount
	for i := range left {
		if counts(left[i]) {
			take := min(left[i].amount, need)
			left[i].amount -= take
			need -= take
		}
	}
	return true
}

// paidRegular returns the paid regular payment of the month of day, nil for none.
func paidRegular(paid []paidDue, day time.Time) *paidDue {
	for i, p := range paid {
		if !p.payoff && months.Of(p.on) == months.Of(day) {
			return &paid[i]
		}
	}
	return nil
}

// paidPayoff returns the paid payoff that the payoff of a promotion due on day stands
// for, nil for none: the newest one, once day is past. One to come is a new payoff.
func paidPayoff(paid []paidDue, promotion *int64, day, today time.Time) *paidDue {
	if !day.Before(today) {
		return nil
	}
	of := keyOf(day, DueItem{Payoff: true, PromotionID: promotion}).promotion
	for i, p := range slices.Backward(paid) {
		if p.payoff && p.promotion == of {
			return &paid[i]
		}
	}
	return nil
}

// countsFrom returns the first day whose payments count toward d, for a viewer with the
// finance days days.
func (d Due) countsFrom(days financeday.Days, det *Details) time.Time {
	switch {
	case d.paid != nil:
		return d.paid.from
	case d.OnFinanceDay:
		return d.DueOn
	}
	return startOf(d.DueOn, days, det)
}

// keepPaid stores the past amounts due of a locked account that are paid and that nobody
// shares, before its details change. It returns all its amounts due as its owner sees
// them.
func (s *Service) keepPaid(ctx context.Context, tx pgx.Tx, accountID int64) ([]Due, error) {
	items, days, err := s.ownersDue(ctx, tx, accountID)
	if err != nil {
		return nil, err
	}
	det, err := readDetails(ctx, tx, accountID)
	if err != nil {
		return nil, err
	}
	for _, d := range items {
		if d.shared || d.paid != nil || d.Handled || d.OnFinanceDay || !d.Covered || !d.DueOn.Before(s.today()) {
			continue
		}
		// One of its month from before no longer holds: its payment was unlinked.
		if !d.Payoff {
			if _, err := tx.Exec(ctx, `delete from paid_dues where account_id = $1 and not payoff and date_trunc('month', due_on) = date_trunc('month', $2::date)`,
				accountID, d.DueOn); err != nil {
				return nil, fmt.Errorf("replace a paid amount due: %w", err)
			}
		}
		if _, err := tx.Exec(ctx, `insert into paid_dues (account_id, due_on, payoff, promotion_id, amount_cents, counts_from) values ($1, $2, $3, $4, $5, $6)
			on conflict (account_id, due_on, payoff, coalesce(promotion_id, 0)) do update set amount_cents = excluded.amount_cents, counts_from = excluded.counts_from`,
			accountID, d.DueOn, d.Payoff, d.PromotionID, int64(d.Amount), d.countsFrom(days, det)); err != nil {
			return nil, fmt.Errorf("keep a paid amount due: %w", err)
		}
	}
	return items, nil
}
