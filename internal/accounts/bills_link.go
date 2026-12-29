package accounts

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/match"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
	"github.com/ReignBock/myfi/internal/splits"
)

// Payments of bills. A link says that a transaction pays one due date of a
// bill, whose actual amount is then the total of its links. Several
// transactions can pay one due date, and each pays one.
//
// myFi links a posted synced charge to a private due date by itself when that is
// its only candidate of any kind for every editor of the account, and no other
// posted transaction without a link fits the due date. The rules of
// auto-confirm decide for a split one. Matching runs after each sync, and when a
// bill is added or changed.
//
// A bank can correct the amount of a transaction that is linked. The due date it pays,
// private or split, follows after the sync (followAmounts), until its month is settled.
//
// Someone who sees a private bill reads how the payments of a due date compare
// with its expected amount, as an ExpectedMatch. A difference asks for an
// answer: AnswerDifference.

const (
	reasonNotMatched  = "This transaction is not matched to an expected transaction."
	reasonAnswered    = "This payment is already answered."
	reasonNoRepeat    = "This bill does not repeat."
	reasonAnswerLater = "Answer the later payment instead."
	reasonGotItFirst  = "Choose Got it first."
	reasonOtherAmount = "This payment is in another currency than the bill, so it cannot change the bill's amount."
	paidAsExpected    = "This payment is as expected."
)

// sharedDue is the SQL test that a group shares due date d: it has a split
// entry, or the bill's running split covers it and its entry is still to come.
const sharedDue = `(exists (select 1 from split_entries e where e.bill_due_id = d.id and e.deleted_at is null)
	or exists (select 1 from bill_splits sp where sp.bill_id = d.bill_id and sp.ended_on is null and ` + splits.CoversSQL + `))`

// waiting is the SQL test that due date d waits for a payment.
const waiting = `d.deleted_at is null and d.actual_cents is null and d.closed_at is null
	and not exists (select 1 from bill_links l where l.bill_due_id = d.id)`

// noLinks is the SQL test that transaction t is in no link or match.
const noLinks = `not exists (select 1 from bill_links l where l.transaction_id = t.id)
	and not exists (select 1 from payment_links l where l.transaction_id = t.id)
	and not exists (select 1 from transfer_pairs p where p.out_transaction_id = t.id or p.in_transaction_id = t.id)
	and not exists (select 1 from expected_matches m where m.transaction_id = t.id)`

// paysPrivate is the SQL test that a charge on transaction t's account may pay
// bill b on its own: the account it is paid from, or without one any account in its
// currency that its owner can edit.
const paysPrivate = `t.account_id in (select a.id from accounts a where a.removed_at is null
	and case when b.paid_from_account_id is not null then a.id = b.paid_from_account_id
		else a.currency = coalesce(b.currency, 'USD') and (a.owner_id = b.owner_id or (not a.hidden and exists (select 1 from account_shares s
			where s.account_id = a.id and s.person_id = b.owner_id and s.rights = 'edit'))) end)`

// payable is a due date with what a payment of it needs. group is the group that
// shares it, 0 for a private one, and entry its split entry, 0 for none yet.
type payable struct {
	bill         bills.Bill
	split        *splits.Split
	due          bills.Due
	name         string
	group, entry int64
}

// repeats reports whether the running split covers the due date of a bill that
// repeats, which has an auto-confirm switch.
func (p payable) repeats() bool {
	return p.split != nil && p.bill.Schedule.Repeat != bills.Never && p.group == p.split.GroupID && !p.due.ScheduledOn.Before(p.split.FromOn)
}

// checkCurrency checks that the due date is in the currency of a transaction: a
// ConflictError. See dueCurrency.
func (p payable) checkCurrency(ctx context.Context, q querier, currency string) error {
	ofBill, err := currencyOf(ctx, q, p.bill, p.split)
	if err != nil {
		return err
	}
	want := dueCurrency(p.due, p.group != 0, ofBill)
	if currency != want {
		return &ConflictError{Reason: reasonCurrency}
	}
	return nil
}

// billOfDue returns the bill a due date is of. One that is gone is a
// ConflictError.
func billOfDue(ctx context.Context, q querier, dueID int64) (int64, error) {
	var id int64
	err := q.QueryRow(ctx, `select bill_id from bill_dues where id = $1 and deleted_at is null`, dueID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, &ConflictError{Reason: reasonGone}
	}
	if err != nil {
		return 0, fmt.Errorf("find the bill of due date %d: %w", dueID, err)
	}
	return id, nil
}

// readDue reads a due date of the bill b with running split sp, and checks that
// the actor, unless nil, may add and remove its payments.
func (s *Service) readDue(ctx context.Context, q querier, actor *money.PersonID, b bills.Bill, sp *splits.Split, dueID int64) (payable, error) {
	p := payable{bill: b, split: sp}
	var err error
	if p.due, p.name, err = bills.LoadDue(ctx, q, dueID); errors.Is(err, bills.ErrNotFound) {
		return p, &ConflictError{Reason: reasonGone}
	} else if err != nil {
		return p, err
	}
	if p.group, p.entry, err = splits.EntryOfDue(ctx, q, dueID); err != nil {
		return p, err
	}
	if p.entry == 0 && sp.Covers(p.due) {
		p.group = sp.GroupID
	}
	if actor == nil {
		return p, nil
	}
	return p, s.mayPay(ctx, q, *actor, p)
}

// mayPay checks that the actor may add and remove payments of a due date: a
// member of the group that shares it, or for a private one a person who can edit
// the bill. ErrForbidden is for someone who sees the due date, ErrNotFound for
// anyone else.
func (s *Service) mayPay(ctx context.Context, q querier, actor money.PersonID, p payable) error {
	if p.group != 0 {
		if member, err := inGroup(ctx, q, actor, p.group); err != nil || member {
			return err
		}
	}
	r, err := s.billRights(ctx, q, actor, p.bill, p.split)
	if err != nil {
		return err
	}
	switch {
	case !r.See, seesPart(actor, p.bill, p.split) && (p.group != p.split.GroupID || !p.split.Covers(p.due)):
		return ErrNotFound
	case p.group != 0 || !r.Edit:
		return ErrForbidden
	}
	return nil
}

