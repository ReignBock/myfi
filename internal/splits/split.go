package splits

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
)

// Splitting a bill. A split is the agreement that a group shares a bill. Each
// due date it covers gets one entry, which copies the payer and percentages
// when it is made: later changes to the split never change it. This package's
// Bill is an entry.
//
// Lock order: the group's row, then the bill's row, then account rows in ID
// order. The methods taking a pgx.Tx run inside the caller's transaction, and
// the caller has locked the group and the bill.

const (
	reasonSettledEntry = "This bill's month is settled. Reopen the month to change it."
	reasonOtherGroup   = "This bill is already split with another group. End that split first."
	reasonPayerOutside = "The account's owner must be a member of the group to pay this bill."
)

// Split is the agreement that a group shares a bill. It covers the due dates
// scheduled on or after FromOn, until it ends. PaidFrom is the payer's pick of
// a paying account.
type Split struct {
	ID, BillID, GroupID, BillTypeID int64
	Payer                           money.PersonID
	Portions                        []money.Portion
	FromOn                          time.Time
	EndedOn                         *time.Time
	PaidFrom                        *int64
}

// SplitInput is what a person enters for a split.
type SplitInput struct {
	GroupID, BillTypeID int64
	Payer               money.PersonID
	Portions            []money.Portion // nil: the bill type's
	FromOn              time.Time
}

// SplitOf returns the bill's running split, or nil when it has none.
func SplitOf(ctx context.Context, q querier, billID int64) (*Split, error) {
	var sp Split
	var payer int64
	err := q.QueryRow(ctx, `select id, bill_id, group_id, bill_type_id, payer_id, from_on, ended_on, paid_from_account_id
		from bill_splits where bill_id = $1 and ended_on is null`, billID).
		Scan(&sp.ID, &sp.BillID, &sp.GroupID, &sp.BillTypeID, &payer, &sp.FromOn, &sp.EndedOn, &sp.PaidFrom)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load the split of bill %d: %w", billID, err)
	}
	sp.Payer = money.PersonID(payer)
	if sp.Portions, err = splitPortions(ctx, q, sp.ID); err != nil {
		return nil, err
	}
	return &sp, nil
}

// splitPortions returns a split's percentages, by person ID.
func splitPortions(ctx context.Context, q querier, splitID int64) ([]money.Portion, error) {
	rows, err := q.Query(ctx, `select person_id, bp from bill_split_portions where split_id = $1 order by person_id`, splitID)
	if err != nil {
		return nil, fmt.Errorf("load split portions: %w", err)
	}
	out, err := pgx.CollectRows(rows, scanPortion)
	if err != nil {
		return nil, fmt.Errorf("load split portions: %w", err)
	}
	return out, nil
}

// setSplitPortions replaces a split's percentages.
func setSplitPortions(ctx context.Context, tx pgx.Tx, splitID int64, p []money.Portion) error {
	if _, err := tx.Exec(ctx, `delete from bill_split_portions where split_id = $1`, splitID); err != nil {
		return fmt.Errorf("clear split portions: %w", err)
	}
	for _, x := range p {
		if _, err := tx.Exec(ctx, `insert into bill_split_portions (split_id, person_id, bp) values ($1, $2, $3)`,
			splitID, int64(x.Person), int32(x.BP)); err != nil {
			return fmt.Errorf("insert split portion: %w", err)
		}
	}
	return nil
}

// SetSplit splits a bill with a group the actor is a member of, or changes the
// bill's running split with that group. Entries already made stay as they are.
// The payer must be a member, and the bill type active unless the split keeps
// it. A new payer starts with no paying account picked. While the bill is
// split with another group it is a ConflictError.
func (s *Service) SetSplit(ctx context.Context, tx pgx.Tx, actor money.PersonID, b bills.Bill, in SplitInput) (Split, error) {
	if ok, err := isMember(ctx, tx, in.GroupID, actor); err != nil {
		return Split{}, err
	} else if !ok {
		return Split{}, ErrNotFound
	}
	cur, err := SplitOf(ctx, tx, b.ID)
	if err != nil {
		return Split{}, err
	}
	if cur != nil && cur.GroupID != in.GroupID {
		return Split{}, &ConflictError{Reason: reasonOtherGroup}
	}
	var bt BillType
	if cur != nil && cur.BillTypeID == in.BillTypeID {
		bt, err = loadBillTypeIn(ctx, tx, in.GroupID, in.BillTypeID)
	} else {
		bt, err = billTypeFor(ctx, tx, in.GroupID, in.BillTypeID)
	}
	if err != nil {
		return Split{}, err
	}
	if ok, err := isMember(ctx, tx, in.GroupID, in.Payer); err != nil {
		return Split{}, err
	} else if !ok {
		return Split{}, &ValidationError{Field: "payerId", Message: "The payer must be a member of the group."}
	}
	if in.Portions == nil {
		if in.Portions, err = memberPortions(ctx, tx, in.GroupID, bt.Portions); err != nil {
			return Split{}, err
		}
	}
	if err := checkPortions(ctx, tx, in.GroupID, in.Portions); err != nil {
		return Split{}, err
	}
	return storeSplit(ctx, tx, b.ID, cur, in)
}

