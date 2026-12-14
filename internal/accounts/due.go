package accounts

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/financeday"
	"github.com/ReignBock/myfi/internal/money"
)

// Due is one amount due on a card, loan or promotion account, as one person
// sees it.
//
// DueOn is the real due date. FinanceDay is the viewer's last finance day
// strictly before it; HasFinanceDay is false, and FinanceDay zero, when the
// viewer has set no finance days. Amount and Paid are positive cents.
//
// Amount: a card's planned payment, else its owed balance on the finance day
// (without finance days, on the previous due date); a card with no balance
// on that day has no amount due, promotions or not. A loan or promotion
// account's payment, never more than its owed balance on that day when one is
// known. Paid: linked payments on or after that day, given to the oldest item
// first, each cent once; a handled item takes none. Covered means Paid is
// at least Amount. Handled means someone marked a past due date handled.
// Overdue means the due date has passed, not covered and not handled.
// Predicted is false until predictions exist.
type Due struct {
	AccountID     int64
	AccountName   string
	Kind          string
	DueOn         time.Time
	FinanceDay    time.Time
	HasFinanceDay bool
	Amount        money.Cents
	Paid          money.Cents
	Covered       bool
	Overdue       bool
	Handled       bool
	Predicted     bool
}

// dueAccount is what the amount due rules read about an account.
type dueAccount struct {
	id        int64
	name      string
	kind      string
	manual    bool
	createdAt time.Time
}

// dueDates returns the account's due dates the rules look at, oldest first.
// They start at the later of the day the account was created and 12 months
// before today. They run through the first due date on or after today, and on
// through every later one that belongs to a finance day on or before today, so
// the current finance day's items are all there.
func dueDates(dueDay int, created, today time.Time, days financeday.Days) []time.Time {
	floor := today.AddDate(0, -12, 0)
	if c := dateOf(created); c.After(floor) {
		floor = c
	}
	current, hasCurrent := financeday.Current(today, days)
	year, month := floor.Year(), floor.Month()
	var out []time.Time
	future := false
	for {
		d := financeday.OnDate(dueDay, year, month)
		if !d.Before(floor) {
			if !d.Before(today) {
				if future {
					fd, _ := financeday.For(d, days)
					if !hasCurrent || fd.After(current) {
						return out
					}
				}
				future = true
			}
			out = append(out, d)
		}
		year, month, _ = time.Date(year, month+1, 1, 0, 0, 0, 0, time.UTC).Date()
	}
}

// previousDueDate returns the due date in the month before due's month.
func previousDueDate(dueDay int, due time.Time) time.Time {
	p := time.Date(due.Year(), due.Month()-1, 1, 0, 0, 0, 0, time.UTC)
	return financeday.OnDate(dueDay, p.Year(), p.Month())
}

// paymentLink is a payment linked to an account: its date and its amount,
// positive.
type paymentLink struct {
	on     time.Time
	amount money.Cents
}

// promotionBalance is one confirmed balance of a promotion inside a card.
type promotionBalance struct {
	on      time.Time
	balance money.Cents
}

type promotionDue struct {
	purchase, end time.Time
	payment       money.Cents
	balances      []promotionBalance // oldest first
}

// owedOf returns what is owed from a balance with the bank's sign.
func owedOf(balance money.Cents) money.Cents { return max(0, -balance) }

// owedOn returns what is owed on the account on day, from the latest stored
// balance on or before day. known is false when there is no such balance;
// owed is then 0.
func owedOn(ctx context.Context, q querier, a dueAccount, day time.Time) (owed money.Cents, known bool, err error) {
	sql := `select balance_cents from account_balances where account_id = $1 and day <= $2
		order by day desc limit 1`
	if a.manual {
		sql = `select balance_cents from confirmed_balances
			where account_id = $1 and promotion_id is null and on_day <= $2
			order by on_day desc, id desc limit 1`
	}
	var b int64
	err = q.QueryRow(ctx, sql, a.id, day).Scan(&b)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("read balance of account %d: %w", a.id, err)
	}
	return owedOf(money.Cents(b)), true, nil
}

