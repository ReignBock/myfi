package accounts

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

// Linking transactions. A transaction links whole: to one due date of a bill, or
// to a split entry of its own, whose actual amount it becomes or adds to
// (bills_link.go); to a card, loan or promotion as a payment;
// or to its other half on another account as a transfer. A bill link excludes
// every other link. A payment link and a transfer pair may share a transaction,
// each once.
//
// Privacy: a transaction linked to a bill is visible to the bill's group
// through EntryView and BillDue: its date, amount, description and the account's
// name. Nothing else of the account is. Linking needs edit rights on the
// transaction's account, so no one publishes another person's private
// transaction; a bill link also needs membership of the bill's group, or for a
// private due date edit rights on the bill.
//
// Lock order: a write that touches a bill locks the group's row first (in
// splits), then the bill's, then the accounts' rows in ID order. Each link or
// unlink runs in one database transaction.

// History actions for links.
const (
	ActionLink   = "link"
	ActionUnlink = "unlink"
	// ActionPaymentChanged is a linked payment or transfer whose bank changed its amount,
	// or whose accounts changed their currency.
	ActionPaymentChanged = "payment.changed"
)

// Link kinds, as the history records them.
const (
	linkBill     = "bill"
	linkSplit    = "split" // only in a LinkSummary
	linkPayment  = "payment"
	linkTransfer = "transfer"
)

// transferDays is the most days apart the two halves of a transfer may post.
const transferDays = 3

const (
	reasonLinked      = "This transaction is already linked."
	reasonLinkChanged = "This transaction's link changed. Try again."
	reasonPaysBill    = "This transaction pays a bill. Split the bill instead."
	reasonCurrency    = "The transaction and the bill must be in the same currency."
)

// linkRecord is a link as account_history stores it: in After for a link, in
// Before for an unlink. TransactionID is the linked transaction: for a
// payment the paying one, for a transfer the outgoing half. A bill link names
// the split entry in BillID, or without one the bill in OwnBillID, which only
// people who see its private due dates read.
type linkRecord struct {
	Kind            string `json:"kind"`
	TransactionID   int64  `json:"transactionId"`
	GroupID         *int64 `json:"groupId,omitempty"`
	BillID          *int64 `json:"billId,omitempty"`
	OwnBillID       *int64 `json:"ownBillId,omitempty"`
	TargetAccountID *int64 `json:"targetAccountId,omitempty"`
	InTransactionID *int64 `json:"inTransactionId,omitempty"`
	Automatic       bool   `json:"automatic"`
	// What a payment moved and what it counts for, as it was linked. Without
	// ArrivedCents nobody knew what arrived. A transfer that a bank corrected has the
	// amounts of its two sides here. The other records have none: their transaction
	// says it.
	AmountCents     *money.Cents `json:"amountCents,omitempty"`
	Currency        string       `json:"currency,omitempty"`
	ArrivedCents    *money.Cents `json:"arrivedCents,omitempty"`
	ArrivedCurrency string       `json:"arrivedCurrency,omitempty"`
}

// paidAmounts is what a payment moved, with the sign of its transaction, and what it
// counts for on the account paid, 0 when nobody knows. The payments of two currencies
// differ in both.
type paidAmounts struct {
	amount    money.Cents
	currency  string
	arrived   money.Cents
	arrivedIn string
}

// link is the history record of the payment txID with these amounts.
func (a paidAmounts) link(txID, target int64, automatic bool) linkRecord {
	r := linkRecord{Kind: linkPayment, TransactionID: txID, TargetAccountID: &target, Automatic: automatic, AmountCents: &a.amount, Currency: a.currency}
	if a.arrived != 0 {
		r.ArrivedCents, r.ArrivedCurrency = &a.arrived, a.arrivedIn
	}
	return r
}

// WithSplits sets the bill splitting service that bill links use, and
// returns s. Until then linking to a bill fails.
func (s *Service) WithSplits(sp *splits.Service) *Service {
	s.splits = sp
	sp.SetAccountBills(s)
	return s
}

var errNoSplits = errors.New("accounts: no splits service set")

// fromSplits turns an error of the splits service into this package's kind.
func fromSplits(err error) error {
	var v *splits.ValidationError
	var c *splits.ConflictError
	switch {
	case err == nil:
		return nil
	case errors.Is(err, splits.ErrNotFound):
		return ErrNotFound
	case errors.As(err, &v):
		return &ValidationError{Field: v.Field, Message: v.Message}
	case errors.As(err, &c):
		return &ConflictError{Reason: c.Reason}
	}
	return err
}

// lockForEdit locks the accounts' rows in ID order and checks that the actor
// has edit rights on each. No rights on any is ErrNotFound; visible but too
// few rights is ErrForbidden.
func lockForEdit(ctx context.Context, tx pgx.Tx, actor money.PersonID, ids ...int64) error {
	sorted := slices.Clone(ids)
	slices.Sort(sorted)
	sorted = slices.Compact(sorted)
	for _, id := range sorted {
		var locked int64
		err := tx.QueryRow(ctx, `select id from accounts where id = $1 for update`, id).Scan(&locked)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock account %d: %w", id, err)
		}
	}
	forbidden := false
	for _, id := range sorted {
		have, err := rightsOn(ctx, tx, actor, id)
		if err != nil {
			return err
		}
		if !have.atLeast(RightsEdit) {
			forbidden = true
		}
	}
	if forbidden {
		return ErrForbidden
	}
	return nil
}

