package accounts

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
)

// Transaction sources.
const (
	SourceSynced   = "synced"
	SourceManual   = "manual"
	SourceExpected = "expected"
)

// History actions for manually added and expected transactions.
const (
	ActionEntryAdded   = "transaction.added"
	ActionEntryChanged = "transaction.changed"
	ActionEntryRemoved = "transaction.removed"
)

const maxDescription = 200

// Transaction is one transaction of an account. Amount keeps the bank's sign:
// positive is money into the account, so on a card or loan a charge is
// negative and a payment positive. Source is synced, manual (added manually)
// or expected. An expected transaction changes no total, amount due, coverage
// or prediction. Only a synced transaction can be pending. Links are its
// links as the reader sees them; only the list readers fill them in.
type Transaction struct {
	ID          int64
	AccountID   int64
	PostedOn    time.Time
	Amount      money.Cents
	Description string
	Source      string
	Pending     bool
	// Repeat is how an expected transaction repeats: RepeatNone, RepeatMonthly
	// or RepeatYearly. Every other transaction has RepeatNone. RepeatAnchor is
	// the date a repeat counts from, so one on the 31st or on February 29
	// returns to that day after a shorter month or year; nil without a repeat.
	Repeat       string
	RepeatAnchor *time.Time
	Links        []LinkSummary
	// Match is its match to an expected transaction, nil without one; only
	// the list readers fill it in.
	Match *ExpectedMatch
	// Interest is true for an interest payment of a savings account; only the
	// list readers fill it in.
	Interest bool
	// BillDue marks a bill's due date that waits for a payment. It is shown among
	// the account's transactions as an expected one with ID 0 (billRows), and changes
	// only on its bill, which BillID and ScheduledOn name for people who can open it.
	BillDue     bool
	BillID      *int64
	ScheduledOn *time.Time
}

// EntryInput is a manually added or expected transaction. Amount keeps the
// bank's sign and is not 0.
type EntryInput struct {
	PostedOn    time.Time
	Amount      money.Cents
	Description string
	// Repeat is RepeatNone, RepeatMonthly or RepeatYearly, and only an
	// expected transaction repeats. Empty means RepeatNone when adding and
	// no change when updating.
	Repeat string
}

func (in EntryInput) validate() (EntryInput, error) {
	if in.PostedOn.IsZero() {
		return in, &ValidationError{Field: "postedOn", Message: "Enter the date."}
	}
	if in.Amount == 0 || in.Amount < -money.MaxBillCents || in.Amount > money.MaxBillCents {
		return in, &ValidationError{Field: "amountCents", Message: money.AmountRange}
	}
	in.Description = strings.TrimSpace(in.Description)
	if n := utf8.RuneCountInString(in.Description); n < 1 || n > maxDescription {
		return in, &ValidationError{Field: "description", Message: "A description is 1 to 200 characters."}
	}
	in.PostedOn = months.DateOf(in.PostedOn)
	return in, nil
}

// repeatFor checks a repeat for a transaction of source. An empty repeat
// becomes current.
func repeatFor(repeat, current, source string) (string, error) {
	if repeat == "" {
		return current, nil
	}
	switch repeat {
	case RepeatNone, RepeatMonthly, RepeatYearly:
	default:
		return "", &ValidationError{Field: "repeat", Message: "Choose none, monthly, or yearly."}
	}
	if repeat != RepeatNone && source != SourceExpected {
		return "", &ValidationError{Field: "repeat", Message: "Only expected transactions repeat."}
	}
	return repeat, nil
}

// anchorFor returns the repeat anchor of a transaction dated on with the
// given repeat. A new date or a new repeat starts counting from that date;
// otherwise cur, the transaction before the change, keeps its anchor.
func anchorFor(repeat string, on time.Time, cur *Transaction) *time.Time {
	if repeat == RepeatNone {
		return nil
	}
	if cur != nil && cur.RepeatAnchor != nil && cur.Repeat == repeat && cur.PostedOn.Equal(on) {
		return cur.RepeatAnchor
	}
	return &on
}

type entryRecord struct {
	ID          int64       `json:"id"`
	Source      string      `json:"source"`
	PostedOn    string      `json:"postedOn"`
	Amount      money.Cents `json:"amountCents"`
	Description string      `json:"description"`
	Repeat      string      `json:"repeat,omitempty"`
}

