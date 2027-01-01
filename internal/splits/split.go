package splits

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
)

// Splitting a bill. A split is the agreement that a group shares a bill. Each
// due date it covers gets one entry, which copies the payer and percentages
// when it is made: later changes to the split never change it.
//
// Lock order: the group's row, then the bill's row, then account rows in ID
// order. The methods taking a pgx.Tx run inside the caller's transaction, and
// the caller has locked the group and the bill.

const (
	reasonSettledEntry = "This bill's month is settled. Reopen the month to change it."
	reasonOtherGroup   = "This bill is already split with another group. End that split first."
	reasonPayerOutside = "The account's owner must be a member of the group to pay this bill."
	reasonNoEntry      = "This due date is not split yet, so its split cannot change."
	reasonLinkedPayer  = "The account that pays this bill decides who paid."

	// ReasonOneOwner is why a split bill takes no payment of a second person.
	ReasonOneOwner = "All of a bill's transactions must come from one person's accounts."
	// ReasonAccountBill is why the payment of an account changes only with it.
	ReasonAccountBill = "This bill follows its account. Change the account instead."
)

// ErrSplitChanged means a bill's split began while a change waited for the bill.
var ErrSplitChanged error = &ConflictError{Reason: "This bill's split changed. Try again."}

// ErrLeavesSplit means a change would move a due date that has an entry to
// before its split.
var ErrLeavesSplit = errors.New("a shared due date leaves its split")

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
	// KeepRest says that what is left out stays as the running split with the same
	// group, or with a zero GroupID, has it. Its percentages go with its bill type.
	KeepRest bool
}

// Over returns in with what KeepRest keeps of the running split sp, nil for none.
func (in SplitInput) Over(sp *Split) SplitInput {
	if !in.KeepRest || sp == nil || in.GroupID != 0 && in.GroupID != sp.GroupID {
		return in
	}
	in.GroupID, in.BillTypeID, in.Payer = sp.GroupID, cmp.Or(in.BillTypeID, sp.BillTypeID), cmp.Or(in.Payer, sp.Payer)
	if in.Portions == nil && in.BillTypeID == sp.BillTypeID {
		in.Portions = sp.Portions
	}
	return in
}

// Covers reports whether the running split sp, nil for none, shares the due date d:
// one scheduled from its start on that is in US dollars, unless a member took its
// entry out.
func (sp *Split) Covers(d bills.Due) bool {
	return sp != nil && !d.ScheduledOn.Before(sp.FromOn) && !d.Unshared && (d.Currency == "" || d.Currency == "USD")
}

// CoversSQL is the SQL test that a split, sp of bill_splits, covers the due date d of
// its bill. See Covers.
const CoversSQL = `(sp.from_on <= d.scheduled_on and not d.unshared and coalesce(d.currency, 'USD') = 'USD')`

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

// LockBill locks the bill for a change, after the group of each split it has or
// had, whose entries the change may reach, and the groups in more, which it may
// be split with next. It returns the bill with its running split, nil when it
// has none. It checks no rights. A missing bill is bills.ErrNotFound.
// ErrSplitChanged comes with the bill and its split, for the caller to check
// first whether the person may know of them.
func LockBill(ctx context.Context, tx pgx.Tx, billID int64, more ...int64) (bills.Bill, *Split, error) {
	rows, err := tx.Query(ctx, `select id from split_groups
		where id in (select group_id from bill_splits where bill_id = $1) or id = any(coalesce($2::bigint[], '{}'))
		order by id for update`, billID, more)
	if err != nil {
		return bills.Bill{}, nil, fmt.Errorf("lock the groups of bill %d: %w", billID, err)
	}
	groups, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return bills.Bill{}, nil, fmt.Errorf("lock the groups of bill %d: %w", billID, err)
	}
	b, err := bills.Lock(ctx, tx, billID)
	if err != nil {
		return bills.Bill{}, nil, err
	}
	sp, err := SplitOf(ctx, tx, billID)
	if err != nil {
		return bills.Bill{}, nil, err
	}
	if sp != nil && !slices.Contains(groups, sp.GroupID) {
		// The split began while this waited for the bill.
		return b, sp, ErrSplitChanged
	}
	return b, sp, nil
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
// The split starts with the bill's first due date on or after in.FromOn: a bill
// with none is a ValidationError. The payer must be a member, and the bill type
// active unless the split keeps it. A new payer starts with no paying account
// picked. While the bill is split with another group it is a ConflictError, and
// so is a payment that the group cannot take, on a due date with no entry that
// the split did not cover before: see LinkedToDue.
func (s *Service) SetSplit(ctx context.Context, tx pgx.Tx, actor money.PersonID, b bills.Bill, in SplitInput) (Split, error) {
	old, err := SplitOf(ctx, tx, b.ID)
	if err != nil {
		return Split{}, err
	}
	sp, err := s.setSplit(ctx, tx, actor, b, in)
	if err != nil {
		return Split{}, err
	}
	on, ok, err := bills.FirstFrom(ctx, tx, b, s.today(), sp.FromOn)
	if err != nil {
		return Split{}, err
	}
	if !ok {
		return Split{}, &ValidationError{Field: "fromOn", Message: MessageNoDueDate}
	}
	if sp, err = StartOn(ctx, tx, sp, on); err != nil {
		return Split{}, err
	}
	var covered *time.Time // the due dates from here on were covered before
	if old != nil {
		covered = &old.FromOn
	}
	rows, err := tx.Query(ctx, `select d.id from bill_dues d join bill_splits sp on sp.id = $2
		where d.bill_id = $1 and d.deleted_at is null and `+CoversSQL+`
		  and ($3::date is null or d.scheduled_on < $3)
		  and exists (select 1 from bill_links l where l.bill_due_id = d.id)
		  and not exists (select 1 from split_entries e where e.bill_due_id = d.id)
		order by d.id`, b.ID, sp.ID, covered)
	if err != nil {
		return Split{}, fmt.Errorf("list paid due dates of bill %d: %w", b.ID, err)
	}
	paid, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return Split{}, fmt.Errorf("list paid due dates of bill %d: %w", b.ID, err)
	}
	for _, id := range paid {
		if _, _, err := LinkedToDue(ctx, tx, sp.GroupID, id); err != nil {
			return Split{}, err
		}
	}
	return sp, nil
}

