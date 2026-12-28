package accounts

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
)

// shareRecord is how a share appears in the history.
type shareRecord struct {
	PersonID money.PersonID `json:"personId"`
	Rights   Rights         `json:"rights"`
}

// Share gives person view or edit rights on an account, or removes them when
// r is empty. Only the owner shares. The person must exist, must still have
// access, and must not be the owner. A person who loses edit rights has the
// account cleared as the one their own bills are paid from.
func (s *Service) Share(ctx context.Context, actor money.PersonID, id int64, person money.PersonID, r Rights) error {
	return s.writePaying(ctx, actor, id, RightsOwner, func(tx pgx.Tx, _ Rights) error {
		if r != "" && r != RightsView && r != RightsEdit {
			return &ValidationError{Field: "rights", Message: "Choose view or edit."}
		}
		var prev *string
		err := tx.QueryRow(ctx, `select rights from account_shares where account_id = $1 and person_id = $2`,
			id, int64(person)).Scan(&prev)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("read share: %w", err)
		}
		var before any
		if prev != nil {
			before = shareRecord{person, Rights(*prev)}
		}
		if r == "" {
			if prev == nil {
				return nil
			}
			if _, err := tx.Exec(ctx, `delete from account_shares where account_id = $1 and person_id = $2`, id, int64(person)); err != nil {
				return fmt.Errorf("remove share: %w", err)
			}
			if err := record(ctx, tx, id, &actor, ActionShareRemoved, before, nil); err != nil {
				return err
			}
			if err := clearBillAccounts(ctx, tx, id); err != nil {
				return err
			}
			return clearMovedDefaults(ctx, tx, actor, id)
		}
		if person == actor {
			return &ValidationError{Field: "person", Message: "You own this account already."}
		}
		var ok bool
		if err := tx.QueryRow(ctx, `select exists (select 1 from people where id = $1 and access_removed_at is null)`,
			int64(person)).Scan(&ok); err != nil {
			return fmt.Errorf("check person: %w", err)
		}
		if !ok {
			return &ValidationError{Field: "person", Message: "Choose a person from the list."}
		}
		if prev != nil && Rights(*prev) == r {
			return nil
		}
		if _, err := tx.Exec(ctx, `insert into account_shares (account_id, person_id, rights) values ($1, $2, $3)
			on conflict (account_id, person_id) do update set rights = excluded.rights`, id, int64(person), string(r)); err != nil {
			return fmt.Errorf("set share: %w", err)
		}
		if err := record(ctx, tx, id, &actor, ActionShareSet, before, shareRecord{person, r}); err != nil {
			return err
		}
		if err := clearBillAccounts(ctx, tx, id); err != nil {
			return err
		}
		return clearMovedDefaults(ctx, tx, actor, id)
	})
}

