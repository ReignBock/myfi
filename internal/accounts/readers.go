package accounts

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
	"github.com/ReignBock/myfi/internal/splits"
)

// Readers the API needs on top of the account rules: link summaries,
// payments to an account, a
// person's connections, and an account's shares.

// LinkSummary is one link of a transaction as one person sees it. Kind is
// bill, split, payment, transfer, expected or pay. A bill link pays a due date of a
// bill, private or split; a split one is a transaction split alone. For what a
// group splits, TargetName is its name and GroupID and EntryID name its split
// entry, only for members of the group; a due date with no entry yet has no IDs of
// one. A private due date has its bill's name only for people who see that due
// date. BillID and ScheduledOn name the due date, for people who can open the bill
// and see that due date, and CanSplit says that they can split the bill, which
// no group splits yet.
// For a payment, the target is the card, loan or promotion, BillID its bill, and
// ScheduledOn a due date that a group splits; for a transfer,
// the account of the other half. TargetName is that account's shown name and
// TargetAccountID its ID, both only for people who can see that account.
// For a match to an expected transaction, TargetName is the expected
// transaction's description, which everyone who sees the account sees.
// Otherwise TargetName is empty and the IDs are nil. Automatic is true for a
// link myFi made by itself.
type LinkSummary struct {
	Kind            string
	TargetName      string
	Automatic       bool
	GroupID         *int64
	EntryID         *int64
	BillID          *int64
	ScheduledOn     *time.Time
	TargetAccountID *int64
	CanSplit        bool
}

// linkRow is one link of a transaction before the privacy filter.
type linkRow struct {
	txID      int64
	kind      string
	automatic bool
	groupID   *int64
	entryID   *int64
	payee     string
	member    bool // of the group that splits it, or the owner of the bill
	inGroup   bool
	accountID *int64
	name      string
	billID    *int64 // the bill of a due date
	on        *time.Time
	private   bool // no group shares that due date
}