// lockDue locks the bill of a due date, after its groups, and reads the due date
// as readDue does.
func (s *Service) lockDue(ctx context.Context, tx pgx.Tx, actor *money.PersonID, dueID int64) (payable, error) {
	id, err := billOfDue(ctx, tx, dueID)
	if err != nil {
		return payable{}, err
	}
	b, sp, changed := splits.LockBill(ctx, tx, id)
	switch {
	case errors.Is(changed, bills.ErrNotFound):
		return payable{}, &ConflictError{Reason: reasonGone}
	case changed != nil && !errors.Is(changed, splits.ErrSplitChanged):
		return payable{}, changed
	}
	p, err := s.readDue(ctx, tx, actor, b, sp, dueID)
	if err != nil {
		return p, err
	}
	return p, changed
}

// LinkToDue links a transaction to the due date of a bill scheduled on a date.
// It needs edit rights on the transaction's account. A due date that a group
// shares needs membership of the group, a private one edit rights on the bill.
// A due date the actor does not see is ErrNotFound, and one too far away a
// ValidationError.
//
// The due date's actual amount becomes the total of its links, whatever it was
// before, and it is no longer Paid another way. The payments of a shared one all
// come from one person's accounts. The first makes that person its entry's
// payer: a ConflictError when they are not in the group. So is a due date in a
// settled month, a transaction with any link or in another currency than the bill,
// and the bill of an account's payment: LinkPayment links to that account instead.
func (s *Service) LinkToDue(ctx context.Context, actor money.PersonID, txID, billID int64, scheduledOn time.Time) error {
	acct, err := accountOfTransaction(ctx, s.db, txID)
	if err != nil {
		return err
	}
	see := func(r BillRights) bool { return r.See }
	return s.changeBill(ctx, actor, billID, see, func(tx pgx.Tx, b bills.Bill, _ *splits.Split, _ BillRights) error {
		if b.AccountID != nil {
			return &ConflictError{Reason: reasonPayAccount}
		}
		d, err := s.storeDue(ctx, tx, b, months.DateOf(scheduledOn))
		if err != nil {
			return err
		}
		return s.linkToDueTx(ctx, tx, &actor, txID, acct, d.ID, false)
	})
}

// linkToDueTx links txID, a transaction of acct, to a due date by the rules of
// LinkToDue. automatic marks a link that myFi makes by itself: for the actor,
// whose auto-confirm switch is on, or with a nil actor as myFi, which takes no
// rights and only a private due date. What the rules for a link by itself leave
// to a person is errNotAutomatic. Errors of the bills and splits packages come
// back as they are.
func (s *Service) linkToDueTx(ctx context.Context, tx pgx.Tx, actor *money.PersonID, txID, acct, dueID int64, automatic bool) error {
	if s.splits == nil {
		return errNoSplits
	}
	p, err := s.lockDue(ctx, tx, actor, dueID)
	if err != nil {
		return err
	}
	if p.bill.AccountID != nil {
		return &ConflictError{Reason: reasonPayAccount}
	}
	var entry splits.Entry
	switch {
	case actor == nil && p.group != 0:
		return errNotAutomatic
	case p.entry != 0:
		if entry, err = s.splits.LockEntryForLink(ctx, tx, *actor, p.group, p.entry); err != nil {
			return err
		}
	}
	if actor != nil {
		err = lockForEdit(ctx, tx, *actor, acct)
	} else {
		err = lockAccount(ctx, tx, acct)
	}
	if err != nil {
		return err
	}
	t, err := linkable(ctx, tx, txID, acct, "transactionId")
	if err != nil {
		return err
	}
	if err := billSource(ctx, tx, t); err != nil {
		return err
	}
	a, err := readLinkAccount(ctx, tx, acct)
	if err != nil {
		return err
	}
	if err := p.checkCurrency(ctx, tx, a.currency); err != nil {
		return err
	}
	var first bool
	if err := tx.QueryRow(ctx, `select not exists (select 1 from bill_links where bill_due_id = $1)`, dueID).Scan(&first); err != nil {
		return fmt.Errorf("read the links of due date %d: %w", dueID, err)
	}
	if automatic {
		if !first || p.due.Actual != nil || p.due.Closed {
			return errNotAutomatic
		}
		if p.group == 0 {
			if err := checkAutomatic(ctx, tx, t, p); err != nil {
				return err
			}
		}
	}
	if err := insertBillLink(ctx, tx, actor, &dueID, nil, t, a, automatic); err != nil {
		return err
	}
	var payer *money.PersonID
	var total *money.Cents
	if p.group != 0 {
		payer, total, err = splits.LinkedToDue(ctx, tx, p.group, dueID)
	} else {
		total, err = splits.DueTotal(ctx, tx, dueID)
	}
	if err != nil {
		return err
	}
	if _, err := s.setPaid(ctx, tx, p, total); err != nil {
		return err
	}
	if p.entry != 0 {
		if !first {
			payer = nil
		}
		if _, err := s.splits.SetLinkedActual(ctx, tx, *actor, p.group, entry.ID, payer); err != nil {
			return err
		}
	}
	if err := clearSuggestions(ctx, tx, txID); err != nil {
		return err
	}
	return record(ctx, tx, acct, actor, ActionLink, nil, p.link(txID, automatic))
}

// setPaid gives a due date the total of its payments as its actual amount, nil
// for none, and takes Paid another way off it. One that has no expected amount, and
// no payment any more, expects what it had as its actual one, and so does its bill
// when it is the only due date. It returns the due date as it is then.
func (s *Service) setPaid(ctx context.Context, tx pgx.Tx, p payable, total *money.Cents) (bills.Due, error) {
	d := p.due
	guess := total == nil && d.Expected == nil
	if guess {
		d.Expected = d.Actual
	}
	d.Actual, d.Closed = total, false
	d, err := bills.SaveDue(ctx, tx, d, p.bill.Owner, s.now())
	if err != nil || !guess || !p.bill.IsOnly(d) {
		return d, err
	}
	_, err = s.followOnly(ctx, tx, p.bill, p.split, d)
	return d, err
}

// link is the history record of a payment of the due date. It names the split
// entry, for the group, or else the bill, for people who see it.
func (p payable) link(txID int64, automatic bool) linkRecord {
	r := linkRecord{Kind: linkBill, TransactionID: txID, Automatic: automatic}
	if p.entry != 0 {
		r.GroupID, r.BillID = &p.group, &p.entry
	} else {
		r.OwnBillID = &p.bill.ID
	}
	return r
}

