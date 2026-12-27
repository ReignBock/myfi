package splits

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/origin"
)

// Bank transactions linked to bills. The accounts service makes and removes
// the links: it owns transactions and the rights on them. This file holds
// what a bill needs: the rules for a bill that gains or loses a link, and
// the list of a bill's links that its group may see.
//
// Lock order: a write that touches a bill and an account locks the group's
// row first, then the bill's, then the accounts' rows in ID order. The methods taking a
// pgx.Tx run inside the caller's transaction and never commit it.

// ReasonLinkedActual is why a linked bill's amount cannot be typed over.
const ReasonLinkedActual = "This bill's amount comes from its linked transactions."

// BillLink is a bank transaction linked to a bill, as the bill's group sees
// it. This is all of the account the group sees: the date, amount and
// description of the transaction, and the account's name. Amount keeps the
// bank's sign, so it is negative: money out of the account. AccountName is
// the account's current name, or its name when the account was removed.
// TransactionID is nil once the account is removed; the rest stays as a
// record. Automatic is true for a link myFi made by itself. OwnerSees is true
// when the bill's owner could see the account at its removal.
type BillLink struct {
	PostedOn      time.Time
	Amount        money.Cents
	Description   string
	AccountName   string
	Automatic     bool
	TransactionID *int64
	OwnerSees     bool
}