// fillLinks sets the Links of each transaction as actor sees them. Each gets
// a list, empty when it has no link.
func (s *Service) fillLinks(ctx context.Context, q querier, actor money.PersonID, ts []Transaction) error {
	if len(ts) == 0 {
		return nil
	}
	ids := make([]int64, len(ts))
	at := make(map[int64]int, len(ts))
	for i := range ts {
		ts[i].Links = []LinkSummary{}
		ids[i] = ts[i].ID
		at[ts[i].ID] = i
	}
	rows, err := q.Query(ctx, `select transaction_id, kind, automatic, group_id, entry_id, payee, in_group, owner or in_group, account_id, account_name, bill_id, scheduled_on, private from (
			select l.transaction_id, case when d.id is null then 'split' else 'bill' end kind, l.automatic, e.group_id, e.id entry_id, e.payee,
				exists (select 1 from group_members m where m.group_id = e.group_id and m.person_id = $2) in_group,
				coalesce(b.owner_id = $2, false) owner,
				null::bigint account_id, ''::text account_name, b.id bill_id, d.scheduled_on, false private, 1 ord
			from bill_links l join split_entries e on `+linkOfSplitEntry+` and e.deleted_at is null
			left join bill_dues d on d.id = e.bill_due_id left join bills b on b.id = d.bill_id
			where l.transaction_id = any($1)
			union all
			select l.transaction_id, 'bill', l.automatic, null, null, coalesce(d.name, `+bills.NameSQL+`),
				exists (select 1 from group_members m where m.group_id = sp.group_id and m.person_id = $2), b.owner_id = $2, null, '', b.id, d.scheduled_on,
				sp.id is null, 1
			from bill_links l join bill_dues d on d.id = l.bill_due_id join bills b on b.id = d.bill_id
			left join bill_splits sp on sp.bill_id = b.id and sp.ended_on is null and `+splits.CoversSQL+`
			where l.transaction_id = any($1) and not exists (select 1 from split_entries e where e.bill_due_id = d.id and e.deleted_at is null)
			union all
			select l.transaction_id, 'payment', l.automatic, null, null, '', false, false, a.id, coalesce(a.display_name, a.name), b.id, d.scheduled_on, false, 2
			from payment_links l join accounts a on a.id = l.target_account_id
			left join bills b on b.account_id = a.id and b.stopped_on is null left join bill_dues d on d.id = l.bill_due_id and d.bill_id = b.id
			where l.transaction_id = any($1)
			union all
			select p.out_transaction_id, 'transfer', p.automatic, null, null, '', false, false, a.id, coalesce(a.display_name, a.name), null, null, false, 3
			from transfer_pairs p join transactions t on t.id = p.in_transaction_id join accounts a on a.id = t.account_id
			where p.out_transaction_id = any($1)
			union all
			select p.in_transaction_id, 'transfer', p.automatic, null, null, '', false, false, a.id, coalesce(a.display_name, a.name), null, null, false, 3
			from transfer_pairs p join transactions t on t.id = p.out_transaction_id join accounts a on a.id = t.account_id
			where p.in_transaction_id = any($1)
			union all
			select m.transaction_id, case when m.pay then 'pay' else 'expected' end, m.automatic, null, null, m.description, false, false, null, '', null, null, false, 4
			from expected_matches m where m.transaction_id = any($1)
		) x order by transaction_id, ord`, ids, int64(actor))
	if err != nil {
		return fmt.Errorf("list links: %w", err)
	}
	links, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (linkRow, error) {
		var l linkRow
		err := r.Scan(&l.txID, &l.kind, &l.automatic, &l.groupID, &l.entryID, &l.payee, &l.inGroup, &l.member, &l.accountID, &l.name, &l.billID, &l.on, &l.private)
		return l, err
	})
	if err != nil {
		return fmt.Errorf("list links: %w", err)
	}
	seen := map[int64]bool{}
	sees := func(acct int64) (bool, error) {
		if v, ok := seen[acct]; ok {
			return v, nil
		}
		_, err := rightsOn(ctx, q, actor, acct)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return false, err
		}
		seen[acct] = err == nil
		return err == nil, nil
	}
	type bill struct{ opens, private, split bool }
	var grouped bool
	if err := q.QueryRow(ctx, `select exists (select 1 from group_members where person_id = $1)`, int64(actor)).Scan(&grouped); err != nil {
		return fmt.Errorf("check the groups of person %d: %w", actor, err)
	}
	known := map[int64]bill{}
	read := func(id int64) (bill, error) {
		if v, ok := known[id]; ok {
			return v, nil
		}
		b, sp, r, err := s.readBill(ctx, q, actor, id)
		if err != nil {
			return bill{}, err
		}
		v := bill{opens: r.See && !r.Anonymous, private: r.See && !seesPart(actor, b, sp)}
		if v.opens && r.EditSplit && sp == nil && grouped {
			if v.split, err = s.canSplit(ctx, q, actor, b, sp); err != nil {
				return bill{}, err
			}
		}
		known[id] = v
		return v, nil
	}
	for _, l := range links {
		sum := LinkSummary{Kind: l.kind, Automatic: l.automatic}
		var of bill
		if l.billID != nil {
			var err error
			if of, err = read(*l.billID); err != nil {
				return err
			}
		}
		if of.opens && (l.member || l.private && of.private || l.kind == linkPayment) {
			sum.BillID, sum.ScheduledOn, sum.CanSplit = l.billID, l.on, of.split
		}
		switch {
		case l.private:
			if of.private {
				sum.TargetName = l.payee
			}
		case (l.kind == linkBill || l.kind == linkSplit) && l.member:
			sum.TargetName = l.payee
			if l.inGroup {
				sum.GroupID, sum.EntryID = l.groupID, l.entryID
			}
		case l.kind == linkExpected || l.kind == linkPay:
			sum.TargetName = l.payee
		case l.accountID != nil:
			ok, err := sees(*l.accountID)
			if err != nil {
				return err
			}
			if ok {
				sum.TargetName, sum.TargetAccountID = l.name, l.accountID
			}
		}
		i := at[l.txID]
		ts[i].Links = append(ts[i].Links, sum)
	}
	return nil
}