// afterDueUnlink brings a due date in line after it lost a payment, or after the bank
// changed one. Its split entry follows, and without any payment left the due date is
// open again and the entry has its payer from before. One without an entry that is in
// the bill's currency from now on may be its split's. actor is nil when no person made
// the change.
func (s *Service) afterDueUnlink(ctx context.Context, tx pgx.Tx, actor *money.PersonID, p payable) error {
	total, err := splits.DueTotal(ctx, tx, p.due.ID)
	if err != nil {
		return err
	}
	d, err := s.setPaid(ctx, tx, p, total)
	if err != nil {
		return err
	}
	if p.entry != 0 {
		return s.splits.SyncEntry(ctx, tx, actor, d.ID, nil)
	}
	return s.makeEntry(ctx, tx, p.bill, p.split, d)
}

// corrected is the SQL test that transaction t differs from its link l of a bill.
const corrected = `(t.amount_cents, t.posted_on) <> (l.snap_amount_cents, l.snap_posted_on)`

// followAmounts brings the payments of due dates from a connection's accounts, and the
// transactions split alone there, or those of a group's entries, in line with the amounts
// and dates the bank gives now, but for those of settled months. It looks for every one that differs,
// not only those of the last sync, so it also finishes what an earlier run did not. A
// failure for one does not stop the others.
func (s *Service) followAmounts(ctx context.Context, of followed) error {
	if s.splits == nil {
		return nil
	}
	type payment struct{ tx, acct, due, bill int64 }
	rows, err := s.db.Query(ctx, `select t.id, t.account_id, d.id, d.bill_id
		from bill_links l join transactions t on t.id = l.transaction_id join accounts a on a.id = t.account_id
		join bill_dues d on d.id = l.bill_due_id
		where ($3 or a.connection_id = $1 or `+paysGroup+`) and a.removed_at is null and `+corrected+`
		  and d.deleted_at is null and not exists (select 1 from split_entries e join settled_months m on m.group_id = e.group_id and m.month = e.month
			where e.bill_due_id = d.id and e.deleted_at is null)
		order by t.id`, of.args()...)
	if err != nil {
		return fmt.Errorf("list corrected payments: %w", err)
	}
	ps, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (payment, error) {
		var p payment
		err := r.Scan(&p.tx, &p.acct, &p.due, &p.bill)
		return p, err
	})
	if err != nil {
		return fmt.Errorf("list corrected payments: %w", err)
	}
	var errs []error
	for _, p := range ps {
		unlinked := false
		err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) (err error) {
			unlinked, err = s.followAmount(ctx, tx, p.tx, p.acct, p.due)
			return err
		})
		if errors.Is(err, splits.ErrSplitChanged) {
			continue // the next sync or the daily run tries again
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("transaction %d: %w", p.tx, err))
		} else if unlinked {
			// Another charge may pay the due date.
			s.matchBill(ctx, p.bill)
		}
	}
	return errors.Join(append(errs, s.followAlone(ctx, of))...)
}

// followAlone is followAmounts for the transactions split alone.
func (s *Service) followAlone(ctx context.Context, of followed) error {
	type part struct{ Tx, Acct, Group, Entry int64 }
	rows, err := s.db.Query(ctx, `select t.id, t.account_id, e.group_id, e.id
		from bill_links l join transactions t on t.id = l.transaction_id join accounts a on a.id = t.account_id
		join split_entries e on e.id = l.entry_id
		where ($3 or a.connection_id = $1 or e.group_id = $2) and a.removed_at is null and `+corrected+` and e.deleted_at is null
		  and (a.currency = 'USD' or t.amount_cents >= 0)
		  and not exists (select 1 from settled_months m where m.group_id = e.group_id and m.month = e.month)
		order by t.id`, of.args()...)
	if err != nil {
		return fmt.Errorf("list corrected split transactions: %w", err)
	}
	ps, err := pgx.CollectRows(rows, pgx.RowToStructByPos[part])
	if err != nil {
		return fmt.Errorf("list corrected split transactions: %w", err)
	}
	var errs []error
	for _, p := range ps {
		unlinked := false
		err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
			var err error
			unlinked, err = s.followEntry(ctx, tx, p.Tx, p.Acct, p.Group, p.Entry)
			return err
		})
		if err != nil {
			errs = append(errs, fmt.Errorf("transaction %d: %w", p.Tx, err))
		} else if unlinked {
			// As after Unlink.
			s.suggestQuietly(ctx, p.Tx)
		}
	}
	return errors.Join(errs...)
}

// followEntry gives the entry of a transaction split alone the amount that the
// transaction has now. The percentages stay, and so does an amount that a person typed.
// A group counts in US dollars, so an amount that is in another currency by now changes
// nothing.
// A transaction that is no longer money out is not split any more, and it reports true.
// Its entry goes, also with a typed amount, which the group's history keeps. A new date
// is the link's alone: the entry stays in its month.
func (s *Service) followEntry(ctx context.Context, tx pgx.Tx, txID, acct, group, entry int64) (bool, error) {
	e, open, err := s.splits.LockOpenEntry(ctx, tx, group, entry)
	if err != nil || !open {
		return false, err
	}
	if err := lockAccount(ctx, tx, acct); err != nil {
		return false, err
	}
	var amount, was, others int64
	var automatic, dateOnly bool
	err = tx.QueryRow(ctx, `select t.amount_cents, l.automatic, t.amount_cents = l.snap_amount_cents, x.total, x.others from bill_links l join transactions t on t.id = l.transaction_id
		join accounts a on a.id = t.account_id
		cross join lateral (select -sum(o.snap_amount_cents)::bigint total, count(*) - 1 others from bill_links o where o.entry_id = l.entry_id) x
		where t.id = $1 and l.entry_id = $2 and `+corrected+`
		  and (a.currency = 'USD' or t.amount_cents >= 0)`, txID, entry).Scan(&amount, &automatic, &dateOnly, &was, &others)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read a corrected split transaction: %w", err)
	}
	unlink := amount >= 0
	if unlink {
		_, err = tx.Exec(ctx, `delete from bill_links where transaction_id = $1`, txID)
	} else {
		err = correctLink(ctx, tx, txID)
	}
	if err != nil {
		return false, fmt.Errorf("correct a split transaction: %w", err)
	}
	if dateOnly && !unlink {
		return false, nil
	}
	switch typed := e.Actual != nil && int64(*e.Actual) != was; {
	case unlink && others == 0:
		err = s.splits.RemoveEntry(ctx, tx, nil, group, entry)
	case typed:
	default:
		err = s.splits.FollowTransactions(ctx, tx, e)
	}
	if err != nil || !unlink {
		return false, err
	}
	return true, record(ctx, tx, acct, nil, ActionUnlink, linkRecord{Kind: linkBill, TransactionID: txID, Automatic: automatic, GroupID: &group, BillID: &entry}, nil)
}