func (t Transaction) record() entryRecord {
	r := entryRecord{t.ID, t.Source, t.PostedOn.Format(time.DateOnly), t.Amount, t.Description, ""}
	if t.Repeat != RepeatNone {
		r.Repeat = t.Repeat
	}
	return r
}

// AddEntry adds a manually added transaction to a manual account. It needs edit
// rights. A synced account takes none: its transactions come from the bank.
// Link suggestions for it follow, as after a sync; their failure is logged,
// never returned.
func (s *Service) AddEntry(ctx context.Context, actor money.PersonID, accountID int64, in EntryInput) (Transaction, error) {
	t, err := s.addEntry(ctx, actor, accountID, in, SourceManual)
	if err != nil {
		return Transaction{}, err
	}
	s.suggestQuietly(ctx, t.ID)
	s.askAbout(ctx, accountID)
	return t, nil
}

func (s *Service) addEntry(ctx context.Context, actor money.PersonID, accountID int64, in EntryInput, source string) (Transaction, error) {
	var out Transaction
	err := s.writeAccount(ctx, actor, accountID, RightsEdit, func(tx pgx.Tx, _ Rights) error {
		var manual bool
		var kind string
		if err := tx.QueryRow(ctx, `select manual, kind from accounts where id = $1`, accountID).Scan(&manual, &kind); err != nil {
			return fmt.Errorf("read account %d: %w", accountID, err)
		}
		if source == SourceManual && !manual {
			return &ValidationError{Field: "accountId", Message: "Transactions of a synced account come from the bank."}
		}
		v, err := in.validate()
		if err != nil {
			return err
		}
		repeat, err := repeatFor(v.Repeat, RepeatNone, source)
		if err != nil {
			return err
		}
		v.Repeat = repeat
		if out, err = insertEntry(ctx, tx, actor, accountID, v, source); err != nil {
			return err
		}
		if source == SourceManual && paymentKind(kind) && out.Amount > 0 {
			_, _, err = pairLinkedPayment(ctx, tx, actor, out, 0)
		}
		return err
	})
	if err != nil {
		return Transaction{}, err
	}
	return out, nil
}

// insertEntry stores a validated transaction and records it. The caller holds
// the account's lock and has checked edit rights.
func insertEntry(ctx context.Context, tx pgx.Tx, actor money.PersonID, accountID int64, v EntryInput, source string) (Transaction, error) {
	out := Transaction{AccountID: accountID, PostedOn: v.PostedOn, Amount: v.Amount, Description: v.Description, Source: source, Repeat: v.Repeat}
	out.RepeatAnchor = anchorFor(v.Repeat, v.PostedOn, nil)
	if err := tx.QueryRow(ctx, `insert into transactions (account_id, posted_on, amount_cents, description, source, created_by, repeat, repeat_anchor)
		values ($1, $2, $3, $4, $5, $6, $7, $8) returning id`, accountID, v.PostedOn, int64(v.Amount), v.Description, source, int64(actor), v.Repeat, out.RepeatAnchor).
		Scan(&out.ID); err != nil {
		return Transaction{}, fmt.Errorf("add transaction: %w", err)
	}
	return out, record(ctx, tx, accountID, &actor, ActionEntryAdded, nil, out.record())
}