// linkAccount is what a link reads about an account.
type linkAccount struct {
	owner  money.PersonID
	name   string
	kind   string
	manual bool
	// currency is the account's, such as USD.
	currency string
}

func readLinkAccount(ctx context.Context, q querier, id int64) (linkAccount, error) {
	var a linkAccount
	var owner int64
	if err := q.QueryRow(ctx, `select owner_id, coalesce(display_name, name), kind, manual, currency from accounts where id = $1`, id).
		Scan(&owner, &a.name, &a.kind, &a.manual, &a.currency); err != nil {
		return linkAccount{}, fmt.Errorf("read account %d: %w", id, err)
	}
	a.owner = money.PersonID(owner)
	return a, nil
}

// linkable reads a transaction of the account, with the account locked. A
// missing one is ErrNotFound. A pending or expected one is a ValidationError:
// it never links.
func linkable(ctx context.Context, q querier, txID, acct int64, field string) (Transaction, error) {
	t, err := scanTransaction(q.QueryRow(ctx, `select `+transactionColumns+` from transactions where id = $1 and account_id = $2`, txID, acct))
	if errors.Is(err, pgx.ErrNoRows) {
		return Transaction{}, ErrNotFound
	}
	if err != nil {
		return Transaction{}, fmt.Errorf("read transaction %d: %w", txID, err)
	}
	if t.Pending || t.Source == SourceExpected {
		return Transaction{}, &ValidationError{Field: field, Message: "Pending and expected transactions cannot be linked."}
	}
	return t, nil
}

// links reports which links a transaction is in. expected is a match to an
// expected transaction (match.go), which excludes every other link.
type links struct{ bill, payment, transfer, expected bool }

// any reports whether the transaction is in any link or match.
func (l links) any() bool { return l.bill || l.payment || l.transfer || l.expected }

func linksOf(ctx context.Context, q querier, txID int64) (links, error) {
	var l links
	if err := q.QueryRow(ctx, `select
			exists (select 1 from bill_links where transaction_id = $1),
			exists (select 1 from payment_links where transaction_id = $1),
			exists (select 1 from transfer_pairs where out_transaction_id = $1 or in_transaction_id = $1),
			exists (select 1 from expected_matches where transaction_id = $1)`, txID).
		Scan(&l.bill, &l.payment, &l.transfer, &l.expected); err != nil {
		return links{}, fmt.Errorf("read links of transaction %d: %w", txID, err)
	}
	return l, nil
}

// billSource checks that a transaction may become a bill's: money out, and
// in no link at all.
func billSource(ctx context.Context, q querier, t Transaction) error {
	l, err := linksOf(ctx, q, t.ID)
	if err != nil {
		return err
	}
	if l.any() {
		return &ConflictError{Reason: reasonLinked}
	}
	if t.Amount >= 0 {
		return &ValidationError{Field: "transactionId", Message: "Only money out of an account can pay a bill."}
	}
	return nil
}

// linkOfSplitEntry is the SQL test that link l is one of split entry e: to its due
// date, or to the entry itself when a transaction was split alone.
const linkOfSplitEntry = `(l.entry_id = e.id or l.bill_due_id = e.bill_due_id)`

// insertBillLink links t to a due date, or to the entry of a split transaction.
// A nil actor is myFi.
func insertBillLink(ctx context.Context, tx pgx.Tx, actor *money.PersonID, due, entry *int64, t Transaction, a linkAccount, automatic bool) error {
	var by *int64
	if actor != nil {
		by = new(int64(*actor))
	}
	if _, err := tx.Exec(ctx, `insert into bill_links (bill_due_id, entry_id, transaction_id, linked_by, automatic, snap_posted_on, snap_amount_cents, snap_description, snap_account_name, payer_id)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`, due, entry, t.ID, by, automatic, t.PostedOn, int64(t.Amount), t.Description, a.name, int64(a.owner)); err != nil {
		return fmt.Errorf("link to bill: %w", err)
	}
	return nil
}

// clearOpenSuggestions removes the open suggestions, for everyone, for a transaction just
// linked as a payment. It can still be the other side of a typed payment, and the answers
// about that stay.
func clearOpenSuggestions(ctx context.Context, tx pgx.Tx, txID int64) error {
	if _, err := tx.Exec(ctx, `delete from suggestions where transaction_id = $1 and (state = 'open' or target_kind not in ('expected', 'transfer'))`, txID); err != nil {
		return fmt.Errorf("clear suggestions: %w", err)
	}
	return nil
}

// clearSuggestions removes every suggestion, for everyone, for transactions
// that were just linked.
func clearSuggestions(ctx context.Context, tx pgx.Tx, txIDs ...int64) error {
	if _, err := tx.Exec(ctx, `delete from suggestions where transaction_id = any($1)`, txIDs); err != nil {
		return fmt.Errorf("clear suggestions: %w", err)
	}
	return nil
}

// TransactionSplit is how a group splits a transaction. A zero Payer means the
// account's owner, and nil Portions the bill type's percentages. Name nil means the
// name the split has, at first the transaction's description, and Comment nil the
// comment it has. Neither changes the transaction.
type TransactionSplit struct {
	GroupID, BillTypeID int64
	Payer               money.PersonID
	Portions            []money.Portion
	Name, Comment       *string
}