// correctLink gives the link of a transaction to a bill the amount and date that the
// transaction has now.
func correctLink(ctx context.Context, tx pgx.Tx, txID int64) error {
	_, err := tx.Exec(ctx, `update bill_links l set snap_amount_cents = t.amount_cents, snap_posted_on = t.posted_on
		from transactions t where t.id = l.transaction_id and t.id = $1`, txID)
	return err
}

// followAmount gives the link of txID, a transaction of acct, to a due date the
// transaction's date and amount, and the due date and its split entry their new total. An
// amount of a shared one that a person typed stays, and so does one in a settled
// month. Answers to a difference were for the old total, so they go from every payment
// of the due date. A transaction that is no longer money out pays nothing: myFi
// unlinks it, and it reports true. A link or a due date that is another now stays as
// it is.
func (s *Service) followAmount(ctx context.Context, tx pgx.Tx, txID, acct, dueID int64) (bool, error) {
	p, err := s.lockDue(ctx, tx, nil, dueID)
	if err != nil {
		return false, err
	}
	var conflict *splits.ConflictError
	if err := splits.CheckOpen(ctx, tx, dueID); errors.As(err, &conflict) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	if err := lockAccount(ctx, tx, acct); err != nil {
		return false, err
	}
	was, err := splits.DueTotal(ctx, tx, dueID)
	if err != nil {
		return false, err
	}
	var amount money.Cents
	var automatic, dateOnly bool
	err = tx.QueryRow(ctx, `select t.amount_cents, l.automatic, t.amount_cents = l.snap_amount_cents from bill_links l join transactions t on t.id = l.transaction_id
		where t.id = $1 and l.bill_due_id = $2 and `+corrected, txID, dueID).Scan(&amount, &automatic, &dateOnly)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read a corrected payment: %w", err)
	}
	unlink := amount >= 0
	if unlink {
		_, err = tx.Exec(ctx, `delete from bill_links where transaction_id = $1`, txID)
	} else {
		err = correctLink(ctx, tx, txID)
	}
	if err != nil {
		return false, fmt.Errorf("correct a payment: %w", err)
	}
	if dateOnly && !unlink {
		return false, nil
	}
	if _, err := tx.Exec(ctx, `update bill_links set acknowledged_by = null, acknowledged_at = null, amount_answer = null
		where bill_due_id = $1`, dueID); err != nil {
		return false, fmt.Errorf("clear the answers to a payment: %w", err)
	}
	if typed := p.group != 0 && !equalCents(p.due.Actual, was); !typed {
		if err := s.afterDueUnlink(ctx, tx, nil, p); err != nil {
			return false, err
		}
	}
	if !unlink {
		return false, nil
	}
	return true, record(ctx, tx, acct, nil, ActionUnlink, p.link(txID, automatic), nil)
}

// CreateBillFromTransaction makes a bill of the actor's as CreateBill does, whose
// first due date the transaction pays. Without in.PaidFrom the bill is paid from
// the transaction's account, and in.Actual means nothing. The rules of LinkToDue
// apply, and with in.Split the transaction must be in US dollars. Both are stored,
// or neither.
func (s *Service) CreateBillFromTransaction(ctx context.Context, actor money.PersonID, txID int64, in BillInput) (BillView, error) {
	acct, err := accountOfTransaction(ctx, s.db, txID)
	if err != nil {
		return BillView{}, err
	}
	have, err := rightsOn(ctx, s.db, actor, acct)
	if err != nil {
		return BillView{}, err
	}
	if err := need(have, RightsEdit); err != nil {
		return BillView{}, err
	}
	if in.PaidFrom == nil {
		in.PaidFrom = &acct
	}
	in.Actual = nil
	if in.Split != nil {
		if ok, err := inDollars(ctx, s.db, acct); err != nil {
			return BillView{}, err
		} else if !ok {
			return BillView{}, &ConflictError{Reason: reasonNotDollars}
		}
	}
	return s.createBill(ctx, actor, in, func(tx pgx.Tx, b bills.Bill) error {
		d, err := bills.StoreDue(ctx, tx, b, b.Schedule.First)
		if err != nil {
			return err
		}
		return s.linkToDueTx(ctx, tx, &actor, txID, acct, d.ID, false)
	}, acct)
}

// dueCandidate is a due date as a link candidate.
func dueCandidate(id int64, name string, on time.Time, expected money.Cents) match.Candidate {
	low, high := match.Around(expected, rangeBP)
	return match.Candidate{Kind: TargetBill, ID: id, Name: name, Expected: expected, Low: low, High: high, On: on}
}

// fitsDue reports whether a transaction may be the payment of a private due
// date: at most expectedDays days apart, the amount within rangeBP of it.
func fitsDue(t match.Txn, c match.Candidate) bool {
	return match.InRange(t, c) && daysBetween(t.On, c.On) <= expectedDays
}

// loneDue returns the private due date a transaction may link to by itself: t is
// a posted synced charge, and the candidates of every editor together are
// exactly that one. checkAutomatic has the rest of the rules.
func loneDue(t Transaction, plans []plan) (int64, bool) {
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
	if only == nil || only.Kind != TargetBill || only.shared {
		return 0, false
	}
	return only.ID, true
}

// autoMatch links t to a private due date as myFi. It reports whether it did. A
// link the rules leave to a person, or refuse, is not an error: the caller
// stores the suggestion instead.
func (s *Service) autoMatch(ctx context.Context, t Transaction, dueID int64) (bool, error) {
	err := fromBills(pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		return s.linkToDueTx(ctx, tx, nil, t.ID, t.AccountID, dueID, true)
	}))
	if errors.Is(err, errNotAutomatic) {
		return false, nil
	}
	if refused(err) {
		s.log.LogAttrs(ctx, slog.LevelInfo, "automatic link refused",
			slog.Int64("transaction_id", t.ID), slog.Int64("bill_due_id", dueID), slog.Any("error", err))
		return false, nil
	}
	return err == nil, err
}