// dueItems returns the account's amounts due for a viewer with finance days
// days, oldest first. Amounts of 0 are left out. A checking or savings
// account, or one without details, has none.
func dueItems(ctx context.Context, q querier, a dueAccount, days financeday.Days, today time.Time) ([]Due, error) {
	if a.kind != KindCard && a.kind != KindLoan && a.kind != KindPromotion {
		return nil, nil
	}
	det, err := readDetails(ctx, q, a.id)
	if err != nil || det == nil {
		return nil, err
	}
	dates := dueDates(det.DueDay, a.createdAt, today, days)

	planned := map[time.Time]money.Cents{}
	handled := map[time.Time]bool{}
	var links []paymentLink
	var promos []promotionDue
	if err := collect(ctx, q, `select due_on, amount_cents from planned_payments where account_id = $1`, a.id, func(r pgx.Rows) error {
		var on time.Time
		var amount int64
		err := r.Scan(&on, &amount)
		planned[on] = money.Cents(amount)
		return err
	}); err != nil {
		return nil, fmt.Errorf("read planned payments: %w", err)
	}
	if err := collect(ctx, q, `select due_on from due_handled where account_id = $1`, a.id, func(r pgx.Rows) error {
		var on time.Time
		err := r.Scan(&on)
		handled[on] = true
		return err
	}); err != nil {
		return nil, fmt.Errorf("read handled dues: %w", err)
	}
	// Each link counts once, by its size: the snapshot keeps the source's sign.
	if err := collect(ctx, q, `select snap_posted_on, abs(snap_amount_cents) from payment_links where target_account_id = $1 order by snap_posted_on, id`, a.id, func(r pgx.Rows) error {
		var l paymentLink
		var amount int64
		err := r.Scan(&l.on, &amount)
		l.amount = money.Cents(amount)
		links = append(links, l)
		return err
	}); err != nil {
		return nil, fmt.Errorf("read payment links: %w", err)
	}
	if a.kind == KindCard {
		byID := map[int64]int{}
		if err := collect(ctx, q, `select p.id, p.purchase_on, p.end_on, p.payment_cents, b.on_day, b.balance_cents
			from promotions p left join confirmed_balances b on b.promotion_id = p.id
			where p.account_id = $1 order by p.id, b.on_day, b.id`, a.id, func(r pgx.Rows) error {
			var id, payment int64
			var purchase, end time.Time
			var on *time.Time
			var balance *int64
			if err := r.Scan(&id, &purchase, &end, &payment, &on, &balance); err != nil {
				return err
			}
			i, ok := byID[id]
			if !ok {
				i = len(promos)
				byID[id] = i
				promos = append(promos, promotionDue{purchase: purchase, end: end, payment: money.Cents(payment)})
			}
			if on != nil {
				promos[i].balances = append(promos[i].balances, promotionBalance{*on, money.Cents(*balance)})
			}
			return nil
		}); err != nil {
			return nil, fmt.Errorf("read promotions: %w", err)
		}
	}

	out := []Due{}
	for _, due := range dates {
		d := Due{AccountID: a.id, AccountName: a.name, Kind: a.kind, DueOn: due}
		d.FinanceDay, d.HasFinanceDay = financeday.For(due, days)
		// The item's day: its finance day, or without finance days the due
		// date before it. Its balance is read on that day, and payments on
		// or after it may count toward it.
		start := d.FinanceDay
		if !d.HasFinanceDay {
			start = previousDueDate(det.DueDay, due)
		}

		if a.kind == KindCard && planned[due] > 0 {
			d.Amount = planned[due]
		} else {
			owed, known, err := owedOn(ctx, q, a, start)
			if err != nil {
				return nil, err
			}
			switch {
			case a.kind == KindCard && known:
				d.Amount = cardAmount(owed, promos, start, due)
			case det.PaymentCents != nil && known:
				d.Amount = min(*det.PaymentCents, owed)
			case det.PaymentCents != nil:
				d.Amount = *det.PaymentCents
			}
		}
		if d.Amount <= 0 {
			continue
		}

		d.Handled = handled[due]
		// Payments go to the oldest item they fit, each cent once. A handled
		// item takes none.
		for i := range links {
			if d.Handled || d.Paid == d.Amount {
				break
			}
			if links[i].amount > 0 && !links[i].on.Before(start) {
				take := min(links[i].amount, d.Amount-d.Paid)
				d.Paid += take
				links[i].amount -= take
			}
		}
		d.Covered = d.Paid >= d.Amount
		d.Overdue = due.Before(today) && !d.Covered && !d.Handled
		out = append(out, d)
	}
	return out, nil
}

