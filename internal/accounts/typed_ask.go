package accounts

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/match"
	"github.com/ReignBock/myfi/internal/money"
)

// A typed payment into a manual card, loan or promotion and the bank's record of it count
// once when they are a transfer pair. myFi pairs them when one record is clearly the one
// (pairLinkedPayment, pairIncoming). When several can be, or the days are further apart,
// the record that is already linked as a payment is suggested as the other side of the
// typed one, and a person answers. Nothing is paired without that answer.

// askable selects the bank records o linked as payments, each with a typed payment t
// that it can be: on the account it pays, in the same currency and in no link, at most $1
// days (expectedDays) apart. e is the expected other side of t on the record's account. A
// typed payment without one, which names no account, has exactly the record's amount.
const askable = ` from payment_links pl
	join transactions o on o.id = pl.transaction_id and o.source = 'synced' and not o.pending
	join accounts a on a.id = o.account_id and a.removed_at is null
	join accounts b on b.id = pl.target_account_id and b.removed_at is null and b.currency = a.currency
	join transactions t on t.account_id = b.id and t.source = 'manual' and t.amount_cents > 0
	left join transactions e on e.other_side_id = t.id
	where not exists (select 1 from transfer_pairs p where p.out_transaction_id = o.id)
	  and ` + noLinks + `
	  and (e.account_id = o.account_id and abs(e.posted_on - o.posted_on) <= $1
		or e.id is null and t.amount_cents = pl.counted_cents and abs(t.posted_on - o.posted_on) <= $1)`

// typedPayment is a typed payment that a bank record linked as a payment can be.
type typedPayment struct {
	half, account int64
	accountName   string
	expected      *int64 // its other side on the record's account
	on            time.Time
	amount        money.Cents
	description   string
	automatic     bool // myFi made the record's payment link
}

// candidate is the suggestion for it: the expected other side, else a transfer with the
// typed one.
func (p typedPayment) candidate() candidate {
	c := match.Candidate{Kind: TargetTransfer, ID: p.half, Name: p.accountName, Expected: p.amount, Low: p.amount, High: p.amount, On: p.on}
	if p.expected != nil {
		c.Kind, c.ID, c.Name = TargetExpected, *p.expected, p.description
		c.Low, c.High = match.Around(p.amount, nearBP)
	}
	return candidate{Candidate: c, otherSide: p.expected != nil}
}

