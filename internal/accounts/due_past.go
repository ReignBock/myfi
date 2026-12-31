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

// What a change of details leaves of the past. The amounts due of an account follow from its
// details, so before these change its past amounts due are stored (past_dues): what each came
// to, and the payments that paid it. A stored one is kept:
//
//   - It has its amount and its own payments first. What these do not cover is due, and the
//     other payments can cover it, oldest first.
//   - It holds while one of its payments is linked, for everyone who sees the account. When
//     none is, the details of now apply. One that was marked Paid another way holds while it is
//     marked, and like any marked one it takes no payment.
//   - One of 0 is a month that nobody owed. It is not due under other details either.

// pastDue is a row of past_dues that holds, or one of 0.
type pastDue struct {
	handledKey
	amount money.Cents
	marked bool
	parts  []countedPayment // its payments that are linked, each with the part that it paid
}

// isPayoffOf reports whether p is the payoff of a promotion inside a card, or of a promotion
// account when it is nil.
func (p pastDue) isPayoffOf(promotion *int64) bool {
	return p.payoff && p.handledKey == keyOf(p.on, DueItem{Payoff: true, PromotionID: promotion})
}

// readPastDues returns the stored past amounts due of an account, oldest first, without those
// that no longer hold. links are its payments, and shared the due dates a group shares: one
// that pays another month of these does not count for its old one. handled has the marked dates.
func readPastDues(ctx context.Context, q querier, accountID int64, links []paymentLink, shared sharedDues, handled map[handledKey]bool) ([]pastDue, error) {
	month := map[int64]months.Month{} // of each shared due date
	for _, r := range shared.rows {
		month[r.ID] = months.Of(r.was.ScheduledOn)
	}
	marked := func(p pastDue) bool {
		for k := range handled {
			if k.payoff == p.payoff && k.promotion == p.promotion && (k.on.Equal(p.on) || !k.payoff && months.Of(k.on) == months.Of(p.on)) {
				return true
			}
		}
		return false
	}
	var out []pastDue
	var ids []int64
	if err := collect(ctx, q, `select d.id, d.due_on, d.payoff, coalesce(d.promotion_id, 0), d.amount_cents, d.marked,
			coalesce(p.transaction_id, 0), coalesce(p.payment_link_id, 0), coalesce(p.amount_cents, 0)
		from past_dues d left join past_due_payments p on p.past_due_id = d.id
		where d.account_id = $1 order by d.due_on, d.payoff, d.promotion_id, d.id, p.transaction_id, p.payment_link_id`, accountID, func(r pgx.Rows) error {
		var id, tx, link, part int64
		var p pastDue
		if err := r.Scan(&id, &p.on, &p.payoff, &p.promotion, &p.amount, &p.marked, &tx, &link, &part); err != nil {
			return err
		}
		if len(ids) == 0 || ids[len(ids)-1] != id {
			ids, out = append(ids, id), append(out, p)
		}
		d := &out[len(out)-1]
		for _, l := range links {
			own := l.dueID == 0 || !d.payoff && month[l.dueID] == months.Of(d.on)
			if own && (link != 0 && !l.onWay && l.id == link || tx != 0 && (l.tx == tx || l.typed == tx)) {
				d.parts = append(d.parts, countedPayment{l, money.Cents(part)})
			}
		}
		return nil
	}); err != nil {
		return nil, fmt.Errorf("read the past amounts due of account %d: %w", accountID, err)
	}
	return slices.DeleteFunc(out, func(p pastDue) bool { return p.amount > 0 && len(p.parts) == 0 && (!p.marked || !marked(p)) }), nil
}

// keptRegular returns the stored regular payment of the month of day, nil for none.
func keptRegular(past []pastDue, day time.Time) *pastDue {
	for i, p := range past {
		if !p.payoff && months.Of(p.on) == months.Of(day) {
			return &past[i]
		}
	}
	return nil
}

// keptPayoff returns the stored payoff that the payoff of a promotion due on day stands
// for, nil for none: the newest one, once day is past. One to come is a new payoff.
func keptPayoff(past []pastDue, promotion *int64, day, today time.Time) *pastDue {
	if !day.Before(today) {
		return nil
	}
	for i, p := range slices.Backward(past) {
		if p.isPayoffOf(promotion) {
			return &past[i]
		}
	}
	return nil
}

// takeOwn counts the payments of a kept amount due toward it, and takes them from links.
func (d *Due) takeOwn(links []paymentLink) {
	if d.kept == nil || d.Handled {
		return
	}
	for _, own := range d.kept.parts {
		for i := range links {
			if l := &links[i]; l.id == own.id && l.onWay == own.onWay {
				if take := min(l.amount, own.amount, d.Amount-d.Paid); take > 0 {
					d.count(*l, take)
					l.amount -= take
				}
			}
		}
	}
}

// countsFrom returns the first day whose payments count toward d, for a viewer with the
// finance days days. The own payments of a kept one count whatever their day.
func (d Due) countsFrom(days financeday.Days, det *Details) time.Time {
	if d.OnFinanceDay {
		return d.DueOn
	}
	return startOf(d.DueOn, days, det)
}