// cardAmount is the amount due on a card with promotions inside it: what is
// owed outside the promotions, plus each promotion's payment. A promotion
// counts when it was bought on or before the balance day (the item's finance
// day, or its previous due date without finance days) and ends on or after
// the due date. Its remaining balance is its latest confirmed one on or before
// the balance day, or its first one when it was added later. Its payment is
// never more than its remaining balance.
func cardAmount(owed money.Cents, promos []promotionDue, balanceDay, due time.Time) money.Cents {
	outside, payments := owed, money.Cents(0)
	for _, p := range promos {
		if p.purchase.After(balanceDay) || p.end.Before(due) || len(p.balances) == 0 {
			continue
		}
		b := p.balances[0]
		for _, c := range p.balances {
			if !c.on.After(balanceDay) {
				b = c
			}
		}
		left := owedOf(b.balance)
		outside -= left
		payments += min(p.payment, left)
	}
	return max(0, outside) + payments
}

// collect runs a one-argument query and calls fn for each row.
func collect(ctx context.Context, q querier, sql string, arg any, fn func(pgx.Rows) error) error {
	rows, err := q.Query(ctx, sql, arg)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := fn(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// readDueAccount reads what the amount due rules need about an account.
func (s *Service) readDueAccount(ctx context.Context, q querier, id int64) (dueAccount, error) {
	a := dueAccount{id: id}
	if err := q.QueryRow(ctx, `select coalesce(display_name, name), kind, manual, created_at from accounts where id = $1`, id).
		Scan(&a.name, &a.kind, &a.manual, &a.createdAt); err != nil {
		return dueAccount{}, fmt.Errorf("read account %d: %w", id, err)
	}
	a.createdAt = a.createdAt.In(s.loc)
	return a, nil
}

// DueFor lists an account's amounts due as the actor sees them, oldest
// first: each due date from the day the account was created, at most 12
// months back, through the next one on or after today and any later one that
// belongs to the current finance day. A handled item stays in this list.
// The actor's own finance days apply, even on someone else's account.
func (s *Service) DueFor(ctx context.Context, actor money.PersonID, accountID int64) ([]Due, error) {
	var out []Due
	err := s.readAccount(ctx, actor, accountID, RightsView, func(tx pgx.Tx, _ Rights) error {
		a, err := s.readDueAccount(ctx, tx, accountID)
		if err != nil {
			return err
		}
		days, err := financeDaysOf(ctx, tx, actor)
		if err != nil {
			return err
		}
		out, err = dueItems(ctx, tx, a, days, s.today())
		return err
	})
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []Due{}
	}
	return out, nil
}

// isDueDate reports whether on is one of the account's due dates.
func isDueDate(ctx context.Context, tx pgx.Tx, accountID int64, on time.Time) (bool, error) {
	det, err := readDetails(ctx, tx, accountID)
	if err != nil || det == nil {
		return false, err
	}
	return financeday.OnDate(det.DueDay, on.Year(), on.Month()).Equal(on), nil
}

type plannedRecord struct {
	DueOn  string       `json:"dueOn"`
	Amount *money.Cents `json:"amountCents"`
}

// SetPlannedPayment sets the amount the person plans to pay on a card for one
// due date, or removes it when amount is nil. It needs edit rights. dueOn
// must be one of the card's due dates.
func (s *Service) SetPlannedPayment(ctx context.Context, actor money.PersonID, accountID int64, dueOn time.Time, amount *money.Cents) error {
	return s.writeAccount(ctx, actor, accountID, RightsEdit, func(tx pgx.Tx, _ Rights) error {
		var kind string
		if err := tx.QueryRow(ctx, `select kind from accounts where id = $1`, accountID).Scan(&kind); err != nil {
			return fmt.Errorf("read account %d: %w", accountID, err)
		}
		if kind != KindCard {
			return &ConflictError{Reason: "Planned payments are for cards."}
		}
		on := dateOf(dueOn)
		ok, err := isDueDate(ctx, tx, accountID, on)
		if err != nil {
			return err
		}
		if !ok {
			return &ValidationError{Field: "dueOn", Message: "Choose one of the card's due dates."}
		}
		if amount != nil && (*amount < 1 || *amount > money.MaxBillCents) {
			return &ValidationError{Field: "amountCents", Message: "Enter an amount from $0.01 to $999,999,999.99."}
		}
		var cur *int64
		err = tx.QueryRow(ctx, `select amount_cents from planned_payments where account_id = $1 and due_on = $2`, accountID, on).Scan(&cur)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("read planned payment: %w", err)
		}
		before := toCents(cur)
		day := on.Format("2006-01-02")
		if amount == nil {
			if before == nil {
				return nil
			}
			if _, err := tx.Exec(ctx, `delete from planned_payments where account_id = $1 and due_on = $2`, accountID, on); err != nil {
				return fmt.Errorf("remove planned payment: %w", err)
			}
			return record(ctx, tx, accountID, &actor, ActionPlannedRemoved, plannedRecord{day, before}, nil)
		}
		if before != nil && *before == *amount {
			return nil
		}
		if _, err := tx.Exec(ctx, `insert into planned_payments (account_id, due_on, amount_cents) values ($1, $2, $3)
			on conflict (account_id, due_on) do update set amount_cents = excluded.amount_cents`, accountID, on, int64(*amount)); err != nil {
			return fmt.Errorf("store planned payment: %w", err)
		}
		var b any
		if before != nil {
			b = plannedRecord{day, before}
		}
		return record(ctx, tx, accountID, &actor, ActionPlannedSet, b, plannedRecord{day, amount})
	})
}