// clearBillAccounts clears the account from the bills whose owner cannot edit
// it, after a change to who can: a bill is never paid from an account its owner
// does not see. writePaying has locked the bills.
func clearBillAccounts(ctx context.Context, tx pgx.Tx, accountID int64) error {
	if err := keepBillCurrency(ctx, tx, accountID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update bills b set paid_from_account_id = null, revision = b.revision + 1 from accounts a
		where a.id = $1 and b.paid_from_account_id = a.id and b.owner_id <> a.owner_id
		  and (a.hidden or not exists (select 1 from account_shares s
			where s.account_id = a.id and s.person_id = b.owner_id and s.rights = $2))`, accountID, string(RightsEdit)); err != nil {
		return fmt.Errorf("clear bill paying accounts: %w", err)
	}
	return nil
}

// keepBillCurrency gives what is paid of the private bills paid from an account
// that account's currency, before they lose the account.
func keepBillCurrency(ctx context.Context, tx pgx.Tx, accountID int64) error {
	a, err := readLinkAccount(ctx, tx, accountID)
	if err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `select b.id from bills b where b.paid_from_account_id = $1 and b.account_id is null
		and not exists (select 1 from bill_splits sp where sp.bill_id = b.id and sp.ended_on is null)`, accountID)
	if err != nil {
		return fmt.Errorf("list bills of account %d: %w", accountID, err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return fmt.Errorf("list bills of account %d: %w", accountID, err)
	}
	return bills.KeepCurrency(ctx, tx, a.currency, ids...)
}

// Comment is a note on a transaction.
type Comment struct {
	ID            int64
	TransactionID int64
	PersonID      money.PersonID
	PersonName    string
	Body          string
	At            time.Time
}

const maxComment = 500

// accountOfTransaction returns the account a transaction belongs to. It does
// not check rights: callers must go on to check them on the account, and
// answer ErrNotFound for both a missing transaction and a hidden one.
func accountOfTransaction(ctx context.Context, q querier, txID int64) (int64, error) {
	var acct int64
	err := q.QueryRow(ctx, `select account_id from transactions where id = $1`, txID).Scan(&acct)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("find transaction %d: %w", txID, err)
	}
	return acct, nil
}

// Comment adds a comment to a transaction. Anyone with view rights on the
// transaction's account can comment.
func (s *Service) Comment(ctx context.Context, actor money.PersonID, txID int64, body string) (Comment, error) {
	body = strings.TrimSpace(body)
	var c Comment
	acct, err := accountOfTransaction(ctx, s.db, txID)
	if err != nil {
		return c, err
	}
	err = s.writeAccount(ctx, actor, acct, RightsView, func(tx pgx.Tx, _ Rights) error {
		// The transaction may have gone while we waited for the lock.
		if got, err := accountOfTransaction(ctx, tx, txID); err != nil || got != acct {
			return ErrNotFound
		}
		if n := utf8.RuneCountInString(body); n < 1 || n > maxComment {
			return &ValidationError{Field: "body", Message: "A comment is 1 to 500 characters."}
		}
		var person string
		if err := tx.QueryRow(ctx, `select display_name from people where id = $1`, int64(actor)).Scan(&person); err != nil {
			return fmt.Errorf("read person: %w", err)
		}
		c = Comment{TransactionID: txID, PersonID: actor, PersonName: person, Body: body}
		if err := tx.QueryRow(ctx, `insert into transaction_comments (transaction_id, person_id, body, at)
			values ($1, $2, $3, $4) returning id, at`, txID, int64(actor), body, s.now()).Scan(&c.ID, &c.At); err != nil {
			return fmt.Errorf("add comment: %w", err)
		}
		// The record names the transaction, not the comment text.
		var desc string
		if err := tx.QueryRow(ctx, `select description from transactions where id = $1`, txID).Scan(&desc); err != nil {
			return fmt.Errorf("read transaction: %w", err)
		}
		return record(ctx, tx, acct, &actor, ActionCommentAdded, nil, commentedRecord{TransactionID: txID, Description: desc})
	})
	if err != nil {
		return Comment{}, err
	}
	return c, nil
}

// Comments lists a transaction's comments, oldest first, for anyone with view
// rights on its account.
func (s *Service) Comments(ctx context.Context, actor money.PersonID, txID int64) ([]Comment, error) {
	acct, err := accountOfTransaction(ctx, s.db, txID)
	if err != nil {
		return nil, err
	}
	var out []Comment
	err = s.readAccount(ctx, actor, acct, RightsView, func(tx pgx.Tx, _ Rights) error {
		rows, err := tx.Query(ctx, `select c.id, c.transaction_id, c.person_id, p.display_name, c.body, c.at
			from transaction_comments c join people p on p.id = c.person_id
			join transactions t on t.id = c.transaction_id
			where c.transaction_id = $1 and t.account_id = $2 order by c.id`, txID, acct)
		if err != nil {
			return fmt.Errorf("list comments: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var c Comment
			var pid int64
			if err := rows.Scan(&c.ID, &c.TransactionID, &pid, &c.PersonName, &c.Body, &c.At); err != nil {
				return fmt.Errorf("scan comment: %w", err)
			}
			c.PersonID = money.PersonID(pid)
			out = append(out, c)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// clearMovedDefaults clears the account as the default paying account of
// every panel it is no longer in, after a sharing change moved it to the
// panel of its new members, and records budget.default there. The owner, the
// actor, was a member of each such panel. A default left behind would come
// back unseen if the sharing changed back.
func clearMovedDefaults(ctx context.Context, tx pgx.Tx, actor money.PersonID, accountID int64) error {
	set, err := membersOfAccount(ctx, tx, accountID)
	if err != nil {
		return err
	}
	return clearDefaults(ctx, tx, actor, accountID, memberIDs(set))
}

// clearDefaults clears the account as the default paying account of every
// panel but the one of keep (nil keeps none) and records budget.default in
// each. Hiding an account clears it everywhere, so unhiding does not bring
// a default back unseen.
func clearDefaults(ctx context.Context, tx pgx.Tx, actor money.PersonID, accountID int64, keep []int64) error {
	var left [][]int64
	err := func() error {
		rows, err := tx.Query(ctx, `update budgets set default_account_id = null
			where default_account_id = $1 and ($2::bigint[] is null or members <> $2) returning members`, accountID, keep)
		if err != nil {
			return err
		}
		left, err = pgx.CollectRows(rows, pgx.RowTo[[]int64])
		return err
	}()
	if err != nil {
		return fmt.Errorf("clear default paying accounts: %w", err)
	}
	for _, m := range left {
		members := make([]money.PersonID, len(m))
		for i, p := range m {
			members[i] = money.PersonID(p)
		}
		if err := recordBudget(ctx, tx, members, actor, ActionBudgetDefault, defaultRecord{&accountID}, defaultRecord{nil}); err != nil {
			return err
		}
	}
	return nil
}