// storeSplit writes in, checked, as the bill's running split: a new one, or
// cur changed.
func storeSplit(ctx context.Context, tx pgx.Tx, billID int64, cur *Split, in SplitInput) (Split, error) {
	var id int64
	if cur == nil {
		if err := tx.QueryRow(ctx, `insert into bill_splits (bill_id, group_id, bill_type_id, payer_id, from_on)
			values ($1, $2, $3, $4, $5) returning id`,
			billID, in.GroupID, in.BillTypeID, int64(in.Payer), in.FromOn).Scan(&id); err != nil {
			return Split{}, fmt.Errorf("insert split: %w", err)
		}
	} else {
		id = cur.ID
		if _, err := tx.Exec(ctx, `update bill_splits set bill_type_id = $2, payer_id = $3, from_on = $4,
				paid_from_account_id = case when payer_id = $3 then paid_from_account_id end
			where id = $1`, id, in.BillTypeID, int64(in.Payer), in.FromOn); err != nil {
			return Split{}, fmt.Errorf("update split: %w", err)
		}
	}
	if err := setSplitPortions(ctx, tx, id, in.Portions); err != nil {
		return Split{}, err
	}
	sp, err := SplitOf(ctx, tx, billID)
	if err != nil {
		return Split{}, err
	}
	return *sp, nil
}

// EndSplit ends the bill's running split today, for a member of its group.
// Entries with an actual amount and settled months stay. An unpaid entry in a
// month that is not settled is deleted, and lets go of its due date, which goes
// on with the bill. A bill with no running split, or split with a group the
// actor is not in, is ErrNotFound.
func (s *Service) EndSplit(ctx context.Context, tx pgx.Tx, actor money.PersonID, b bills.Bill) error {
	sp, err := SplitOf(ctx, tx, b.ID)
	if err != nil {
		return err
	}
	if sp == nil {
		return ErrNotFound
	}
	if ok, err := isMember(ctx, tx, sp.GroupID, actor); err != nil {
		return err
	} else if !ok {
		return ErrNotFound
	}
	if _, err := tx.Exec(ctx, `update bill_splits set ended_on = $2 where id = $1`, sp.ID, s.today()); err != nil {
		return fmt.Errorf("end split: %w", err)
	}
	rows, err := tx.Query(ctx, `select e.id from split_entries e join bill_dues d on d.id = e.bill_due_id
		where d.bill_id = $1 and e.group_id = $2 and e.actual_cents is null and e.deleted_at is null
		  and not exists (select 1 from settled_months m where m.group_id = e.group_id and m.month = e.month)
		order by e.id`, b.ID, sp.GroupID)
	if err != nil {
		return fmt.Errorf("list unpaid entries: %w", err)
	}
	unpaid, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return fmt.Errorf("list unpaid entries: %w", err)
	}
	for _, id := range unpaid {
		cur, err := s.loadBillIn(ctx, tx, sp.GroupID, id)
		if err != nil {
			return err
		}
		if err := s.deleteEntry(ctx, tx, actor, cur); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `update split_entries set bill_due_id = null where id = $1`, id); err != nil {
			return fmt.Errorf("let go of a due date: %w", err)
		}
	}
	return nil
}

// deleteEntry marks an entry deleted and records it.
func (s *Service) deleteEntry(ctx context.Context, tx pgx.Tx, actor money.PersonID, cur Bill) error {
	if _, err := tx.Exec(ctx, `
		update split_entries set deleted_at = now(), revision = revision + 1, updated_at = now() where id = $1`,
		cur.ID); err != nil {
		return fmt.Errorf("delete bill: %w", err)
	}
	return s.record(ctx, tx, Event{GroupID: cur.GroupID, Actor: &actor, Kind: KindBillDeleted,
		BillID: &cur.ID, Month: &cur.Month, Before: recordOf(cur)})
}

