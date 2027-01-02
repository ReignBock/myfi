package accounts

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/match"
	"github.com/ReignBock/myfi/internal/money"
)

// Expected matches. A match links a real transaction to the expected
// transaction it paid and keeps what that expected transaction was: its
// description, date, amount and repeat. A one-off expected transaction goes; a
// repeating one moves to its next date. A person makes a match by accepting its
// suggestion, which comes after each sync, and when an expected transaction is
// added or changed. Money out that is expected is a bill (bills_link.go), except
// for the other side of a manually added transaction (otherside.go).
//
// Undoing a match (Unlink) brings the expected transaction back as it was
// and returns the transaction to the suggestions.

// linkExpected is a match's kind in a linkRecord.
const linkExpected = "expected"

// The states of a match, derived from what is stored. Only a money-out match
// can be paid, different or offer: the 1% rule, Got it and the amount offer
// cover money out, so a money-in match is done.
const (
	// MatchPaid is within 1% of the expected amount: paid as expected.
	MatchPaid = "paid"
	// MatchDifferent is more than 1% off and not acknowledged.
	MatchDifferent = "different"
	// MatchOffer is acknowledged and the newest payment of a repeating bill,
	// which waits for Change or Keep.
	MatchOffer = "offer"
	// MatchDone is acknowledged with nothing left to answer, or money in.
	MatchDone = "done"
)

// laterMatchSQL is true when the repeating expected transaction of the match m
// has a newer match. The newest match is the one made last: by at, then
// transaction_id. Undo goes by it.
const laterMatchSQL = `exists (select 1 from expected_matches n where n.expected_id = m.expected_id
	and (n.at, n.transaction_id) > (m.at, m.transaction_id))`

// History actions for the answers to a match.
const (
	ActionMatchAcknowledged = "match.acknowledged"
	ActionMatchAmount       = "match.amount"
)

// matchToleranceBP is how far a charge may be from its expected amount and
// still be paid as expected: 1%, either way.
const matchToleranceBP money.BasisPoints = 100

const reasonLaterMatch = "Undo the later match first."

// errNotAutomatic is a link or match the rules leave to the person: the
// transaction stays a suggestion.
var errNotAutomatic = errors.New("accounts: not an automatic link")

// ExpectedMatch is a transaction's match to an expected transaction, or how it
// pays a private due date of a bill (dueMatches), where Description is the bill's
// name and Actual the total of the due date's payments.
// Expected, Actual and Difference keep the bank's sign; Difference is
// Actual minus Expected. Description, ExpectedOn, Expected and Repeat are
// what the expected transaction was when it matched. ExpectedID is the
// repeating expected transaction that moved on, nil for a one-off one or
// one deleted since. Automatic is true when myFi made the match. Undoable is
// true when Unlink may undo it: a one-off match, or the newest match of its
// repeating expected transaction (laterMatchSQL), or a payment of a bill that the
// actor can edit. Pay is true for a deposit
// matched to a pay date (paymatch.go): Description is then the pay's name and
// ExpectedOn the pay date. Bill is true for the payment of a bill's due date.
// AmountOffer is true when
// the match offers Change or Keep: in state offer, and in state different
// when the answer may come with Got it.
type ExpectedMatch struct {
	Description string
	ExpectedOn  time.Time
	Expected    money.Cents
	Actual      money.Cents
	Difference  money.Cents
	Repeat      string
	Automatic   bool
	State       string
	ExpectedID  *int64
	Undoable    bool
	AmountOffer bool
	Pay         bool
	Bill        bool
}

// matchState derives a match's state. open is whether the match still has the
// amount offer.
func matchState(actual, expected money.Cents, acknowledged, open bool) string {
	switch {
	case expected > 0:
		return MatchDone
	case money.Within(actual, expected, matchToleranceBP):
		return MatchPaid
	case !acknowledged:
		return MatchDifferent
	case open:
		return MatchOffer
	}
	return MatchDone
}

