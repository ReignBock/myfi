package accounts

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/splits"
)

// linkedPayment is a payment of a card, loan or promotion as it is linked and as its
// transaction and the two accounts are now.
type linkedPayment struct {
	tx, acct, target int64
	due              int64
	automatic        bool
	on               time.Time // the day of its transaction now
	linked, now      paidAmounts
}

// linkedPayments selects payments l that differ from their transactions t, in their
// amounts, currencies or date, unless a settled month holds them. What a payment counts for is its own amount in one
// currency. Between two it is the money in of its transfer when a bank reported that.
// Once that bank says that nothing arrived, in one currency or two, it counts for
// nothing. What a person said, typed as that money in or when they linked the payment,
// holds for the amount they said it of.
const linkedPayments = `select l.transaction_id, t.account_id, l.target_account_id, coalesce(l.bill_due_id, 0), l.automatic, t.posted_on,
		l.snap_amount_cents, coalesce(l.snap_currency, ''), l.counted_cents, l.counted_currency,
		t.amount_cents, a.currency, n.counted, b.currency
	from payment_links l join transactions t on t.id = l.transaction_id
	join accounts a on a.id = t.account_id and a.removed_at is null
	join accounts b on b.id = l.target_account_id and b.removed_at is null
	cross join lateral (select case
		when a.currency = b.currency and exists (select 1 from transfer_pairs x join transactions i on i.id = x.in_transaction_id
			where x.out_transaction_id = t.id and i.account_id = b.id and i.source = 'synced' and i.amount_cents <= 0) then 0
		when a.currency = b.currency then greatest(-t.amount_cents, 0)
		else coalesce((select greatest(i.amount_cents, 0) from transfer_pairs x join transactions i on i.id = x.in_transaction_id
				where x.out_transaction_id = t.id and i.account_id = b.id
				  and (i.source = 'synced' or i.amount_cents > 0 and t.amount_cents = l.snap_amount_cents)),
			(select l.counted_cents where t.amount_cents = l.snap_amount_cents and l.snap_currency <> l.counted_currency
				and (l.snap_currency, l.counted_currency) = (a.currency, b.currency)), 0) end as counted) n
	where ((t.amount_cents, n.counted, b.currency) <> (l.snap_amount_cents, l.counted_cents, l.counted_currency)
		or a.currency is distinct from l.snap_currency or n.counted = 0 or t.posted_on <> l.snap_posted_on)
	  and not exists (select 1 from split_entries e join settled_months m on m.group_id = e.group_id and m.month = e.month
		where e.bill_due_id = l.bill_due_id and e.deleted_at is null)`

func scanLinkedPayment(r pgx.CollectableRow) (linkedPayment, error) {
	var p linkedPayment
	err := r.Scan(&p.tx, &p.acct, &p.target, &p.due, &p.automatic, &p.on, &p.linked.amount, &p.linked.currency, &p.linked.arrived, &p.linked.arrivedIn,
		&p.now.amount, &p.now.currency, &p.now.arrived, &p.now.arrivedIn)
	return p, err
}

// followed is whose payments follow what a bank corrected: those from and to the accounts
// of a connection, those that pay the entries of a group, or all of them.
type followed struct {
	connection, group int64
	all               bool
}

// args are the arguments of ofFollowed.
func (of followed) args() []any { return []any{of.connection, of.group, of.all} }

// ofFollowed is the SQL test, with a followed as $1 to $3, for the payment l from
// account a to account b.
const ofFollowed = `($3 or a.connection_id = $1 or b.connection_id = $1 or ` + paysGroup + `)`

// paysGroup is the SQL test that the payment l pays an entry of the group $2.
const paysGroup = `exists (select 1 from split_entries e where e.bill_due_id = l.bill_due_id and e.group_id = $2 and e.deleted_at is null)`

// followQuietly runs one of the functions that follow a bank's corrections and logs a
// failure. The next sync of that bank tries again, and so does the daily run
// (FollowCorrections). what names it in the log.
func (s *Service) followQuietly(ctx context.Context, what string, of followed, follow func(context.Context, followed) error) {
	if err := follow(ctx, of); err != nil && ctx.Err() == nil {
		s.log.LogAttrs(ctx, slog.LevelError, what+" failed",
			slog.Int64("connection_id", of.connection), slog.Int64("group_id", of.group), slog.Any("error", err))
	}
}

// MonthReopened brings the payments of a group's entries in line with what the banks
// corrected while a month was settled, for splits.AccountBills. A disconnected bank has
// no next sync that would.
func (s *Service) MonthReopened(ctx context.Context, groupID int64) {
	s.follow(ctx, followed{group: groupID})
}