// checkAutomatic checks, with the bill and the account locked, what a link of t
// to a private due date by itself needs beyond the candidate lists: a posted
// synced charge that fits, on an account the bill is paid from, with no link
// undone before and no rejected suggestion of the due date, and no other posted
// transaction without a link that fits.
func checkAutomatic(ctx context.Context, tx pgx.Tx, t Transaction, p payable) error {
	if t.Source != SourceSynced || p.due.Expected == nil {
		return errNotAutomatic
	}
	c := dueCandidate(p.due.ID, p.name, p.due.On, *p.due.Expected)
	if !fitsDue(txnOf(t), c) {
		return errNotAutomatic
	}
	undone, err := readUndone(ctx, tx, t.AccountID, t.ID)
	if err != nil {
		return err
	}
	var rejected, pays bool
	if err := tx.QueryRow(ctx, `select exists (select 1 from suggestions
			where transaction_id = $1 and target_kind = $2 and target_id = $3 and state = 'rejected'),
			exists (select 1 from transactions t, bills b where t.id = $1 and b.id = $4 and `+paysPrivate+`)`,
		t.ID, TargetBill, p.due.ID, p.bill.ID).Scan(&rejected, &pays); err != nil {
		return fmt.Errorf("check an automatic link: %w", err)
	}
	if undone || rejected || !pays {
		return errNotAutomatic
	}
	rows, err := tx.Query(ctx, `select t.posted_on, t.amount_cents from transactions t, bills b
		where b.id = $1 and t.id <> $2 and `+paysPrivate+` and not t.pending and t.source <> 'expected' and t.amount_cents < 0
		  and abs(t.posted_on - $3::date) <= $4 and `+noLinks, p.bill.ID, t.ID, p.due.On, expectedDays)
	if err != nil {
		return fmt.Errorf("list other charges: %w", err)
	}
	others, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Transaction, error) {
		var o Transaction
		err := r.Scan(&o.PostedOn, &o.Amount)
		return o, err
	})
	if err != nil {
		return fmt.Errorf("list other charges: %w", err)
	}
	if slices.ContainsFunc(others, func(o Transaction) bool { return fitsDue(txnOf(o), c) }) {
		return errNotAutomatic
	}
	return nil
}

// matchBill looks for payments of a bill after it was added or changed: the
// posted synced charges of the last suggestDays days without a link, within
// expectedDays of one of its open private due dates, get their suggestions
// again, which links one that fits. A failure is logged, never returned.
func (s *Service) matchBill(ctx context.Context, billID int64) {
	err := func() error {
		rows, err := s.db.Query(ctx, `select t.id from transactions t, bills b
			where b.id = $1 and `+paysPrivate+` and t.source = 'synced' and not t.pending and t.amount_cents < 0 and t.posted_on >= $2
			  and exists (select 1 from bill_dues d where d.bill_id = b.id and `+waiting+` and not `+sharedDue+`
				and abs(t.posted_on - d.due_on) <= $3)
			  and `+noLinks+`
			order by t.posted_on, t.id`, billID, s.today().AddDate(0, 0, -suggestDays), expectedDays)
		if err != nil {
			return fmt.Errorf("list transactions to link: %w", err)
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return fmt.Errorf("list transactions to link: %w", err)
		}
		return s.suggestFor(ctx, ids)
	}()
	if err != nil && ctx.Err() == nil {
		s.log.LogAttrs(ctx, slog.LevelError, "link suggestions failed", slog.Int64("bill_id", billID), slog.Any("error", err))
	}
}

// privateDue is a private due date that waits for a payment, with its bill.
type privateDue struct {
	bill bills.Bill
	due  bills.Due
}

