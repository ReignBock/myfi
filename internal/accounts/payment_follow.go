package accounts

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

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
	linked, now      paidAmounts
}

// linkedPayments selects payments l that differ from their transactions t, unless a
// settled month holds them. What a payment counts for is its own amount in one
// currency. Between two it is the money in of its transfer when a bank reported that, and
// nobody knows it once that bank says that nothing arrived. What a person said, typed as that money in or when they linked the payment, holds
// for the amount they said it of.
const linkedPayments = `select l.transaction_id, t.account_id, l.target_account_id, coalesce(l.bill_due_id, 0), l.automatic,
		l.snap_amount_cents, coalesce(l.snap_currency, ''), l.counted_cents, l.counted_currency,
		t.amount_cents, a.currency, n.counted, p.currency
	from payment_links l join transactions t on t.id = l.transaction_id
	join accounts a on a.id = t.account_id and a.removed_at is null
	join accounts p on p.id = l.target_account_id and p.removed_at is null
	cross join lateral (select case when a.currency = p.currency then greatest(-t.amount_cents, 0)
		else coalesce((select greatest(i.amount_cents, 0) from transfer_pairs x join transactions i on i.id = x.in_transaction_id
				where x.out_transaction_id = t.id and i.account_id = p.id
				  and (i.source = 'synced' or i.amount_cents > 0 and t.amount_cents = l.snap_amount_cents)),
			(select l.counted_cents where t.amount_cents = l.snap_amount_cents and l.snap_currency <> l.counted_currency
				and (l.snap_currency, l.counted_currency) = (a.currency, p.currency)), 0) end as counted) n
	where ((t.amount_cents, n.counted, p.currency) <> (l.snap_amount_cents, l.counted_cents, l.counted_currency)
		or a.currency is distinct from l.snap_currency or n.counted = 0)
	  and not exists (select 1 from split_entries e join settled_months m on m.group_id = e.group_id and m.month = e.month
		where e.bill_due_id = l.bill_due_id and e.deleted_at is null)`

func scanLinkedPayment(r pgx.CollectableRow) (linkedPayment, error) {
	var p linkedPayment
	err := r.Scan(&p.tx, &p.acct, &p.target, &p.due, &p.automatic, &p.linked.amount, &p.linked.currency, &p.linked.arrived, &p.linked.arrivedIn,
		&p.now.amount, &p.now.currency, &p.now.arrived, &p.now.arrivedIn)
	return p, err
}

// followPayments brings the payments from and to a connection's accounts in line with
// what the bank says now, and the shared due dates they pay with them. It looks for
// every payment that differs, so it also finishes what an earlier run did not. A failure
// for one does not stop the others.
func (s *Service) followPayments(ctx context.Context, connID int64) error {
	rows, err := s.db.Query(ctx, linkedPayments+` and $1 in (a.connection_id, p.connection_id) order by l.id`, connID)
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

// followPaymentsQuietly runs followPayments and logs a failure: the next sync tries
// again.
func (s *Service) followPaymentsQuietly(ctx context.Context, connID int64) {
	if err := s.followPayments(ctx, connID); err != nil && ctx.Err() == nil {
		s.log.LogAttrs(ctx, slog.LevelError, "correcting payments of accounts failed",
			slog.Int64("connection_id", connID), slog.Any("error", err))
	}
}

// followPayment corrects one payment, and records it on both accounts. One that is no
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
	if _, err := tx.Exec(ctx, `update payment_links set snap_amount_cents = $2, snap_currency = $3, counted_cents = $4, counted_currency = $5
		where transaction_id = $1`, p.tx, int64(p.now.amount), p.now.currency, int64(p.now.arrived), p.now.arrivedIn); err != nil {
		return fmt.Errorf("correct a payment: %w", err)
	}
	return s.afterCorrection(ctx, tx, p)
}

// afterCorrection brings the due dates a group shares in line after the payment p of a
// locked account got another amount. The running split gives its payments out again. A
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
		if d.ID != p.due || d.gone || d.Closed || d.entry == 0 || sp != nil && !d.ScheduledOn.Before(sp.FromOn) {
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