// MessageNoDueDate refuses a split that would never share anything.
const MessageNoDueDate = "The bill has no due date on or after this day. Choose an earlier day."

// FirstToShare returns the first date from from on that a split of the bill with
// the group can cover: one with a due date in US dollars that no other group has an
// entry for. One whose entry a member took out is only for a split that the bill's
// owner starts, which starts says.
func (s *Service) FirstToShare(ctx context.Context, q querier, b bills.Bill, groupID int64, from time.Time, starts bool) (time.Time, bool, error) {
	for {
		on, ok, err := bills.FirstFrom(ctx, q, b, s.today(), from)
		if err != nil || !ok {
			return time.Time{}, false, err
		}
		var taken bool
		if err := q.QueryRow(ctx, `select exists (select 1 from bill_dues d left join split_entries e on e.bill_due_id = d.id and e.deleted_at is null
			where d.bill_id = $1 and d.scheduled_on = $2 and (e.group_id <> $3 or d.unshared and not $4 or coalesce(d.currency, 'USD') <> 'USD'))`,
			b.ID, on, groupID, starts).Scan(&taken); err != nil {
			return time.Time{}, false, fmt.Errorf("check the due dates of bill %d: %w", b.ID, err)
		}
		if !taken {
			return on, true, nil
		}
		from = on.AddDate(0, 0, 1)
	}
}

// SplitAccountBill is SetSplit for the payment of a loan or promotion account:
// the split starts on in.FromOn, which the caller has made one of its due dates,
// and the caller checks the payments of the dates it covers.
func (s *Service) SplitAccountBill(ctx context.Context, tx pgx.Tx, actor money.PersonID, b bills.Bill, in SplitInput) (Split, error) {
	return s.setSplit(ctx, tx, actor, b, in)
}

// setSplit is SetSplit for a split that starts on in.FromOn, whatever the bill's
// due dates.
func (s *Service) setSplit(ctx context.Context, tx pgx.Tx, actor money.PersonID, b bills.Bill, in SplitInput) (Split, error) {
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
		bt, err = s.loadBillTypeIn(ctx, tx, in.GroupID, in.BillTypeID)
	} else {
		bt, err = s.billTypeFor(ctx, tx, in.GroupID, in.BillTypeID)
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
// on with the bill. The bill stays in US dollars and lets go of an account in
// another currency, so load it again. A bill with no running split, or split with a
// group the actor is not in, is ErrNotFound.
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
	return s.FinishSplit(ctx, tx, &actor, *sp)
}

// FinishSplit is EndSplit for the running split sp, whoever the actor is. It is
// for an account that has no payments any more, or none in US dollars. actor is nil when
// no person made the change.
func (s *Service) FinishSplit(ctx context.Context, tx pgx.Tx, actor *money.PersonID, sp Split) error {
	if err := bills.Revalue(ctx, tx, []int64{sp.BillID}, func() error {
		_, err := tx.Exec(ctx, `update bill_splits set ended_on = $2 where id = $1`, sp.ID, s.today())
		return err
	}); err != nil {
		return fmt.Errorf("end split: %w", err)
	}
	return s.RemoveUnpaid(ctx, tx, actor, sp.BillID, sp.GroupID, time.Time{}, nil)
}