type handledRecord struct {
	DueOn string `json:"dueOn"`
}

// MarkHandled marks a past due date of a card, loan or promotion account as
// handled, so it is no longer overdue for anyone who sees the account. It
// needs edit rights. Marking it again changes nothing.
func (s *Service) MarkHandled(ctx context.Context, actor money.PersonID, accountID int64, dueOn time.Time) error {
	return s.writeAccount(ctx, actor, accountID, RightsEdit, func(tx pgx.Tx, _ Rights) error {
		on := dateOf(dueOn)
		ok, err := isDueDate(ctx, tx, accountID, on)
		if err != nil {
			return err
		}
		if !ok || !on.Before(s.today()) {
			return &ValidationError{Field: "dueOn", Message: "Choose a due date of this account that has passed."}
		}
		tag, err := tx.Exec(ctx, `insert into due_handled (account_id, due_on, by_person) values ($1, $2, $3)
			on conflict (account_id, due_on) do nothing`, accountID, on, int64(actor))
		if err != nil {
			return fmt.Errorf("mark handled: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return nil
		}
		return record(ctx, tx, accountID, &actor, ActionHandled, nil, handledRecord{on.Format("2006-01-02")})
	})
}

// dueAccountOf takes what the amount due rules need from a loaded account.
func dueAccountOf(a Account, loc *time.Location) dueAccount {
	return dueAccount{id: a.ID, name: a.ShownName(), kind: a.Kind, manual: a.Manual, createdAt: a.CreatedAt.In(loc)}
}
