package accounts

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
)

// The due dates of an account follow from its terms. A change of the details starts a new
// term, so every due date before it keeps its date and amount:
//
//   - A due day starts in this month when its date is today or later and this month has had
//     no due date yet. Else it starts next month.
//   - The amount, the rate and how a card is paid start with the first due date that is
//     today or later.
//   - The changes of one day are one change: the next one takes the last one back first.
//   - A payoff is one event. One that is past and paid, part-paid or marked stays as it was
//     (past_payoffs). Any other follows the new terms.
//
// The first terms of an account have no start. After its kind changed there is no due date
// before the new ones.

// term is what the due dates of an account have from a month on. A promotion inside a card
// has terms with the payoff alone.
type term struct {
	from        *months.Month // nil for a first term
	dueDay      int           // 0 for the months before the kind changed
	rate        money.RateBP
	payment     *money.Cents
	cardPayment string
	payoffOn    *time.Time
	payoffOther bool       // a kept payoff stands for this one
	payoffOrder *time.Time // see payoffDue.order
	entered     *time.Time
}

// same reports whether two terms say the same of a due date.
func (t term) same(o term) bool {
	return t.dueDay == o.dueDay && t.rate == o.rate && equalCents(t.payment, o.payment) && t.cardPayment == o.cardPayment && equalDate(t.payoffOn, o.payoffOn)
}

// schedule has the terms of an account, or of a promotion inside a card, oldest first.
type schedule []term

// at returns the term of a month. ok is false when the month is before the first one.
func (s schedule) at(m months.Month) (t term, ok bool) {
	for _, o := range s {
		if o.from == nil || !m.Before(*o.from) {
			t, ok = o, true
		}
	}
	return t, ok
}

// on returns the due date of a month. ok is false when it has none.
func (s schedule) on(m months.Month) (time.Time, bool) {
	t, _ := s.at(m)
	if t.dueDay == 0 {
		return time.Time{}, false
	}
	return months.DueDate(m, t.dueDay), true
}

// is reports whether day is a due date.
func (s schedule) is(day time.Time) bool {
	on, ok := s.on(months.Of(day))
	return ok && on.Equal(day)
}

// in returns the due dates after the day after, up to and including through, oldest first.
func (s schedule) in(after, through time.Time) []time.Time {
	var out []time.Time
	for m := months.Of(after); !m.FirstDay().After(through); m = m.Next() {
		if d, ok := s.on(m); ok && d.After(after) && !d.After(through) {
			out = append(out, d)
		}
	}
	return out
}

// day returns the due date of a month. One without any has that of the first due day.
func (s schedule) day(m months.Month) time.Time {
	if d, ok := s.on(m); ok {
		return d
	}
	i := slices.IndexFunc(s, func(t term) bool { return t.dueDay != 0 })
	return months.DueDate(m, s[i].dueDay)
}

// before returns the latest due date before day.
func (s schedule) before(day time.Time) time.Time {
	if d := s.day(months.Of(day)); d.Before(day) {
		return d
	}
	return s.day(months.Of(months.Of(day).FirstDay().AddDate(0, 0, -1)))
}

// next returns the first due date after day.
func (s schedule) next(day time.Time) time.Time {
	if d := s.day(months.Of(day)); d.After(day) {
		return d
	}
	return s.day(months.Of(day).Next())
}

// keptPayoff is a row of past_payoffs.
type keptPayoff struct {
	promotion int64 // 0 for a promotion account
	on        time.Time
	amount    money.Cents
	order     *time.Time
	kept      time.Time // the day it was kept
}

// term returns what d says of a due date.
func (d *Details) term() term {
	t := term{dueDay: d.DueDay, rate: d.RateBP, payment: d.PaymentCents, cardPayment: d.CardPayment}
	if d.PromoEndOn != nil {
		t.payoffOn = payoffDate(*d.PromoEndOn, d.PayoffDays)
	}
	return t
}

// dates returns the terms of the account that has the details d.
func (d *Details) dates() schedule {
	if len(d.terms) == 0 {
		return schedule{d.term()}
	}
	return d.terms
}

// at returns the details that the due date on is due under.
func (d *Details) at(on time.Time) *Details {
	out := *d
	if t, ok := d.dates().at(months.Of(on)); ok && t.dueDay != 0 {
		out.RateBP, out.PaymentCents, out.CardPayment = t.rate, t.payment, t.cardPayment
	}
	return &out
}

// readTerms returns the terms of an account, and of the promotions inside it by their ID:
// those of the account itself are under 0.
func readTerms(ctx context.Context, q querier, accountID int64) (map[int64]schedule, error) {
	out := map[int64]schedule{}
	if err := collect(ctx, q, `select coalesce(promotion_id, 0), from_month, coalesce(due_day, 0), coalesce(rate_bp, 0), payment_cents, coalesce(card_payment, ''),
			payoff_on, not payoff_listed, payoff_order, entered_on
		from due_terms where account_id = $1 and replaced_on is null order by from_month nulls first`, accountID, func(r pgx.Rows) error {
		var id int64
		var from *time.Time
		var rate int32
		var payment *int64
		var t term
		err := r.Scan(&id, &from, &t.dueDay, &rate, &payment, &t.cardPayment, &t.payoffOn, &t.payoffOther, &t.payoffOrder, &t.entered)
		if from != nil {
			m := months.Of(*from)
			t.from = &m
		}
		t.rate, t.payment = money.RateBP(rate), toCents(payment)
		out[id] = append(out[id], t)
		return err
	}); err != nil {
		return nil, fmt.Errorf("read the terms of account %d: %w", accountID, err)
	}
	return out, nil
}