// CheckUnsettled checks, before a locked bill becomes one due once or its one
// date changes, that the actor may change the entries of its unpaid due dates of
// today or later scheduled from from on, or that of its one date. An entry in a
// settled month is a ConflictError. For an actor outside its group it is
// bills.ErrKept, and so is one that ClosedDues gives them.
func (s *Service) CheckUnsettled(ctx context.Context, tx pgx.Tx, actor money.PersonID, billID int64, from time.Time, sp *Split) error {
	closed, err := ClosedDues(ctx, tx, actor, billID, sp)
	if err != nil {
		return err
	}
	var settled, kept bool
	if err := tx.QueryRow(ctx, `select coalesce(bool_or(x.settled and x.member), false),
			coalesce(bool_or(x.settled and not x.member or x.id = any(coalesce($5::bigint[], '{}'))), false)
		from (select d.id,
				exists (select 1 from settled_months m where m.group_id = e.group_id and m.month = e.month) as settled,
				exists (select 1 from group_members m where m.group_id = e.group_id and m.person_id = $2) as member
			from bill_dues d join bills b on b.id = d.bill_id join split_entries e on e.bill_due_id = d.id and e.deleted_at is null
			where b.id = $1 and d.scheduled_on >= $3 and d.actual_cents is null and d.closed_at is null and d.deleted_at is null
			  and not exists (select 1 from bill_links l where l.bill_due_id = d.id)
			  and case when b.repeat = 'never' then d.scheduled_on = b.first_on else d.due_on >= $4 end) x`,
		billID, int64(actor), from, s.today(), closed).Scan(&settled, &kept); err != nil {
		return fmt.Errorf("check the settled months of bill %d: %w", billID, err)
	}
	switch {
	case settled:
		return &ConflictError{Reason: reasonSettledEntry}
	case kept:
		return bills.ErrKept
	}
	return nil
}

// RemoveUnpaid deletes a group's entries for a bill that have no actual amount
// and are in a month that is not settled, for due dates due from from on and not
// in except. Each lets go of its due date. actor is nil when no person made the change.
func (s *Service) RemoveUnpaid(ctx context.Context, tx pgx.Tx, actor *money.PersonID, billID, groupID int64, from time.Time, except []int64) error {
	rows, err := tx.Query(ctx, `select e.id from split_entries e join bill_dues d on d.id = e.bill_due_id
		where d.bill_id = $1 and e.group_id = $2 and e.actual_cents is null and e.deleted_at is null and d.due_on >= $3
		  and d.id <> all(coalesce($4::bigint[], '{}'))
		  and not exists (select 1 from settled_months m where m.group_id = e.group_id and m.month = e.month)
		order by e.id`, billID, groupID, from, except)
	if err != nil {
		return fmt.Errorf("list unpaid entries: %w", err)
	}
	unpaid, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return fmt.Errorf("list unpaid entries: %w", err)
	}
	for _, id := range unpaid {
		if err := s.RemoveEntry(ctx, tx, actor, groupID, id); err != nil {
			return err
		}
	}
	return nil
}

// RemoveEntry deletes an entry of a group, which lets go of its due date. An
// unpaid due date of a bill in another currency takes the bill's expected amount.
// The caller has checked that its month is not settled. actor is nil when no
// person made the change.
func (s *Service) RemoveEntry(ctx context.Context, tx pgx.Tx, actor *money.PersonID, groupID, id int64) error {
	cur, err := s.loadEntryIn(ctx, tx, groupID, id)
	if err != nil {
		return err
	}
	var billIDs []int64 // none when a member split a transaction alone
	if cur.BillID != nil {
		billIDs = []int64{*cur.BillID}
	}
	return bills.Revalue(ctx, tx, billIDs, func() error {
		if err := s.deleteEntry(ctx, tx, actor, cur); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `update split_entries set bill_due_id = null where id = $1`, id); err != nil {
			return fmt.Errorf("let go of a due date: %w", err)
		}
		return nil
	})
}

// BringEntryBack undoes RemoveEntry for the entry id of the due date dueID, by nobody. Its
// payer, type and percentages are those it had, and the members are the same since. The
// caller brings its amounts in line.
func (s *Service) BringEntryBack(ctx context.Context, tx pgx.Tx, groupID, id, dueID int64) error {
	if _, err := tx.Exec(ctx, `update split_entries set deleted_at = null, bill_due_id = $3, revision = revision + 1, updated_at = now()
		where id = $1 and group_id = $2`, id, groupID, dueID); err != nil {
		return fmt.Errorf("bring entry %d back: %w", id, err)
	}
	settled, err := settledMonths(ctx, tx, groupID)
	if err != nil {
		return err
	}
	e, err := s.loadEntryIn(ctx, tx, groupID, id)
	if err != nil {
		return err
	}
	if settled[e.Month] {
		e.Month = months.Assign(months.Of(e.Date), settled)
		if _, err := tx.Exec(ctx, `update split_entries set month = $2 where id = $1`, id, e.Month.FirstDay()); err != nil {
			return fmt.Errorf("move entry %d: %w", id, err)
		}
	}
	return s.record(ctx, tx, Event{GroupID: groupID, Kind: KindBillCreated, EntryID: &id, Month: &e.Month, After: recordOf(e)})
}