// BillLinks lists the transactions linked to a bill of the group, oldest
// first, for any member of the group. A missing or deleted bill, or a
// non-member, is ErrNotFound.
func (s *Service) BillLinks(ctx context.Context, actor money.PersonID, groupID, billID int64) ([]BillLink, error) {
	out := []BillLink{}
	err := s.read(ctx, actor, groupID, func(tx pgx.Tx) error {
		if _, err := s.loadBillIn(ctx, tx, groupID, billID); err != nil {
			return err
		}
		got, err := readLinks(ctx, tx, linkOfEntry, billID)
		if err != nil {
			return err
		}
		for _, l := range got {
			out = append(out, l.BillLink)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// DueLinks returns the transactions linked to each due date of a bill, by the
// due date's ID, oldest first. It checks no rights.
func DueLinks(ctx context.Context, q querier, billID int64) (map[int64][]BillLink, error) {
	got, err := readLinks(ctx, q, `l.bill_due_id in (select id from bill_dues where bill_id = $1)`, billID)
	if err != nil {
		return nil, err
	}
	out := map[int64][]BillLink{}
	for _, l := range got {
		out[*l.dueID] = append(out[*l.dueID], l.BillLink)
	}
	return out, nil
}

// dueLink is a link with the due date it pays, nil for a split transaction.
type dueLink struct {
	BillLink
	dueID *int64
}

// readLinks returns the bill links l that where selects, with arg as its $1,
// oldest first.
func readLinks(ctx context.Context, q querier, where string, arg int64) ([]dueLink, error) {
	rows, err := q.Query(ctx, `
		select l.bill_due_id, l.snap_posted_on, l.snap_amount_cents, l.snap_description,
			coalesce(a.display_name, a.name, l.snap_account_name), l.automatic, l.transaction_id, l.owner_sees
		from `+linkRows+` l
		left join transactions t on t.id = l.transaction_id
		left join accounts a on a.id = t.account_id
		where `+where+`
		order by l.snap_posted_on, l.id`, arg)
	if err != nil {
		return nil, fmt.Errorf("list bill links: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (dueLink, error) {
		var l dueLink
		var amount int64
		err := r.Scan(&l.dueID, &l.PostedOn, &amount, &l.Description, &l.AccountName, &l.Automatic, &l.TransactionID, &l.OwnerSees)
		l.Amount = money.Cents(amount)
		return l, err
	})
	if err != nil {
		return nil, fmt.Errorf("list bill links: %w", err)
	}
	return out, nil
}

// LockGroupForLink locks the group's row in tx and checks that the actor is
// a member. A missing group or a non-member is ErrNotFound.
func (s *Service) LockGroupForLink(ctx context.Context, tx pgx.Tx, actor money.PersonID, groupID int64) error {
	if err := lockGroup(ctx, tx, groupID); err != nil {
		return err
	}
	ok, err := isMember(ctx, tx, groupID, actor)
	if err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	return nil
}

// LockBillForLink locks the group as LockGroupForLink does and returns the
// bill, which may then gain or lose a link. A missing or deleted bill is
// ErrNotFound. A bill in a settled month is a ConflictError.
func (s *Service) LockBillForLink(ctx context.Context, tx pgx.Tx, actor money.PersonID, groupID, billID int64) (Bill, error) {
	if err := s.LockGroupForLink(ctx, tx, actor, groupID); err != nil {
		return Bill{}, err
	}
	b, _, err := s.editableBill(ctx, tx, groupID, billID)
	return b, err
}

// CreateBillForLink splits a transaction alone, in tx: it makes an entry by the
// rules of CreateBill, with no due date behind it. The caller has called
// LockGroupForLink, and links the transaction.
func (s *Service) CreateBillForLink(ctx context.Context, tx pgx.Tx, actor money.PersonID, groupID int64, in BillInput) (Bill, error) {
	v, err := s.newEntry(ctx, tx, groupID, in)
	if err != nil {
		return Bill{}, err
	}
	return s.insertEntry(ctx, tx, &actor, groupID, v)
}

// ChangeForLink changes the split of a transaction split alone, in tx: the bill
// type, payer and percentages of its entry, which keeps the rest. Nil portions
// are the bill type's. The rules of UpdateBill apply. The caller has called
// LockGroupForLink.
func (s *Service) ChangeForLink(ctx context.Context, tx pgx.Tx, actor money.PersonID, groupID, billID int64, in SplitInput) (Bill, error) {
	cur, _, err := s.editableBill(ctx, tx, groupID, billID)
	if err != nil {
		return Bill{}, err
	}
	if in.Portions == nil && in.BillTypeID == cur.BillTypeID {
		bt, err := loadBillTypeIn(ctx, tx, groupID, in.BillTypeID)
		if err != nil {
			return Bill{}, err
		}
		if in.Portions, err = memberPortions(ctx, tx, groupID, bt.Portions); err != nil {
			return Bill{}, err
		}
	}
	return s.updateBill(ctx, tx, actor, groupID, billID, BillInput{BillTypeID: in.BillTypeID, Payee: cur.Payee, Payer: in.Payer,
		Date: cur.Date, Actual: cur.Actual, Comment: cur.Comment, Portions: in.Portions})
}

// DeleteForLink is DeleteBill in tx. The caller has called LockGroupForLink.
func (s *Service) DeleteForLink(ctx context.Context, tx pgx.Tx, actor money.PersonID, groupID, billID int64) error {
	return s.deleteBill(ctx, tx, actor, groupID, billID)
}

// LinkedToDue returns what the transactions linked to a due date give its entry
// in the group: the owner of their accounts as its payer, and their total as its
// amount. Both are nil without a link, and the owner is once the accounts are
// removed. The payments of a loan or promotion give no total: the due date has
// its amount already. Payments from two people's accounts, or from someone outside the
// group, are a ConflictError.
func LinkedToDue(ctx context.Context, q querier, groupID, dueID int64) (*money.PersonID, *money.Cents, error) {
	total, err := DueTotal(ctx, q, dueID)
	if err != nil {
		return nil, nil, err
	}
	var owners int
	var owner *int64
	if err := q.QueryRow(ctx, `select count(distinct a.owner_id), min(a.owner_id)
		from `+linkRows+` l join transactions t on t.id = l.transaction_id join accounts a on a.id = t.account_id
		where l.bill_due_id = $1`, dueID).Scan(&owners, &owner); err != nil {
		return nil, nil, fmt.Errorf("read who pays due date %d: %w", dueID, err)
	}
	if owners > 1 {
		return nil, nil, &ConflictError{Reason: ReasonOneOwner}
	}
	if owner == nil {
		return nil, total, nil
	}
	payer := money.PersonID(*owner)
	return &payer, total, checkOwnerInGroup(ctx, q, groupID, payer)
}

// DueTotal returns the total of the transactions linked to a due date, turned
// positive, or nil without a link. A total no bill can have is a ConflictError.
func DueTotal(ctx context.Context, q querier, dueID int64) (*money.Cents, error) {
	var n int
	var sum int64
	if err := q.QueryRow(ctx, `select count(*), coalesce(sum(snap_amount_cents), 0) from bill_links where bill_due_id = $1`, dueID).
		Scan(&n, &sum); err != nil {
		return nil, fmt.Errorf("read the links of due date %d: %w", dueID, err)
	}
	if n == 0 {
		return nil, nil
	}
	total := money.Cents(-sum)
	return &total, checkLinkedTotal(total)
}

func checkLinkedTotal(total money.Cents) error {
	if total < 1 || total > money.MaxBillCents {
		return &ConflictError{Reason: "The linked transactions must total 1 cent to $999,999,999.99."}
	}
	return nil
}

// SetLinkedActual brings a bill in line with its links after one was added
// or removed, in tx. The caller has called LockBillForLink. With links, the
// actual amount is the total of the links' amounts, turned positive. With
// none, the actual amount stays as it was and can be typed again. payer,
// when set, becomes the bill's payer and must be a member of the group:
// otherwise a ConflictError. The revision goes up, because the bill's links
// changed. A changed bill is recorded in the history, and so is a bill that
// lost its last link.
func (s *Service) SetLinkedActual(ctx context.Context, tx pgx.Tx, actor money.PersonID, groupID, billID int64, payer *money.PersonID) (Bill, error) {
	cur, settled, err := s.editableBill(ctx, tx, groupID, billID)
	if err != nil {
		return Bill{}, err
	}
	n, total, err := linkedTotal(ctx, tx, billID)
	if err != nil {
		return Bill{}, err
	}
	v := valuesOf(cur)
	if n > 0 {
		if err := checkLinkedTotal(total); err != nil {
			return Bill{}, err
		}
		v.actual = &total
	}
	if cur.DueID != nil {
		if _, err := tx.Exec(ctx, `update bill_dues set actual_cents = $2 where id = $1`, *cur.DueID, v.actual); err != nil {
			return Bill{}, fmt.Errorf("set linked actual: %w", err)
		}
		if v, err = syncedValues(ctx, tx, cur, settled); err != nil {
			return Bill{}, err
		}
	}
	if payer != nil {
		if err := checkLinkPayer(ctx, tx, cur, *payer); err != nil {
			return Bill{}, err
		}
		v.payer = *payer
	}
	// Losing its last link changes the bill even when its amount and payer
	// stay: the amount can be typed again.
	return s.updateEntry(ctx, tx, &actor, cur, v, n == 0)
}

// linkRows are the transactions that pay due dates and split transactions, as
// rows of bill_links: those, and the payments linked to an account whose payment
// a group splits.
const linkRows = `(select id, entry_id, bill_due_id, transaction_id, automatic, snap_posted_on, snap_amount_cents, snap_description,
		snap_account_name, owner_sees from bill_links
	union all select id, null, bill_due_id, transaction_id, automatic, snap_posted_on, snap_amount_cents, snap_description,
		snap_account_name, false from payment_links where bill_due_id is not null)`

// linkOfEntry is the SQL test that link l is one of entry $1: to its due date,
// or to the entry itself for a split transaction.
const linkOfEntry = `(l.entry_id = $1 or l.bill_due_id = (select bill_due_id from split_entries where id = $1))`

// linkedTotal returns how many links a bill has and their total amount,
// turned positive: a bill is paid by money out of an account.
func linkedTotal(ctx context.Context, q querier, billID int64) (int, money.Cents, error) {
	var n int
	var sum int64
	if err := q.QueryRow(ctx, `select count(*), coalesce(sum(snap_amount_cents), 0) from bill_links l where `+linkOfEntry,
		billID).Scan(&n, &sum); err != nil {
		return 0, 0, fmt.Errorf("read bill links: %w", err)
	}
	return n, money.Cents(-sum), nil
}

func sameJSON(a, b any) (bool, error) {
	x, err := json.Marshal(a)
	if err != nil {
		return false, fmt.Errorf("history value: %w", err)
	}
	y, err := json.Marshal(b)
	if err != nil {
		return false, fmt.Errorf("history value: %w", err)
	}
	return string(x) == string(y), nil
}

// unlinkRecord is a removed bill link as account_history stores it, in the
// shape the accounts service uses for its own link records.
type unlinkRecord struct {
	Kind          string `json:"kind"`
	TransactionID int64  `json:"transactionId"`
	GroupID       int64  `json:"groupId"`
	BillID        int64  `json:"billId"`
	Automatic     bool   `json:"automatic"`
}

// dropBillLinks removes a bill's links, so their transactions can be linked
// again. It locks the transactions' accounts in ID order, after the group
// the caller locked, and records an unlink on each account. Links whose
// account was removed only go.
func dropBillLinks(ctx context.Context, tx pgx.Tx, actor money.PersonID, groupID, billID int64) error {
	if _, err := tx.Exec(ctx, `select a.id from accounts a
		where a.id in (select t.account_id from bill_links l join transactions t on t.id = l.transaction_id where `+linkOfEntry+`)
		order by a.id for update`, billID); err != nil {
		return fmt.Errorf("lock linked accounts: %w", err)
	}
	rows, err := tx.Query(ctx, `delete from bill_links l where `+linkOfEntry+`
		returning l.transaction_id, l.automatic, (select account_id from transactions where id = l.transaction_id)`, billID)
	if err != nil {
		return fmt.Errorf("delete bill links: %w", err)
	}
	type dropped struct {
		tx, acct  *int64
		automatic bool
	}
	got, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (dropped, error) {
		var d dropped
		err := r.Scan(&d.tx, &d.automatic, &d.acct)
		return d, err
	})
	if err != nil {
		return fmt.Errorf("delete bill links: %w", err)
	}
	for _, d := range got {
		if d.tx == nil {
			continue
		}
		before, err := json.Marshal(unlinkRecord{Kind: "bill", TransactionID: *d.tx, GroupID: groupID, BillID: billID, Automatic: d.automatic})
		if err != nil {
			return fmt.Errorf("history value: %w", err)
		}
		if _, err := tx.Exec(ctx, `insert into account_history (account_id, actor_id, action, before, after, via_ai)
			values ($1, $2, 'unlink', $3::jsonb, null, $4)`, *d.acct, int64(actor), string(before), origin.IsAI(ctx)); err != nil {
			return fmt.Errorf("record unlink: %w", err)
		}
	}
	return nil
}