// readKeptPayoffs returns the payoffs of an account that keep their date and amount.
func readKeptPayoffs(ctx context.Context, q querier, accountID int64) ([]keptPayoff, error) {
	var out []keptPayoff
	if err := collect(ctx, q, `select coalesce(promotion_id, 0), due_on, amount_cents, payoff_order, kept_on from past_payoffs where account_id = $1 order by due_on, id`, accountID, func(r pgx.Rows) error {
		var k keptPayoff
		var amount int64
		err := r.Scan(&k.promotion, &k.on, &amount, &k.order, &k.kept)
		k.amount = money.Cents(amount)
		out = append(out, k)
		return err
	}); err != nil {
		return nil, fmt.Errorf("read the past payoffs of account %d: %w", accountID, err)
	}
	return out, nil
}

// termChange starts new terms for a locked account, or for a promotion inside it when
// promotion is not 0. shown are the amounts due from before the change.
type termChange struct {
	account   dueAccount
	promotion int64
	to        term
	shown     []Due
}

// startTerm makes the change c.
func (s *Service) startTerm(ctx context.Context, tx pgx.Tx, c termChange) error {
	today, id := s.today(), c.account.id
	exec := func(sql string, args ...any) error {
		if _, err := tx.Exec(ctx, sql, append([]any{id, c.promotion}, args...)...); err != nil {
			return fmt.Errorf("change the terms of account %d: %w", id, err)
		}
		return nil
	}
	const own = ` where account_id = $1 and coalesce(promotion_id, 0) = $2`
	read := func() (schedule, schedule, error) {
		all, err := readTerms(ctx, tx, id)
		return all[c.promotion], all[0], err
	}
	now, _, err := read()
	if err != nil {
		return err
	}
	if n := len(now); n > 0 && now[n-1].same(c.to) {
		return nil
	}
	// The first entry is corrected on its day while nothing stands on its due dates.
	if err := exec(`update due_terms set entered_on = null`+own+` and from_month is null and entered_on is not null
		and (entered_on < $3 or exists (select 1 from due_handled h where h.account_id = $1)
			or exists (select 1 from bills b where b.account_id = $1 and (exists (select 1 from bill_splits s where s.bill_id = b.id)
				or exists (select 1 from bill_dues d where d.bill_id = b.id))))`, today); err != nil {
		return err
	}
	for _, sql := range []string{
		`delete from due_terms` + own + ` and entered_on = $3`,
		`update due_terms set replaced_on = null` + own + ` and replaced_on = $3`,
		`delete from due_terms` + own + ` and replaced_on < $3`,
	} {
		if err := exec(sql, today); err != nil {
			return err
		}
	}
	now, dates, err := read()
	if err != nil {
		return err
	}
	n := len(now)
	if n > 0 && now[n-1].same(c.to) {
		return exec(`delete from past_payoffs`+own+` and kept_on = $3`, today)
	}
	var was term
	if n > 0 {
		was = now[n-1]
	}
	if err := s.keepPayoffs(ctx, tx, c, was); err != nil {
		return err
	}
	to := c.to
	if to.payoffOn != nil {
		if equalDate(to.payoffOn, was.payoffOn) {
			to.payoffOther, to.payoffOrder = was.payoffOther, was.payoffOrder
		} else {
			kept, err := readKeptPayoffs(ctx, tx, id)
			if err != nil {
				return err
			}
			var other, wasKept bool
			for _, k := range kept {
				if k.promotion == c.promotion {
					other = true
					wasKept = wasKept || was.payoffOn != nil && k.on.Equal(*was.payoffOn)
				}
			}
			if to.payoffOn.Before(today) {
				to.payoffOther = other && (was.payoffOn == nil || was.payoffOther || wasKept)
				to.payoffOrder = &today
			}
		}
	}
	put := func(from *months.Month, t term) error {
		var first *time.Time
		if from != nil {
			day := from.FirstDay()
			first = &day
		}
		if err := exec(`update due_terms set replaced_on = $3`+own+` and replaced_on is null and ($4::date is null or from_month >= $4)`, today, first); err != nil {
			return err
		}
		var dueDay *int
		var rate *int32
		if c.promotion == 0 {
			bp := int32(t.rate)
			dueDay, rate = &t.dueDay, &bp
		}
		return exec(`insert into due_terms (account_id, promotion_id, from_month, due_day, rate_bp, payment_cents, card_payment, payoff_on, payoff_listed, payoff_order, entered_on)
			values ($1, nullif($2::bigint, 0), $4, $5, $6, $7, nullif($8, ''), $9, $10, $11, $3)`,
			today, first, dueDay, rate, t.payment, t.cardPayment, t.payoffOn, !t.payoffOther, t.payoffOrder)
	}
	if n == 0 && (c.promotion == 0 || len(dates) == 0) { // a card without details has no due date yet
		return put(nil, to)
	}
	month, added := months.Of(today), months.DateOf(c.account.createdAt)
	old, had := dates.on(month)
	had = had && !old.Before(added)
	comes := had && !old.Before(today) // this month's due date is still to come
	if c.promotion != 0 {
		if had && !comes {
			month = month.Next()
		}
		return put(&month, to)
	}
	if !months.DueDate(month, to.dueDay).Before(today) && (comes || !had) {
		return put(&month, to)
	}
	if comes {
		t, cur := to, term{}
		cur, _ = dates.at(month)
		t.dueDay = cur.dueDay
		if err := put(&month, t); err != nil {
			return err
		}
	}
	month = month.Next()
	return put(&month, to)
}