// privateDues returns the private due dates that wait for a payment, of those read
// gives for each of the bills that where, a condition on bills b with args,
// selects, as the actor sees them. The payments of accounts are no private bills.
// What the owner's bill has from before a split is for the owner alone.
func (s *Service) privateDues(ctx context.Context, q querier, actor money.PersonID, read func(bills.Bill) ([]bills.Due, error),
	where string, args ...any) ([]privateDue, error) {
	rows, err := q.Query(ctx, `select b.id from bills b where b.account_id is null and (`+where+`) order by b.id`, args...)
	if err != nil {
		return nil, fmt.Errorf("list private bills: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, fmt.Errorf("list private bills: %w", err)
	}
	var out []privateDue
	for _, id := range ids {
		b, sp, _, err := s.readBill(ctx, q, actor, id)
		if err != nil {
			return nil, err
		}
		if seesPart(actor, b, sp) {
			continue
		}
		dues, err := read(b)
		if err != nil {
			return nil, err
		}
		shared, err := collectIDs(ctx, q, `select d.id from bill_dues d where d.bill_id = $1 and `+sharedDue, id)
		if err != nil {
			return nil, err
		}
		for _, d := range dues {
			if shared[d.ID] || d.Actual != nil || d.Closed || d.Expected == nil || sp.Covers(d) {
				continue
			}
			out = append(out, privateDue{b, d})
		}
	}
	return out, nil
}

// billRows returns the open due dates of bills paid from an account, as the actor
// sees them, each as an expected transaction with no ID: every one so far and the
// next, as GetBill has them. It names its bill and scheduled date for people who can
// open the bill and see that due date.
//
// A split one is among them when its payer picked the account for the split it is
// of (entryPicks) and can still pay from it. Anyone who cannot open the bill reads
// LabelSplitBill. The payments of accounts are not among them.
func (s *Service) billRows(ctx context.Context, q querier, actor money.PersonID, account int64) ([]Transaction, error) {
	dues, err := s.privateDues(ctx, q, actor, func(b bills.Bill) ([]bills.Due, error) {
		return bills.AllDues(ctx, q, b, s.today(), time.Time{}, nil)
	}, `b.paid_from_account_id = $1`, account)
	if err != nil {
		return nil, err
	}
	out := make([]Transaction, 0, len(dues))
	for _, d := range dues {
		out = append(out, billRow(d.bill, d.due, account))
	}
	shared, err := s.splitRows(ctx, q, actor, account)
	return append(out, shared...), err
}

// splitRows returns the rows of billRows that a group splits.
func (s *Service) splitRows(ctx context.Context, q querier, actor money.PersonID, account int64) ([]Transaction, error) {
	if s.splits == nil {
		return nil, nil
	}
	ids, err := collectIDs(ctx, q, `select sp.bill_id from bill_splits sp join bills b on b.id = sp.bill_id
		where sp.paid_from_account_id = $1 and b.account_id is null`, account)
	if err != nil {
		return nil, err
	}
	out := []Transaction{}
	for _, id := range slices.Sorted(maps.Keys(ids)) {
		b, sp, r, err := s.readBill(ctx, q, actor, id)
		if err != nil {
			return nil, err
		}
		dues, err := bills.AllDues(ctx, q, b, s.today(), time.Time{}, nil)
		if err != nil {
			return nil, err
		}
		entries, err := s.splits.EntriesOf(ctx, q, id)
		if err != nil {
			return nil, err
		}
		made := make([]int64, 0, len(entries))
		for _, e := range entries {
			made = append(made, e.ID)
		}
		picks, err := entryPicks(ctx, q, made)
		if err != nil {
			return nil, err
		}
		running, err := splitPicks(ctx, q, []int64{id})
		if err != nil {
			return nil, err
		}
		hidden, err := hiddenDues(ctx, q, actor, b, sp)
		if err != nil {
			return nil, err
		}
		for _, d := range dues {
			if d.Actual != nil || d.Closed || d.Expected == nil {
				continue
			}
			name, from := b.Name, int64(0)
			if e, ok := entries[d.ID]; ok && d.ID != 0 {
				name, from = e.Payee, picks[e.ID]
			} else if sp.Covers(d) {
				from = running[id]
			}
			if from != account {
				continue
			}
			row := billRow(b, d, account)
			row.Description = name
			if !r.See || r.Anonymous || d.ID != 0 && slices.Contains(hidden, d.ID) {
				row.Description, row.BillID, row.ScheduledOn, row.Repeat = LabelSplitBill, nil, nil, RepeatNone
			}
			out = append(out, row)
		}
	}
	return out, nil
}

// billRow is a due date of a bill as an expected transaction of the
// account it is paid from.
func billRow(b bills.Bill, d bills.Due, account int64) Transaction {
	return Transaction{AccountID: account, PostedOn: d.On, Amount: -*d.Expected, Description: b.Name, Source: SourceExpected,
		Repeat: repeatOf(b.Schedule.Repeat), Links: []LinkSummary{}, BillDue: true, BillID: &b.ID, ScheduledOn: &d.ScheduledOn}
}

// repeatOf is a bill's repeat as an expected transaction has it.
func repeatOf(r bills.Repeat) string {
	if r == bills.Never {
		return RepeatNone
	}
	return string(r)
}

// seesPrivate reports whether the actor sees the private due dates of a bill.
func (s *Service) seesPrivate(ctx context.Context, q querier, actor money.PersonID, billID int64) (bool, error) {
	b, sp, r, err := s.readBill(ctx, q, actor, billID)
	if errors.Is(err, bills.ErrNotFound) {
		return false, nil
	}
	return err == nil && r.See && !seesPart(actor, b, sp), err
}

// dueMatch is how the payments of a private due date compare with it, for one of
// its links, with what an answer needs. asks says the link is the newest of its
// due date, later that the bill has a newer one on any due date, and foreign that
// the due date, or the account of a payment of it, is in another currency than the
// bill, which is in currency.
type dueMatch struct {
	ExpectedMatch
	acknowledged, asks, later, repeats, foreign bool
	answer                                      *string
	currency                                    string
	edit                                        bool // the actor can edit the bill
}

// dueMatches returns the comparison for each of the transactions that pays a
// private due date the actor sees, by transaction. Actual is the total of the
// due date's payments. Only the newest payment of a due date can be different or
// wait for an answer, and only the newest of the bill offers the new amount, in the
// bill's currency.
func (s *Service) dueMatches(ctx context.Context, q querier, actor money.PersonID, txIDs []int64) (map[int64]dueMatch, error) {
	type row struct {
		tx, bill int64
		due      string   // the currency of the due date, "" for the bill's
		paid     []string // those of the accounts its payments are from
		dueMatch
	}
	rows, err := q.Query(ctx, `select l.transaction_id, b.id, l.automatic, l.acknowledged_at is not null, l.amount_answer,
			coalesce(d.name, `+bills.NameSQL+`), d.due_on, -d.expected_cents, (select sum(x.snap_amount_cents) from bill_links x where x.bill_due_id = d.id)::bigint,
			b.repeat, b.repeat <> 'never' and b.stopped_on is null,
			not exists (select 1 from bill_links n where n.bill_due_id = d.id and (n.at, n.id) > (l.at, l.id)),
			exists (select 1 from bill_links n join bill_dues o on o.id = n.bill_due_id where o.bill_id = b.id and (n.at, n.id) > (l.at, l.id)),
			coalesce(d.currency, ''),
			array(select distinct a.currency from bill_links x join transactions t on t.id = x.transaction_id join accounts a on a.id = t.account_id
				where x.bill_due_id = d.id)
		from bill_links l join bill_dues d on d.id = l.bill_due_id join bills b on b.id = d.bill_id
		where l.transaction_id = any($1) and d.expected_cents is not null and not `+sharedDue, txIDs)
	if err != nil {
		return nil, fmt.Errorf("read the payments of bills: %w", err)
	}
	got, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (row, error) {
		var x row
		var repeat bills.Repeat
		err := r.Scan(&x.tx, &x.bill, &x.Automatic, &x.acknowledged, &x.answer, &x.Description, &x.ExpectedOn, &x.Expected, &x.Actual,
			&repeat, &x.repeats, &x.asks, &x.later, &x.due, &x.paid)
		x.Bill = true
		x.Repeat, x.Difference = repeatOf(repeat), x.Actual-x.Expected
		return x, err
	})
	if err != nil {
		return nil, fmt.Errorf("read the payments of bills: %w", err)
	}
	type sight struct {
		see, edit bool
		currency  string
	}
	seen := map[int64]sight{}
	out := map[int64]dueMatch{}
	for _, x := range got {
		v, ok := seen[x.bill]
		if !ok {
			b, sp, r, err := s.readBill(ctx, q, actor, x.bill)
			if err != nil {
				return nil, err
			}
			v = sight{see: r.See && !seesPart(actor, b, sp), edit: r.Edit}
			if v.currency, err = currencyOf(ctx, q, b, sp); err != nil {
				return nil, err
			}
			seen[x.bill] = v
		}
		if !v.see {
			continue
		}
		x.currency = v.currency
		x.foreign = dueCurrency(bills.Due{Currency: x.due}, false, v.currency) != v.currency ||
			slices.ContainsFunc(x.paid, func(c string) bool { return c != v.currency })
		open := x.repeats && !x.later && !x.foreign && x.answer == nil
		x.State = matchState(x.Actual, x.Expected, x.acknowledged || !x.asks, open)
		x.edit, x.Undoable = v.edit, v.edit
		x.AmountOffer = open && v.edit && (x.State == MatchDifferent || x.State == MatchOffer)
		out[x.tx] = x.dueMatch
	}
	return out, nil
}

