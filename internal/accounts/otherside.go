package accounts

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/match"
	"github.com/ReignBock/myfi/internal/money"
)

// The other side of a manually added transaction (AddEntryBetween). On a
// synced checking or savings account it is an expected transaction whose
// other_side_id names the manually added one, until the bank reports the real
// one. A posted synced transaction of exactly that amount, at most
// expectedDays from the expected date, then takes its place: the two real
// sides are linked as a transfer, and as a payment when the money goes into
// a card, loan or promotion. One of another amount is left to the person as
// their first suggestion. Once accepted, the manually added side gets the bank's
// amount, when both accounts are in one currency.

// insertOtherSide adds the expected transaction on a synced account that is
// the other side of half. The caller holds both accounts' locks and has
// checked edit rights.
func insertOtherSide(ctx context.Context, tx pgx.Tx, actor money.PersonID, accountID int64, half Transaction) (Transaction, error) {
	e, err := insertEntry(ctx, tx, actor, accountID,
		EntryInput{PostedOn: half.PostedOn, Amount: -half.Amount, Description: half.Description, Repeat: RepeatNone}, SourceExpected)
	if err != nil {
		return Transaction{}, err
	}
	if _, err := tx.Exec(ctx, `update transactions set other_side_id = $2 where id = $1`, e.ID, half.ID); err != nil {
		return Transaction{}, fmt.Errorf("store the other side: %w", err)
	}
	return e, nil
}

// awaitedSide returns the expected transaction that is the other side of the manually
// added transaction txID, or nil.
func awaitedSide(ctx context.Context, tx pgx.Tx, txID int64) (*Transaction, error) {
	e, err := scanTransaction(tx.QueryRow(ctx, `select `+transactionColumns+` from transactions where other_side_id = $1 for update`, txID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the other side: %w", err)
	}
	return &e, nil
}

// otherSideOf is awaitedSide when the actor can edit the account it is on, else nil.
func otherSideOf(ctx context.Context, tx pgx.Tx, actor money.PersonID, txID int64) (*Transaction, error) {
	e, err := awaitedSide(ctx, tx, txID)
	if err != nil || e == nil {
		return nil, err
	}
	have, err := rightsOn(ctx, tx, actor, e.AccountID)
	if errors.Is(err, ErrNotFound) || (err == nil && !have.atLeast(RightsEdit)) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return e, nil
}

// halfOf returns the manually added transaction that the expected transaction
// expID is the other side of, or nil.
func halfOf(ctx context.Context, q querier, expID int64) (*Transaction, error) {
	h, err := scanTransaction(q.QueryRow(ctx, `select `+transactionColumns+` from transactions
		where id = (select other_side_id from transactions where id = $1)`, expID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the manually added side: %w", err)
	}
	return &h, nil
}

// arrived links the synced transaction t, which is already checked to be
// free of links, to the manually added transaction half in place of the
// expected one. It needs edit rights on both accounts.
func (s *Service) arrived(ctx context.Context, tx pgx.Tx, actor money.PersonID, t, half Transaction, automatic bool) error {
	if err := lockForEdit(ctx, tx, actor, t.AccountID, half.AccountID); err != nil {
		return err
	}
	l, err := linksOf(ctx, tx, half.ID)
	if err != nil {
		return err
	}
	if l.any() {
		return &ConflictError{Reason: reasonLinked}
	}
	one, err := sameCurrency(ctx, tx, t.AccountID, half.AccountID)
	if err != nil {
		return err
	}
	if one {
		if half, err = followOtherSide(ctx, tx, &actor, half, t.Amount); err != nil {
			return err
		}
	}
	return s.linkSides(ctx, tx, actor, t, half, automatic)
}

// nearBP is how far the bank's amount can be from a manually added side for a person's
// link to match the two.
const nearBP money.BasisPoints = 100

// otherSideOn selects the day that the other side of the manually added transaction t is
// due on the account $2: that of its expected side, or its own when the two were a
// transfer before that a person or a bank undid. It selects nothing for another account.
const otherSideOn = `(select e.posted_on as day from transactions e where e.other_side_id = t.id and e.account_id = $2
	union all select t.posted_on where t.source = 'manual'
		and not exists (select 1 from transactions e where e.other_side_id = t.id)
		and exists (select 1 from account_history h join transactions o on o.id = (h.before->>'transactionId')::bigint
			where h.account_id = t.account_id and h.action = 'unlink' and h.before->>'kind' = 'transfer'
			  and (h.before->>'inTransactionId')::bigint = t.id and o.account_id = $2))`

// nearlyWaits returns the manually added transaction on the target account whose other
// side is on t's account (otherSideOn), at most expectedDays from t and within nearBP of its
// amount. nil means none or several, or two currencies.
func nearlyWaits(ctx context.Context, tx pgx.Tx, t Transaction, targetAccountID int64) (*Transaction, error) {
	if one, err := sameCurrency(ctx, tx, t.AccountID, targetAccountID); err != nil || !one {
		return nil, err
	}
	rows, err := tx.Query(ctx, `select `+transactionColumns+` from transactions t where t.account_id = $1
		and exists (select 1 from `+otherSideOn+` w where abs(w.day - $3::date) <= $4)
		and `+noLinks+` order by t.id for update`, targetAccountID, t.AccountID, t.PostedOn, expectedDays)
	if err != nil {
		return nil, fmt.Errorf("list what waits for the other side: %w", err)
	}
	waiting, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Transaction, error) { return scanTransaction(r) })
	if err != nil {
		return nil, fmt.Errorf("list what waits for the other side: %w", err)
	}
	waiting = slices.DeleteFunc(waiting, func(h Transaction) bool {
		low, high := match.Around(abs(h.Amount), nearBP)
		return h.Amount < 0 == (t.Amount < 0) || abs(t.Amount) < low || abs(t.Amount) > high
	})
	if len(waiting) != 1 {
		return nil, nil
	}
	return &waiting[0], nil
}