// AddEntryBetween adds a manually added transaction to a manual account and
// its other side to otherID: money out of the one is money into the other,
// and the other way round. It needs edit rights on both accounts, which hold
// the same currency.
//
// A manual other account gets the opposite amount on the same day, and the
// two are linked as a transfer, and as a payment when the money goes into a
// card, loan or promotion. A synced checking or savings account gets it as
// an expected transaction, which the bank's own replaces (otherside.go), unless the
// bank's is linked as the payment already: the two are then linked as a transfer. A
// synced card, loan or promotion only receives money: the transaction is
// linked to it as a payment, and the bank reports the rest. All of it is
// stored, or none.
func (s *Service) AddEntryBetween(ctx context.Context, actor money.PersonID, accountID, otherID int64, in EntryInput) (Transaction, error) {
	var out, expected Transaction
	err := fromBills(pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := lockAccountBills(ctx, tx, accountID, otherID); err != nil {
			return err
		}
		if err := lockForEdit(ctx, tx, actor, accountID, otherID); err != nil {
			return err
		}
		if accountID == otherID {
			return &ValidationError{Field: "otherAccountId", Message: "Choose another account."}
		}
		acct, err := readLinkAccount(ctx, tx, accountID)
		if err != nil {
			return err
		}
		other, err := readLinkAccount(ctx, tx, otherID)
		if err != nil {
			return err
		}
		if !acct.manual {
			return &ValidationError{Field: "accountId", Message: "Transactions of a synced account come from the bank."}
		}
		if acct.currency != other.currency {
			return &ValidationError{Field: "otherAccountId", Message: "Choose an account in the same currency."}
		}
		v, err := in.validate()
		if err != nil {
			return err
		}
		if v.Repeat, err = repeatFor(v.Repeat, RepeatNone, SourceManual); err != nil {
			return err
		}
		if !other.manual && v.Amount > 0 && paymentKind(other.kind) {
			return &ValidationError{Field: "otherAccountId", Message: "Money from a synced card, loan or promotion comes from the bank."}
		}
		if out, err = insertEntry(ctx, tx, actor, accountID, v, SourceManual); err != nil {
			return err
		}
		switch {
		case other.manual:
			opposite := v
			opposite.Amount = -v.Amount
			half, err := insertEntry(ctx, tx, actor, otherID, opposite, SourceManual)
			if err != nil {
				return err
			}
			if err := s.linkSides(ctx, tx, actor, out, half, false); err != nil {
				return err
			}
		case paymentKind(other.kind):
			if err := s.linkPaymentTx(ctx, tx, actor, out.ID, accountID, otherID, nil, false); err != nil {
				return err
			}
		default:
			paired := false
			if v.Amount > 0 && paymentKind(acct.kind) {
				if out, paired, err = pairLinkedPayment(ctx, tx, actor, out, otherID); err != nil {
					return err
				}
			}
			if !paired {
				if expected, err = insertOtherSide(ctx, tx, actor, otherID, out); err != nil {
					return err
				}
			}
		}
		filled := []Transaction{out}
		if err := s.fillLinks(ctx, tx, actor, filled); err != nil {
			return err
		}
		out = filled[0]
		return nil
	}))
	if err != nil {
		return Transaction{}, err
	}
	s.followSplitsQuietly(ctx, ofAccounts, []int64{accountID, otherID})
	if expected.ID != 0 {
		// The bank may have reported it already.
		s.matchAfterExpected(ctx, expected)
		s.askAbout(ctx, accountID)
	}
	return out, nil
}

// Around the day that a person types for a payment from a named account, how far the
// bank's record can be: a bank posts on or after the day a person pays.
const (
	recordDaysAfter  = expectedDays
	recordDaysBefore = transferDays
)

// pairLinkedPayment pairs a manually added payment into a manual card, loan or
// promotion with the payment linked to that account, as LinkPayment does the
// other way round: one that is in no transfer pair. The account then counts the payment
// once, whichever is entered first.
//
// from is the account the person says it is from. The payment is then one from there,
// posted up to recordDaysAfter after the typed day or recordDaysBefore before it. One
// that counts for the typed amount comes first, the nearest day and then the lower ID.
// Else it is the only one within nearBP of that amount, in one currency, and the typed
// payment gets its amount. With 0 for no account it is the only one of the typed amount
// from any account, at most transferDays apart.
//
// The pair takes the payment link's automatic flag. It needs edit rights on the payment's
// account; without them the entry stays unpaired. What stays unpaired is a question for a
// person (askAbout). It returns the entry as it is now, and
// whether it paired.
func pairLinkedPayment(ctx context.Context, tx pgx.Tx, actor money.PersonID, in Transaction, from int64) (Transaction, bool, error) {
	type match struct {
		ID, Acct  int64
		Automatic bool
		Counted   money.Cents
	}
	after, before := transferDays, transferDays
	if from != 0 {
		after, before = recordDaysAfter, recordDaysBefore
	}
	rows, err := tx.Query(ctx, `select t.id, t.account_id, pl.automatic, pl.counted_cents from payment_links pl join transactions t on t.id = pl.transaction_id
		where pl.target_account_id = $1 and t.posted_on - $3::date between -$5::int and $4::int and $6::bigint in (0, t.account_id)
		  and not exists (select 1 from transfer_pairs p where p.out_transaction_id = t.id or p.in_transaction_id = t.id)
		order by pl.counted_cents <> $2, abs(t.posted_on - $3::date), t.id`, in.AccountID, int64(in.Amount), in.PostedOn, after, before, from)
	if err != nil {
		return in, false, fmt.Errorf("find the linked payment: %w", err)
	}
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[match])
	if err != nil {
		return in, false, fmt.Errorf("find the linked payment: %w", err)
	}
	exact := slices.DeleteFunc(slices.Clone(found), func(m match) bool { return m.Counted != in.Amount })
	var m match
	switch {
	case len(exact) == 1 || len(exact) > 1 && from != 0:
		m = exact[0]
	case len(exact) == 0 && from != 0:
		nearly := slices.DeleteFunc(found, func(m match) bool { return !near(in.Amount, -m.Counted) })
		if len(nearly) != 1 {
			return in, false, nil
		}
		if one, err := sameCurrency(ctx, tx, nearly[0].Acct, in.AccountID); err != nil || !one {
			return in, false, err
		}
		m = nearly[0]
	default:
		return in, false, nil
	}
	// Pairing writes on the payment's account, so it needs edit rights there
	// too. Without them the entry stays unpaired.
	have, err := rightsOn(ctx, tx, actor, m.Acct)
	if errors.Is(err, ErrNotFound) || (err == nil && !have.atLeast(RightsEdit)) {
		return in, false, nil
	}
	if err != nil {
		return in, false, err
	}
	if in, err = followOtherSide(ctx, tx, &actor, in, -m.Counted); err != nil {
		return in, false, err
	}
	return in, true, pairTransfer(ctx, tx, actor, m.ID, m.Acct, in.ID, in.AccountID, m.Automatic)
}