// AnswerDifference records a person's answers to the payment txID of a private
// due date whose payments differ from the expected amount: Got it, then the
// amount answer. It needs edit rights on the transaction's account, and an
// amount answer on the bill too. An answer counts for everyone.
//
// Got it on a payment as expected is a ValidationError on "acknowledge", and
// again does nothing. An amount answer needs Got it, here or earlier, a bill that
// repeats and is not stopped, its newest payment, a due date and payments in the bill's
// currency, and no earlier answer: otherwise a ConflictError. AmountChange sets the bill's
// expected amount to the total of the due date's payments, by the rules of
// UpdateBill, and AmountKeep leaves it. A transaction that pays no private due date
// the actor sees is a ConflictError.
func (s *Service) AnswerDifference(ctx context.Context, actor money.PersonID, txID int64, in MatchUpdate) error {
	acct, err := accountOfTransaction(ctx, s.db, txID)
	if err != nil {
		return err
	}
	billID, err := paidPrivately(ctx, s.db, txID)
	if err != nil {
		return err
	}
	err = fromBills(pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var b bills.Bill
		var sp *splits.Split
		if billID != 0 {
			var err error
			if b, sp, err = splits.LockBill(ctx, tx, billID); err != nil {
				return err
			}
		}
		if err := lockForEdit(ctx, tx, actor, acct); err != nil {
			return err
		}
		if err := in.validate(); err != nil {
			return err
		}
		got, err := s.dueMatches(ctx, tx, actor, []int64{txID})
		if err != nil {
			return err
		}
		m, ok := got[txID]
		if now, err := paidPrivately(ctx, tx, txID); err != nil {
			return err
		} else if !ok || now != billID {
			return &ConflictError{Reason: reasonNotMatched}
		}
		if in.Acknowledge && !m.acknowledged {
			switch {
			case money.Within(m.Actual, m.Expected, matchToleranceBP):
				return &ValidationError{Field: "acknowledge", Message: paidAsExpected}
			case !m.asks:
				return &ConflictError{Reason: reasonAnswerLater}
			}
			if _, err := tx.Exec(ctx, `update bill_links set acknowledged_by = $2, acknowledged_at = $3 where transaction_id = $1`,
				txID, int64(actor), s.now()); err != nil {
				return fmt.Errorf("acknowledge a payment: %w", err)
			}
			m.acknowledged = true
			if err := record(ctx, tx, acct, &actor, ActionMatchAcknowledged, nil, matchRecord{TransactionID: txID}); err != nil {
				return err
			}
		}
		if in.Amount == nil {
			return nil
		}
		return s.answerAmount(ctx, tx, actor, acct, txID, b, sp, m, *in.Amount)
	}))
	if err != nil {
		return err
	}
	if in.Amount != nil && *in.Amount == AmountChange {
		// The new amount may fit a charge the old one did not.
		s.matchBill(ctx, billID)
	}
	return nil
}

// answerAmount records the amount answer to the payment m of the locked bill b.
func (s *Service) answerAmount(ctx context.Context, tx pgx.Tx, actor money.PersonID, acct, txID int64, b bills.Bill, sp *splits.Split,
	m dueMatch, choice string) error {
	switch {
	case !m.edit:
		return ErrForbidden
	case !m.acknowledged:
		return &ConflictError{Reason: reasonGotItFirst}
	case m.answer != nil:
		return &ConflictError{Reason: reasonAnswered}
	case m.Repeat == RepeatNone:
		return &ConflictError{Reason: reasonNoRepeat}
	case !m.repeats:
		return &ConflictError{Reason: reasonStopped}
	case m.later:
		// Its amount would come from a payment older than the latest.
		return &ConflictError{Reason: reasonAnswerLater}
	case m.foreign:
		return &ConflictError{Reason: reasonOtherAmount}
	}
	var was money.Cents
	if b.Expected != nil {
		was = -*b.Expected
	}
	is, stored := was, "kept"
	if choice == AmountChange {
		is, stored = m.Actual, "changed"
		before, err := s.billState(ctx, tx, b, sp)
		if err != nil {
			return err
		}
		next, sp, err := s.reschedule(ctx, tx, actor, b, b, sp, -m.Actual, b.Schedule, false)
		if err != nil {
			return err
		}
		after, err := s.billState(ctx, tx, next, sp)
		if err != nil {
			return err
		}
		if err := s.recordBill(ctx, tx, &actor, splits.KindSharedChanged, before, after); err != nil {
			return err
		}
		if err := s.makeDue(ctx, tx, next, sp); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `update bill_links set amount_answer = $2 where transaction_id = $1`, txID, stored); err != nil {
		return fmt.Errorf("answer the amount of a payment: %w", err)
	}
	return record(ctx, tx, acct, &actor, ActionMatchAmount,
		matchRecord{TransactionID: txID, OwnBillID: &b.ID, Amount: &was, Currency: m.currency},
		matchRecord{TransactionID: txID, OwnBillID: &b.ID, Answer: stored, Amount: &is, Currency: m.currency})
}

// paidPrivately returns the bill whose private due date a transaction pays, or 0.
func paidPrivately(ctx context.Context, q querier, txID int64) (int64, error) {
	var id int64
	err := q.QueryRow(ctx, `select d.bill_id from bill_links l join bill_dues d on d.id = l.bill_due_id
		where l.transaction_id = $1 and not `+sharedDue, txID).Scan(&id)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return 0, fmt.Errorf("read what transaction %d pays: %w", txID, err)
	}
	return id, nil
}