// SplitTransaction splits a transaction that pays no bill with a group, or
// changes the split it has. It makes one entry with the transaction's amount and
// date, and no bill.
//
// It needs edit rights on the transaction's account and membership of the group,
// and to move the split to another group, membership of both. The first group's
// entry is then deleted, and the new one keeps its name and comment. An entry in a settled
// month does not change. A transaction that pays a bill, or has any other link, is a
// ConflictError, and so is a new split of one in another currency: groups count in US
// dollars.
func (s *Service) SplitTransaction(ctx context.Context, actor money.PersonID, txID int64, in TransactionSplit) (EntryView, error) {
	var out EntryView
	var groups []int64
	missing := checkGroup(in.GroupID)
	if missing == nil {
		groups = append(groups, in.GroupID)
	}
	view := func(tx pgx.Tx, id int64) error {
		st, err := s.loadEntry(ctx, tx, in.GroupID, id)
		if err != nil {
			return err
		}
		out, err = s.entryView(ctx, tx, actor, st)
		return err
	}
	err := s.changeTransactionSplit(ctx, actor, txID, func(tx pgx.Tx, acct int64, cur transactionSplit) error {
		if missing != nil {
			return missing
		}
		if cur.paysBill {
			return &ConflictError{Reason: reasonPaysBill}
		}
		if cur.entry != 0 && cur.group == in.GroupID {
			change := splits.EntryChange{BillTypeID: &in.BillTypeID, Payer: &in.Payer, Portions: in.Portions, TypePortions: true,
				Name: in.Name, Comment: in.Comment}
			if in.Payer == 0 {
				a, err := readLinkAccount(ctx, tx, acct)
				if err != nil {
					return err
				}
				change.Payer = &a.owner
			}
			if _, err := s.splits.ChangeEntry(ctx, tx, actor, cur.group, cur.entry, change); err != nil {
				return err
			}
			return view(tx, cur.entry)
		}
		name, comment := in.Name, in.Comment
		if cur.entry != 0 {
			old, err := s.splits.LoadEntry(ctx, tx, cur.group, cur.entry)
			if err != nil {
				return err
			}
			name, comment = cmp.Or(name, &old.Payee), cmp.Or(comment, &old.Comment)
			if err := s.splits.DeleteEntry(ctx, tx, actor, cur.group, cur.entry); err != nil {
				return err
			}
		}
		t, err := linkable(ctx, tx, txID, acct, "transactionId")
		if err != nil {
			return err
		}
		entry := splits.EntryInput{BillTypeID: in.BillTypeID, Name: entryName(t.Description), Payer: in.Payer, Portions: in.Portions}
		if name != nil {
			entry.Name = *name
		}
		if comment != nil {
			entry.Comment = *comment
		}
		made, err := s.createEntryFrom(ctx, tx, actor, t, in.GroupID, entry)
		if err != nil {
			return err
		}
		return view(tx, made.ID)
	}, groups...)
	if err != nil {
		return EntryView{}, err
	}
	return out, nil
}

// UnsplitTransaction deletes the entry of a transaction that is split alone. It
// needs edit rights on the transaction's account and membership of the group. An
// entry in a settled month stays: a ConflictError, as is a transaction that is
// not split.
func (s *Service) UnsplitTransaction(ctx context.Context, actor money.PersonID, txID int64) error {
	err := s.changeTransactionSplit(ctx, actor, txID, func(tx pgx.Tx, _ int64, cur transactionSplit) error {
		if cur.entry == 0 {
			return &ConflictError{Reason: "This transaction is not split."}
		}
		return s.splits.DeleteEntry(ctx, tx, actor, cur.group, cur.entry)
	})
	if err != nil {
		return err
	}
	// As after Unlink.
	s.suggestQuietly(ctx, txID)
	return nil
}

// transactionSplit is how a transaction is split alone: its entry and the group,
// zero for none. paysBill says that it pays a due date of a bill instead.
type transactionSplit struct {
	group, entry int64
	paysBill     bool
}

func splitOfTransaction(ctx context.Context, q querier, txID int64) (transactionSplit, error) {
	var out transactionSplit
	err := q.QueryRow(ctx, `select coalesce(e.group_id, 0), coalesce(e.id, 0), l.bill_due_id is not null
		from bill_links l left join split_entries e on e.id = l.entry_id where l.transaction_id = $1`, txID).
		Scan(&out.group, &out.entry, &out.paysBill)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return transactionSplit{}, fmt.Errorf("read the split of transaction %d: %w", txID, err)
	}
	return out, nil
}

// changeTransactionSplit runs fn in a transaction with how txID, of account
// acct, is split now. It first locks groups and the group it is split with, in
// the order of their IDs, then the account, and checks that the actor is in each
// group and can edit the account.
func (s *Service) changeTransactionSplit(ctx context.Context, actor money.PersonID, txID int64,
	fn func(tx pgx.Tx, acct int64, cur transactionSplit) error, groups ...int64) error {
	if s.splits == nil {
		return errNoSplits
	}
	acct, err := accountOfTransaction(ctx, s.db, txID)
	if err != nil {
		return err
	}
	seen, err := splitOfTransaction(ctx, s.db, txID)
	if err != nil {
		return err
	}
	if seen.entry != 0 {
		groups = append(groups, seen.group)
	}
	slices.Sort(groups)
	groups = slices.Compact(groups)
	return fromSplits(pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		for _, g := range groups {
			if err := s.splits.LockGroupForLink(ctx, tx, actor, g); err != nil {
				return err
			}
		}
		if err := lockForEdit(ctx, tx, actor, acct); err != nil {
			return err
		}
		cur, err := splitOfTransaction(ctx, tx, txID)
		if err != nil {
			return err
		}
		if cur.entry != 0 && !slices.Contains(groups, cur.group) {
			return &ConflictError{Reason: reasonLinkChanged}
		}
		return fn(tx, acct, cur)
	}))
}