// TxCursor marks where a page of transactions ended: the last row's posted
// day and ID. The next page starts after it. ID 0 is a bill's due date, the last
// rows of their day.
type TxCursor struct {
	PostedOn time.Time
	ID       int64
}

// listTransactions lists an account's transactions newest first, on or after
// since and on or before until when set, after the cursor when set. limit 0
// means all.
func listTransactions(ctx context.Context, q querier, accountID int64, since, until *time.Time, after *TxCursor, limit int) ([]Transaction, error) {
	var from, to, afterOn *time.Time
	var afterID *int64
	if since != nil {
		d := months.DateOf(*since)
		from = &d
	}
	if until != nil {
		d := months.DateOf(*until)
		to = &d
	}
	if after != nil {
		d := months.DateOf(after.PostedOn)
		afterOn, afterID = &d, &after.ID
	}
	var lim *int
	if limit > 0 {
		lim = &limit
	}
	rows, err := q.Query(ctx, `select `+transactionColumns+` from transactions
		where account_id = $1 and ($2::date is null or posted_on >= $2)
		  and ($3::date is null or (posted_on, id) < ($3::date, $4::bigint))
		  and ($6::date is null or posted_on <= $6)
		order by posted_on desc, id desc limit $5`, accountID, from, afterOn, afterID, lim, to)
	if err != nil {
		return nil, fmt.Errorf("list transactions: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Transaction, error) { return scanTransaction(r) })
	if err != nil {
		return nil, fmt.Errorf("list transactions: %w", err)
	}
	if out == nil {
		out = []Transaction{}
	}
	return out, nil
}

// mergeRows puts the due dates of bills in due, in any order, among the
// transactions ts, newest first. Those of a day come after its transactions.
func mergeRows(ts, due []Transaction) []Transaction {
	out := slices.Concat(ts, due)
	slices.SortStableFunc(out, func(a, b Transaction) int {
		return cmp.Or(b.PostedOn.Compare(a.PostedOn), cmp.Compare(b.ID, a.ID))
	})
	return out
}

// TransactionPage lists one page of an account's transactions, newest first,
// with their links as the actor sees them: limit rows (100 when limit is not
// positive), posted on or after since and on or before until when set, after the
// cursor when set. It has the rows of billRows too, like Transactions. A page that
// ends with one has all of that day, so it may be longer. next is nil on the last
// page. Anyone who can see the account can read them.
func (s *Service) TransactionPage(ctx context.Context, actor money.PersonID, accountID int64, since, until *time.Time, after *TxCursor, limit int) (page []Transaction, next *TxCursor, err error) {
	if limit <= 0 {
		limit = 100
	}
	err = s.readAccount(ctx, actor, accountID, RightsView, func(tx pgx.Tx, _ Rights) error {
		got, err := listTransactions(ctx, tx, accountID, since, until, after, limit+1)
		if err != nil {
			return err
		}
		if err := s.fillMatches(ctx, tx, actor, got); err != nil {
			return err
		}
		if err := fillInterest(ctx, tx, accountID, got); err != nil {
			return err
		}
		if err := s.fillLinks(ctx, tx, actor, got); err != nil {
			return err
		}
		due, err := s.billRows(ctx, tx, actor, accountID)
		if err != nil {
			return err
		}
		due = slices.DeleteFunc(due, func(t Transaction) bool {
			return since != nil && t.PostedOn.Before(months.DateOf(*since)) || until != nil && t.PostedOn.After(months.DateOf(*until)) ||
				after != nil && (t.PostedOn.After(after.PostedOn) || after.ID == 0 && t.PostedOn.Equal(after.PostedOn))
		})
		page, next = mergeRows(got, due), nil
		end := limit
		for end < len(page) && page[end-1].ID == 0 && page[end].ID == 0 && page[end].PostedOn.Equal(page[end-1].PostedOn) {
			end++
		}
		if end < len(page) {
			next = &TxCursor{PostedOn: page[end-1].PostedOn, ID: page[end-1].ID}
			page = page[:end]
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return page, next, nil
}

// PaymentLink is a payment linked to a card, loan or promotion account, as
// one person sees it. Amount is what arrived, positive. AccountName is the
// paying account's shown name, or its name when it was removed.
// TransactionID is the paying transaction, only for people who can edit
// the paying account; nil otherwise and once that account is removed.
// InBalance is true when the payment changes a manual account's balance as
// a row of its own, as readMoves counts it: not from an expected
// transaction, and not paired as a transfer with a manually added transaction
// on the account, which counts in its place. A synced account's bank sends
// its own payment rows, so it is false there.
type PaymentLink struct {
	PostedOn      time.Time
	Amount        money.Cents
	Description   string
	AccountName   string
	Automatic     bool
	TransactionID *int64
	InBalance     bool
}

// PaymentLinks lists the payments linked to an account, newest first. Anyone
// who can see the account sees them and the paying account's name, even when
// they cannot see that account.
func (s *Service) PaymentLinks(ctx context.Context, actor money.PersonID, accountID int64) ([]PaymentLink, error) {
	out := []PaymentLink{}
	err := s.readAccount(ctx, actor, accountID, RightsView, func(tx pgx.Tx, _ Rights) error {
		type row struct {
			link PaymentLink
			acct *int64
		}
		rows, err := tx.Query(ctx, `select l.snap_posted_on, l.counted_cents, l.snap_description,
				coalesce(a.display_name, a.name, l.snap_account_name), l.automatic, l.transaction_id, t.account_id,
				target.connection_id is null and `+paymentCounts+`
				  and not exists (select 1 from transfer_pairs p join transactions e on e.id = p.in_transaction_id
					where p.out_transaction_id = l.transaction_id and e.account_id = $1 and e.source = 'manual')
			from payment_links l
			join accounts target on target.id = l.target_account_id
			left join transactions t on t.id = l.transaction_id
			left join accounts a on a.id = t.account_id
			where l.target_account_id = $1
			order by l.snap_posted_on desc, l.id desc`, accountID)
		if err != nil {
			return fmt.Errorf("list payments: %w", err)
		}
		got, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (row, error) {
			var x row
			var amount int64
			err := r.Scan(&x.link.PostedOn, &amount, &x.link.Description, &x.link.AccountName, &x.link.Automatic,
				&x.link.TransactionID, &x.acct, &x.link.InBalance)
			x.link.Amount = money.Cents(amount)
			return x, err
		})
		if err != nil {
			return fmt.Errorf("list payments: %w", err)
		}
		for _, x := range got {
			if x.acct == nil {
				x.link.TransactionID = nil
			} else if ok, err := canEdit(ctx, tx, actor, *x.acct); err != nil {
				return err
			} else if !ok {
				x.link.TransactionID = nil
			}
			out = append(out, x.link)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// hideLinks removes from bill links what the actor may not see. The description
// and the account's name stay for a member of the group that splits the due
// date, as member says, and for someone who sees the transaction's account. The
// TransactionID stays for someone who can edit that account. Once the account is
// removed, both stay for the owner of a private due date, as owner says, who
// could see the account until then.
func hideLinks(ctx context.Context, q querier, actor money.PersonID, links []splits.BillLink, member, owner bool) error {
	for i := range links {
		l := &links[i]
		var have Rights
		seen := member || owner && l.TransactionID == nil && l.OwnerSees
		if l.TransactionID != nil {
			acct, err := accountOfTransaction(ctx, q, *l.TransactionID)
			if err == nil {
				have, err = rightsOn(ctx, q, actor, acct)
			}
			if err != nil && !errors.Is(err, ErrNotFound) {
				return err
			}
		}
		if !have.atLeast(RightsEdit) {
			l.TransactionID = nil
		}
		if !seen && !have.atLeast(RightsView) {
			l.Description, l.AccountName = "", ""
		}
	}
	return nil
}

// hideHistoryDetails removes from history records what the actor may not see.
// In link and unlink records, groupId and billId, the split entry, go for someone
// outside that group, and ownBillId for someone who does not see that bill's private
// due dates; so do the bill, its amount and the currency from the answer to a payment.
// targetAccountId goes for someone who cannot see that account, and
// transactionId and inTransactionId for someone who cannot see that
// transaction's account. What arrived of a payment goes with the one, and what it
// moved with the other. In details records, and the details a kind change
// removed, paidFromAccountId goes for someone who cannot see that account, and
// paidFromHidden says that it did. So do payoffAccountId, with payoffAccountHidden,
// in the records of a payoff account, and fromAccountId, with fromAccountHidden, in
// those of a savings deposit. In recurring.paidfrom records, recurringBillId, the
// bill, goes for someone who cannot open it. In the records of a bill, split goes
// for someone outside its group, and paidFromAccountId for someone who cannot see
// that account, with nothing in its place. What is left is named as the API names
// it: billId becomes entryId, and ownBillId and recurringBillId become billId.
func (s *Service) hideHistoryDetails(ctx context.Context, q querier, actor money.PersonID, entries []HistoryEntry) error {
	member := map[int64]bool{}
	sees := map[int64]bool{}
	canSee := func(acct int64) (bool, error) {
		if v, ok := sees[acct]; ok {
			return v, nil
		}
		_, err := rightsOn(ctx, q, actor, acct)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return false, err
		}
		sees[acct] = err == nil
		return err == nil, nil
	}
	canSeeTx := func(txID int64) (bool, error) {
		acct, err := accountOfTransaction(ctx, q, txID)
		if errors.Is(err, ErrNotFound) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return canSee(acct)
	}
	isMember := func(group int64) (bool, error) {
		if v, ok := member[group]; ok {
			return v, nil
		}
		in, err := inGroup(ctx, q, actor, group)
		if err != nil {
			return false, err
		}
		member[group] = in
		return in, nil
	}
	opens := s.billOpener(q, actor)
	openBill := func(bill int64) (bool, error) { return opens(ctx, bill) }
	ownBill := func(bill int64) (bool, error) { return s.seesPrivate(ctx, q, actor, bill) }
	// drop removes the keys when keep says the ID in m[key] is not visible.
	drop := func(m map[string]json.RawMessage, key string, keep func(int64) (bool, error), also ...string) (bool, error) {
		raw, ok := m[key]
		if !ok || string(raw) == "null" {
			return false, nil
		}
		var id int64
		if err := json.Unmarshal(raw, &id); err != nil {
			return false, fmt.Errorf("read history %s: %w", key, err)
		}
		visible, err := keep(id)
		if err != nil || visible {
			return false, err
		}
		delete(m, key)
		for _, k := range also {
			delete(m, k)
		}
		return true, nil
	}
	ofBill := false // the entry being read is about a bill
	var hide func(raw json.RawMessage) (json.RawMessage, error)
	hide = func(raw json.RawMessage) (json.RawMessage, error) {
		if len(raw) == 0 || string(raw) == "null" {
			return raw, nil
		}
		var m map[string]json.RawMessage
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, fmt.Errorf("read history value: %w", err)
		}
		changed := false
		// A payment and a transfer have the amounts they moved: the money out, and what
		// arrived.
		var paid, arrived []string
		if kind := string(m["kind"]); kind == `"`+linkPayment+`"` || kind == `"`+linkTransfer+`"` {
			paid, arrived = []string{"amountCents", "currency"}, []string{"arrivedCents", "arrivedCurrency"}
		}
		for _, d := range []struct {
			key  string
			keep func(int64) (bool, error)
			also []string
		}{
			{"groupId", isMember, []string{"billId"}},
			{"ownBillId", ownBill, []string{"amountCents", "currency"}},
			{"targetAccountId", canSee, arrived},
			{"transactionId", canSeeTx, paid},
			{"inTransactionId", canSeeTx, arrived},
			{"paidFromAccountId", canSee, nil},
			{"payoffAccountId", canSee, nil},
			{"fromAccountId", canSee, nil},
			{"recurringBillId", openBill, nil},
		} {
			c, err := drop(m, d.key, d.keep, d.also...)
			if err != nil {
				return nil, err
			}
			flag := map[string]string{"paidFromAccountId": "paidFromHidden", "payoffAccountId": "payoffAccountHidden",
				"fromAccountId": "fromAccountHidden"}[d.key]
			if c && flag != "" && !ofBill {
				m[flag] = json.RawMessage("true")
			}
			changed = changed || c
		}
		if raw, ok := m["split"]; ok {
			var sp struct {
				GroupID int64 `json:"groupId"`
			}
			if err := json.Unmarshal(raw, &sp); err != nil {
				return nil, fmt.Errorf("read history split: %w", err)
			}
			in, err := isMember(sp.GroupID)
			if err != nil {
				return nil, err
			}
			if !in {
				delete(m, "split")
				changed = true
			}
		}
		// A kind change records the details it removed inside its record.
		if d, ok := m["details"]; ok {
			h, err := hide(d)
			if err != nil {
				return nil, err
			}
			if string(h) != string(d) {
				m["details"] = h
				changed = true
			}
		}
		if !changed {
			return raw, nil
		}
		b, err := json.Marshal(m)
		if err != nil {
			return nil, fmt.Errorf("write history value: %w", err)
		}
		return b, nil
	}
	for i := range entries {
		e := &entries[i]
		named := false // the record has its own words, with no IDs to name
		ofBill = false
		switch e.Action {
		case ActionLink, ActionUnlink, ActionPaymentChanged, ActionBillPaidFrom:
		case ActionDetails, ActionKind, ActionMatchAmount, ActionPayoffAccount, ActionDepositSet, ActionDepositRemoved:
			named = true
		case splits.KindSharedAdded, splits.KindSharedChanged, splits.KindSharedStopped, splits.KindSharedDue, splits.KindSharedDueRemoved:
			named, ofBill = true, true
		default:
			continue
		}
		var err error
		if e.Before, err = hide(e.Before); err != nil {
			return err
		}
		if e.After, err = hide(e.After); err != nil {
			return err
		}
		for _, raw := range []*json.RawMessage{&e.Before, &e.After} {
			if !named {
				if *raw, err = nameLinked(ctx, q, *raw); err != nil {
					return err
				}
			}
			if ofBill {
				continue
			}
			if *raw, err = renameIDs(*raw); err != nil {
				return err
			}
		}
	}
	return nil
}

// renameIDs gives the bill and the split entry in a stored record the names that
// the API has for them.
func renameIDs(raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return raw, nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("read history value: %w", err)
	}
	changed := false
	for _, n := range [][2]string{{"billId", "entryId"}, {"ownBillId", "billId"}, {"recurringBillId", "billId"}} {
		if v, ok := m[n[0]]; ok {
			delete(m, n[0])
			m[n[1]], changed = v, true
		}
	}
	if !changed {
		return raw, nil
	}
	b, err := json.Marshal(m)
	if err != nil {
		return nil, fmt.Errorf("write history value: %w", err)
	}
	return b, nil
}

// nameLinked adds to a link, unlink, payment.changed or recurring.paidfrom record the
// words its IDs stand for: the transaction's description, its amount with the currency
// of its account when the record has none, and the name of the bill, as payee. It runs
// after hideHistoryDetails has removed the IDs the reader may not see, so it names
// nothing hidden. What no longer exists stays unnamed.
func nameLinked(ctx context.Context, q querier, raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return raw, nil
	}
	var ids struct {
		Transaction *int64 `json:"transactionId"`
		Entry       *int64 `json:"billId"`
		PaidFrom    *int64 `json:"recurringBillId"`
		OwnBill     *int64 `json:"ownBillId"`
	}
	m := map[string]json.RawMessage{}
	if err := errors.Join(json.Unmarshal(raw, &ids), json.Unmarshal(raw, &m)); err != nil {
		return nil, fmt.Errorf("read history value: %w", err)
	}
	var description, currency, payee *string
	var amount *int64
	err := q.QueryRow(ctx, `select (select description from transactions where id = $1),
		(select amount_cents from transactions where id = $1),
		(select a.currency from transactions t join accounts a on a.id = t.account_id where t.id = $1),
		coalesce((select payee from split_entries where id = $2), (select name from bills where id = coalesce($3::bigint, $4::bigint)))`,
		ids.Transaction, ids.Entry, ids.PaidFrom, ids.OwnBill).Scan(&description, &amount, &currency, &payee)
	if err != nil {
		return nil, fmt.Errorf("name history value: %w", err)
	}
	names := map[string]any{"description": description, "payee": payee}
	if _, own := m["amountCents"]; !own {
		names["amountCents"], names["currency"] = amount, currency
	}
	for key, v := range names {
		b, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("write history value: %w", err)
		}
		if string(b) != "null" {
			m[key] = b
		}
	}
	b, err := json.Marshal(m)
	if err != nil {
		return nil, fmt.Errorf("write history value: %w", err)
	}
	return b, nil
}

// ConnectionInfo is one of a person's SimpleFIN connections as its owner
// sees it. It never carries the access URL or the setup token. NextSyncNow
// is when Sync now may next run, not before now; zero for a disconnected
// connection. SyncNowLeft is how many Sync now runs the last 24 hours leave.
// GapFrom and GapUntil bound history a long break left for backfill to read.
// BackfillDone is true once older history is read.
type ConnectionInfo struct {
	ID           int64
	Connected    bool
	LastSyncedAt *time.Time
	NextSyncNow  time.Time
	SyncNowLeft  int
	GapFrom      *time.Time
	GapUntil     *time.Time
	BackfillDone bool
	CreatedAt    time.Time
}

// Connections lists the actor's own SimpleFIN connections, oldest first.
func (s *Service) Connections(ctx context.Context, actor money.PersonID) ([]ConnectionInfo, error) {
	if err := requirePerson(ctx, s.db, actor); err != nil {
		return nil, err
	}
	out := []ConnectionInfo{}
	err := s.snapshot(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `select id, disconnected_at is null, last_synced_at, gap_from, gap_until,
				backfill_done_at is not null, created_at
			from simplefin_connections where person_id = $1 order by id`, int64(actor))
		if err != nil {
			return fmt.Errorf("list connections: %w", err)
		}
		got, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (ConnectionInfo, error) {
			var c ConnectionInfo
			err := r.Scan(&c.ID, &c.Connected, &c.LastSyncedAt, &c.GapFrom, &c.GapUntil, &c.BackfillDone, &c.CreatedAt)
			return c, err
		})
		if err != nil {
			return fmt.Errorf("list connections: %w", err)
		}
		now := s.now()
		for i := range got {
			if !got[i].Connected {
				continue
			}
			reqs, err := s.recentRequests(ctx, tx, got[i].ID, now)
			if err != nil {
				return err
			}
			got[i].NextSyncNow = nextAllowed(reqs, syncManual, now)
			got[i].SyncNowLeft = syncNowLeft(reqs)
		}
		out = append(out, got...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Share is one person an account is shared with.
type Share struct {
	PersonID   money.PersonID
	PersonName string
	Rights     Rights
}

// Shares lists who an account is shared with, by name. Only the owner can
// read them: anyone else who can see the account gets ErrForbidden.
func (s *Service) Shares(ctx context.Context, actor money.PersonID, accountID int64) ([]Share, error) {
	out := []Share{}
	err := s.readAccount(ctx, actor, accountID, RightsOwner, func(tx pgx.Tx, _ Rights) error {
		rows, err := tx.Query(ctx, `select s.person_id, p.display_name, s.rights
			from account_shares s join people p on p.id = s.person_id
			where s.account_id = $1 order by lower(p.display_name), s.person_id`, accountID)
		if err != nil {
			return fmt.Errorf("list shares: %w", err)
		}
		got, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Share, error) {
			var sh Share
			var id int64
			var rights string
			err := r.Scan(&id, &sh.PersonName, &rights)
			sh.PersonID, sh.Rights = money.PersonID(id), Rights(rights)
			return sh, err
		})
		if err != nil {
			return fmt.Errorf("list shares: %w", err)
		}
		out = append(out, got...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
