package accounts

import (
	"context"
	"errors"
	"fmt"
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
	pays                 bool // the money out is linked as a payment
}

// typedPairs selects them, unless a settled month holds the payment.
const typedPairs = `select o.id, o.account_id, i.account_id, coalesce(l.target_account_id, i.account_id),
		case when o.source = 'synced' then i.id else o.id end,
		case when o.source = 'synced' then o.amount_cents else i.amount_cents end, o.source = 'synced', l.id is not null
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
	err := r.Scan(&p.out, &p.outAcct, &p.inAcct, &p.target, &p.typed, &p.bank, &p.outSynced, &p.pays)
	return p, err
}

// followPairs gives the manually added sides of transfers with a connection's accounts, or
// of the payments of a group's entries, the amounts that the bank says now, so the money
// counts once, and takes apart the transfers that no longer hold. Like followPayments,
// which corrects the payments among them, it also finishes what an earlier run did not.
func (s *Service) followPairs(ctx context.Context, of followed) error {
	return errors.Join(s.followTyped(ctx, of), s.endTransfers(ctx, of), s.noteAmounts(ctx, of))
}

// noteAmounts stores the amounts of the transfers that a correction left in place: those
// of two banks whose money still goes that way, and those in one currency whose sides
// agree. A later line in history then starts from them.
func (s *Service) noteAmounts(ctx context.Context, of followed) error {
	if _, err := s.db.Exec(ctx, `update transfer_pairs x
		set out_cents = o.amount_cents, out_currency = a.currency, in_cents = i.amount_cents, in_currency = b.currency
		from transactions o join accounts a on a.id = o.account_id, transactions i join accounts b on b.id = i.account_id
		where o.id = x.out_transaction_id and i.id = x.in_transaction_id
		  and (x.out_cents, x.out_currency, x.in_cents, x.in_currency) is distinct from (o.amount_cents, a.currency, i.amount_cents, b.currency)
		  and o.amount_cents < 0 and i.amount_cents > 0
		  and ((o.source, i.source) = ('synced', 'synced') or a.currency = b.currency and o.amount_cents = -i.amount_cents)
		  and ($3 or $1 in (a.connection_id, b.connection_id)
			or exists (select 1 from payment_links l where l.transaction_id = o.id and `+paysGroup+`))`, of.args()...); err != nil {
		return fmt.Errorf("note corrected transfers: %w", err)
	}
	return nil
}

func (s *Service) followTyped(ctx context.Context, of followed) error {
	rows, err := s.db.Query(ctx, typedPairs+` and `+ofFollowed+` order by o.id`, of.args()...)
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

// followPair corrects one pair. When the bank's side is no longer money in its
// direction, nothing moved between the two accounts, and myFi unlinks them. A payment
// that its own bank took back is left to followPayment.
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
		if p.pays && p.outSynced {
			return nil
		}
		if err := recordReversal(ctx, tx, p); err != nil {
			return err
		}
		return s.unlinkPaymentAndTransfer(ctx, tx, nil, p.out, p.outAcct, p.target)
	}
	half, err := scanTransaction(tx.QueryRow(ctx, `select `+transactionColumns+` from transactions where id = $1 for update`, p.typed))
	if err != nil {
		return fmt.Errorf("read the manually added side: %w", err)
	}
	_, err = followOtherSide(ctx, tx, nil, half, p.bank)
	return err
}

// recordReversal records on both accounts that the bank of one side of a pair in one
// currency says that the money did not move. The typed side has the amount from before.
func recordReversal(ctx context.Context, tx pgx.Tx, p typedPair) error {
	var in int64
	var typed money.Cents
	var currency string
	var automatic bool
	if err := tx.QueryRow(ctx, `select x.in_transaction_id, x.automatic, t.amount_cents, a.currency from transfer_pairs x
		join transactions t on t.id = $2 join accounts a on a.id = t.account_id where x.out_transaction_id = $1`, p.out, p.typed).
		Scan(&in, &automatic, &typed, &currency); err != nil {
		return fmt.Errorf("read a reversed transfer: %w", err)
	}
	was := paidAmounts{-abs(typed), currency, abs(typed), currency}
	is := was
	if is.arrived = 0; p.outSynced {
		is.amount = p.bank
	}
	before, after := was.pair(p.out, in, automatic), is.pair(p.out, in, automatic)
	if p.pays {
		before, after = was.link(p.out, p.target, automatic), is.link(p.out, p.target, automatic)
	}
	return recordOnBoth(ctx, tx, p.outAcct, p.inAcct, before, after)
}

// recordOnBoth records on both accounts what a bank changed of a payment or a transfer.
func recordOnBoth(ctx context.Context, tx pgx.Tx, a, b int64, before, after linkRecord) error {
	for _, id := range []int64{a, b} {
		if err := record(ctx, tx, id, nil, ActionPaymentChanged, before, after); err != nil {
			return err
		}
	}
	return nil
}

// pair is the history record of a transfer whose sides have these amounts.
func (a paidAmounts) pair(outID, inID int64, automatic bool) linkRecord {
	r := a.link(outID, 0, automatic)
	r.Kind, r.TargetAccountID, r.InTransactionID = linkTransfer, nil, &inID
	return r
}

// endedTransfer is a transfer that no longer holds, as it was linked and as it is now.
type endedTransfer struct {
	out, in, outAcct, inAcct int64
	automatic                bool
	linked, now              paidAmounts
}

// endedTransfers selects transfers that are no payment and that a bank corrected: between
// two currencies, those with a side that a person typed, which nobody can work out again,
// and those of two banks whose money no longer went that way.
const endedTransfers = `select o.id, i.id, o.account_id, i.account_id, x.automatic,
		x.out_cents, x.out_currency, greatest(x.in_cents, 0), x.in_currency, o.amount_cents, a.currency, greatest(i.amount_cents, 0), b.currency
	from transfer_pairs x
	join transactions o on o.id = x.out_transaction_id
	join transactions i on i.id = x.in_transaction_id
	join accounts a on a.id = o.account_id and a.removed_at is null
	join accounts b on b.id = i.account_id and b.removed_at is null
	where (x.out_cents, x.out_currency, x.in_cents, x.in_currency) <> (o.amount_cents, a.currency, i.amount_cents, b.currency)
	  and (a.currency <> b.currency and (o.source, i.source) in (('synced', 'manual'), ('manual', 'synced'))
		or (o.source, i.source) = ('synced', 'synced') and (o.amount_cents >= 0 or i.amount_cents <= 0))
	  and not exists (select 1 from payment_links l where l.transaction_id = o.id)`

func scanEndedTransfer(r pgx.CollectableRow) (endedTransfer, error) {
	var t endedTransfer
	err := r.Scan(&t.out, &t.in, &t.outAcct, &t.inAcct, &t.automatic, &t.linked.amount, &t.linked.currency, &t.linked.arrived, &t.linked.arrivedIn,
		&t.now.amount, &t.now.currency, &t.now.arrived, &t.now.arrivedIn)
	return t, err
}

// endTransfers takes apart the transfers with a connection's accounts, or all, that no
// longer hold, so a person can correct the side they typed. They pay no entry of a group.
func (s *Service) endTransfers(ctx context.Context, of followed) error {
	rows, err := s.db.Query(ctx, endedTransfers+` and ($2 or $1 in (a.connection_id, b.connection_id)) order by o.id`, of.connection, of.all)
	if err != nil {
		return fmt.Errorf("list ended transfers: %w", err)
	}
	ts, err := pgx.CollectRows(rows, scanEndedTransfer)
	if err != nil {
		return fmt.Errorf("list ended transfers: %w", err)
	}
	var errs []error
	for _, t := range ts {
		if err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error { return s.endTransfer(ctx, tx, t) }); err != nil {
			errs = append(errs, fmt.Errorf("transaction %d: %w", t.out, err))
		}
	}
	return errors.Join(errs...)
}

func (s *Service) endTransfer(ctx context.Context, tx pgx.Tx, found endedTransfer) error {
	if err := lockAccounts(ctx, tx, found.outAcct, found.inAcct); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, endedTransfers+` and o.id = $1 and i.id = $2`, found.out, found.in)
	if err != nil {
		return fmt.Errorf("read an ended transfer: %w", err)
	}
	t, err := pgx.CollectOneRow(rows, scanEndedTransfer)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read an ended transfer: %w", err)
	}
	if err := recordOnBoth(ctx, tx, t.outAcct, t.inAcct, t.linked.pair(t.out, t.in, t.automatic), t.now.pair(t.out, t.in, t.automatic)); err != nil {
		return err
	}
	return s.unlinkPaymentAndTransfer(ctx, tx, nil, t.out, t.outAcct, 0)
}