// entryName returns the name of the entry of a transaction with a description,
// which a bank can leave empty or make longer than a name.
func entryName(description string) string {
	name := []rune(strings.TrimSpace(description))
	if len(name) == 0 {
		return "Transaction"
	}
	return strings.TrimSpace(string(name[:min(len(name), splits.MaxPayee)]))
}

// createEntryFrom makes the entry of a transaction split alone in a locked
// group, and links it, with the transaction's amount and date. A zero in.Payer means
// the account's owner. The caller has checked the actor's rights and locked
// the account.
func (s *Service) createEntryFrom(ctx context.Context, tx pgx.Tx, actor money.PersonID, t Transaction, groupID int64, in splits.EntryInput) (splits.Entry, error) {
	if err := billSource(ctx, tx, t); err != nil {
		return splits.Entry{}, err
	}
	a, err := readLinkAccount(ctx, tx, t.AccountID)
	if err != nil {
		return splits.Entry{}, err
	}
	if a.currency != usd {
		return splits.Entry{}, &ConflictError{Reason: reasonNotDollars}
	}
	in.Actual, in.Date = -t.Amount, t.PostedOn
	if in.Payer == 0 {
		in.Payer = a.owner
	}
	b, err := s.splits.CreateEntry(ctx, tx, actor, groupID, in)
	if err != nil {
		return splits.Entry{}, err
	}
	if err := insertBillLink(ctx, tx, &actor, nil, &b.ID, t, a, false); err != nil {
		return splits.Entry{}, err
	}
	if err := clearSuggestions(ctx, tx, t.ID); err != nil {
		return splits.Entry{}, err
	}
	return b, record(ctx, tx, t.AccountID, &actor, ActionLink, nil, linkRecord{Kind: linkBill, TransactionID: t.ID, GroupID: &groupID, BillID: &b.ID})
}

// LinkPayment records a transaction as a payment to a card, loan or
// promotion account. It needs edit rights on both accounts. The transaction
// must be money out, and in no bill link or other payment link. When exactly
// one transaction of the target is the matching money in (the opposite
// amount, posted at most 3 days apart, in no link; synced on a synced target,
// manually added on a manual one), the two are also paired as a transfer,
// unless the payment already is in one. A manual target's balance then
// counts the payment once.
//
// arrived is what the payment counts for, in the currency of the target. Between two
// currencies the person says it, unless the transaction is in a transfer pair with
// money in on the target: that says it then. In one currency it is the transaction's
// own amount, and arrived may be nil.
//
// While a group splits the target's payment, the transaction pays the oldest due
// date of the split not paid in full, whose entry gets the amount due once it is.
// The first payment makes the owner of its account the entry's payer: a
// ConflictError when they are not in the group, or when an earlier payment of
// the due date came from another person's account.
func (s *Service) LinkPayment(ctx context.Context, actor money.PersonID, txID, targetAccountID int64, arrived *money.Cents) error {
	acct, err := accountOfTransaction(ctx, s.db, txID)
	if err != nil {
		return err
	}
	if err := fromBills(pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		return s.linkPaymentTx(ctx, tx, actor, txID, acct, targetAccountID, arrived, false)
	})); err != nil {
		return err
	}
	// Several typed payments can be this one.
	s.suggestQuietly(ctx, txID)
	return nil
}