// CheckOpen checks that the entry of a due date, if it has one, is not in a
// settled month: a ConflictError.
func CheckOpen(ctx context.Context, q querier, dueID int64) error {
	var settled bool
	if err := q.QueryRow(ctx, `select exists (select 1 from split_entries e
		join settled_months m on m.group_id = e.group_id and m.month = e.month
		where e.bill_due_id = $1 and e.deleted_at is null)`, dueID).Scan(&settled); err != nil {
		return fmt.Errorf("check the month of due date %d: %w", dueID, err)
	}
	if settled {
		return &ConflictError{Reason: reasonSettledEntry}
	}
	return nil
}

// deleteEntry marks an entry deleted and records it. actor is nil when no person
// deleted it.
func (s *Service) deleteEntry(ctx context.Context, tx pgx.Tx, actor *money.PersonID, cur Entry) error {
	if _, err := tx.Exec(ctx, `
		update split_entries set deleted_at = now(), revision = revision + 1, updated_at = now() where id = $1`,
		cur.ID); err != nil {
		return fmt.Errorf("delete bill: %w", err)
	}
	return s.record(ctx, tx, Event{GroupID: cur.GroupID, Actor: actor, Kind: KindBillDeleted,
		EntryID: &cur.ID, Month: &cur.Month, Before: recordOf(cur)})
}

// MakeEntries makes the missing entries of the bill's running split sp: one
// for each stored due date it covers that is due by the end of this month and
// never had an entry. Each counts in the first unsettled month on or after its
// date. It returns how many it made.
//
// A due date paid before counts as one split all along. With linked transactions
// the entry has their total, and their account's owner as its payer. One marked
// Paid another way has the expected amount as its actual one. The history has the
// entry of one paid before as a payment.
//
// When the split's percentages do not fit the members, it makes none and logs
// each date it skipped. It also skips and logs a date with a payment that the
// group cannot take: see LinkedToDue.
func (s *Service) MakeEntries(ctx context.Context, tx pgx.Tx, b bills.Bill, sp Split) (int, error) {
	rows, err := tx.Query(ctx, `select d.id, d.due_on, coalesce(d.name, `+bills.NameSQL+`), d.expected_cents,
			coalesce(d.actual_cents, case when d.closed_at is not null then d.expected_cents end), d.comment
		from bill_dues d join bills b on b.id = d.bill_id join bill_splits sp on sp.id = $2
		where d.bill_id = $1 and d.deleted_at is null and `+CoversSQL+` and d.due_on < $3
		  and (d.expected_cents is not null or d.actual_cents is not null)
		  and not exists (select 1 from split_entries e where e.bill_due_id = d.id)
		order by d.scheduled_on`, b.ID, sp.ID, s.thisMonth().Next().FirstDay())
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
			s.log.LogAttrs(ctx, slog.LevelWarn, "split entry skipped: the split's percentages do not fit the members",
				slog.Int64("bill_id", b.ID), slog.String("due_on", v.date.Format(time.DateOnly)))
		}
		return 0, nil
	}
	settled, err := settledMonths(ctx, tx, sp.GroupID)
	if err != nil {
		return 0, err
	}
	made := 0
	for _, v := range missing {
		payer, total, err := LinkedToDue(ctx, tx, sp.GroupID, *v.dueID)
		if refused := (*ConflictError)(nil); errors.As(err, &refused) {
			s.log.LogAttrs(ctx, slog.LevelWarn, "split entry skipped: the group cannot take its payment",
				slog.Int64("bill_id", b.ID), slog.String("due_on", v.date.Format(time.DateOnly)), slog.String("reason", refused.Reason))
			continue
		}
		if err != nil {
			return made, err
		}
		before := v.payer
		if payer != nil {
			v.payer = *payer
		}
		if total != nil {
			v.actual = total
		}
		if _, err := tx.Exec(ctx, `update bill_dues set actual_cents = $2 where id = $1 and actual_cents is distinct from $2`, *v.dueID, v.actual); err != nil {
			return made, fmt.Errorf("set the amount of due date %d: %w", *v.dueID, err)
		}
		v.portions, v.month = portions, months.Assign(months.Of(v.date), settled)
		kind := KindBillCreated
		if v.actual != nil {
			kind = KindBillPaid
		}
		e, err := s.insertEntry(ctx, tx, nil, sp.GroupID, v, kind)
		if err != nil {
			return made, err
		}
		if before != v.payer {
			if err := rememberPayer(ctx, tx, e.ID, &before); err != nil {
				return made, err
			}
		}
		if err := followOnly(ctx, tx, e); err != nil {
			return made, err
		}
		made++
	}
	return made, nil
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
func valuesOf(b Entry) entryValues {
	return entryValues{dueID: b.DueID, billTypeID: b.BillTypeID, payee: b.Payee, comment: b.Comment, payer: b.Payer, date: b.Date,
		month: b.Month, expected: b.Expected, actual: b.Actual, portions: b.Portions}
}