// followOtherSide gives a manually added transaction the amount of its other side, which
// a bank reported as other, and records the change. actor is nil when no person made it.
func followOtherSide(ctx context.Context, tx pgx.Tx, actor *money.PersonID, half Transaction, other money.Cents) (Transaction, error) {
	now := half
	if now.Amount = -other; now.Amount == half.Amount {
		return half, nil
	}
	if _, err := tx.Exec(ctx, `update transactions set amount_cents = $2 where id = $1`, half.ID, int64(now.Amount)); err != nil {
		return half, fmt.Errorf("correct transaction %d: %w", half.ID, err)
	}
	return now, record(ctx, tx, half.AccountID, actor, ActionEntryChanged, half.record(), now.record())
}

// linkSides links two real transactions, money out and money in, as a transfer,
// and as a payment when the money goes into a card, loan or promotion. The
// caller holds both accounts' locks, and before them those of lockAccountBills,
// and has checked edit rights.
func (s *Service) linkSides(ctx context.Context, tx pgx.Tx, actor money.PersonID, a, b Transaction, automatic bool) error {
	out, in := a, b
	if a.Amount > 0 {
		out, in = b, a
	}
	// Paired before the payment link, which would otherwise look for the
	// money in by its amount and could find another.
	if err := pairTransfer(ctx, tx, actor, out.ID, out.AccountID, in.ID, in.AccountID, automatic); err != nil {
		return err
	}
	to, err := readLinkAccount(ctx, tx, in.AccountID)
	if err != nil {
		return err
	}
	if !paymentKind(to.kind) {
		return nil
	}
	return s.linkPaymentTx(ctx, tx, actor, out.ID, out.AccountID, in.AccountID, nil, automatic)
}

// autoArrived links the posted synced transaction t to the manually added one
// it is the other side of, as the person who typed that one. It reports
// whether it did. What the rules or rights refuse is not an error: t then
// gets suggestions like any other.
func (s *Service) autoArrived(ctx context.Context, t Transaction) (bool, error) {
	if t.Source != SourceSynced || t.Pending {
		return false, nil
	}
	done := false
	err := fromBills(pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		done = false
		var expID, person int64
		err := tx.QueryRow(ctx, `select e.id, e.created_by from transactions e join transactions h on h.id = e.other_side_id
			where e.account_id = $1 and h.amount_cents = -$2::bigint and abs(e.posted_on - $3::date) <= $4 and e.created_by is not null
			order by abs(e.posted_on - $3::date), e.id limit 1`, t.AccountID, int64(t.Amount), t.PostedOn, expectedDays).Scan(&expID, &person)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("find the expected side: %w", err)
		}
		if err := s.matchExpected(ctx, tx, money.PersonID(person), t.ID, t.AccountID, expID, true); err != nil {
			return err
		}
		done = true
		return nil
	}))
	if refused(err) || errors.Is(err, errNotAutomatic) {
		s.log.LogAttrs(ctx, slog.LevelInfo, "automatic link refused",
			slog.Int64("transaction_id", t.ID), slog.String("target_kind", TargetTransfer), slog.Any("error", err))
		return false, nil
	}
	return err == nil && done, err
}