// linkPaymentTx is LinkPayment in tx, for a transaction of acct. automatic
// marks a link myFi makes by itself for the actor, and the transfer pair it
// brings. A caller that holds the lock of an account has called lockAccountBills
// for the target before it. Errors of the splits package come back as they are.
func (s *Service) linkPaymentTx(ctx context.Context, tx pgx.Tx, actor money.PersonID, txID, acct, targetAccountID int64, arrived *money.Cents, automatic bool) error {
	if err := lockAccountBills(ctx, tx, targetAccountID); err != nil {
		return err
	}
	if err := lockForEdit(ctx, tx, actor, acct, targetAccountID); err != nil {
		return err
	}
	if acct == targetAccountID {
		return &ValidationError{Field: "targetAccountId", Message: "A payment goes to another account."}
	}
	target, err := readLinkAccount(ctx, tx, targetAccountID)
	if err != nil {
		return err
	}
	if !paymentKind(target.kind) {
		return &ValidationError{Field: "targetAccountId", Message: "Payments go to a card, loan, or promotion."}
	}
	t, err := linkable(ctx, tx, txID, acct, "transactionId")
	if err != nil {
		return err
	}
	if t.Amount >= 0 {
		return &ValidationError{Field: "transactionId", Message: "Only money out of an account can be a payment."}
	}
	// A purchase made a promotion is not a payment.
	var promoted bool
	if err := tx.QueryRow(ctx, `select exists (select 1 from promotions where transaction_id = $1)`, txID).Scan(&promoted); err != nil {
		return fmt.Errorf("read promotions of transaction %d: %w", txID, err)
	}
	if promoted {
		return &ValidationError{Field: "transactionId", Message: "A promotional purchase cannot be a payment."}
	}
	l, err := linksOf(ctx, tx, txID)
	if err != nil {
		return err
	}
	if l.bill || l.payment || l.expected {
		return &ConflictError{Reason: reasonLinked}
	}
	src, err := readLinkAccount(ctx, tx, acct)
	if err != nil {
		return err
	}
	counted, err := countsFor(ctx, tx, t, src, target, targetAccountID, arrived)
	if err != nil {
		return err
	}
	var linkID int64
	if err := tx.QueryRow(ctx, `insert into payment_links (transaction_id, target_account_id, linked_by, automatic, snap_posted_on, snap_amount_cents,
			snap_description, snap_account_name, counted_cents, snap_currency, counted_currency, payer_id)
		select $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, owner_id from accounts where id = $12 returning id`, txID, targetAccountID, int64(actor), automatic, t.PostedOn, int64(t.Amount),
		t.Description, src.name, int64(counted), src.currency, target.currency, acct).Scan(&linkID); err != nil {
		return fmt.Errorf("link payment: %w", err)
	}
	if err := clearOpenSuggestions(ctx, tx, txID); err != nil {
		return err
	}
	rec := paidAmounts{t.Amount, src.currency, counted, target.currency}.link(txID, targetAccountID, automatic)
	for _, id := range []int64{acct, targetAccountID} {
		if err := record(ctx, tx, id, &actor, ActionLink, nil, rec); err != nil {
			return err
		}
	}
	if !l.transfer {
		if err := pairIncoming(ctx, tx, actor, t, acct, target.manual, targetAccountID, counted, automatic); err != nil {
			return err
		}
	}
	// Last: a payment typed on the account and paired with this one counts once.
	return s.paySplit(ctx, tx, actor, targetAccountID, linkID)
}

// arrivedField names what arrived in a ValidationError.
const arrivedField = "arrivedCents"

// countsFor returns what the payment t from the account src counts for on the target
// account, in the currency of that one: see LinkPayment.
func countsFor(ctx context.Context, q querier, t Transaction, src, target linkAccount, targetAccountID int64, arrived *money.Cents) (money.Cents, error) {
	if src.currency == target.currency {
		if arrived != nil && *arrived != -t.Amount {
			return 0, &ValidationError{Field: arrivedField, Message: "Both accounts are in " + src.currency + ", so the payment counts for its own amount."}
		}
		return -t.Amount, nil
	}
	var in int64
	err := q.QueryRow(ctx, `select i.amount_cents from transfer_pairs p join transactions i on i.id = p.in_transaction_id
		where p.out_transaction_id = $1 and i.account_id = $2`, t.ID, targetAccountID).Scan(&in)
	switch {
	case err == nil && arrived != nil && *arrived != money.Cents(in):
		return 0, &ValidationError{Field: arrivedField, Message: "The transfer says another amount arrived."}
	case err == nil:
		return money.Cents(in), nil
	case !errors.Is(err, pgx.ErrNoRows):
		return 0, fmt.Errorf("read what arrived of transaction %d: %w", t.ID, err)
	case arrived == nil:
		return 0, &ValidationError{Field: arrivedField, Message: "Enter the amount that arrived, in " + target.currency + "."}
	case *arrived < 1 || *arrived > money.MaxBillCents:
		return 0, &ValidationError{Field: arrivedField, Message: money.AmountRange}
	}
	return *arrived, nil
}

// pairIncoming pairs the payment t of the account acct with the money in it makes
// on the target account. That is the one it was paired with before (formerHalf), or the
// nearest one typed there that expects its other side on acct (otherSideOn), else the one
// transaction that can be it. counted is what arrived. A payment that a person links is
// also the other side of a typed one within 1% of it, which gets its amount: the one it
// was with before, else the only one that waits.
func pairIncoming(ctx context.Context, tx pgx.Tx, actor money.PersonID, t Transaction, acct int64, manual bool, targetAccountID int64, counted money.Cents, automatic bool) error {
	// The money in is synced on a synced target and manually added on a manual
	// one.
	source := SourceSynced
	if manual {
		source = SourceManual
		half, err := formerHalf(ctx, tx, t, targetAccountID, counted, !automatic)
		if err != nil {
			return err
		}
		if half != nil {
			if half.Amount != counted {
				if _, err := followOtherSide(ctx, tx, &actor, *half, t.Amount); err != nil {
					return err
				}
			}
			return pairTransfer(ctx, tx, actor, t.ID, acct, half.ID, targetAccountID, automatic)
		}
	}
	rows, err := tx.Query(ctx, `select t.id, w.day is not null from transactions t left join lateral `+otherSideOn+` w on true
		where t.account_id = $1 and t.amount_cents = $3 and t.source = $6 and not t.pending
		  and (abs(w.day - $4::date) <= $7 or w.day is null and abs(t.posted_on - $4::date) <= $5
			and not exists (select 1 from transactions e where e.other_side_id = t.id))
		  and `+noLinks+`
		order by w.day is null, abs(w.day - $4::date), t.id limit 2`, targetAccountID, t.ID, int64(counted), t.PostedOn, transferDays, source, expectedDays)
	if err != nil {
		return fmt.Errorf("find the incoming payment: %w", err)
	}
	type incoming struct {
		ID    int64
		Waits bool
	}
	match, err := pgx.CollectRows(rows, pgx.RowToStructByPos[incoming])
	if err != nil {
		return fmt.Errorf("find the incoming payment: %w", err)
	}
	if len(match) == 0 && !automatic {
		half, err := nearlyWaits(ctx, tx, t, targetAccountID)
		if err != nil || half == nil {
			return err
		}
		if _, err := followOtherSide(ctx, tx, &actor, *half, t.Amount); err != nil {
			return err
		}
		match = []incoming{{ID: half.ID, Waits: true}}
	}
	if len(match) == 0 || len(match) > 1 && !match[0].Waits {
		return nil
	}
	return pairTransfer(ctx, tx, actor, t.ID, acct, match[0].ID, targetAccountID, automatic)
}

