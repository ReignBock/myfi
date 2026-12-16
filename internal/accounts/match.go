package accounts

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/match"
	"github.com/ReignBock/myfi/internal/money"
)

// Expected matches (phase 5 design, sections 3 and 4; plan decisions E1 to
// E7). A match links a real transaction to the expected transaction it paid
// and keeps what that expected transaction was: its description, date,
// amount and repeat. A one-off expected transaction goes; a repeating one
// moves to its next date.
//
// myFi makes a match by itself (automatic) for a posted synced charge whose
// only candidate of any kind, for every editor of the account, is one
// expected transaction, when no other posted, unlinked, unmatched
// transaction of the account fits that expected transaction. Money in and
// hand-entered transactions keep the suggestion; accepting it makes the same
// match, not automatic. Matching runs after each sync, and when an expected
// transaction is added or changed.
//
// Undoing a match (Unlink) brings the expected transaction back as it was
// and returns the charge to the suggestions. It never matches by itself
// again.

// linkExpected is a match's kind in a linkRecord.
const linkExpected = "expected"

// The states of a match (E3), derived from what is stored. Only a money-out
// match can be paid, different or offer: the 1% rule, Got it and the amount
// offer cover money out (design section 3), so a money-in match is done.
const (
	// MatchPaid is within 1% of the expected amount: paid as expected.
	MatchPaid = "paid"
	// MatchDifferent is more than 1% off and not acknowledged.
	MatchDifferent = "different"
	// MatchOffer is acknowledged and the newest match of its repeating
	// expected transaction, which still exists and waits for Change or Keep.
	MatchOffer = "offer"
	// MatchDone is acknowledged with nothing left to answer, or money in.
	MatchDone = "done"
)

// laterMatchSQL is true when the repeating expected transaction of the match
// m has a newer match. The newest match is the one made last: by at, then
// transaction_id. Undo (E7), the amount answer (E8) and the offer state (E3)
// all go by it.
const laterMatchSQL = `exists (select 1 from expected_matches n where n.expected_id = m.expected_id
	and (n.at, n.transaction_id) > (m.at, m.transaction_id))`

// History actions for the answers to a match.
const (
	ActionMatchAcknowledged = "match.acknowledged"
	ActionMatchAmount       = "match.amount"
	ActionMatchNote         = "match.note"
)

// matchToleranceBP is how far a charge may be from its expected amount and
// still be paid as expected: 1%, either way (design section 5).
const matchToleranceBP money.BasisPoints = 100

const reasonLaterMatch = "Undo the later match first."

// errNotAutomatic is a match the rules of E4 leave to the person: the
// transaction stays a suggestion.
var errNotAutomatic = errors.New("accounts: not an automatic match")

// ExpectedMatch is a transaction's match to an expected transaction.
// Expected, Actual and Difference keep the bank's sign; Difference is
// Actual minus Expected. Description, ExpectedOn, Expected and Repeat are
// what the expected transaction was when it matched. ExpectedID is the
// repeating expected transaction that moved on, nil for a one-off one or
// one deleted since. Automatic is true when myFi made the match. Undoable is
// true when Unlink may undo it: a one-off match, or the newest match of its
// repeating expected transaction (laterMatchSQL).
type ExpectedMatch struct {
	Description string
	ExpectedOn  time.Time
	Expected    money.Cents
	Actual      money.Cents
	Difference  money.Cents
	Repeat      string
	Automatic   bool
	State       string
	Note        *string
	ExpectedID  *int64
	Undoable    bool
}

// matchState derives a match's state (E3). open is whether the match still
// has the amount offer (offerOpen).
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

// offerOpen reports whether a match still has the amount offer: money out,
// its repeating expected transaction still exists, it is the newest match of
// it, and it has no answer yet.
func offerOpen(expected money.Cents, repeat string, expectedID *int64, later bool, answer *string) bool {
	return expected < 0 && repeat != RepeatNone && expectedID != nil && !later && answer == nil
}