// MakeEntries makes the missing entries of the bill's running split sp: one
// for each stored due date it covers that is due by the end of this month and
// never had an entry. Each counts in the first unsettled month on or after its
// date. It returns how many it made. When the split's percentages do not fit
// the members, it makes none and logs each date it skipped.
func (s *Service) MakeEntries(ctx context.Context, tx pgx.Tx, b bills.Bill, sp Split) (int, error) {
	rows, err := tx.Query(ctx, `select d.id, d.due_on, coalesce(d.name, b.name), d.expected_cents, d.actual_cents, d.comment
		from bill_dues d join bills b on b.id = d.bill_id
		where d.bill_id = $1 and d.deleted_at is null and d.scheduled_on >= $2 and d.due_on < $3
		  and (d.expected_cents is not null or d.actual_cents is not null)
		  and not exists (select 1 from split_entries e where e.bill_due_id = d.id)
		order by d.scheduled_on`, b.ID, sp.FromOn, s.thisMonth().Next().FirstDay())
	if err != nil {
		return 0, fmt.Errorf("list due dates to split: %w", err)
	}
	missing, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (entryValues, error) {
		v := entryValues{billTypeID: sp.BillTypeID, payer: sp.Payer}
		err := r.Scan(&v.dueID, &v.date, &v.payee, &v.expected, &v.actual, &v.comment)
		return v, err
	})
	if err != nil {
		return 0, fmt.Errorf("list due dates to split: %w", err)
	}
	if len(missing) == 0 {
		return 0, nil
	}
	portions, ok, err := fittingPortions(ctx, tx, sp)
	if err != nil {
		return 0, err
	}
	if !ok {
		for _, v := range missing {
			s.log.LogAttrs(ctx, slog.LevelWarn, "expected bill skipped: the split's percentages do not fit the members",
				slog.Int64("bill_id", b.ID), slog.String("due_on", v.date.Format(time.DateOnly)))
		}
		return 0, nil
	}
	settled, err := settledMonths(ctx, tx, sp.GroupID)
	if err != nil {
		return 0, err
	}
	for i, v := range missing {
		v.portions, v.month = portions, months.Assign(months.Of(v.date), settled)
		if _, err := s.insertEntry(ctx, tx, nil, sp.GroupID, v); err != nil {
			return i, err
		}
	}
	return len(missing), nil
}

// fittingPortions returns the percentages new entries of a split get: the
// split's, over the current members. ok is false when they do not fit the
// members.
func fittingPortions(ctx context.Context, tx pgx.Tx, sp Split) (p []money.Portion, ok bool, err error) {
	if p, err = memberPortions(ctx, tx, sp.GroupID, sp.Portions); err != nil {
		return nil, false, err
	}
	err = checkPortions(ctx, tx, sp.GroupID, p)
	var ve *ValidationError
	if errors.As(err, &ve) {
		return nil, false, nil
	}
	return p, err == nil, err
}

// entryValues are the stored values of an entry. dueID is nil for a split
// transaction.
type entryValues struct {
	dueID            *int64
	billTypeID       int64
	payee, comment   string
	payer            money.PersonID
	date             time.Time
	month            months.Month
	expected, actual *money.Cents
	portions         []money.Portion
}

// valuesOf returns the values an entry has now.
func valuesOf(b Bill) entryValues {
	return entryValues{dueID: b.DueID, billTypeID: b.BillTypeID, payee: b.Payee, comment: b.Comment, payer: b.Payer, date: b.Date,
		month: b.Month, expected: b.Expected, actual: b.Actual, portions: b.Portions}
}

// insertEntry stores a new entry of the group and records it. actor is nil
// when no person made it.
func (s *Service) insertEntry(ctx context.Context, tx pgx.Tx, actor *money.PersonID, groupID int64, v entryValues) (Bill, error) {
	var id int64
	if err := tx.QueryRow(ctx, `
		insert into split_entries (group_id, bill_type_id, payee, payer_id, bill_date, month, expected_cents, actual_cents, comment, bill_due_id)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) returning id`,
		groupID, v.billTypeID, v.payee, int64(v.payer), v.date, v.month.FirstDay(), v.expected, v.actual, v.comment, v.dueID,
	).Scan(&id); err != nil {
		return Bill{}, fmt.Errorf("insert bill: %w", err)
	}
	if err := setBillPortions(ctx, tx, id, v.portions); err != nil {
		return Bill{}, err
	}
	b, err := s.loadBillIn(ctx, tx, groupID, id)
	if err != nil {
		return Bill{}, err
	}
	return b, s.record(ctx, tx, Event{GroupID: groupID, Actor: actor, Kind: KindBillCreated,
		BillID: &id, Month: &b.Month, After: recordOf(b)})
}