// paymentKind reports whether an account of kind takes payments.
func paymentKind(kind string) bool {
	return kind == KindCard || kind == KindLoan || kind == KindPromotion
}

// pairTransfer stores a transfer pair and records it on both accounts. The other side
// that a manually added half still expects goes, whoever can edit its account: it is here
// now.
func pairTransfer(ctx context.Context, tx pgx.Tx, actor money.PersonID, outID, outAcct, inID, inAcct int64, automatic bool) error {
	if _, err := tx.Exec(ctx, `insert into transfer_pairs (out_transaction_id, in_transaction_id, linked_by, automatic, out_cents, out_currency, in_cents, in_currency)
		select o.id, i.id, $3, $4, o.amount_cents, a.currency, i.amount_cents, b.currency
		from transactions o join accounts a on a.id = o.account_id, transactions i join accounts b on b.id = i.account_id where o.id = $1 and i.id = $2`,
		outID, inID, int64(actor), automatic); err != nil {
		return fmt.Errorf("link transfer: %w", err)
	}
	for _, id := range []int64{outID, inID} {
		e, err := awaitedSide(ctx, tx, id)
		if err != nil {
			return err
		}
		if e != nil {
			if _, err := closeExpected(ctx, tx, *e); err != nil {
				return err
			}
		}
	}
	if err := clearSuggestions(ctx, tx, outID, inID); err != nil {
		return err
	}
	rec := linkRecord{Kind: linkTransfer, TransactionID: outID, InTransactionID: &inID, Automatic: automatic}
	for _, id := range []int64{outAcct, inAcct} {
		if err := record(ctx, tx, id, &actor, ActionLink, nil, rec); err != nil {
			return err
		}
	}
	return nil
}

// LinkTransfer marks two transactions as one transfer between two accounts:
// outTxID is money out of one, inTxID the money into another, posted at most 3 days
// apart. In one currency the amounts are the same. Between two, each account has its
// own, and a payment made of the money out must count for the money in. It needs edit
// rights on both accounts. Neither may be in a bill link or another transfer pair. A
// transfer pair changes no total and never counts as a payment.
func (s *Service) LinkTransfer(ctx context.Context, actor money.PersonID, outTxID, inTxID int64) error {
	outAcct, err := accountOfTransaction(ctx, s.db, outTxID)
	if err != nil {
		return err
	}
	inAcct, err := accountOfTransaction(ctx, s.db, inTxID)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		return linkTransferTx(ctx, tx, actor, outTxID, outAcct, inTxID, inAcct)
	})
}

// linkTransferTx is LinkTransfer in tx. A transfer is never linked
// automatically.
func linkTransferTx(ctx context.Context, tx pgx.Tx, actor money.PersonID, outTxID, outAcct, inTxID, inAcct int64) error {
	if err := lockForEdit(ctx, tx, actor, outAcct, inAcct); err != nil {
		return err
	}
	out, err := linkable(ctx, tx, outTxID, outAcct, "outTransactionId")
	if err != nil {
		return err
	}
	in, err := linkable(ctx, tx, inTxID, inAcct, "inTransactionId")
	if err != nil {
		return err
	}
	if outAcct == inAcct {
		return &ValidationError{Field: "inTransactionId", Message: "A transfer is between two accounts."}
	}
	if out.Amount >= 0 {
		return &ValidationError{Field: "outTransactionId", Message: "Choose the money out first."}
	}
	if err := sameTransfer(ctx, tx, out, in); err != nil {
		return err
	}
	if gap := in.PostedOn.Sub(out.PostedOn).Hours() / 24; gap > transferDays || gap < -transferDays {
		return &ValidationError{Field: "inTransactionId", Message: "The two dates must be at most 3 days apart."}
	}
	for _, id := range []int64{outTxID, inTxID} {
		l, err := linksOf(ctx, tx, id)
		if err != nil {
			return err
		}
		if l.bill || l.transfer || l.expected {
			return &ConflictError{Reason: reasonLinked}
		}
	}
	return pairTransfer(ctx, tx, actor, outTxID, outAcct, inTxID, inAcct, false)
}

// sameTransfer checks that the amounts of the money out and in can be one transfer.
func sameTransfer(ctx context.Context, q querier, out, in Transaction) error {
	var one bool
	var counted *int64
	if err := q.QueryRow(ctx, `select (select currency from accounts where id = $1) = (select currency from accounts where id = $2),
			(select counted_cents from payment_links where transaction_id = $3 and target_account_id = $2)`,
		out.AccountID, in.AccountID, out.ID).Scan(&one, &counted); err != nil {
		return fmt.Errorf("read the currencies of a transfer: %w", err)
	}
	bad := func(message string) error { return &ValidationError{Field: "inTransactionId", Message: message} }
	switch {
	case in.Amount <= 0:
		return bad("Choose money into the other account.")
	case one && in.Amount != -out.Amount:
		return bad("The two amounts must match.")
	case counted != nil && money.Cents(*counted) != in.Amount:
		return bad("The payment says another amount arrived. Unlink the payment first.")
	}
	return nil
}