// readMatches reads the matches of the given transactions, by transaction.
func readMatches(ctx context.Context, q querier, txIDs []int64) (map[int64]ExpectedMatch, error) {
	rows, err := q.Query(ctx, `select m.transaction_id, t.amount_cents, m.expected_id, m.description, m.expected_on, m.expected_cents,
			m.repeat, m.automatic, m.acknowledged_at is not null, m.amount_answer, m.note, `+laterMatchSQL+`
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
		var answer *string
		m := &row.m
		if err := r.Scan(&row.id, &actual, &m.ExpectedID, &m.Description, &m.ExpectedOn, &expected,
			&m.Repeat, &m.Automatic, &acknowledged, &answer, &m.Note, &later); err != nil {
			return row, err
		}
		m.Actual, m.Expected = money.Cents(actual), money.Cents(expected)
		m.Difference = m.Actual - m.Expected
		m.State = matchState(m.Actual, m.Expected, acknowledged, offerOpen(m.Expected, m.Repeat, m.ExpectedID, later, answer))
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
	return out, nil
}

// fillMatches sets the Match of each transaction that has one.
func fillMatches(ctx context.Context, q querier, ts []Transaction) error {
	if len(ts) == 0 {
		return nil
	}
	ids := make([]int64, len(ts))
	for i := range ts {
		ids[i] = ts[i].ID
	}
	got, err := readMatches(ctx, q, ids)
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

// loneExpected returns the expected transaction a transaction may match by
// itself (E4): t is a posted synced charge, and the candidates of every
// editor together are exactly one, an expected transaction. The rest of E4
// is checked when the match is written (checkAutomatic).
func loneExpected(t Transaction, plans []plan) (int64, bool) {
	if t.Source != SourceSynced || t.Pending || t.Amount >= 0 {
		return 0, false
	}
	var only *candidate
	for _, p := range plans {
		for i := range p.cands {
			c := &p.cands[i]
			if only == nil {
				only = c
			} else if only.Kind != c.Kind || only.ID != c.ID {
				return 0, false
			}
		}
	}
	if only == nil || only.Kind != TargetExpected {
		return 0, false
	}
	return only.ID, true
}

// autoMatch matches t to the expected transaction expID as myFi. It reports
// whether it matched. A match the rules leave to the person (E4), or refuse,
// such as an expected transaction that went meanwhile, is not an error: the
// caller stores the suggestion instead.
func (s *Service) autoMatch(ctx context.Context, t Transaction, expID int64) (bool, error) {
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		return matchExpected(ctx, tx, nil, t.ID, t.AccountID, expID, true)
	})
	if errors.Is(err, errNotAutomatic) {
		return false, nil
	}
	if refused(err) {
		s.log.LogAttrs(ctx, slog.LevelInfo, "automatic match refused",
			slog.Int64("transaction_id", t.ID), slog.Int64("expected_id", expID), slog.Any("error", err))
		return false, nil
	}
	return err == nil, err
}

// checkAutomatic checks, with the account locked, what an automatic match of
// t to e needs beyond the candidate lists (E4): a posted synced charge that
// fits e and was never undone, no rejected suggestion of e for it, and no
// other posted, unlinked, unmatched transaction of the account that fits e.
func checkAutomatic(ctx context.Context, tx pgx.Tx, t, e Transaction) error {
	if t.Source != SourceSynced || t.Amount >= 0 || !fitsExpected(t, e) {
		return errNotAutomatic
	}
	var undone bool
	if _, err := readUndone(ctx, tx, t.AccountID, t.ID, &undone); err != nil {
		return err
	}
	var rejected bool
	if err := tx.QueryRow(ctx, `select exists (select 1 from suggestions
		where transaction_id = $1 and target_kind = $2 and target_id = $3 and state = 'rejected')`,
		t.ID, TargetExpected, e.ID).Scan(&rejected); err != nil {
		return fmt.Errorf("read rejected suggestions: %w", err)
	}
	if undone || rejected {
		return errNotAutomatic
	}
	rows, err := tx.Query(ctx, `select `+transactionColumns+` from transactions t
		where t.account_id = $1 and t.id <> $2 and not t.pending and t.source <> 'expected'
		  and abs(t.posted_on - $3::date) <= $4
		  and not exists (select 1 from bill_links l where l.transaction_id = t.id)
		  and not exists (select 1 from payment_links l where l.transaction_id = t.id)
		  and not exists (select 1 from transfer_pairs p where p.out_transaction_id = t.id or p.in_transaction_id = t.id)
		  and not exists (select 1 from expected_matches m where m.transaction_id = t.id)`,
		t.AccountID, t.ID, e.PostedOn, expectedDays)
	if err != nil {
		return fmt.Errorf("list other charges: %w", err)
	}
	others, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Transaction, error) { return scanTransaction(r) })
	if err != nil {
		return fmt.Errorf("list other charges: %w", err)
	}
	for _, o := range others {
		if fitsExpected(o, e) {
			return errNotAutomatic
		}
	}
	return nil
}

// matchAfterExpected looks for matches after the expected transaction e was
// added or changed (E5): the account's posted, unlinked, unmatched synced
// transactions from the last suggestDays days within expectedDays of e's
// date get their suggestions again, which matches one that fits. A failure
// is logged, never returned.
func (s *Service) matchAfterExpected(ctx context.Context, e Transaction) {
	err := func() error {
		rows, err := s.db.Query(ctx, `select t.id from transactions t
			where t.account_id = $1 and t.source = 'synced' and not t.pending
			  and t.posted_on >= $2 and abs(t.posted_on - $3::date) <= $4
			  and not exists (select 1 from bill_links l where l.transaction_id = t.id)
			  and not exists (select 1 from payment_links l where l.transaction_id = t.id)
			  and not exists (select 1 from transfer_pairs p where p.out_transaction_id = t.id or p.in_transaction_id = t.id)
			  and not exists (select 1 from expected_matches m where m.transaction_id = t.id)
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
// transaction back (E7): a one-off one is added again from the match; a
// repeating one that still exists moves back to the matched date, keeping
// its current amount. Only the newest match of a repeating expected
// transaction can be undone. A repeating one deleted since is added again
// from the match, unless an earlier undo of another of its matches already
// did: that copy moves back to the matched date when it is later, so there
// is only ever one. The caller holds the account's lock and has checked edit
// rights. It reports whether there was a match.
func undoMatch(ctx context.Context, tx pgx.Tx, actor money.PersonID, txID, acct int64) (bool, error) {
	var expectedID *int64
	var desc, repeat string
	var on time.Time
	var anchor *time.Time
	var cents int64
	var automatic, later bool
	err := tx.QueryRow(ctx, `select m.expected_id, m.description, m.expected_on, m.expected_cents, m.repeat, m.repeat_anchor,
			m.automatic, `+laterMatchSQL+`
		from expected_matches m where m.transaction_id = $1 for update`, txID).
		Scan(&expectedID, &desc, &on, &cents, &repeat, &anchor, &automatic, &later)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read match: %w", err)
	}
	if later {
		return false, &ConflictError{Reason: reasonLaterMatch}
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
	} else {
		if repeat == RepeatNone {
			anchor = nil
		}
		if _, err := tx.Exec(ctx, `insert into transactions (account_id, posted_on, amount_cents, description, source, created_by, repeat, repeat_anchor)
			values ($1, $2, $3, $4, $5, $6, $7, $8)`, acct, on, cents, desc, SourceExpected, int64(actor), repeat, anchor); err != nil {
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

// The answers to the amount offer (E8).
const (
	AmountChange = "change"
	AmountKeep   = "keep"
)

// maxMatchNote is the longest note on a match, in characters.
const maxMatchNote = 500

// MatchUpdate is one person's answer to a match (E8). Acknowledge is Got it.
// Amount answers the offer for a repeating expected transaction:
// AmountChange or AmountKeep. Note sets the note, trimmed; ClearNote
// removes it, and wins over Note.
type MatchUpdate struct {
	Acknowledge bool
	Amount      *string
	Note        *string
	ClearNote   bool
}

// matchRecord is what the match.* history actions record. TransactionID is
// the matched transaction; ExpectedID the repeating expected transaction an
// amount answer is about. Answer is "changed" or "kept", Amount the
// expected amount, Note the note.
type matchRecord struct {
	TransactionID int64        `json:"transactionId"`
	ExpectedID    *int64       `json:"expectedId,omitempty"`
	Answer        string       `json:"answer,omitempty"`
	Amount        *money.Cents `json:"amountCents,omitempty"`
	Note          *string      `json:"note,omitempty"`
}

// UpdateMatch records a person's answers to the match on txID, in this
// order: Got it, the amount answer, the note. It needs edit rights on the
// account: view rights get ErrForbidden, none ErrNotFound. An answer counts
// for everyone who sees the account (design section 5).
//
// Got it on a match paid as expected is a ValidationError on "acknowledge";
// on an acknowledged match it does nothing. An amount answer needs the
// match acknowledged, here or earlier, a repeating expected transaction
// that still exists, the newest match of it, and no earlier answer:
// otherwise a ConflictError. A money-in match has nothing to answer: Got it
// or an amount answer on one is a ConflictError; a note is allowed.
// AmountChange sets that expected transaction's amount to the match's
// actual amount; AmountKeep leaves it. A transaction with no match is a
// ConflictError.
func (s *Service) UpdateMatch(ctx context.Context, actor money.PersonID, txID int64, in MatchUpdate) error {
	acct, err := accountOfTransaction(ctx, s.db, txID)
	if err != nil {
		return err
	}
	changed := false
	var expected Transaction
	err = s.writeAccount(ctx, actor, acct, RightsEdit, func(tx pgx.Tx, _ Rights) error {
		changed = false
		note, err := in.validate()
		if err != nil {
			return err
		}
		var actual, expectedCents int64
		var expectedID *int64
		var repeat string
		var acknowledged, later bool
		var answer, oldNote *string
		err = tx.QueryRow(ctx, `select t.amount_cents, m.expected_cents, m.expected_id, m.repeat,
				m.acknowledged_at is not null, m.amount_answer, m.note, `+laterMatchSQL+`
			from expected_matches m join transactions t on t.id = m.transaction_id
			where m.transaction_id = $1 and m.account_id = $2 for update of m`, txID, acct).
			Scan(&actual, &expectedCents, &expectedID, &repeat, &acknowledged, &answer, &oldNote, &later)
		if errors.Is(err, pgx.ErrNoRows) {
			return &ConflictError{Reason: "This transaction is not matched to an expected transaction."}
		}
		if err != nil {
			return fmt.Errorf("read match: %w", err)
		}
		if expectedCents > 0 && (in.Acknowledge || in.Amount != nil) {
			return &ConflictError{Reason: "Money in has nothing to answer."}
		}
		if in.Acknowledge && !acknowledged {
			if money.Within(money.Cents(actual), money.Cents(expectedCents), matchToleranceBP) {
				return &ValidationError{Field: "acknowledge", Message: "This match is paid as expected."}
			}
			if _, err := tx.Exec(ctx, `update expected_matches set acknowledged_by = $2, acknowledged_at = now()
				where transaction_id = $1`, txID, int64(actor)); err != nil {
				return fmt.Errorf("acknowledge match: %w", err)
			}
			acknowledged = true
			if err := record(ctx, tx, acct, &actor, ActionMatchAcknowledged, nil, matchRecord{TransactionID: txID}); err != nil {
				return err
			}
		}
		if in.Amount != nil {
			if err := answerAmount(ctx, tx, actor, acct, txID, *in.Amount, money.Cents(actual), acknowledged, repeat, expectedID, later, answer, &expected); err != nil {
				return err
			}
			changed = *in.Amount == AmountChange
		}
		if (in.Note != nil || in.ClearNote) && !equalPtr(note, oldNote) {
			if _, err := tx.Exec(ctx, `update expected_matches set note = $2 where transaction_id = $1`, txID, note); err != nil {
				return fmt.Errorf("set match note: %w", err)
			}
			return record(ctx, tx, acct, &actor, ActionMatchNote,
				matchRecord{TransactionID: txID, Note: oldNote}, matchRecord{TransactionID: txID, Note: note})
		}
		return nil
	})
	if err != nil {
		return err
	}
	if changed {
		// The new amount may fit a charge the old one did not (E5).
		s.matchAfterExpected(ctx, expected)
	}
	return nil
}

// answerAmount records the amount answer to the match on txID (E8) and
// sets *out to the expected transaction as it is after the answer.
func answerAmount(ctx context.Context, tx pgx.Tx, actor money.PersonID, acct, txID int64, choice string, actual money.Cents,
	acknowledged bool, repeat string, expectedID *int64, later bool, answer *string, out *Transaction) error {
	switch {
	case !acknowledged:
		return &ConflictError{Reason: "Choose Got it first."}
	case answer != nil:
		return &ConflictError{Reason: "This match is already answered."}
	case repeat == RepeatNone || expectedID == nil:
		return &ConflictError{Reason: "This expected transaction does not repeat."}
	case later:
		// Its amount would come from a charge older than the latest.
		return &ConflictError{Reason: "Answer the later match instead."}
	}
	e, err := scanTransaction(tx.QueryRow(ctx, `select `+transactionColumns+` from transactions
		where id = $1 and account_id = $2 and source = 'expected' for update`, *expectedID, acct))
	if errors.Is(err, pgx.ErrNoRows) {
		return &ConflictError{Reason: "This expected transaction does not repeat."}
	}
	if err != nil {
		return fmt.Errorf("read expected transaction: %w", err)
	}
	before, stored := e.Amount, "kept"
	if choice == AmountChange {
		stored = "changed"
		if _, err := tx.Exec(ctx, `update transactions set amount_cents = $2 where id = $1`, e.ID, int64(actual)); err != nil {
			return fmt.Errorf("change expected amount: %w", err)
		}
		e.Amount = actual
	}
	if _, err := tx.Exec(ctx, `update expected_matches set amount_answer = $2 where transaction_id = $1`, txID, stored); err != nil {
		return fmt.Errorf("answer match amount: %w", err)
	}
	*out = e
	return record(ctx, tx, acct, &actor, ActionMatchAmount,
		matchRecord{TransactionID: txID, ExpectedID: &e.ID, Amount: &before},
		matchRecord{TransactionID: txID, ExpectedID: &e.ID, Answer: stored, Amount: &e.Amount})
}

// validate checks the answer's values and returns the note to store, nil
// for none. ClearNote wins over Note.
func (in MatchUpdate) validate() (*string, error) {
	if in.Amount != nil && *in.Amount != AmountChange && *in.Amount != AmountKeep {
		return nil, &ValidationError{Field: "amount", Message: "Choose change or keep."}
	}
	if in.Note == nil || in.ClearNote {
		return nil, nil
	}
	n := strings.TrimSpace(*in.Note)
	if c := utf8.RuneCountInString(n); c < 1 || c > maxMatchNote {
		return nil, &ValidationError{Field: "note", Message: "A note is 1 to 500 characters."}
	}
	return &n, nil
}
