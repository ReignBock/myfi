package accounts

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
)

// Transaction sources.
const (
	SourceSynced   = "synced"
	SourceManual   = "manual"
	SourceExpected = "expected"
)

// History actions for hand-entered and expected transactions.
const (
	ActionEntryAdded   = "transaction.added"
	ActionEntryChanged = "transaction.changed"
	ActionEntryRemoved = "transaction.removed"
)

const maxDescription = 200

// Transaction is one transaction of an account. Amount keeps the bank's sign:
// positive is money into the account, so on a card or loan a charge is
// negative and a payment positive. Source is synced, manual (entered by hand)
// or expected. An expected transaction changes no total, amount due, coverage
// or prediction. Only a synced transaction can be pending.
type Transaction struct {
	ID          int64
	AccountID   int64
	PostedOn    time.Time
	Amount      money.Cents
	Description string
	Source      string
	Pending     bool
}

// EntryInput is a hand-entered or expected transaction. Amount keeps the
// bank's sign and is not 0.
type EntryInput struct {
	PostedOn    time.Time
	Amount      money.Cents
	Description string
}

func (in EntryInput) validate() (EntryInput, error) {
	if in.PostedOn.IsZero() {
		return in, &ValidationError{Field: "postedOn", Message: "Enter the date."}
	}
	if in.Amount == 0 || in.Amount < -money.MaxBillCents || in.Amount > money.MaxBillCents {
		return in, &ValidationError{Field: "amountCents", Message: "Enter an amount from $0.01 to $999,999,999.99."}
	}
	in.Description = strings.TrimSpace(in.Description)
	if n := utf8.RuneCountInString(in.Description); n < 1 || n > maxDescription {
		return in, &ValidationError{Field: "description", Message: "A description is 1 to 200 characters."}
	}
	in.PostedOn = dateOf(in.PostedOn)
	return in, nil
}

type entryRecord struct {
	ID          int64       `json:"id"`
	Source      string      `json:"source"`
	PostedOn    string      `json:"postedOn"`
	Amount      money.Cents `json:"amountCents"`
	Description string      `json:"description"`
}

func (t Transaction) record() entryRecord {
	return entryRecord{t.ID, t.Source, t.PostedOn.Format("2006-01-02"), t.Amount, t.Description}
}

// AddEntry adds a hand-entered transaction to a manual account. It needs edit
// rights. A synced account takes none: its transactions come from the bank.
// Link suggestions for it follow, as after a sync; their failure is logged,
// never returned.
func (s *Service) AddEntry(ctx context.Context, actor money.PersonID, accountID int64, in EntryInput) (Transaction, error) {
	t, err := s.addEntry(ctx, actor, accountID, in, SourceManual)
	if err != nil {
		return Transaction{}, err
	}
	s.suggestQuietly(ctx, t.ID, 0)
	return t, nil
}

func (s *Service) addEntry(ctx context.Context, actor money.PersonID, accountID int64, in EntryInput, source string) (Transaction, error) {
	var out Transaction
	err := s.writeAccount(ctx, actor, accountID, RightsEdit, func(tx pgx.Tx, _ Rights) error {
		var manual bool
		if err := tx.QueryRow(ctx, `select manual from accounts where id = $1`, accountID).Scan(&manual); err != nil {
			return fmt.Errorf("read account %d: %w", accountID, err)
		}
		if source == SourceManual && !manual {
			return &ValidationError{Field: "accountId", Message: "Transactions of a synced account come from the bank."}
		}
		v, err := in.validate()
		if err != nil {
			return err
		}
		out = Transaction{AccountID: accountID, PostedOn: v.PostedOn, Amount: v.Amount, Description: v.Description, Source: source}
		if err := tx.QueryRow(ctx, `insert into transactions (account_id, posted_on, amount_cents, description, source, created_by)
			values ($1, $2, $3, $4, $5, $6) returning id`, accountID, v.PostedOn, int64(v.Amount), v.Description, source, int64(actor)).
			Scan(&out.ID); err != nil {
			return fmt.Errorf("add transaction: %w", err)
		}
		return record(ctx, tx, accountID, &actor, ActionEntryAdded, nil, out.record())
	})
	if err != nil {
		return Transaction{}, err
	}
	return out, nil
}