// Unlink removes a transaction's links: its link to a bill, its match to an
// expected transaction (undoMatch), or else its payment link and its
// transfer pair. Unlinking the money in of a pair made from a
// payment link removes that payment link too, and needs edit rights on the
// payment's account (else ErrForbidden). It needs edit rights on the transaction's
// account, and for a bill link what LinkToDue needs, or membership of the group
// of a transaction split alone. An entry in a settled month keeps its links, also
// those of a loan or promotion payment that a group splits. The
// due date's actual amount becomes the total of its other links. Without any it is
// open again, and its split entry has its payer from before. The entry of a transaction
// split alone is deleted instead. A transaction with no link is a ConflictError.
func (s *Service) Unlink(ctx context.Context, actor money.PersonID, txID int64) error {
	acct, err := accountOfTransaction(ctx, s.db, txID)
	if err != nil {
		return err
	}
	// What it pays decides what to lock, and the account locks last.
	var due, entry, group int64
	err = s.db.QueryRow(ctx, `select coalesce(l.bill_due_id, 0), coalesce(l.entry_id, 0), coalesce(e.group_id, 0)
		from bill_links l left join split_entries e on e.id = l.entry_id where l.transaction_id = $1`, txID).Scan(&due, &entry, &group)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("read bill link: %w", err)
	}
	// The account a payment, or the one paired with this money in, went to.
	var target int64
	if err := s.db.QueryRow(ctx, `select coalesce((select target_account_id from payment_links where transaction_id = $1),
			(select pl.target_account_id from transfer_pairs p join payment_links pl on pl.transaction_id = p.out_transaction_id
				where p.in_transaction_id = $1 and pl.target_account_id = $2), 0)`, txID, acct).Scan(&target); err != nil {
		return fmt.Errorf("read payment link: %w", err)
	}
	if due+entry != 0 && s.splits == nil {
		return errNoSplits
	}
	err = fromBills(pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var p payable
		var err error
		switch {
		case due != 0:
			if p, err = s.lockDue(ctx, tx, &actor, due); err != nil {
				return err
			}
			if p.entry != 0 {
				if _, err := s.splits.LockEntryForLink(ctx, tx, actor, p.group, p.entry); err != nil {
					return err
				}
			}
		case entry != 0:
			if _, err := s.splits.LockEntryForLink(ctx, tx, actor, group, entry); err != nil {
				return err
			}
		case target != 0:
			if err := lockAccountBills(ctx, tx, target); err != nil {
				return err
			}
		}
		if err := lockForUnlink(ctx, tx, actor, txID, acct); err != nil {
			return err
		}
		var nowDue, nowEntry int64
		var automatic bool
		err = tx.QueryRow(ctx, `delete from bill_links where transaction_id = $1
			returning coalesce(bill_due_id, 0), coalesce(entry_id, 0), automatic`, txID).Scan(&nowDue, &nowEntry, &automatic)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			if due+entry != 0 {
				// The link went while we waited.
				return &ConflictError{Reason: "This transaction is not linked."}
			}
		case err != nil:
			return fmt.Errorf("unlink from bill: %w", err)
		case nowDue != due || nowEntry != entry:
			return &ConflictError{Reason: reasonLinkChanged}
		case due != 0:
			if err := s.afterDueUnlink(ctx, tx, &actor, p); err != nil {
				return err
			}
			return record(ctx, tx, acct, &actor, ActionUnlink, p.link(txID, automatic), nil)
		default:
			if err := s.afterEntryUnlink(ctx, tx, actor, group, entry); err != nil {
				return err
			}
			return record(ctx, tx, acct, &actor, ActionUnlink,
				linkRecord{Kind: linkBill, TransactionID: txID, GroupID: &group, BillID: &entry, Automatic: automatic}, nil)
		}
		matched, err := undoMatch(ctx, tx, actor, txID, acct)
		if err != nil || matched {
			return err
		}
		return s.unlinkPaymentAndTransfer(ctx, tx, &actor, txID, acct, target)
	}))
	if err != nil {
		return err
	}
	// The transaction goes back to the suggestions. The unlink history row
	// keeps it from being linked automatically again.
	s.suggestQuietly(ctx, txID)
	if target != 0 {
		// Another record can be the typed payment that it was with.
		s.askAbout(ctx, target)
	}
	return nil
}

// afterEntryUnlink brings the entry of a transaction split alone in line after it
// lost a link. The entry goes with its last one.
func (s *Service) afterEntryUnlink(ctx context.Context, tx pgx.Tx, actor money.PersonID, groupID, entryID int64) error {
	var left bool
	if err := tx.QueryRow(ctx, `select exists (select 1 from bill_links where entry_id = $1)`, entryID).Scan(&left); err != nil {
		return fmt.Errorf("read bill links: %w", err)
	}
	if !left {
		return s.splits.DeleteEntry(ctx, tx, actor, groupID, entryID)
	}
	_, err := s.splits.SetLinkedActual(ctx, tx, actor, groupID, entryID, nil)
	return err
}