// insertEntry stores a new entry of the group and records it as kind. actor is nil
// when no person made it.
func (s *Service) insertEntry(ctx context.Context, tx pgx.Tx, actor *money.PersonID, groupID int64, v entryValues, kind string) (Entry, error) {
	var id int64
	if err := tx.QueryRow(ctx, `
		insert into split_entries (group_id, bill_type_id, payee, payer_id, bill_date, month, expected_cents, actual_cents, comment, bill_due_id)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) returning id`,
		groupID, v.billTypeID, v.payee, int64(v.payer), v.date, v.month.FirstDay(), v.expected, v.actual, v.comment, v.dueID,
	).Scan(&id); err != nil {
		return Entry{}, fmt.Errorf("insert bill: %w", err)
	}
	if err := setEntryPortions(ctx, tx, id, v.portions); err != nil {
		return Entry{}, err
	}
	b, err := s.loadEntryIn(ctx, tx, groupID, id)
	if err != nil {
		return Entry{}, err
	}
	return b, s.record(ctx, tx, Event{GroupID: groupID, Actor: actor, Kind: kind,
		EntryID: &id, Month: &b.Month, After: recordOf(b)})
}

// updateEntry gives an entry the values v, raises its revision and records the
// change, if a value changed.
func (s *Service) updateEntry(ctx context.Context, tx pgx.Tx, actor *money.PersonID, cur Entry, v entryValues) (Entry, error) {
	if _, err := tx.Exec(ctx, `
		update split_entries set bill_type_id = $2, payee = $3, payer_id = $4, bill_date = $5, month = $6,
			expected_cents = $7, actual_cents = $8, comment = $9, revision = revision + 1, updated_at = now()
		where id = $1`,
		cur.ID, v.billTypeID, v.payee, int64(v.payer), v.date, v.month.FirstDay(), v.expected, v.actual, v.comment); err != nil {
		return Entry{}, fmt.Errorf("update bill: %w", err)
	}
	if err := setEntryPortions(ctx, tx, cur.ID, v.portions); err != nil {
		return Entry{}, err
	}
	b, err := s.loadEntryIn(ctx, tx, cur.GroupID, cur.ID)
	if err != nil {
		return Entry{}, err
	}
	if b.BillTypeID != cur.BillTypeID || b.Payer != cur.Payer || !slices.Equal(b.Portions, cur.Portions) {
		if err := followOnly(ctx, tx, b); err != nil {
			return Entry{}, err
		}
	}
	before, after := recordOf(cur), recordOf(b)
	same, err := sameJSON(before, after)
	if err != nil {
		return b, err
	}
	if same {
		return b, nil
	}
	return b, s.record(ctx, tx, Event{GroupID: cur.GroupID, Actor: actor, Kind: KindBillUpdated,
		EntryID: &cur.ID, Month: &b.Month, Before: before, After: after})
}

// followOnly gives the running split of a bill that does not repeat the type, payer
// and percentages of e, the entry of its one due date. Any other entry changes no
// split.
func followOnly(ctx context.Context, tx pgx.Tx, e Entry) error {
	if e.DueID == nil {
		return nil
	}
	var id int64
	err := tx.QueryRow(ctx, `update bill_splits sp set bill_type_id = $3, payer_id = $4,
			paid_from_account_id = case when sp.payer_id = $4 then sp.paid_from_account_id end
		from bills b join bill_dues d on d.bill_id = b.id and d.scheduled_on = b.first_on
		where sp.bill_id = b.id and sp.ended_on is null and sp.group_id = $2 and b.repeat = 'never' and b.account_id is null and d.id = $1
		returning sp.id`, *e.DueID, e.GroupID, e.BillTypeID, int64(e.Payer)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("bring the split of entry %d in line: %w", e.ID, err)
	}
	return setSplitPortions(ctx, tx, id, e.Portions)
}

// SyncEntry brings the entry of a due date in line with it: its name, date,
// amounts and comment. A new date moves the entry to the first unsettled month
// on or after it. payer, when set, becomes the entry's payer and must be a
// member of the group, else a ConflictError. The entry remembers who it was before the
// first one, and without payer gets them back as payerBack says. An entry in a settled
// month never changes: a ConflictError. A due date with no entry, or a deleted one, has
// nothing to bring in line, and an entry already in line stays as it is. actor
// is nil when no person made the change.
func (s *Service) SyncEntry(ctx context.Context, tx pgx.Tx, actor *money.PersonID, dueID int64, payer *money.PersonID) error {
	groupID, id, err := EntryOfDue(ctx, tx, dueID)
	if err != nil || id == 0 {
		return err
	}
	cur, settled, err := s.editableEntry(ctx, tx, groupID, id)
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
	} else if before, err := payerBack(ctx, tx, id); err != nil {
		return err
	} else if before != nil {
		v.payer = *before
	}
	if v.equal(valuesOf(cur)) {
		return nil
	}
	if payer != nil && *payer != cur.Payer {
		if err := rememberPayer(ctx, tx, id, &cur.Payer); err != nil {
			return err
		}
	}
	_, err = s.updateEntry(ctx, tx, actor, cur, v)
	return err
}

