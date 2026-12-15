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
// row first, then the accounts' rows in ID order. The methods taking a
// pgx.Tx run inside the caller's transaction and never commit it.

// reasonLinkedActual is why a linked bill's amount cannot be typed over.
const reasonLinkedActual = "This bill's amount comes from its linked transactions."

// BillLink is a bank transaction linked to a bill, as the bill's group sees
// it. This is all of the account the group sees: the date, amount and
// description of the transaction, and the account's name. Amount keeps the
// bank's sign, so it is negative: money out of the account. AccountName is
// the account's current name, or its name when the account was removed.
// TransactionID is nil once the account is removed; the rest stays as a
// record. Automatic is true for a link myFi made by itself.
type BillLink struct {
	PostedOn      time.Time
	Amount        money.Cents
	Description   string
	AccountName   string
	Automatic     bool
	TransactionID *int64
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
		rows, err := tx.Query(ctx, `
			select l.snap_posted_on, l.snap_amount_cents, l.snap_description,
				coalesce(a.display_name, a.name, l.snap_account_name), l.automatic, l.transaction_id
			from bill_links l
			left join transactions t on t.id = l.transaction_id
			left join accounts a on a.id = t.account_id
			where l.bill_id = $1
			order by l.snap_posted_on, l.id`, billID)
		if err != nil {
			return fmt.Errorf("list bill links: %w", err)
		}
		got, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (BillLink, error) {
			var l BillLink
			var amount int64
			err := r.Scan(&l.PostedOn, &amount, &l.Description, &l.AccountName, &l.Automatic, &l.TransactionID)
			l.Amount = money.Cents(amount)
			return l, err
		})
		if err != nil {
			return fmt.Errorf("list bill links: %w", err)
		}
		out = append(out, got...)
		return nil
	})
	if err != nil {
		return nil, err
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

// CreateBillForLink creates a bill as CreateBill does, in tx. The caller has
// called LockGroupForLink.
func (s *Service) CreateBillForLink(ctx context.Context, tx pgx.Tx, actor money.PersonID, groupID int64, in BillInput) (Bill, error) {
	return s.createBill(ctx, tx, actor, groupID, in)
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
	cur, err := s.loadBillIn(ctx, tx, groupID, billID)
	if err != nil {
		return Bill{}, err
	}
	n, total, err := linkedTotal(ctx, tx, billID)
	if err != nil {
		return Bill{}, err
	}
	actual := cur.Actual
	if n > 0 {
		if total < 1 || total > money.MaxBillCents {
			return Bill{}, &ConflictError{Reason: "The linked transactions must total 1 cent to $999,999,999.99."}
		}
		actual = &total
	}
	newPayer := cur.Payer
	if payer != nil && *payer != cur.Payer {
		ok, err := isMember(ctx, tx, groupID, *payer)
		if err != nil {
			return Bill{}, err
		}
		if !ok {
			return Bill{}, &ConflictError{Reason: "The account's owner must be a member of the group to pay this bill."}
		}
		newPayer = *payer
	}
	var a *int64
	if actual != nil {
		v := int64(*actual)
		a = &v
	}
	if _, err := tx.Exec(ctx, `update bills set actual_cents = $2, payer_id = $3, revision = revision + 1, updated_at = now()
		where id = $1`, billID, a, int64(newPayer)); err != nil {
		return Bill{}, fmt.Errorf("set linked actual: %w", err)
	}
	b, err := s.loadBillIn(ctx, tx, groupID, billID)
	if err != nil {
		return Bill{}, err
	}
	before, after := recordOf(cur), recordOf(b)
	same, err := sameJSON(before, after)
	if err != nil {
		return b, err
	}
	// Losing its last link changes the bill even when its amount and payer
	// stay: the amount can be typed again (ruling R53).
	if same && n > 0 {
		return b, nil
	}
	return b, s.record(ctx, tx, Event{GroupID: groupID, Actor: &actor, Kind: KindBillUpdated,
		BillID: &billID, Month: &b.Month, Before: before, After: after})
}

// linkedTotal returns how many links a bill has and their total amount,
// turned positive: a bill is paid by money out of an account.
func linkedTotal(ctx context.Context, q querier, billID int64) (int, money.Cents, error) {
	var n int
	var sum int64
	if err := q.QueryRow(ctx, `select count(*), coalesce(sum(snap_amount_cents), 0) from bill_links where bill_id = $1`,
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
		where a.id in (select t.account_id from bill_links l join transactions t on t.id = l.transaction_id where l.bill_id = $1)
		order by a.id for update`, billID); err != nil {
		return fmt.Errorf("lock linked accounts: %w", err)
	}
	rows, err := tx.Query(ctx, `delete from bill_links l where l.bill_id = $1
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