// FollowCorrections brings every payment, transfer and transaction split alone in line
// with what the banks say now, but for those of settled months. It looks for each one
// that differs, so it finishes what a sync or a reopened month left undone, whether or
// not that was logged, also for a bank that is disconnected since. The scheduler runs it
// once a day.
func (s *Service) FollowCorrections(ctx context.Context) {
	s.follow(ctx, followed{all: true})
}

func (s *Service) follow(ctx context.Context, of followed) {
	s.followQuietly(ctx, "correcting transfers", of, s.followPairs)
	s.followQuietly(ctx, "correcting payments of accounts", of, s.followPayments)
	s.followQuietly(ctx, "correcting payments", of, s.followAmounts)
}

// followPayments brings the payments from and to a connection's accounts, or those of a
// group's entries, in line with what the bank says now, and the shared due dates they pay
// with them. It looks for every payment that differs, so it also finishes what an earlier
// run did not. A failure for one does not stop the others.
func (s *Service) followPayments(ctx context.Context, of followed) error {
	rows, err := s.db.Query(ctx, linkedPayments+` and `+ofFollowed+` order by l.id`, of.args()...)
	if err != nil {
		return fmt.Errorf("list corrected payments: %w", err)
	}
	ps, err := pgx.CollectRows(rows, scanLinkedPayment)
	if err != nil {
		return fmt.Errorf("list corrected payments: %w", err)
	}
	var errs []error
	for _, p := range ps {
		err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error { return s.followPayment(ctx, tx, p) })
		// A link or an account that changed just now is done by that change.
		if err != nil && !errors.Is(err, ErrNotFound) && !errors.Is(err, splits.ErrSplitChanged) {
			errs = append(errs, fmt.Errorf("transaction %d: %w", p.tx, err))
		}
	}
	return errors.Join(errs...)
}

// followPayment corrects one payment. It records new amounts on both accounts, but not a
// new date. One that is no
// longer money out pays nothing, and one whose arrival nobody knows any more counts for
// nothing: myFi unlinks both.
func (s *Service) followPayment(ctx context.Context, tx pgx.Tx, found linkedPayment) error {
	if err := lockAccountBills(ctx, tx, found.target); err != nil {
		return err
	}
	for _, id := range []int64{min(found.acct, found.target), max(found.acct, found.target)} {
		if err := lockAccount(ctx, tx, id); err != nil {
			return err
		}
	}
	rows, err := tx.Query(ctx, linkedPayments+` and l.transaction_id = $1 and l.target_account_id = $2`, found.tx, found.target)
	if err != nil {
		return fmt.Errorf("read a corrected payment: %w", err)
	}
	p, err := pgx.CollectOneRow(rows, scanLinkedPayment)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read a corrected payment: %w", err)
	}
	if p.now != p.linked {
		for _, id := range []int64{p.acct, p.target} {
			if err := record(ctx, tx, id, nil, ActionPaymentChanged, p.linked.link(p.tx, p.target, p.automatic), p.now.link(p.tx, p.target, p.automatic)); err != nil {
				return err
			}
		}
	}
	if p.now.amount >= 0 || p.now.arrived == 0 {
		return s.unlinkPaymentAndTransfer(ctx, tx, nil, p.tx, p.acct, p.target)
	}
	if _, err := tx.Exec(ctx, `update payment_links set snap_amount_cents = $2, snap_currency = $3, counted_cents = $4, counted_currency = $5,
			snap_posted_on = $6
		where transaction_id = $1`, p.tx, int64(p.now.amount), p.now.currency, int64(p.now.arrived), p.now.arrivedIn, p.on); err != nil {
		return fmt.Errorf("correct a payment: %w", err)
	}
	return s.afterCorrection(ctx, tx, p)
}

// afterCorrection brings the due dates a group shares in line after the payment p of a
// locked account got another amount or date. The running split gives its payments out again. A
// due date kept from a split that ended waits for no more money, so its amount is what
// was paid of it, unless it was Paid another way.
func (s *Service) afterCorrection(ctx context.Context, tx pgx.Tx, p linkedPayment) error {
	b, sp, ok, err := accountBill(ctx, tx, p.target)
	if err != nil || !ok {
		return err
	}
	dues, err := readSplitDues(ctx, tx, b.ID)
	if err != nil {
		return err
	}
	for _, d := range dues {
		if d.ID != p.due || d.gone || d.Closed || d.entry == 0 || sp != nil && d.of(sp.GroupID, sp.FromOn) {
			continue
		}
		amount := min(d.paid, d.own())
		d.Expected, d.Actual = &amount, &amount
		if _, err := bills.SaveDue(ctx, tx, d.Due, b.Owner, s.now()); err != nil {
			return err
		}
		return s.splits.SyncEntry(ctx, tx, nil, d.ID, nil)
	}
	if sp == nil {
		return nil
	}
	return s.givePayments(ctx, tx, nil, b, sp, change{})
}