// rememberPayer keeps who the payer of an entry was before its first payment. One it
// has already stays. A nil payer forgets it, as when a member picks another payer.
func rememberPayer(ctx context.Context, tx pgx.Tx, id int64, payer *money.PersonID) error {
	if _, err := tx.Exec(ctx, `update split_entries set payer_before_id = case when $2::bigint is not null then coalesce(payer_before_id, $2) end
		where id = $1`, id, (*int64)(payer)); err != nil {
		return fmt.Errorf("remember the payer of entry %d: %w", id, err)
	}
	return nil
}

// payerBack returns who the payer of an entry was before its due date had payments, once
// it has none any more, and forgets it. On a bill that a person entered, the amount must
// be gone too: one that a person typed is what that payer paid. It is nil when
// there is nobody to give back, or when they have left the group since.
func payerBack(ctx context.Context, tx pgx.Tx, id int64) (*money.PersonID, error) {
	var before int64
	var member bool
	err := tx.QueryRow(ctx, `update split_entries e set payer_before_id = null from split_entries was
		where e.id = $1 and was.id = e.id and e.payer_before_id is not null
		  and not exists (select 1 from payment_links l where l.bill_due_id = e.bill_due_id and l.counted_cents > 0)
		  and not exists (select 1 from bill_links l where l.bill_due_id = e.bill_due_id)
		  and exists (select 1 from bill_dues d join bills b on b.id = d.bill_id
			where d.id = e.bill_due_id and (b.account_id is not null or d.actual_cents is null))
		returning was.payer_before_id,
			exists (select 1 from group_members m where m.group_id = e.group_id and m.person_id = was.payer_before_id)`, id).Scan(&before, &member)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !member {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("give the payer of entry %d back: %w", id, err)
	}
	return (*money.PersonID)(&before), nil
}

// EntryOfDue returns the entry of a due date and its group, or zeros when it has
// none.
func EntryOfDue(ctx context.Context, q querier, dueID int64) (groupID, id int64, err error) {
	err = q.QueryRow(ctx, `select group_id, id from split_entries where bill_due_id = $1 and deleted_at is null`, dueID).Scan(&groupID, &id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, fmt.Errorf("find the entry of due date %d: %w", dueID, err)
	}
	return groupID, id, nil
}

// SetEntrySplit changes the entry of a due date by the rules of ChangeEntry, for
// a member of its group. A due date with no entry is a ConflictError.
func (s *Service) SetEntrySplit(ctx context.Context, tx pgx.Tx, actor money.PersonID, dueID int64, in EntryChange) error {
	groupID, id, err := EntryOfDue(ctx, tx, dueID)
	if err != nil {
		return err
	}
	if id == 0 {
		return &ConflictError{Reason: reasonNoEntry}
	}
	if ok, err := isMember(ctx, tx, groupID, actor); err != nil {
		return err
	} else if !ok {
		return ErrNotFound
	}
	_, err = s.ChangeEntry(ctx, tx, actor, groupID, id, in)
	return err
}

// EntriesOf returns the entries of a bill's due dates, by the due date's ID. It
// checks no rights.
func (s *Service) EntriesOf(ctx context.Context, q querier, billID int64) (map[int64]Entry, error) {
	rows, err := q.Query(ctx, `select e.group_id, e.id from split_entries e join bill_dues d on d.id = e.bill_due_id
		where d.bill_id = $1 and e.deleted_at is null order by e.id`, billID)
	if err != nil {
		return nil, fmt.Errorf("list entries of bill %d: %w", billID, err)
	}
	keys, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (k struct{ group, id int64 }, err error) {
		err = r.Scan(&k.group, &k.id)
		return k, err
	})
	if err != nil {
		return nil, fmt.Errorf("list entries of bill %d: %w", billID, err)
	}
	out := make(map[int64]Entry, len(keys))
	for _, k := range keys {
		e, err := s.loadEntryIn(ctx, q, k.group, k.id)
		if err != nil {
			return nil, err
		}
		out[*e.DueID] = e
	}
	return out, nil
}

