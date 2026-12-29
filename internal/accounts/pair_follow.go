package accounts

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

// typedPair is a transfer pair in one currency with a synced side and a manually added
// one, whose amounts differ.
type typedPair struct {
	out, outAcct, inAcct int64
	target               int64 // what the money out pays, else the account of the money in
	typed                int64
	bank                 money.Cents // the synced side's amount
	outSynced            bool
}

// typedPairs selects them, unless a settled month holds the payment.
const typedPairs = `select o.id, o.account_id, i.account_id, coalesce(l.target_account_id, i.account_id),
		case when o.source = 'synced' then i.id else o.id end,
		case when o.source = 'synced' then o.amount_cents else i.amount_cents end, o.source = 'synced'
	from transfer_pairs x
	join transactions o on o.id = x.out_transaction_id
	join transactions i on i.id = x.in_transaction_id
	join accounts a on a.id = o.account_id and a.removed_at is null
	join accounts b on b.id = i.account_id and b.removed_at is null and b.currency = a.currency
	left join payment_links l on l.transaction_id = o.id
	where o.amount_cents <> -i.amount_cents
	  and (o.source, i.source) in (('synced', 'manual'), ('manual', 'synced'))
	  and not exists (select 1 from split_entries e join settled_months m on m.group_id = e.group_id and m.month = e.month
		where e.bill_due_id = l.bill_due_id and e.deleted_at is null)`

func scanTypedPair(r pgx.CollectableRow) (typedPair, error) {
	var p typedPair
	err := r.Scan(&p.out, &p.outAcct, &p.inAcct, &p.target, &p.typed, &p.bank, &p.outSynced)
	return p, err
}

// followPairs gives the manually added sides of transfers with a connection's accounts
// the amounts that the bank says now, so the money counts once. Like followPayments,
// which corrects the payments among them, it also finishes what an earlier run did not.
func (s *Service) followPairs(ctx context.Context, connID int64) error {
	rows, err := s.db.Query(ctx, typedPairs+` and $1 in (a.connection_id, b.connection_id) order by o.id`, connID)
	if err != nil {
		return fmt.Errorf("list corrected transfers: %w", err)
	}
	ps, err := pgx.CollectRows(rows, scanTypedPair)
	if err != nil {
		return fmt.Errorf("list corrected transfers: %w", err)
	}
	var errs []error
	typed := []int64{}
	for _, p := range ps {
		err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error { return s.followPair(ctx, tx, p) })
		switch {
		case err == nil:
			typed = append(typed, p.outAcct, p.inAcct)
		// A link or an account that changed just now is done by that change.
		case !errors.Is(err, ErrNotFound) && !errors.Is(err, splits.ErrSplitChanged):
			errs = append(errs, fmt.Errorf("transaction %d: %w", p.out, err))
		}
	}
	// A manual loan's balance moved with its typed payment.
	if len(typed) > 0 {
		slices.Sort(typed)
		s.followSplitsQuietly(ctx, ofAccounts, slices.Compact(typed))
	}
	return errors.Join(errs...)
}

// followPairsQuietly runs followPairs and logs a failure: the next sync tries again.
func (s *Service) followPairsQuietly(ctx context.Context, connID int64) {
	if err := s.followPairs(ctx, connID); err != nil && ctx.Err() == nil {
		s.log.LogAttrs(ctx, slog.LevelError, "correcting transfers failed",
			slog.Int64("connection_id", connID), slog.Any("error", err))
	}
}

// followPair corrects one pair. When the bank's side is no longer money in its
// direction, nothing moved between the two accounts, and myFi unlinks them.
func (s *Service) followPair(ctx context.Context, tx pgx.Tx, found typedPair) error {
	if err := lockAccountBills(ctx, tx, found.target); err != nil {
		return err
	}
	if err := lockAccounts(ctx, tx, found.outAcct, found.inAcct, found.target); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, typedPairs+` and x.out_transaction_id = $1 and coalesce(l.target_account_id, i.account_id) = $2`, found.out, found.target)
	if err != nil {
		return fmt.Errorf("read a corrected transfer: %w", err)
	}
	p, err := pgx.CollectOneRow(rows, scanTypedPair)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read a corrected transfer: %w", err)
	}
	if p.bank == 0 || p.bank < 0 != p.outSynced {
		return s.unlinkPaymentAndTransfer(ctx, tx, nil, p.out, p.outAcct, p.target)
	}
	half, err := scanTransaction(tx.QueryRow(ctx, `select `+transactionColumns+` from transactions where id = $1 for update`, p.typed))
	if err != nil {
		return fmt.Errorf("read the manually added side: %w", err)
	}
	_, err = followOtherSide(ctx, tx, nil, half, p.bank)
	return err
}
