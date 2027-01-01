package accounts

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/simplefin"
)

// knownAccount is one of the connection's account rows.
type knownAccount struct {
	id       int64
	removed  bool
	currency string
}

// apply writes one response in one transaction. It locks the connection row,
// then every account row of the connection in ID order. When the connection
// was disconnected, or its owner lost access, while the request ran, it
// writes nothing and returns errStopped. Removed accounts are skipped: never
// made again, never updated.
func (s *Service) apply(ctx context.Context, db *pgxpool.Conn, c connState, w window, set simplefin.Set, now time.Time,
	after func(pgx.Tx, outcome) error) (outcome, error) {
	var o outcome
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		o = outcome{}
		owner, known, err := lockSynced(ctx, tx, c.id)
		if err != nil {
			return err
		}
		for _, a := range set.Accounts {
			for _, t := range a.Transactions {
				// Only a transaction inside the window shows there is history
				// there; a bank may send others.
				if !t.Pending && !t.Posted.Before(w.start) && t.Posted.Before(w.end) {
					o.posted++
				}
			}
		}
		if err := storeAccounts(ctx, tx, c.id, owner, set, known); err != nil {
			return err
		}
		wasPending := map[string]bool{}
		if w.pending {
			if wasPending, err = dropPending(ctx, tx, set, known); err != nil {
				return err
			}
		}
		held := heldAccounts(set)
		for _, a := range set.Accounts {
			k := known[a.ID]
			if k.removed {
				continue
			}
			// An account with an error may report a stale balance: keep its
			// last balance and last synced time.
			if !held(a) {
				if err := s.storeBalance(ctx, tx, k.id, a, now); err != nil {
					return err
				}
			}
			for _, t := range a.Transactions {
				if t.ID == "" || t.Pending && !w.pending {
					continue
				}
				if err := s.storeSynced(ctx, tx, k.id, t, wasPending, now, &o); err != nil {
					return err
				}
			}
		}
		if err := s.applyErrors(ctx, tx, c.id, set, known, now, &o); err != nil {
			return err
		}
		if err := after(tx, o); err != nil {
			return fmt.Errorf("update sync state: %w", err)
		}
		return nil
	})
	o.applied = err == nil
	return o, err
}

// lockSynced locks a connection and then its accounts, in ID order. It returns the
// connection's owner and its accounts by their SimpleFIN ID. A connection that may not
// sync any more is errStopped.
func lockSynced(ctx context.Context, tx pgx.Tx, connID int64) (owner int64, known map[string]knownAccount, err error) {
	var disconnected, accessRemoved bool
	if err := tx.QueryRow(ctx, `select c.person_id, c.disconnected_at is not null, p.access_removed_at is not null
		from simplefin_connections c join people p on p.id = c.person_id
		where c.id = $1 for no key update of c for share of p`, connID).Scan(&owner, &disconnected, &accessRemoved); err != nil {
		return 0, nil, fmt.Errorf("lock connection %d: %w", connID, err)
	}
	if disconnected || accessRemoved {
		return 0, nil, errStopped
	}
	known = map[string]knownAccount{}
	if err := collect(ctx, tx, `select id, simplefin_id, removed_at is not null, currency from accounts
		where connection_id = $1 order by id for update`, connID, func(r pgx.Rows) error {
		var k knownAccount
		var sfID string
		err := r.Scan(&k.id, &sfID, &k.removed, &k.currency)
		known[sfID] = k
		return err
	}); err != nil {
		return 0, nil, fmt.Errorf("lock accounts: %w", err)
	}
	return owner, known, nil
}

// storeAccounts brings the names, banks and currencies of the connection's accounts in
// line with the response, and makes those that are new, which it adds to known.
func storeAccounts(ctx context.Context, tx pgx.Tx, connID, owner int64, set simplefin.Set, known map[string]knownAccount) error {
	banks, sites := map[string]string{}, map[string]*string{}
	for _, b := range set.Connections {
		banks[b.ID] = b.Name
		sites[b.ID] = bankSite(b.OrgURL)
	}
	for _, a := range set.Accounts {
		bank := cmp.Or(banks[a.ConnID], a.ConnID, "SimpleFIN")
		currency := cmp.Or(a.Currency, "USD")
		if k, ok := known[a.ID]; ok {
			if k.removed {
				continue
			}
			if _, err := tx.Exec(ctx, `update accounts set name = $2, bank_name = $3, currency = $4,
					bank_site = coalesce($5, bank_site)
				where id = $1 and (name, bank_name, currency, bank_site) is distinct from ($2, $3, $4, coalesce($5, bank_site))`,
				k.id, a.Name, bank, currency, sites[a.ConnID]); err != nil {
				return fmt.Errorf("update account %d: %w", k.id, err)
			}
			continue
		}
		kind := guessKind(a.Name, a.Balance)
		var id int64
		if err := tx.QueryRow(ctx, `insert into accounts (owner_id, connection_id, simplefin_id, bank_name, name, kind, kind_confirmed, currency, bank_site)
			values ($1, $2, $3, $4, $5, $6, false, $7, $8) returning id`, owner, connID, a.ID, bank, a.Name, kind, currency, sites[a.ConnID]).Scan(&id); err != nil {
			return fmt.Errorf("create synced account: %w", err)
		}
		if err := record(ctx, tx, id, nil, ActionCreated, nil, syncedRecord{a.Name, kind, bank}); err != nil {
			return err
		}
		known[a.ID] = knownAccount{id: id}
	}
	return nil
}