// UpdateEntry changes a manually added or expected transaction. It needs edit
// rights on its account. A synced transaction is never changed. A transaction
// linked to a bill, a payment or a transfer, or matched to an expected
// transaction, must be unlinked first: a ConflictError. An expected deposit does
// not become money out, and expected money out does not start to repeat, since
// either is a bill: a ValidationError. The expected other side of a manually added
// one changes with it.
func (s *Service) UpdateEntry(ctx context.Context, actor money.PersonID, txID int64, in EntryInput) (Transaction, error) {
	var out Transaction
	var other *Transaction
	err := s.writeEntry(ctx, actor, txID, func(tx pgx.Tx, cur Transaction) error {
		v, err := in.validate()
		if err != nil {
			return err
		}
		repeat, err := repeatFor(v.Repeat, cur.Repeat, cur.Source)
		if err != nil {
			return err
		}
		if cur.Source == SourceExpected && cur.Amount > 0 && v.Amount < 0 {
			return &ValidationError{Field: "amountCents", Message: "Add money out as a new expected transaction."}
		}
		if cur.Source == SourceExpected && v.Amount < 0 && repeat != RepeatNone && cur.Repeat == RepeatNone {
			return &ValidationError{Field: "repeat", Message: "To repeat money out, add it as a new expected transaction."}
		}
		out = cur
		out.PostedOn, out.Amount, out.Description, out.Repeat = v.PostedOn, v.Amount, v.Description, repeat
		out.RepeatAnchor = anchorFor(repeat, v.PostedOn, &cur)
		if out.record() == cur.record() {
			return nil
		}
		if _, err := tx.Exec(ctx, `update transactions set posted_on = $2, amount_cents = $3, description = $4, repeat = $5, repeat_anchor = $6 where id = $1`,
			txID, v.PostedOn, int64(v.Amount), v.Description, repeat, out.RepeatAnchor); err != nil {
			return fmt.Errorf("change transaction: %w", err)
		}
		if err := record(ctx, tx, cur.AccountID, &actor, ActionEntryChanged, cur.record(), out.record()); err != nil {
			return err
		}
		if other, err = otherSideOf(ctx, tx, actor, txID); err != nil || other == nil {
			return err
		}
		before := other.record()
		other.RepeatAnchor = anchorFor(other.Repeat, v.PostedOn, other)
		other.PostedOn, other.Amount, other.Description = v.PostedOn, -v.Amount, v.Description
		if _, err := tx.Exec(ctx, `update transactions set posted_on = $2, amount_cents = $3, description = $4, repeat_anchor = $5 where id = $1`,
			other.ID, other.PostedOn, int64(other.Amount), other.Description, other.RepeatAnchor); err != nil {
			return fmt.Errorf("change the other side: %w", err)
		}
		return record(ctx, tx, other.AccountID, &actor, ActionEntryChanged, before, other.record())
	})
	if err != nil {
		return Transaction{}, err
	}
	if out.Source == SourceExpected {
		s.matchAfterExpected(ctx, out)
	}
	if other != nil {
		s.matchAfterExpected(ctx, *other)
	}
	if out.Source == SourceManual {
		s.askAbout(ctx, out.AccountID)
	}
	return out, nil
}