// typedPayments returns the typed payments that the bank record t, linked as a payment,
// can be, within nearBP of its amount.
func typedPayments(ctx context.Context, q querier, t Transaction) ([]typedPayment, error) {
	rows, err := q.Query(ctx, `select t.id, b.id, coalesce(b.display_name, b.name), e.id, coalesce(e.posted_on, t.posted_on), t.amount_cents,
		coalesce(e.description, t.description), pl.automatic`+askable+` and o.id = $2 order by t.id`, expectedDays, t.ID)
	if err != nil {
		return nil, fmt.Errorf("list the typed payments that transaction %d can be: %w", t.ID, err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (typedPayment, error) {
		var p typedPayment
		err := r.Scan(&p.half, &p.account, &p.accountName, &p.expected, &p.on, &p.amount, &p.description, &p.automatic)
		return p, err
	})
	if err != nil {
		return nil, fmt.Errorf("list the typed payments that transaction %d can be: %w", t.ID, err)
	}
	return slices.DeleteFunc(out, func(p typedPayment) bool { return !near(p.amount, t.Amount) }), nil
}

// typedPaymentOf returns the typed payment that a suggestion for t names, for a person
// who can edit its account, or nil when t no longer can be it.
func typedPaymentOf(ctx context.Context, q querier, actor money.PersonID, t Transaction, kind string, target int64) (*typedPayment, error) {
	all, err := typedPayments(ctx, q, t)
	if err != nil {
		return nil, err
	}
	for _, p := range all {
		if c := p.candidate(); c.Kind != kind || c.ID != target {
			continue
		}
		if ok, err := canEdit(ctx, q, actor, p.account); err != nil || !ok {
			return nil, err
		}
		return &p, nil
	}
	return nil, nil
}

// typedCandidates returns the person's candidates for t, linked as a payment: the typed
// payments it can be, on accounts they can edit, the highest score first, then the nearest day and the nearest amount.
func typedCandidates(ctx context.Context, q querier, p money.PersonID, t Transaction) ([]candidate, error) {
	all, err := typedPayments(ctx, q, t)
	if err != nil {
		return nil, err
	}
	var out []candidate
	for _, typed := range all {
		ok, err := canEdit(ctx, q, p, typed.account)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		c := typed.candidate()
		c.score = match.Score(txnOf(t), c.Candidate)
		out = append(out, c)
	}
	slices.SortStableFunc(out, func(a, b candidate) int {
		return cmp.Or(b.score-a.score, daysBetween(a.On, t.PostedOn)-daysBetween(b.On, t.PostedOn),
			cmp.Compare(abs(a.Expected+t.Amount), abs(b.Expected+t.Amount)))
	})
	return out, nil
}

// keepRejections moves the rejected suggestions that name the expected transaction
// expectedID, the other side of a typed payment, to the typed payment, which is asked about
// itself once that side is gone: see candidate.
func keepRejections(ctx context.Context, tx pgx.Tx, expectedID int64) error {
	if _, err := tx.Exec(ctx, `insert into suggestions (transaction_id, person_id, target_kind, target_id, score, state, at)
		select s.transaction_id, s.person_id, $3, e.other_side_id, s.score, s.state, s.at
		from suggestions s join transactions e on e.id = s.target_id and e.other_side_id is not null
		where s.target_kind = $2 and s.target_id = $1 and s.state = 'rejected'
		on conflict (transaction_id, person_id, target_kind, target_id) do update set state = excluded.state`,
		expectedID, TargetExpected, TargetTransfer); err != nil {
		return fmt.Errorf("keep rejected suggestions: %w", err)
	}
	return nil
}

// acceptTyped pairs the bank record txID, linked as a payment, with the typed payment that
// a suggestion names, which gets the bank's amount. The pair takes the payment link's
// automatic flag, as in pairLinkedPayment. It returns the account of the typed one.
func acceptTyped(ctx context.Context, tx pgx.Tx, actor money.PersonID, txID, acct int64, kind string, target int64) (int64, error) {
	var to int64
	err := tx.QueryRow(ctx, `select target_account_id from payment_links where transaction_id = $1`, txID).Scan(&to)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, &ConflictError{Reason: reasonGone}
	}
	if err != nil {
		return 0, fmt.Errorf("read the payment of transaction %d: %w", txID, err)
	}
	if err := lockAccountBills(ctx, tx, to); err != nil {
		return 0, err
	}
	if err := lockForEdit(ctx, tx, actor, acct, to); err != nil {
		return 0, err
	}
	t, err := linkable(ctx, tx, txID, acct, "transactionId")
	if err != nil {
		return 0, err
	}
	p, err := typedPaymentOf(ctx, tx, actor, t, kind, target)
	if err != nil {
		return 0, err
	}
	if p == nil || p.account != to {
		return 0, &ConflictError{Reason: reasonGone}
	}
	half, err := linkable(ctx, tx, p.half, p.account, "transactionId")
	if err != nil {
		return 0, err
	}
	if _, err := followOtherSide(ctx, tx, &actor, half, t.Amount); err != nil {
		return 0, err
	}
	return p.account, pairTransfer(ctx, tx, actor, txID, acct, half.ID, p.account, p.automatic)
}

// askAbout suggests links again for the bank records that a typed payment on the account
// can be. A failure is logged, never returned.
func (s *Service) askAbout(ctx context.Context, accountID int64) {
	ids, err := s.recordsToAsk(ctx, `b.id = $3`, accountID)
	if err == nil {
		err = s.suggestFor(ctx, ids)
	}
	if err != nil && ctx.Err() == nil {
		s.log.LogAttrs(ctx, slog.LevelError, "link suggestions failed", slog.Int64("account_id", accountID), slog.Any("error", err))
	}
}

// recordsToAsk returns the bank records from the last suggestDays days that a typed payment
// can be, and that pass a SQL test of askable with $3 as id.
func (s *Service) recordsToAsk(ctx context.Context, test string, id int64) ([]int64, error) {
	rows, err := s.db.Query(ctx, `select distinct o.id`+askable+` and o.posted_on >= $2 and `+test+` order by o.id`,
		expectedDays, s.today().AddDate(0, 0, -suggestDays), id)
	if err != nil {
		return nil, fmt.Errorf("list payments to ask about: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, fmt.Errorf("list payments to ask about: %w", err)
	}
	return ids, nil
}