// dropPending deletes the pending transactions of each account in the response, which
// replaces them as a whole. An account missing from the response keeps its own. It
// returns which were there, by pendingKey: one seen again does not count as added.
func dropPending(ctx context.Context, tx pgx.Tx, set simplefin.Set, known map[string]knownAccount) (map[string]bool, error) {
	present := []int64{}
	for _, a := range set.Accounts {
		if k := known[a.ID]; !k.removed {
			present = append(present, k.id)
		}
	}
	was := map[string]bool{}
	if err := collect(ctx, tx, `delete from transactions where account_id = any($1) and pending
		returning account_id, simplefin_id`, present, func(r pgx.Rows) error {
		var acct int64
		var sfID string
		err := r.Scan(&acct, &sfID)
		was[pendingKey(acct, sfID)] = true
		return err
	}); err != nil {
		return nil, fmt.Errorf("delete pending transactions: %w", err)
	}
	return was, nil
}

// storeBalance stores the balance of today that the bank reports for an account.
func (s *Service) storeBalance(ctx context.Context, tx pgx.Tx, accountID int64, a simplefin.Account, now time.Time) error {
	if _, err := tx.Exec(ctx, `insert into account_balances (account_id, day, balance_cents, available_cents)
		values ($1, $2, $3, $4)
		on conflict (account_id, day) do update set balance_cents = excluded.balance_cents, available_cents = excluded.available_cents`,
		accountID, s.dayOf(now), int64(a.Balance), centsPtr(a.Available)); err != nil {
		return fmt.Errorf("store balance: %w", err)
	}
	if _, err := tx.Exec(ctx, `update accounts set last_synced_at = $2 where id = $1`, accountID, now); err != nil {
		return fmt.Errorf("store last synced: %w", err)
	}
	return nil
}

// storeSynced stores one transaction of a bank, and counts it in o when it is new or
// changed. wasPending are the pending ones that dropPending deleted.
func (s *Service) storeSynced(ctx context.Context, tx pgx.Tx, accountID int64, t simplefin.Transaction, wasPending map[string]bool, now time.Time, o *outcome) error {
	if t.Pending {
		tag, err := tx.Exec(ctx, `insert into transactions (account_id, simplefin_id, posted_on, amount_cents, description, pending, source, created_at)
			values ($1, $2, $3, $4, $5, true, 'synced', $6) on conflict (account_id, simplefin_id) do nothing`,
			accountID, t.ID, s.dayOf(now), int64(t.Amount), t.Description, now)
		if err != nil {
			return fmt.Errorf("store pending transaction: %w", err)
		}
		if tag.RowsAffected() == 1 && !wasPending[pendingKey(accountID, t.ID)] {
			o.added++
		}
		return nil
	}
	var inserted bool
	// created_at is of the same day as the balance that storeBalance stores:
	// creditPayments compares them.
	err := tx.QueryRow(ctx, `insert into transactions (account_id, simplefin_id, posted_on, amount_cents, description, pending, source, created_at)
		values ($1, $2, $3, $4, $5, false, 'synced', $6)
		on conflict (account_id, simplefin_id) do update
			set posted_on = excluded.posted_on, amount_cents = excluded.amount_cents,
				description = excluded.description, pending = false,
				created_at = case when transactions.pending then excluded.created_at else transactions.created_at end
			where (transactions.posted_on, transactions.amount_cents, transactions.description, transactions.pending)
				is distinct from (excluded.posted_on, excluded.amount_cents, excluded.description, false)
		returning xmax = 0`, accountID, t.ID, s.postedDay(t.Posted), int64(t.Amount), t.Description, now).Scan(&inserted)
	switch {
	case errors.Is(err, pgx.ErrNoRows): // unchanged
	case err != nil:
		return fmt.Errorf("store transaction: %w", err)
	case inserted:
		o.added++
	default:
		o.updated++
	}
	return nil
}