// DeleteEntry removes a manually added or expected transaction. It needs edit
// rights on its account. A synced transaction is never removed this way. A
// transaction linked to a bill, a payment or a transfer must be unlinked
// first: a ConflictError. The expected other side of a manually added one goes
// with it.
func (s *Service) DeleteEntry(ctx context.Context, actor money.PersonID, txID int64) error {
	return s.writeEntry(ctx, actor, txID, func(tx pgx.Tx, cur Transaction) error {
		other, err := otherSideOf(ctx, tx, actor, txID)
		if err != nil {
			return err
		}
		if other != nil {
			if _, err := closeExpected(ctx, tx, *other); err != nil {
				return err
			}
			if err := record(ctx, tx, other.AccountID, &actor, ActionEntryRemoved, other.record(), nil); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `delete from transactions where id = $1`, txID); err != nil {
			return fmt.Errorf("remove transaction: %w", err)
		}
		return record(ctx, tx, cur.AccountID, &actor, ActionEntryRemoved, cur.record(), nil)
	})
}

// writeEntry runs fn on a manually added or expected transaction, holding its
// account's lock, after checking edit rights. A missing transaction, or one
// the actor cannot see, is ErrNotFound. A synced one is a ValidationError. A
// linked one is a ConflictError: changing it would leave the link's record
// wrong.
func (s *Service) writeEntry(ctx context.Context, actor money.PersonID, txID int64, fn func(tx pgx.Tx, cur Transaction) error) error {
	acct, err := accountOfTransaction(ctx, s.db, txID)
	if err != nil {
		return err
	}
	return s.writeAccount(ctx, actor, acct, RightsEdit, func(tx pgx.Tx, _ Rights) error {
		cur, err := scanTransaction(tx.QueryRow(ctx, `select `+transactionColumns+` from transactions where id = $1 and account_id = $2`, txID, acct))
		if errors.Is(err, pgx.ErrNoRows) {
			// It went while we waited for the lock.
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read transaction %d: %w", txID, err)
		}
		if cur.Source == SourceSynced {
			return &ValidationError{Field: "transactionId", Message: "Synced transactions cannot be changed."}
		}
		var linked bool
		if err := tx.QueryRow(ctx, `select exists (select 1 from bill_links where transaction_id = $1)
			or exists (select 1 from payment_links where transaction_id = $1)
			or exists (select 1 from transfer_pairs where out_transaction_id = $1 or in_transaction_id = $1)
			or exists (select 1 from expected_matches where transaction_id = $1)`, txID).Scan(&linked); err != nil {
			return fmt.Errorf("check links: %w", err)
		}
		if linked {
			return &ConflictError{Reason: "Unlink this transaction first."}
		}
		return fn(tx, cur)
	})
}

const transactionColumns = `id, account_id, posted_on, amount_cents, description, source, pending, repeat, repeat_anchor`

func scanTransaction(row pgx.Row) (Transaction, error) {
	var t Transaction
	var amount int64
	err := row.Scan(&t.ID, &t.AccountID, &t.PostedOn, &amount, &t.Description, &t.Source, &t.Pending, &t.Repeat, &t.RepeatAnchor)
	t.Amount = money.Cents(amount)
	return t, err
}

// Transactions lists an account's transactions, newest first: synced,
// pending, manually added and expected, each with its Source and its links as
// the actor sees them. Among them are the due dates of billRows, each last on its
// day. since, when set, keeps only those posted on or after that day. Anyone who can see
// the account can read them.
func (s *Service) Transactions(ctx context.Context, actor money.PersonID, accountID int64, since *time.Time) ([]Transaction, error) {
	var out []Transaction
	err := s.readAccount(ctx, actor, accountID, RightsView, func(tx pgx.Tx, _ Rights) (err error) {
		if out, err = listTransactions(ctx, tx, accountID, since, nil, nil, 0); err != nil {
			return err
		}
		if err := s.fillMatches(ctx, tx, actor, out); err != nil {
			return err
		}
		if err := fillInterest(ctx, tx, accountID, out); err != nil {
			return err
		}
		if err := s.fillLinks(ctx, tx, actor, out); err != nil {
			return err
		}
		due, err := s.billRows(ctx, tx, actor, accountID)
		if err != nil {
			return err
		}
		if since != nil {
			due = slices.DeleteFunc(due, func(t Transaction) bool { return t.PostedOn.Before(months.DateOf(*since)) })
		}
		out = mergeRows(out, due)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