// readMatches reads the matches of the given transactions as the actor sees
// them, by transaction: those to an expected transaction, and the payments of
// private due dates (dueMatches).
func (s *Service) readMatches(ctx context.Context, q querier, actor money.PersonID, txIDs []int64) (map[int64]ExpectedMatch, error) {
	rows, err := q.Query(ctx, `select m.transaction_id, t.amount_cents, m.expected_id, m.description, m.expected_on, m.expected_cents,
			m.repeat, m.automatic, m.acknowledged_at is not null, m.pay, `+laterMatchSQL+`
		from expected_matches m join transactions t on t.id = m.transaction_id
		where m.transaction_id = any($1)`, txIDs)
	if err != nil {
		return nil, fmt.Errorf("read matches: %w", err)
	}
	type matchRow struct {
		id int64
		m  ExpectedMatch
	}
	got, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (matchRow, error) {
		var row matchRow
		var actual, expected int64
		var acknowledged, later bool
		m := &row.m
		if err := r.Scan(&row.id, &actual, &m.ExpectedID, &m.Description, &m.ExpectedOn, &expected,
			&m.Repeat, &m.Automatic, &acknowledged, &m.Pay, &later); err != nil {
			return row, err
		}
		m.Actual, m.Expected = money.Cents(actual), money.Cents(expected)
		m.Difference = m.Actual - m.Expected
		m.State = matchState(m.Actual, m.Expected, acknowledged, false)
		m.Undoable = !later
		return row, nil
	})
	if err != nil {
		return nil, fmt.Errorf("read matches: %w", err)
	}
	out := make(map[int64]ExpectedMatch, len(got))
	for _, r := range got {
		out[r.id] = r.m
	}
	paid, err := s.dueMatches(ctx, q, actor, txIDs)
	if err != nil {
		return nil, err
	}
	for id, m := range paid {
		out[id] = m.ExpectedMatch
	}
	return out, nil
}

// fillMatches sets the Match of each transaction that has one the actor sees.
func (s *Service) fillMatches(ctx context.Context, q querier, actor money.PersonID, ts []Transaction) error {
	if len(ts) == 0 {
		return nil
	}
	ids := make([]int64, len(ts))
	for i := range ts {
		ids[i] = ts[i].ID
	}
	got, err := s.readMatches(ctx, q, actor, ids)
	if err != nil {
		return err
	}
	for i := range ts {
		if m, ok := got[ts[i].ID]; ok {
			ts[i].Match = &m
		}
	}
	return nil
}

// expectedCandidate is an expected transaction as a match candidate.
func expectedCandidate(e Transaction) match.Candidate {
	exp := abs(e.Amount)
	low, high := match.Around(exp, rangeBP)
	return match.Candidate{Kind: TargetExpected, ID: e.ID, Name: e.Description, Expected: exp, Low: low, High: high, On: e.PostedOn}
}

// fitsExpected reports whether t fits the expected transaction e: the same
// sign, at most expectedDays days apart, the amount within rangeBP of it.
func fitsExpected(t, e Transaction) bool {
	return (t.Amount < 0) == (e.Amount < 0) && match.InRange(txnOf(t), expectedCandidate(e)) &&
		daysBetween(t.PostedOn, e.PostedOn) <= expectedDays
}

// matchAfterExpected looks for matches after the expected transaction e was
// added or changed: the account's posted, unlinked, unmatched synced
// transactions from the last suggestDays days within expectedDays of e's date
// get their suggestions again, which matches one that fits. A failure is
// logged, never returned.
func (s *Service) matchAfterExpected(ctx context.Context, e Transaction) {
	err := func() error {
		rows, err := s.db.Query(ctx, `select t.id from transactions t
			where t.account_id = $1 and t.source = 'synced' and not t.pending
			  and t.posted_on >= $2 and abs(t.posted_on - $3::date) <= $4
			  and `+noLinks+`
			order by t.posted_on, t.id`, e.AccountID, s.today().AddDate(0, 0, -suggestDays), e.PostedOn, expectedDays)
		if err != nil {
			return fmt.Errorf("list transactions to match: %w", err)
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return fmt.Errorf("list transactions to match: %w", err)
		}
		return s.suggestFor(ctx, ids)
	}()
	if err != nil && ctx.Err() == nil {
		s.log.LogAttrs(ctx, slog.LevelError, "link suggestions failed",
			slog.Int64("expected_id", e.ID), slog.Any("error", err))
	}
}