// keepPast stores the past amounts due of a locked account that are paid or marked and that
// nobody shares, before its details change. moved returns the date that the change gives an
// amount due: one paid ahead is stored too when that is past. It returns all its amounts due
// as its owner sees them, for keepRest.
func (s *Service) keepPast(ctx context.Context, tx pgx.Tx, accountID int64, moved func(Due) time.Time) ([]Due, error) {
	items, err := s.ownersDue(ctx, tx, accountID)
	if err != nil {
		return nil, err
	}
	today := s.today()
	for _, d := range items {
		if d.shared || d.OnFinanceDay || !d.Covered && !d.Handled || !d.DueOn.Before(today) && !moved(d).Before(today) {
			continue
		}
		if d.Handled && d.kept != nil { // its payments count for it again after an undo
			if _, err := tx.Exec(ctx, `update past_dues set marked = true where account_id = $1 and payoff = $2 and coalesce(promotion_id, 0) = $3 and due_on = $4`,
				accountID, d.kept.payoff, d.kept.promotion, d.kept.on); err != nil {
				return nil, fmt.Errorf("keep a marked amount due: %w", err)
			}
			continue
		}
		if err := storePast(ctx, tx, accountID, d, true); err != nil {
			return nil, err
		}
	}
	return items, nil
}

// storePast stores a past amount due with what counts toward it. Another row of its month, or
// of its payoff, goes: its payments are linked no more. Without replace that one stays.
func storePast(ctx context.Context, tx pgx.Tx, accountID int64, d Due, replace bool) error {
	if replace {
		if _, err := tx.Exec(ctx, `delete from past_dues where account_id = $1 and payoff = $2 and promotion_id is not distinct from $3
			and (due_on = $4 or not payoff and date_trunc('month', due_on::timestamp) = date_trunc('month', $4::date::timestamp))`,
			accountID, d.Payoff, d.PromotionID, d.DueOn); err != nil {
			return fmt.Errorf("replace a past amount due: %w", err)
		}
	}
	var id int64
	if err := tx.QueryRow(ctx, `with made as (insert into past_dues (account_id, due_on, payoff, promotion_id, amount_cents, marked) values ($1, $2, $3, $4, $5, $6)
			on conflict do nothing returning id) select coalesce((select id from made), 0)`,
		accountID, d.DueOn, d.Payoff, d.PromotionID, int64(d.Amount), d.Handled).Scan(&id); err != nil {
		return fmt.Errorf("keep a past amount due: %w", err)
	}
	if id == 0 {
		return nil
	}
	for _, c := range d.counted {
		var transaction, link *int64
		if transaction = &c.tx; c.tx == 0 {
			transaction, link = nil, &c.id
		}
		if _, err := tx.Exec(ctx, `insert into past_due_payments (past_due_id, transaction_id, payment_link_id, amount_cents) values ($1, $2, $3, $4)`,
			id, transaction, link, int64(c.amount)); err != nil {
			return fmt.Errorf("keep a payment of a past amount due: %w", err)
		}
	}
	return nil
}

// keepRest stores, after the details of a locked account changed, what keepPast could not
// know yet. before are the amounts due from before the change. An unpaid one that the change
// takes away is stored, so it is owed again when the change is taken back. A past month that
// only the change makes due is stored as one that nobody owed. A payoff that was paid and is
// overdue on another date is marked Paid another way.
func (s *Service) keepRest(ctx context.Context, tx pgx.Tx, actor money.PersonID, accountID int64, before []Due) error {
	now, err := s.ownersDue(ctx, tx, accountID)
	if err != nil {
		return err
	}
	today := s.today()
	regular := func(l []Due, d Due) bool {
		return slices.ContainsFunc(l, func(o Due) bool { return !o.Payoff && !o.OnFinanceDay && months.Of(o.DueOn) == months.Of(d.DueOn) })
	}
	for _, d := range before {
		if d.Payoff || d.OnFinanceDay || d.shared || !d.DueOn.Before(today) || regular(now, d) {
			continue
		}
		d.counted = nil
		if err := storePast(ctx, tx, accountID, d, false); err != nil {
			return err
		}
	}
	for _, d := range now {
		switch {
		case d.shared || d.OnFinanceDay || !d.DueOn.Before(today):
		case !d.Payoff && !regular(before, d):
			d.Amount, d.Handled, d.counted = 0, false, nil
			if err := storePast(ctx, tx, accountID, d, false); err != nil {
				return err
			}
		case d.Payoff && d.Overdue && slices.ContainsFunc(before, func(o Due) bool {
			return o.Payoff && sameID(o.PromotionID, d.PromotionID) && (o.Covered || o.Handled)
		}):
			if err := handleDue(ctx, tx, actor, accountID, d.DueOn, DueItem{Payoff: true, PromotionID: d.PromotionID}); err != nil {
				return err
			}
		}
	}
	return nil
}