// UpdateEntry changes a hand-entered or expected transaction. It needs edit
// rights on its account. A synced transaction is never changed. A transaction
// linked to a bill, a payment or a transfer must be unlinked first: a
// ConflictError.
func (s *Service) UpdateEntry(ctx context.Context, actor money.PersonID, txID int64, in EntryInput) (Transaction, error) {
	var out Transaction
	err := s.writeEntry(ctx, actor, txID, func(tx pgx.Tx, cur Transaction) error {
		v, err := in.validate()
		if err != nil {
			return err
		}
		out = cur
		out.PostedOn, out.Amount, out.Description = v.PostedOn, v.Amount, v.Description
		if out == cur {
			return nil
		}
		if _, err := tx.Exec(ctx, `update transactions set posted_on = $2, amount_cents = $3, description = $4 where id = $1`,
			txID, v.PostedOn, int64(v.Amount), v.Description); err != nil {
			return fmt.Errorf("change transaction: %w", err)
		}
		return record(ctx, tx, cur.AccountID, &actor, ActionEntryChanged, cur.record(), out.record())
	})
	if err != nil {
		return Transaction{}, err
	}
	return out, nil
}

// DeleteEntry removes a hand-entered or expected transaction. It needs edit
// rights on its account. A synced transaction is never removed this way. A
// transaction linked to a bill, a payment or a transfer must be unlinked
// first: a ConflictError.
func (s *Service) DeleteEntry(ctx context.Context, actor money.PersonID, txID int64) error {
	return s.writeEntry(ctx, actor, txID, func(tx pgx.Tx, cur Transaction) error {
		if _, err := tx.Exec(ctx, `delete from transactions where id = $1`, txID); err != nil {
			return fmt.Errorf("remove transaction: %w", err)
		}
		return record(ctx, tx, cur.AccountID, &actor, ActionEntryRemoved, cur.record(), nil)
	})
}

// writeEntry runs fn on a hand-entered or expected transaction, holding its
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
			or exists (select 1 from transfer_pairs where out_transaction_id = $1 or in_transaction_id = $1)`, txID).Scan(&linked); err != nil {
			return fmt.Errorf("check links: %w", err)
		}
		if linked {
			return &ConflictError{Reason: "Unlink this transaction first."}
		}
		return fn(tx, cur)
	})
}

const transactionColumns = `id, account_id, posted_on, amount_cents, description, source, pending`

func scanTransaction(row pgx.Row) (Transaction, error) {
	var t Transaction
	var amount int64
	err := row.Scan(&t.ID, &t.AccountID, &t.PostedOn, &amount, &t.Description, &t.Source, &t.Pending)
	t.Amount = money.Cents(amount)
	return t, err
}

// Transactions lists an account's transactions, newest first: synced,
// pending, hand-entered and expected, each with its Source. since, when set,
// keeps only those posted on or after that day. Anyone who can see the
// account can read them.
func (s *Service) Transactions(ctx context.Context, actor money.PersonID, accountID int64, since *time.Time) ([]Transaction, error) {
	var from *time.Time
	if since != nil {
		d := dateOf(*since)
		from = &d
	}
	out := []Transaction{}
	err := s.readAccount(ctx, actor, accountID, RightsView, func(tx pgx.Tx, _ Rights) error {
		rows, err := tx.Query(ctx, `select `+transactionColumns+` from transactions
			where account_id = $1 and ($2::date is null or posted_on >= $2)
			order by posted_on desc, id desc`, accountID, from)
		if err != nil {
			return fmt.Errorf("list transactions: %w", err)
		}
		got, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Transaction, error) { return scanTransaction(r) })
		if err != nil {
			return fmt.Errorf("list transactions: %w", err)
		}
		out = append(out, got...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