// applyErrors records the response's errors and clears every other open error
// of the connection: a response arrived, so myFi's own errors are over, and
// SimpleFIN lists all its current ones. Errors about a removed account are
// dropped and hold nothing back. act.missingdata is not stored: it only feeds
// the backfill stop rule.
func (s *Service) applyErrors(ctx context.Context, tx pgx.Tx, connID int64, set simplefin.Set,
	known map[string]knownAccount, now time.Time, o *outcome) error {
	noMore := map[string]bool{}     // account IDs
	noMoreConn := map[string]bool{} // institution IDs
	open := []int64{}
	for _, e := range set.Errors {
		o.codes = append(o.codes, e.Code)
		if e.Code == codeNoMoreData {
			if e.AccountID != "" {
				noMore[e.AccountID] = true
			} else {
				noMoreConn[e.ConnID] = true
			}
			continue
		}
		var accountID *int64
		if e.AccountID != "" {
			if k, ok := known[e.AccountID]; ok {
				if k.removed {
					continue
				}
				id := k.id
				accountID = &id
			}
		}
		o.blocking = true
		msg := strings.TrimSpace(e.Message)
		if msg == "" {
			msg = "SimpleFIN Bridge reported a problem without a message."
		}
		id, _, err := upsertError(ctx, tx, connID, accountID, e.Code, msg, now)
		if err != nil {
			return err
		}
		open = append(open, id)
	}
	if _, err := tx.Exec(ctx, `update connection_errors set cleared_at = $3
		where connection_id = $1 and cleared_at is null and id <> all($2)`, connID, open, now); err != nil {
		return fmt.Errorf("clear connection errors: %w", err)
	}
	live := 0
	o.allNoMoreData = true
	for _, a := range set.Accounts {
		if known[a.ID].removed {
			continue
		}
		live++
		if !noMore[a.ID] && !noMoreConn[a.ConnID] {
			o.allNoMoreData = false
		}
	}
	if live == 0 {
		o.allNoMoreData = false
	}
	return nil
}

// heldAccounts reports which accounts of a response an error holds back: an
// error naming the account, or an error naming no account for its bank (or
// for every bank when it names none). act.missingdata holds nothing back.
func heldAccounts(set simplefin.Set) func(simplefin.Account) bool {
	accts, banks, all := map[string]bool{}, map[string]bool{}, false
	for _, e := range set.Errors {
		switch {
		case e.Code == codeNoMoreData:
		case e.AccountID != "":
			accts[e.AccountID] = true
		case e.ConnID != "":
			banks[e.ConnID] = true
		default:
			all = true
		}
	}
	return func(a simplefin.Account) bool { return all || accts[a.ID] || banks[a.ConnID] }
}

// postedDay returns a posted transaction's date, as 00:00 UTC. A bank that
// knows only the date sends 00:00:00 UTC, so that time is the date itself.
// Any other time is a moment, and its date is the install time zone's.
func (s *Service) postedDay(t time.Time) time.Time {
	u := t.UTC()
	if u.Hour() == 0 && u.Minute() == 0 && u.Second() == 0 && u.Nanosecond() == 0 {
		return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
	}
	return s.dayOf(t)
}

func pendingKey(accountID int64, sfID string) string { return fmt.Sprint(accountID, "/", sfID) }

func centsPtr(c *money.Cents) *int64 {
	if c == nil {
		return nil
	}
	v := int64(*c)
	return &v
}

// dayOf returns t's date in the install time zone, as 00:00 UTC.
func (s *Service) dayOf(t time.Time) time.Time {
	l := t.In(s.loc)
	return time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, time.UTC)
}

// firstFullDay returns the first install-time-zone day that a window
// starting at t covers whole, as 00:00 UTC: t's own day when t is midnight,
// else the next day.
func (s *Service) firstFullDay(t time.Time) time.Time {
	d := s.dayOf(t)
	l := t.In(s.loc)
	if l.Equal(time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, s.loc)) {
		return d
	}
	return d.AddDate(0, 0, 1)
}

type syncedRecord struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	Bank string `json:"bankName"`
}

// guessKind guesses a new synced account's kind from the whole words of its
// name, then from its balance. Savings words come first, so "Credit Union Share
// Savings" is savings.
func guessKind(name string, balance money.Cents) string {
	words := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return !unicode.IsLetter(r) }) {
		words[w] = true
	}
	has := func(list ...string) bool {
		for _, w := range list {
			if words[w] {
				return true
			}
		}
		return false
	}
	switch {
	case has("saving", "savings"):
		return KindSavings
	case has("card", "credit", "visa", "mastercard", "amex", "discover"):
		return KindCard
	case has("loan", "mortgage", "auto"):
		return KindLoan
	case balance < 0:
		return KindCard
	}
	return KindChecking
}

// Needs attention messages for items that are not errors.
const (
	kindMessage         = "Check this account's kind. myFi guessed it."
	disconnectedMessage = "This connection is disconnected. Its accounts no longer sync. Connect again to sync them."
)