// updateEntry gives an entry the values v, raises its revision and records the
// change. always records it even when no value changed.
func (s *Service) updateEntry(ctx context.Context, tx pgx.Tx, actor *money.PersonID, cur Bill, v entryValues, always bool) (Bill, error) {
	if _, err := tx.Exec(ctx, `
		update split_entries set bill_type_id = $2, payee = $3, payer_id = $4, bill_date = $5, month = $6,
			expected_cents = $7, actual_cents = $8, comment = $9, revision = revision + 1, updated_at = now()
		where id = $1`,
		cur.ID, v.billTypeID, v.payee, int64(v.payer), v.date, v.month.FirstDay(), v.expected, v.actual, v.comment); err != nil {
		return Bill{}, fmt.Errorf("update bill: %w", err)
	}
	if err := setBillPortions(ctx, tx, cur.ID, v.portions); err != nil {
		return Bill{}, err
	}
	b, err := s.loadBillIn(ctx, tx, cur.GroupID, cur.ID)
	if err != nil {
		return Bill{}, err
	}
	before, after := recordOf(cur), recordOf(b)
	same, err := sameJSON(before, after)
	if err != nil {
		return b, err
	}
	if same && !always {
		return b, nil
	}
	return b, s.record(ctx, tx, Event{GroupID: cur.GroupID, Actor: actor, Kind: KindBillUpdated,
		BillID: &cur.ID, Month: &b.Month, Before: before, After: after})
}

// SyncEntry brings the entry of a due date in line with it: its name, date,
// amounts and comment. A new date moves the entry to the first unsettled month
// on or after it. payer, when set, becomes the entry's payer and must be a
// member of the group, else a ConflictError. An entry in a settled month never
// changes: a ConflictError. A due date with no entry, or a deleted one, has
// nothing to bring in line, and an entry already in line stays as it is. actor
// is nil when no person made the change.
func (s *Service) SyncEntry(ctx context.Context, tx pgx.Tx, actor *money.PersonID, dueID int64, payer *money.PersonID) error {
	var groupID, id int64
	err := tx.QueryRow(ctx, `select group_id, id from split_entries where bill_due_id = $1 and deleted_at is null`, dueID).Scan(&groupID, &id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("find the entry of due date %d: %w", dueID, err)
	}
	cur, settled, err := s.editableBill(ctx, tx, groupID, id)
	if err != nil {
		return err
	}
	v, err := syncedValues(ctx, tx, cur, settled)
	if err != nil {
		return err
	}
	if payer != nil {
		if err := checkLinkPayer(ctx, tx, cur, *payer); err != nil {
			return err
		}
		v.payer = *payer
	}
	if v.equal(valuesOf(cur)) {
		return nil
	}
	_, err = s.updateEntry(ctx, tx, actor, cur, v, false)
	return err
}

// syncedValues returns the values of cur with what its due date says now.
func syncedValues(ctx context.Context, tx pgx.Tx, cur Bill, settled map[months.Month]bool) (entryValues, error) {
	v := valuesOf(cur)
	if err := tx.QueryRow(ctx, `select coalesce(d.name, b.name), d.due_on, d.expected_cents, d.actual_cents, d.comment
		from bill_dues d join bills b on b.id = d.bill_id where d.id = $1`, *cur.DueID).
		Scan(&v.payee, &v.date, &v.expected, &v.actual, &v.comment); err != nil {
		return v, fmt.Errorf("read due date %d: %w", *cur.DueID, err)
	}
	if !v.date.Equal(cur.Date) {
		v.month = months.Assign(months.Of(v.date), settled)
	}
	return v, nil
}

// equal reports whether v and o hold the same values, the percentages aside.
func (v entryValues) equal(o entryValues) bool {
	return v.billTypeID == o.billTypeID && v.payee == o.payee && v.comment == o.comment && v.payer == o.payer && v.date.Equal(o.date) &&
		v.month == o.month && sameCents(v.expected, o.expected) && sameCents(v.actual, o.actual)
}

func sameCents(a, b *money.Cents) bool {
	return (a == nil) == (b == nil) && (a == nil || *a == *b)
}

// checkLinkPayer checks that payer, the owner of an account a transaction
// comes from, may pay an entry.
func checkLinkPayer(ctx context.Context, tx pgx.Tx, cur Bill, payer money.PersonID) error {
	if payer == cur.Payer {
		return nil
	}
	ok, err := isMember(ctx, tx, cur.GroupID, payer)
	if err != nil {
		return err
	}
	if !ok {
		return &ConflictError{Reason: reasonPayerOutside}
	}
	return nil
}