// forgetChanges removes what the changes of the days before today left for a correction on
// their day.
func (s *Service) forgetChanges(ctx context.Context) error {
	for _, sql := range []string{`delete from changed_details where changed_on < $1`, `delete from due_terms where replaced_on < $1`} {
		if _, err := s.db.Exec(ctx, sql, s.today()); err != nil {
			return fmt.Errorf("forget the changes of earlier days: %w", err)
		}
	}
	return nil
}

// checkPayoff refuses a payoff of a promotion account on the day of a past payment: that one
// stays, and a bill has one due date a day.
func (s *Service) checkPayoff(ctx context.Context, tx pgx.Tx, a dueAccount) error {
	all, err := readTerms(ctx, tx, a.id)
	if err != nil {
		return err
	}
	dates := all[0]
	on := dates[len(dates)-1].payoffOn
	if on == nil || on.Before(months.DateOf(a.createdAt)) || !dates.is(*on) {
		return nil
	}
	if t, _ := dates.at(months.Of(*on)); t.payoffOn != nil && !on.Before(*t.payoffOn) {
		return nil
	}
	return &ValidationError{Field: "promoEndOn", Message: fmt.Sprintf("A payment was due on the payoff date, %s. Change the end date or the payoff days.", on.Format(time.DateOnly))}
}

// keepPayoffs stores the payoffs of c.shown that are past and paid, part-paid or marked. was
// are the terms before the change. A payoff that only an earlier change of today made is not
// kept: the changes of one day are one.
func (s *Service) keepPayoffs(ctx context.Context, tx pgx.Tx, c termChange, was term) error {
	for _, d := range c.shown {
		if !d.Payoff || !d.DueOn.Before(s.today()) || d.Paid == 0 && !d.Handled || idOf(d.PromotionID) != c.promotion || was.payoffOn == nil || !d.DueOn.Equal(*was.payoffOn) {
			continue
		}
		if _, err := tx.Exec(ctx, `insert into past_payoffs (account_id, promotion_id, due_on, amount_cents, payoff_order, kept_on) values ($1, $2, $3, $4, $5, $6)
			on conflict do nothing`, c.account.id, d.PromotionID, d.DueOn, int64(d.Amount), was.payoffOrder, s.today()); err != nil {
			return fmt.Errorf("keep a past payoff of account %d: %w", c.account.id, err)
		}
	}
	return nil
}

// followTerms brings what a person set on the due dates to come of a locked account to the
// dates that its terms give their months now: the planned payments, and the marks of the
// months that a bill which moved here still has.
func (s *Service) followTerms(ctx context.Context, tx pgx.Tx, accountID int64) error {
	all, err := readTerms(ctx, tx, accountID)
	if err != nil {
		return err
	}
	dates := all[0]
	for _, t := range []struct{ table, sql string }{
		{"planned_payments", `account_id = $1`},
		{"due_handled", `account_id = $1 and moved and not payoff`},
	} {
		var days []time.Time
		if err := collect(ctx, tx, `select due_on from `+t.table+` where `+t.sql+` order by due_on`, accountID, func(r pgx.Rows) error {
			var on time.Time
			err := r.Scan(&on)
			days = append(days, on)
			return err
		}); err != nil {
			return fmt.Errorf("read the due dates of %s: %w", t.table, err)
		}
		for _, was := range days {
			on, ok := dates.on(months.Of(was))
			if !ok || was.Before(s.today()) || on.Before(s.today()) || on.Equal(was) || slices.ContainsFunc(days, on.Equal) {
				continue
			}
			if _, err := tx.Exec(ctx, `update `+t.table+` set due_on = $3 where due_on = $2 and `+t.sql, accountID, was, on); err != nil {
				return fmt.Errorf("move a due date of %s: %w", t.table, err)
			}
		}
	}
	return nil
}

// idOf returns an optional ID, 0 for none.
func idOf(id *int64) int64 {
	if id == nil {
		return 0
	}
	return *id
}