// undoMatch removes txID's match, if it has one, and brings its expected
// transaction back: a one-off one is added again from the match; a repeating
// one that still exists moves back to the matched date, keeping its current
// amount. Only the newest match of a repeating expected transaction can be
// undone. A repeating one deleted since is added again from the match, unless
// an earlier undo of another of its matches already did: that copy moves back
// to the matched date when it is later, so there is only ever one.
//
// One that was the other side of a manually added transaction is so again, and of the
// person who added that one, unless that one is gone or in a link (freeHalf). A one-off
// one then also takes its present date, amount and description, when the actor can edit its
// account, as a change there by that person does (UpdateEntry).
//
// The caller holds the locks of lockForUnlink and has checked edit rights. It reports
// whether there was a match.
func undoMatch(ctx context.Context, tx pgx.Tx, actor money.PersonID, txID, acct int64) (bool, error) {
	var expectedID, otherSide *int64
	var desc, repeat string
	var on time.Time
	var anchor *time.Time
	var cents int64
	var automatic, pay, later bool
	err := tx.QueryRow(ctx, `select m.expected_id, m.description, m.expected_on, m.expected_cents, m.repeat, m.repeat_anchor,
			m.automatic, m.pay, m.other_side_id, `+laterMatchSQL+`
		from expected_matches m where m.transaction_id = $1 for update`, txID).
		Scan(&expectedID, &desc, &on, &cents, &repeat, &anchor, &automatic, &pay, &otherSide, &later)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read match: %w", err)
	}
	if pay {
		// The pay date is open again; there is nothing else to bring back.
		if _, err := tx.Exec(ctx, `delete from expected_matches where transaction_id = $1`, txID); err != nil {
			return false, fmt.Errorf("remove pay match: %w", err)
		}
		return true, record(ctx, tx, acct, &actor, ActionUnlink, linkRecord{Kind: linkPay, TransactionID: txID, Automatic: automatic}, nil)
	}
	if later {
		return false, &ConflictError{Reason: reasonLaterMatch}
	}
	var half *typedHalf
	if otherSide != nil {
		if half, err = freeHalf(ctx, tx, *otherSide); err != nil {
			return false, err
		}
	}
	// moveTo is the date the expected transaction moves back to: the matched
	// date, or for a copy an earlier undo brought back, the earlier of the
	// two.
	moveTo := "$2::date"
	if expectedID == nil && repeat != RepeatNone {
		err := tx.QueryRow(ctx, `select id from transactions where account_id = $1 and source = 'expected'
			and description = $2 and repeat = $3 and repeat_anchor is not distinct from $4
			order by posted_on, id limit 1 for update`, acct, desc, repeat, anchor).Scan(&expectedID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return false, fmt.Errorf("read expected transaction brought back: %w", err)
		}
		moveTo = "least(posted_on, $2::date)"
	}
	if expectedID != nil {
		// Suggestions naming it were made for the date it leaves.
		if _, err := tx.Exec(ctx, `delete from suggestions where target_kind = $1 and target_id = $2`, TargetExpected, *expectedID); err != nil {
			return false, fmt.Errorf("remove suggestions to the expected transaction: %w", err)
		}
		if _, err := tx.Exec(ctx, `update transactions set posted_on = `+moveTo+` where id = $1`, *expectedID, on); err != nil {
			return false, fmt.Errorf("move expected transaction back: %w", err)
		}
		if half != nil {
			if _, err := tx.Exec(ctx, `update transactions set created_by = $2, other_side_id = $3 where id = $1`,
				*expectedID, half.by, half.id); err != nil {
				return false, fmt.Errorf("make expected transaction the other side again: %w", err)
			}
		}
	} else {
		if repeat == RepeatNone {
			anchor = nil
		}
		by := int64(actor)
		var side *int64
		if half != nil {
			by, side = half.by, &half.id
		}
		if half != nil && repeat == RepeatNone {
			have, err := rightsOn(ctx, tx, actor, half.account)
			if err != nil && !errors.Is(err, ErrNotFound) {
				return false, err
			}
			if err == nil && have.atLeast(RightsEdit) {
				on, cents, desc = half.on, -half.cents, half.description
			}
		}
		if _, err := tx.Exec(ctx, `insert into transactions (account_id, posted_on, amount_cents, description, source, created_by, repeat, repeat_anchor, other_side_id)
			values ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			acct, on, cents, desc, SourceExpected, by, repeat, anchor, side); err != nil {
			return false, fmt.Errorf("add the expected transaction back: %w", err)
		}
	}
	if _, err := tx.Exec(ctx, `delete from expected_matches where transaction_id = $1`, txID); err != nil {
		return false, fmt.Errorf("remove match: %w", err)
	}
	if _, err := tx.Exec(ctx, `update transactions set budget_bill = false where id = $1`, txID); err != nil {
		return false, fmt.Errorf("clear the budget bill: %w", err)
	}
	return true, record(ctx, tx, acct, &actor, ActionUnlink, linkRecord{Kind: linkExpected, TransactionID: txID, Automatic: automatic}, nil)
}

// typedHalf is a manually added transaction whose other side is expected. by is the person
// who added it.
type typedHalf struct {
	id, account, cents, by int64
	on                     time.Time
	description            string
}

// freeHalf returns the manually added transaction id, or nil when it is gone or in a
// link. The caller holds its account's lock.
func freeHalf(ctx context.Context, q querier, id int64) (*typedHalf, error) {
	h := typedHalf{id: id}
	err := q.QueryRow(ctx, `select t.account_id, t.amount_cents, t.created_by, t.posted_on, t.description from transactions t
		where t.id = $1 and t.created_by is not null and `+noLinks, id).Scan(&h.account, &h.cents, &h.by, &h.on, &h.description)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the manually added side: %w", err)
	}
	return &h, nil
}

// The answers to the amount offer.
const (
	AmountChange = "change"
	AmountKeep   = "keep"
)

// MatchUpdate is one person's answer to a match. Acknowledge is Got it. Amount
// answers the offer for a repeating bill: AmountChange or AmountKeep. A comment on the
// transaction says why it differs.
type MatchUpdate struct {
	Acknowledge bool
	Amount      *string
}

// matchRecord is what the match.* history actions record. TransactionID is
// the matched transaction; OwnBillID the bill an amount answer is about. Answer
// is "changed" or "kept", and Amount the bill's expected amount, in its Currency.
type matchRecord struct {
	TransactionID int64        `json:"transactionId"`
	OwnBillID     *int64       `json:"ownBillId,omitempty"`
	Answer        string       `json:"answer,omitempty"`
	Amount        *money.Cents `json:"amountCents,omitempty"`
	Currency      string       `json:"currency,omitempty"`
}

// UpdateMatch records a person's answers to the match on txID. For a payment of a
// private due date it is AnswerDifference. For a match to an expected transaction
// it needs edit rights on the account: view rights get ErrForbidden, none
// ErrNotFound. An answer counts for everyone who sees the account.
//
// Got it on a match paid as expected is a ValidationError on "acknowledge";
// on an acknowledged match it does nothing. An amount answer is a ConflictError:
// money out that repeats is a bill. So is any answer to money in, and a
// transaction with no match.
func (s *Service) UpdateMatch(ctx context.Context, actor money.PersonID, txID int64, in MatchUpdate) error {
	acct, err := accountOfTransaction(ctx, s.db, txID)
	if err != nil {
		return err
	}
	bill, err := paidPrivately(ctx, s.db, txID)
	if err != nil {
		return err
	}
	if bill != 0 {
		return s.AnswerDifference(ctx, actor, txID, in)
	}
	return s.writeAccount(ctx, actor, acct, RightsEdit, func(tx pgx.Tx, _ Rights) error {
		if err := in.validate(); err != nil {
			return err
		}
		var actual, expected money.Cents
		var acknowledged bool
		err := tx.QueryRow(ctx, `select t.amount_cents, m.expected_cents, m.acknowledged_at is not null
			from expected_matches m join transactions t on t.id = m.transaction_id
			where m.transaction_id = $1 and m.account_id = $2 for update of m`, txID, acct).Scan(&actual, &expected, &acknowledged)
		if errors.Is(err, pgx.ErrNoRows) {
			return &ConflictError{Reason: reasonNotMatched}
		}
		if err != nil {
			return fmt.Errorf("read match: %w", err)
		}
		if expected > 0 && (in.Acknowledge || in.Amount != nil) {
			return &ConflictError{Reason: "Money in has nothing to answer."}
		}
		if in.Amount != nil {
			return &ConflictError{Reason: "This expected transaction does not repeat."}
		}
		if !in.Acknowledge || acknowledged {
			return nil
		}
		if money.Within(actual, expected, matchToleranceBP) {
			return &ValidationError{Field: "acknowledge", Message: "This match is paid as expected."}
		}
		if _, err := tx.Exec(ctx, `update expected_matches set acknowledged_by = $2, acknowledged_at = now()
			where transaction_id = $1`, txID, int64(actor)); err != nil {
			return fmt.Errorf("acknowledge match: %w", err)
		}
		return record(ctx, tx, acct, &actor, ActionMatchAcknowledged, nil, matchRecord{TransactionID: txID})
	})
}

// validate checks the answer's values.
func (in MatchUpdate) validate() error {
	if in.Amount != nil && *in.Amount != AmountChange && *in.Amount != AmountKeep {
		return &ValidationError{Field: "amount", Message: "Choose change or keep."}
	}
	return nil
}