// dueCandidates returns the due dates of bills that wait for a payment and that
// t may pay, for the editor p of t's account, whose owner is owner. Each is in the
// currency of that account. The payments of accounts are candidates of their own
// (paymentCandidates).
//
// One that a group shares needs both p and owner in the group and an unsettled
// month, and its bill's earlier payments help to recognize t. Before it has a
// split entry it is for a t within expectedDays of it. While the running split covers a due date of a repeating bill, the bill has an
// auto-confirm switch.
//
// A private one needs t to fit it (fitsDue) and p to be able to edit the bill. A
// bill paid from an account takes charges of that account alone. One without an
// account is for its owner, and so is what a running split does not cover.
func dueCandidates(ctx context.Context, q querier, p, owner money.PersonID, t Transaction, cache *suggestCache) ([]candidate, error) {
	rows, err := q.Query(ctx, `select d.id, d.bill_id, coalesce(e.payee, d.name, b.name), d.due_on, d.expected_cents,
			g.id is not null, b.repeat <> 'never' and sp.group_id is not null and sp.group_id = g.id
		from bill_dues d join bills b on b.id = d.bill_id
		left join split_entries e on e.bill_due_id = d.id and e.deleted_at is null
		left join bill_splits run on run.bill_id = b.id and run.ended_on is null
		left join bill_splits sp on sp.id = run.id and `+splits.CoversSQL+`
		left join split_groups g on g.id = coalesce(e.group_id, sp.group_id)
		where d.deleted_at is null and d.expected_cents is not null and b.account_id is null
		  and (select a.currency from accounts a where a.id = $3) = case when g.id is not null then 'USD' else `+bills.CurrencySQL+` end
		  and not exists (select 1 from bill_links l where l.bill_due_id = d.id)
		  and d.closed_at is null and coalesce(e.actual_cents, d.actual_cents) is null
		  and case when g.id is not null then
			exists (select 1 from group_members m where m.group_id = g.id and m.person_id = $1)
			and exists (select 1 from group_members m where m.group_id = g.id and m.person_id = $2)
			and not exists (select 1 from settled_months s where s.group_id = g.id and s.month = e.month)
			and (e.id is not null or abs(d.due_on - $4::date) <= $5)
		  else
			abs(d.due_on - $4::date) <= $5
			and case when b.paid_from_account_id is null then b.owner_id = $1 else b.paid_from_account_id = $3 end
			and (run.id is null or b.owner_id = $1)
		  end
		order by d.id`, int64(p), int64(owner), t.AccountID, t.PostedOn, expectedDays)
	if err != nil {
		return nil, fmt.Errorf("list bill candidates: %w", err)
	}
	type dueRow struct {
		candidate
		bill    int64
		repeats bool
	}
	got, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (dueRow, error) {
		var x dueRow
		var id int64
		var name string
		var on time.Time
		var expected money.Cents
		err := r.Scan(&id, &x.bill, &name, &on, &expected, &x.shared, &x.repeats)
		x.Candidate = dueCandidate(id, name, on, expected)
		return x, err
	})
	if err != nil {
		return nil, fmt.Errorf("list bill candidates: %w", err)
	}
	var out []candidate
	for _, x := range got {
		if !x.shared {
			if fitsDue(txnOf(t), x.Candidate) {
				out = append(out, x.candidate)
			}
			continue
		}
		key := autoKey{AutoBill, x.bill}
		past, ok := cache.past[key]
		if !ok {
			past, err = collectStrings(ctx, q, `select l.snap_description from bill_links l join bill_dues d on d.id = l.bill_due_id
				where d.bill_id = $1 order by l.at desc, l.id desc limit $2`, x.bill, pastDescriptions)
			if err != nil {
				return nil, err
			}
			cache.past[key] = past
		}
		x.PastDescriptions = past
		if x.repeats {
			x.key = &key
		}
		out = append(out, x.candidate)
	}
	return out, nil
}

// describeBill fills in the due date that a suggestion links to: its name, date
// and amount, and for one that a group shares its entry, if it has one yet, the
// group and the actor's share. It reports false when the actor could no longer
// link to it.
func (s *Service) describeBill(ctx context.Context, q querier, actor money.PersonID, g *Suggestion) (bool, error) {
	var gone *ConflictError
	id, err := billOfDue(ctx, q, g.TargetID)
	if errors.As(err, &gone) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	b, sp, _, err := s.readBill(ctx, q, actor, id)
	if err != nil {
		return false, err
	}
	p, err := s.readDue(ctx, q, &actor, b, sp, g.TargetID)
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrForbidden) || errors.As(err, &gone) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	a, err := readLinkAccount(ctx, q, g.AccountID)
	if err != nil {
		return false, err
	}
	if err := p.checkCurrency(ctx, q, a.currency); errors.As(err, &gone) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	var open bool
	var actual *money.Cents
	if err := q.QueryRow(ctx, `select not exists (select 1 from bill_links l where l.bill_due_id = d.id)
			and not exists (select 1 from settled_months s where s.group_id = e.group_id and s.month = e.month), e.actual_cents
		from bill_dues d left join split_entries e on e.bill_due_id = d.id and e.deleted_at is null where d.id = $1`, p.due.ID).
		Scan(&open, &actual); err != nil {
		return false, fmt.Errorf("read due date %d: %w", p.due.ID, err)
	}
	if !open || p.entry == 0 && (p.due.Actual != nil || p.due.Closed) {
		return false, nil
	}
	var amount money.Cents
	switch {
	case actual != nil:
		amount = *actual
	case p.due.Expected != nil:
		amount = *p.due.Expected
	}
	g.TargetName, g.TargetOn, g.TargetAmount = p.name, &p.due.On, &amount
	if ok, err := s.billOpener(q, actor)(ctx, p.bill.ID); err != nil {
		return false, err
	} else if ok {
		g.BillID, g.ScheduledOn = &p.bill.ID, &p.due.ScheduledOn
	}
	if p.group == 0 {
		return true, nil
	}
	var name string
	if err := q.QueryRow(ctx, `select name from split_groups where id = $1`, p.group).Scan(&name); err != nil {
		return false, fmt.Errorf("read the name of group %d: %w", p.group, err)
	}
	g.GroupID, g.GroupName = &p.group, &name
	if p.entry != 0 {
		g.EntryID = &p.entry
		g.Share, err = shareOf(ctx, q, actor, p.entry, amount)
		return true, err
	}
	g.Share = shareIn(actor, amount, p.split.Portions)
	return true, nil
}