// pairedPaymentSource returns the account of the payment paired with txID
// when txID is the money in of a transfer pair whose money out is linked as
// a payment into acct, else 0.
func pairedPaymentSource(ctx context.Context, q querier, txID, acct int64) (int64, error) {
	var src int64
	err := q.QueryRow(ctx, `select t.account_id from transfer_pairs p
		join payment_links pl on pl.transaction_id = p.out_transaction_id and pl.target_account_id = $2
		join transactions t on t.id = p.out_transaction_id
		where p.in_transaction_id = $1`, txID, acct).Scan(&src)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("read the paired payment: %w", err)
	}
	return src, nil
}

// lockForUnlink locks, in ID order, every account that unlinking the transaction of acct
// writes on or follows: acct, the other side of its transfer pair, the accounts that its
// payment, or the one paired with it, goes from and to, and that of the manually added
// transaction that its match names. The actor needs edit rights on
// acct as lockForEdit checks, and on the account of a paired payment
// (pairedPaymentSource), whose payment link the unlink removes too: without them it is
// ErrForbidden.
func lockForUnlink(ctx context.Context, tx pgx.Tx, actor money.PersonID, txID, acct int64) error {
	rows, err := tx.Query(ctx, `with sides as (
			select $1::bigint as id
			union select out_transaction_id from transfer_pairs where in_transaction_id = $1
			union select in_transaction_id from transfer_pairs where out_transaction_id = $1)
		select t.account_id from sides join transactions t on t.id = sides.id
		union select l.target_account_id from sides join payment_links l on l.transaction_id = sides.id
		union select t.account_id from expected_matches m join transactions t on t.id = m.other_side_id where m.transaction_id = $1`, txID)
	if err != nil {
		return fmt.Errorf("read the accounts of a link: %w", err)
	}
	involved, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return fmt.Errorf("read the accounts of a link: %w", err)
	}
	if err := lockAccounts(ctx, tx, append(involved, acct)...); err != nil {
		return err
	}
	if err := lockForEdit(ctx, tx, actor, acct); err != nil {
		return err
	}
	src, err := pairedPaymentSource(ctx, tx, txID, acct)
	if err != nil || src == 0 {
		return err
	}
	have, err := rightsOn(ctx, tx, actor, src)
	if errors.Is(err, ErrNotFound) || (err == nil && !have.atLeast(RightsEdit)) {
		return ErrForbidden
	}
	return err
}

// unlinkPaymentAndTransfer removes a transaction's payment link and transfer
// pair and records each on the accounts involved. Unlinking the money in of
// a pair made from a payment link also removes that payment link, as
// unlinking the payment does; lockForUnlink has checked the rights. locked is the
// account whose bill is locked. The due date the payment paid, if a group shares
// it, follows; one in a settled month is a ConflictError. actor is nil when no person
// made the change.
func (s *Service) unlinkPaymentAndTransfer(ctx context.Context, tx pgx.Tx, actor *money.PersonID, txID, acct, locked int64) error {
	found := false
	src, err := pairedPaymentSource(ctx, tx, txID, acct)
	if err != nil {
		return err
	}
	payTx, payAcct := txID, acct
	if src != 0 {
		if err := tx.QueryRow(ctx, `select out_transaction_id from transfer_pairs where in_transaction_id = $1`, txID).Scan(&payTx); err != nil {
			return fmt.Errorf("read the paired payment: %w", err)
		}
		payAcct = src
	}
	var target int64
	off := takenOff{tx: payTx}
	var automatic bool
	var was paidAmounts
	err = tx.QueryRow(ctx, `delete from payment_links where transaction_id = $1
		returning target_account_id, automatic, coalesce(bill_due_id, 0), snap_posted_on, snap_amount_cents, coalesce(snap_currency, ''), counted_cents, counted_currency`, payTx).
		Scan(&target, &automatic, &off.due, &off.on, &was.amount, &was.currency, &was.arrived, &was.arrivedIn)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return fmt.Errorf("unlink payment: %w", err)
	default:
		found = true
		if target != locked {
			return &ConflictError{Reason: reasonLinkChanged}
		}
		if off.due != 0 {
			if err := splits.CheckOpen(ctx, tx, off.due); err != nil {
				return err
			}
		}
		off.amount = was.arrived
		if err := s.afterPaymentUnlink(ctx, tx, actor, target, off); err != nil {
			return err
		}
		rec := was.link(payTx, target, automatic)
		for _, id := range []int64{payAcct, target} {
			if err := record(ctx, tx, id, actor, ActionUnlink, rec, nil); err != nil {
				return err
			}
		}
	}
	var outID, inID, outAcct, inAcct int64
	err = tx.QueryRow(ctx, `delete from transfer_pairs p where p.out_transaction_id = $1 or p.in_transaction_id = $1
		returning p.out_transaction_id, p.in_transaction_id, p.automatic,
			(select account_id from transactions where id = p.out_transaction_id),
			(select account_id from transactions where id = p.in_transaction_id)`, txID).
		Scan(&outID, &inID, &automatic, &outAcct, &inAcct)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return fmt.Errorf("unlink transfer: %w", err)
	default:
		found = true
		rec := linkRecord{Kind: linkTransfer, TransactionID: outID, InTransactionID: &inID, Automatic: automatic}
		for _, id := range []int64{outAcct, inAcct} {
			if err := record(ctx, tx, id, actor, ActionUnlink, rec, nil); err != nil {
				return err
			}
		}
	}
	if !found {
		return &ConflictError{Reason: "This transaction is not linked."}
	}
	return nil
}