// PrivateDues returns the IDs of the bill's stored due dates from the start of its
// running split sp on that are its owner's alone: they have no entry, and the split
// does not cover them.
func PrivateDues(ctx context.Context, q querier, sp Split) ([]int64, error) {
	rows, err := q.Query(ctx, `select d.id from bill_dues d join bill_splits sp on sp.id = $1
		where d.bill_id = sp.bill_id and d.scheduled_on >= sp.from_on and d.deleted_at is null and not `+CoversSQL+`
		  and not exists (select 1 from split_entries e where e.bill_due_id = d.id and e.deleted_at is null)
		order by d.id`, sp.ID)
	if err != nil {
		return nil, fmt.Errorf("list private due dates of bill %d: %w", sp.BillID, err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, fmt.Errorf("list private due dates of bill %d: %w", sp.BillID, err)
	}
	return out, nil
}

// HeldDues returns the IDs of the bill's due dates with an entry of a group the
// actor is not in.
func HeldDues(ctx context.Context, q querier, actor money.PersonID, billID int64) ([]int64, error) {
	rows, err := q.Query(ctx, `select d.id from bill_dues d join split_entries e on e.bill_due_id = d.id and e.deleted_at is null
		where d.bill_id = $1 and not exists (select 1 from group_members m where m.group_id = e.group_id and m.person_id = $2)
		order by d.id`, billID, int64(actor))
	if err != nil {
		return nil, fmt.Errorf("list due dates of other groups of bill %d: %w", billID, err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, fmt.Errorf("list due dates of other groups of bill %d: %w", billID, err)
	}
	return out, nil
}

// SettledDues returns the IDs of the bill's due dates with an entry in a settled
// month.
func SettledDues(ctx context.Context, q querier, billID int64) ([]int64, error) {
	rows, err := q.Query(ctx, `select d.id from bill_dues d join split_entries e on e.bill_due_id = d.id and e.deleted_at is null
		join settled_months m on m.group_id = e.group_id and m.month = e.month
		where d.bill_id = $1 order by d.id`, billID)
	if err != nil {
		return nil, fmt.Errorf("list settled due dates of bill %d: %w", billID, err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, fmt.Errorf("list settled due dates of bill %d: %w", billID, err)
	}
	return out, nil
}

// ClosedDues returns the IDs of the bill's due dates with an entry that the actor
// may not change, because they are not in its group and it does not belong to
// the bill's running split sp, nil for none, or its month is settled.
func ClosedDues(ctx context.Context, q querier, actor money.PersonID, billID int64, sp *Split) ([]int64, error) {
	var group *int64
	var from *time.Time
	if sp != nil {
		group, from = &sp.GroupID, &sp.FromOn
	}
	rows, err := q.Query(ctx, `select d.id from bill_dues d join split_entries e on e.bill_due_id = d.id and e.deleted_at is null
		where d.bill_id = $1
		  and not exists (select 1 from group_members m where m.group_id = e.group_id and m.person_id = $2)
		  and ((e.group_id = $3 and d.scheduled_on >= $4) is not true
			or exists (select 1 from settled_months m where m.group_id = e.group_id and m.month = e.month))
		order by d.id`, billID, int64(actor), group, from)
	if err != nil {
		return nil, fmt.Errorf("list closed due dates of bill %d: %w", billID, err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, fmt.Errorf("list closed due dates of bill %d: %w", billID, err)
	}
	return out, nil
}

// MoveStart returns the running split sp of a bill whose schedule changes from
// that of old to next by bills.AlignDues or to Never, and starts it earlier when
// its first due date moves to before it. It never does so for a due date from
// before the split, nor over one: those stay private. except are the due dates
// that the change leaves as they are.
func MoveStart(ctx context.Context, tx pgx.Tx, old bills.Bill, next bills.Schedule, today time.Time, sp Split, except []int64) (Split, error) {
	on := next.First
	switch {
	case old.Schedule.Repeat == bills.Never && next.Repeat == bills.Never:
		if old.Schedule.First.Before(sp.FromOn) {
			return sp, nil
		}
	case next.Repeat == bills.Never:
		d, ok, err := bills.Upcoming(ctx, tx, old, today, time.Time{}, except)
		if err != nil {
			return Split{}, err
		}
		if !ok || d.ScheduledOn.Before(sp.FromOn) {
			return sp, nil
		}
	default:
		d, ok, err := bills.Upcoming(ctx, tx, old, today, sp.FromOn, nil)
		if err != nil {
			return Split{}, err
		}
		if !ok || !d.On.Equal(d.ScheduledOn) {
			return sp, nil
		}
		on = next.Moves(d.ScheduledOn, today)
	}
	if !on.Before(sp.FromOn) {
		return sp, nil
	}
	private, err := bills.PrivateFrom(ctx, tx, old, next, on, today, sp.FromOn, except)
	if err != nil {
		return Split{}, err
	}
	if private {
		return sp, nil
	}
	return StartOn(ctx, tx, sp, on)
}

// SharedDues returns the IDs of the due dates that the running split sp covers
// and that have an entry of its group.
func SharedDues(ctx context.Context, q querier, sp Split) ([]int64, error) {
	rows, err := q.Query(ctx, `select d.id from bill_dues d join split_entries e on e.bill_due_id = d.id and e.deleted_at is null
		where d.bill_id = $1 and e.group_id = $2 and d.scheduled_on >= $3 order by d.id`, sp.BillID, sp.GroupID, sp.FromOn)
	if err != nil {
		return nil, fmt.Errorf("list shared due dates of bill %d: %w", sp.BillID, err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, fmt.Errorf("list shared due dates of bill %d: %w", sp.BillID, err)
	}
	return out, nil
}

// CheckShared checks, after a change of the bill, that the split sp still covers
// those of the due dates dues, from SharedDues before it, that still have an
// entry. Otherwise it is ErrLeavesSplit.
func CheckShared(ctx context.Context, q querier, sp Split, dues []int64) error {
	var left bool
	if err := q.QueryRow(ctx, `select exists (select 1 from bill_dues d join split_entries e on e.bill_due_id = d.id and e.deleted_at is null
		where d.id = any(coalesce($1::bigint[], '{}')) and d.scheduled_on < $2)`, dues, sp.FromOn).Scan(&left); err != nil {
		return fmt.Errorf("check the shared due dates of bill %d: %w", sp.BillID, err)
	}
	if left {
		return ErrLeavesSplit
	}
	return nil
}

// StartOn starts the running split sp on the day on.
func StartOn(ctx context.Context, tx pgx.Tx, sp Split, on time.Time) (Split, error) {
	if _, err := tx.Exec(ctx, `update bill_splits set from_on = $2 where id = $1`, sp.ID, on); err != nil {
		return Split{}, fmt.Errorf("move the start of a split: %w", err)
	}
	sp.FromOn = on
	return sp, nil
}

// FollowBill brings a bill's entries in line after the bill changed: those of
// the due dates in dues, and the one of a bill that does not repeat, but none in
// except. An entry in a settled month is a ConflictError when its due date is in
// dues. Every other entry keeps the bill's old name.
func (s *Service) FollowBill(ctx context.Context, tx pgx.Tx, actor money.PersonID, b bills.Bill, oldName string, dues, except []int64) error {
	rows, err := tx.Query(ctx, `select d.id from bill_dues d join split_entries e on e.bill_due_id = d.id and e.deleted_at is null
		where d.bill_id = $1 and d.id <> all(coalesce($5::bigint[], '{}')) and (d.id = any($2) or ($3 and d.scheduled_on = $4
			and not exists (select 1 from settled_months m where m.group_id = e.group_id and m.month = e.month)))
		order by d.id`, b.ID, dues, b.Schedule.Repeat == bills.Never, b.Schedule.First, except)
	if err != nil {
		return fmt.Errorf("list entries to bring in line: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return fmt.Errorf("list entries to bring in line: %w", err)
	}
	if b.Name != oldName {
		if err := keepNames(ctx, tx, b.ID, oldName, ids); err != nil {
			return err
		}
	}
	for _, id := range ids {
		if err := s.SyncEntry(ctx, tx, &actor, id, nil); err != nil {
			return err
		}
	}
	return nil
}

// keepNames gives the bill's due dates that have an entry, except those in
// except, the name the bill had as their own.
func keepNames(ctx context.Context, tx pgx.Tx, billID int64, name string, except []int64) error {
	if _, err := tx.Exec(ctx, `update bill_dues d set name = $2 where d.bill_id = $1 and d.name is null and d.id <> all($3)
		and exists (select 1 from split_entries e where e.bill_due_id = d.id)`, billID, name, except); err != nil {
		return fmt.Errorf("keep the names of bills already made: %w", err)
	}
	return nil
}

// DropSplits removes every split of a locked bill that has no entry, before the
// bill is deleted. Entries deleted earlier let go of its due dates.
func DropSplits(ctx context.Context, tx pgx.Tx, billID int64) error {
	for _, sql := range []string{
		`update split_entries set bill_due_id = null where deleted_at is not null and bill_due_id in (select id from bill_dues where bill_id = $1)`,
		`delete from bill_splits where bill_id = $1`,
	} {
		if _, err := tx.Exec(ctx, sql, billID); err != nil {
			return fmt.Errorf("remove the splits of bill %d: %w", billID, err)
		}
	}
	return nil
}

// syncedValues returns the values of cur with what its due date says now.
func syncedValues(ctx context.Context, tx pgx.Tx, cur Entry, settled map[months.Month]bool) (entryValues, error) {
	v := valuesOf(cur)
	if err := tx.QueryRow(ctx, `select coalesce(d.name, `+bills.NameSQL+`), d.due_on, d.expected_cents, d.actual_cents, d.comment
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
func checkLinkPayer(ctx context.Context, tx pgx.Tx, cur Entry, payer money.PersonID) error {
	if payer == cur.Payer {
		return nil
	}
	return checkOwnerInGroup(ctx, tx, cur.GroupID, payer)
}

// checkOwnerInGroup checks that the owner of an account that pays a bill is a
// member of the group.
func checkOwnerInGroup(ctx context.Context, q querier, groupID int64, owner money.PersonID) error {
	ok, err := isMember(ctx, q, groupID, owner)
	if err != nil {
		return err
	}
	if !ok {
		return &ConflictError{Reason: reasonPayerOutside}
	}
	return nil
}
