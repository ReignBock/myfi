package accounts

import (
	"context"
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

// MoveBillToAccount makes a bill a person entered the payment of a loan or
// promotion account: This is a loan payment. The bill's split goes on with the
// account's bill from the month of its oldest unpaid due date, with the same group,
// bill type, payer and percentages. A month that stays on the entered bill stays out
// of every split of the account's for good. The entered bill stops, and
// its unpaid due dates go. What is paid stays as it is, with its entries and
// transactions, and so does what another group or the owner alone still has, unless the
// account has that month paid. The account's own due dates are Paid another way in the
// months that stay on the entered bill. A group that splits the account's payment
// already shares those as paid. In any other month the account's stays as it is.
//
// It needs edit rights on both, and for a split bill membership of the group and an
// account of the actor's own. An account that is no loan or promotion with details is a
// ValidationError on accountId. For a split bill, one whose payment is split already or is in another
// currency is a ConflictError. It returns the account's bill.
func (s *Service) MoveBillToAccount(ctx context.Context, actor money.PersonID, billID, accountID int64) (BillView, error) {
	if s.splits == nil {
		return BillView{}, errNoSplits
	}
	var out BillView
	err := fromBills(pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// The groups of both bills, then both bills in ID order.
		for _, sql := range []string{
			`select 1 from split_groups where id in (select sp.group_id from bill_splits sp join bills b on b.id = sp.bill_id
				where b.id = $1 or b.account_id = $2) order by id for update`,
			`select 1 from bills where id = $1 or account_id = $2 order by id for update`,
		} {
			if _, err := tx.Exec(ctx, sql, billID, accountID); err != nil {
				return fmt.Errorf("lock bill %d and that of account %d: %w", billID, accountID, err)
			}
		}
		b, sp, changed := splits.LockBill(ctx, tx, billID)
		if changed != nil && !errors.Is(changed, splits.ErrSplitChanged) {
			return changed
		}
		r, err := s.billRights(ctx, tx, actor, b, sp)
		if err != nil {
			return err
		}
		if !r.See {
			return ErrNotFound
		}
		if err := checkMove(b, sp, r); err != nil {
			return err
		}
		if changed != nil {
			return changed
		}
		if accountID <= 0 {
			return &ValidationError{Field: "accountId", Message: loanOnly}
		}
		if err := lockAccountBills(ctx, tx, accountID); err != nil {
			return err
		}
		to, cur, ok, err := accountBill(ctx, tx, accountID)
		if err != nil {
			return err
		}
		if ok {
			if err := lockWithPaying(ctx, tx, to); err != nil {
				return err
			}
		}
		if err := lockForEdit(ctx, tx, actor, accountID); err != nil {
			return err
		}
		if err := checkMoveTo(ctx, tx, actor, accountID, cur, sp != nil); err != nil {
			return err
		}
		a, err := s.readDueAccount(ctx, tx, accountID)
		if err != nil {
			return err
		}
		items, err := s.itemsFor(ctx, tx, actor, a)
		if err != nil {
			return err
		}
		on, moved, others, err := s.stopFromUnpaid(ctx, tx, actor, b, sp)
		if err != nil {
			return err
		}
		if err := s.dropPaidMonths(ctx, tx, actor, billID, items); err != nil {
			return err
		}
		stay, err := monthsLeft(ctx, tx, billID, moved)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `update bills set moved_to_account_id = $2 where id = $1`, billID, accountID); err != nil {
			return fmt.Errorf("note where bill %d moved: %w", billID, err)
		}
		if err := s.closeOldMonths(ctx, tx, actor, a, items, to, cur, stay); err != nil {
			return err
		}
		if err := leaveOut(ctx, tx, to, cur, slices.Concat(stay, others)); err != nil {
			return err
		}
		if sp != nil && !on.IsZero() {
			if err := s.splitAccount(ctx, tx, actor, to, nil, splits.SplitInput{GroupID: sp.GroupID, BillTypeID: sp.BillTypeID,
				Payer: sp.Payer, Portions: sp.Portions, FromOn: months.Of(on).FirstDay()}); err != nil {
				return err
			}
		}
		out, _, err = s.viewBill(ctx, tx, actor, to.ID)
		return err
	}))
	if err != nil {
		return BillView{}, err
	}
	return out, nil
}

// checkMove checks that someone with rights r on the bill b, whose running split
// is sp, can make it the payment of an account.
func checkMove(b bills.Bill, sp *splits.Split, r BillRights) error {
	switch {
	case r.Anonymous:
		return ErrBillForbidden
	case b.AccountID != nil:
		return &ConflictError{Reason: splits.ReasonAccountBill}
	case !r.Edit || !r.End || sp != nil && !r.EditSplit:
		return ErrBillForbidden
	case b.Schedule.StoppedOn != nil:
		return &ConflictError{Reason: reasonStopped}
	}
	return nil
}

// checkMoveTo checks that an account the actor can edit, whose payment has the
// running split cur, can take a bill: a loan or promotion with its details filled
// in, and for a split bill one of the actor's own whose payment a group can split and none
// does.
func checkMoveTo(ctx context.Context, q querier, actor money.PersonID, accountID int64, cur *splits.Split, split bool) error {
	a, err := readLinkAccount(ctx, q, accountID)
	if err != nil {
		return err
	}
	det, err := readDetails(ctx, q, accountID)
	if err != nil {
		return err
	}
	switch {
	case a.kind != KindLoan && a.kind != KindPromotion || det == nil:
		return &ValidationError{Field: "accountId", Message: loanOnly}
	case !split:
		return nil
	case cur != nil:
		return &ConflictError{Reason: reasonAccountSplit}
	}
	if have, err := rightsOn(ctx, q, actor, accountID); err != nil {
		return err
	} else if have != RightsOwner {
		return &ConflictError{Reason: reasonOwnerSplits}
	}
	return checkSplitAccount(ctx, q, accountID)
}

// moveTargets returns the accounts that MoveBillToAccount takes for a bill that the
// actor can move, split or not. Hidden ones are left out.
func (s *Service) moveTargets(ctx context.Context, q querier, actor money.PersonID, split bool) ([]Account, error) {
	all, err := listAccounts(ctx, q, actor, ViewOurs, false, s.today())
	if err != nil {
		return nil, err
	}
	var out []Account
	for _, a := range all {
		if !a.Rights.atLeast(RightsEdit) {
			continue
		}
		_, cur, _, err := accountBill(ctx, q, a.ID)
		if err != nil {
			return nil, err
		}
		if err := checkMoveTo(ctx, q, actor, a.ID, cur, split); refused(err) {
			continue
		} else if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

// monthsLeft returns the months that a stopped bill still has a due date in, oldest
// first: what it paid, and what is owed there still. The months in moved are not among
// them.
func monthsLeft(ctx context.Context, q querier, billID int64, moved []months.Month) ([]months.Month, error) {
	var out []months.Month
	if err := collect(ctx, q, `select scheduled_on from bill_dues where bill_id = $1 and deleted_at is null order by scheduled_on`, billID, func(r pgx.Rows) error {
		var day time.Time
		err := r.Scan(&day)
		if m := months.Of(day); !slices.Contains(moved, m) && !slices.Contains(out, m) {
			out = append(out, m)
		}
		return err
	}); err != nil {
		return nil, fmt.Errorf("read the due dates of bill %d: %w", billID, err)
	}
	return out, nil
}

// sharedOnAccount reports whether a group shares a month of the bill on the account that
// the bill moved to: with an entry, or later with the running split.
func sharedOnAccount(ctx context.Context, q querier, billID int64) (bool, error) {
	var shared bool
	if err := q.QueryRow(ctx, `select exists (select 1 from bills b join bills a on a.account_id = b.moved_to_account_id
			join bill_dues d on d.bill_id = b.id and d.deleted_at is null cross join date_trunc('month', d.scheduled_on) month
		where b.id = $1 and (
			exists (select 1 from bill_dues o join split_entries e on e.bill_due_id = o.id and e.deleted_at is null
				where o.bill_id = a.id and date_trunc('month', o.scheduled_on) = month)
			or exists (select 1 from bill_splits sp where sp.bill_id = a.id and sp.ended_on is null and date_trunc('month', sp.from_on) <= month)
				and not exists (select 1 from bill_dues o where o.bill_id = a.id and o.unshared and date_trunc('month', o.scheduled_on) = month)))`,
		billID).Scan(&shared); err != nil {
		return false, fmt.Errorf("check where bill %d is split: %w", billID, err)
	}
	return shared, nil
}

// sharedOnMoved returns the months that a group shares on a bill that moved to the account.
func sharedOnMoved(ctx context.Context, q querier, accountID int64) ([]months.Month, error) {
	var out []months.Month
	if err := collect(ctx, q, `select distinct d.scheduled_on from bills b join bill_dues d on d.bill_id = b.id and d.deleted_at is null
		where b.moved_to_account_id = $1 and (
			exists (select 1 from split_entries e where e.bill_due_id = d.id and e.deleted_at is null)
			or exists (select 1 from bill_splits sp where sp.bill_id = b.id and sp.ended_on is null and `+splits.CoversSQL+`))
		order by d.scheduled_on`, accountID, func(r pgx.Rows) error {
		var on time.Time
		err := r.Scan(&on)
		out = append(out, months.Of(on))
		return err
	}); err != nil {
		return nil, fmt.Errorf("list the shared months of the bills that moved to account %d: %w", accountID, err)
	}
	return out, nil
}

// leaveOut keeps the months ms out of every split of an account's locked bill. One that
// has a payment or a split entry there stays as it is, and so does one that the running
// split sp, nil for none, covers.
func leaveOut(ctx context.Context, tx pgx.Tx, b bills.Bill, sp *splits.Split, ms []months.Month) error {
	det, err := readDetails(ctx, tx, *b.AccountID)
	if err != nil {
		return err
	}
	dates := det.dates()
	for _, m := range ms {
		if sp != nil && !dates.day(m).Before(sp.FromOn) {
			continue
		}
		if _, err := tx.Exec(ctx, `with stored as (
				update bill_dues d set unshared = d.unshared or not exists (select 1 from payment_links l where l.bill_due_id = d.id)
					and not exists (select 1 from split_entries e where e.bill_due_id = d.id and e.deleted_at is null)
				where d.bill_id = $1 and d.scheduled_on >= $3 and d.scheduled_on < $4 returning d.id)
			insert into bill_dues (bill_id, scheduled_on, due_on, unshared) select $1, $2, $2, true where not exists (select 1 from stored)`,
			b.ID, dates.day(m), m.FirstDay(), m.Next().FirstDay()); err != nil {
			return fmt.Errorf("leave %s out of the split of bill %d: %w", m, b.ID, err)
		}
	}
	return nil
}

// itemsFor returns the amounts due of an account by the finance days of the actor.
func (s *Service) itemsFor(ctx context.Context, q querier, actor money.PersonID, a dueAccount) ([]Due, error) {
	days, err := financeDaysOf(ctx, q, actor)
	if err != nil {
		return nil, err
	}
	return dueItems(ctx, q, a, days, s.today())
}

// dropPaidMonths removes the due dates of a stopped bill that nobody paid or shares, in the
// months that the account it moves to has paid. items are the amounts due of the account.
func (s *Service) dropPaidMonths(ctx context.Context, tx pgx.Tx, actor money.PersonID, billID int64, items []Due) error {
	b, err := bills.Load(ctx, tx, billID)
	if err != nil {
		return err
	}
	for _, d := range items {
		if !d.Covered && !d.Handled || d.Payoff {
			continue
		}
		month := months.Of(d.DueOn)
		rows, err := tx.Query(ctx, `select d.scheduled_on from bill_dues d where d.bill_id = $1 and d.scheduled_on >= $2 and d.scheduled_on < $3
			and d.deleted_at is null and d.actual_cents is null and d.closed_at is null
			and not exists (select 1 from bill_links l where l.bill_due_id = d.id)
			and not exists (select 1 from split_entries e where e.bill_due_id = d.id and e.deleted_at is null)`, billID, month.FirstDay(), month.Next().FirstDay())
		if err != nil {
			return fmt.Errorf("list the unpaid due dates of bill %d: %w", billID, err)
		}
		days, err := pgx.CollectRows(rows, pgx.RowTo[time.Time])
		if err != nil {
			return fmt.Errorf("list the unpaid due dates of bill %d: %w", billID, err)
		}
		for _, on := range days {
			due, err := s.storeDue(ctx, tx, b, on)
			if err != nil {
				return err
			}
			before, err := s.dueState(ctx, tx, b, nil, due)
			if err != nil {
				return err
			}
			if err := bills.RemoveDue(ctx, tx, due.ID); err != nil {
				return err
			}
			if err := recordBillHistory(ctx, tx, b.ID, &actor, splits.KindSharedDueRemoved, before, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

// closeOldMonths marks the due dates of a loan or promotion account, whose amounts due are
// items, Paid another way in the months old, which stay on the bill it takes over from, so
// a month is owed once. Nobody can take these marks back while a bill that moved here has
// the month. One that is there already becomes such a mark. b is the account's bill, and
// the group of its running split sp, nil for none, shares the marked due dates as paid.
func (s *Service) closeOldMonths(ctx context.Context, tx pgx.Tx, actor money.PersonID, a dueAccount, items []Due, b bills.Bill, sp *splits.Split, old []months.Month) error {
	last := s.today()
	for i := range items {
		d := items[i]
		if d.DueOn.After(last) {
			last = d.DueOn
		}
		if !slices.Contains(old, months.Of(d.DueOn)) || d.Payoff || d.Covered {
			continue
		}
		if d.shared && !d.Handled {
			if err := s.markSplit(ctx, tx, actor, b, sp, d.DueOn, DueItem{}); err != nil {
				return err
			}
			// The payments that it frees can pay another month in full.
			now, err := s.itemsFor(ctx, tx, actor, a)
			if err != nil {
				return err
			}
			for k := range items {
				if at := slices.IndexFunc(now, func(o Due) bool { return o.DueOn.Equal(items[k].DueOn) && o.Payoff == items[k].Payoff }); at >= 0 {
					items[k] = now[at]
				}
			}
		}
		if err := closeMoved(ctx, tx, actor, a.id, d.DueOn); err != nil {
			return err
		}
	}
	// One paid ahead is not among the amounts due yet.
	det, err := readDetails(ctx, tx, a.id)
	if err != nil {
		return err
	}
	for _, m := range old {
		on := det.dates().day(m)
		if !on.After(last) {
			continue
		}
		if err := closeMoved(ctx, tx, actor, a.id, on); err != nil {
			return err
		}
	}
	if sp == nil {
		return nil
	}
	return s.syncSplit(ctx, tx, &actor, b, sp)
}

// closeMoved marks the due date on on of an account handled, since a bill that moved to
// the account has its month. See keptMonth.
func closeMoved(ctx context.Context, tx pgx.Tx, actor money.PersonID, accountID int64, on time.Time) error {
	if err := handleDue(ctx, tx, actor, accountID, on, DueItem{}); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update due_handled set moved = true where account_id = $1 and due_on = $2 and not payoff`, accountID, on); err != nil {
		return fmt.Errorf("keep a handled mark: %w", err)
	}
	return nil
}

// stopFromUnpaid ends the split sp of a locked bill and stops the bill on its
// first due date not paid yet, overdue or not, of those the split shares if it has
// one, and without those a group has an entry for since an earlier split. That due
// date and the unpaid ones after it go, except those of keptDues. It returns the
// date of the first one, or the first date after the last due date when that is not
// the split's, and zero when nothing is left to pay. moved are the months of the ones
// that go, others those of the rest of the due dates.
func (s *Service) stopFromUnpaid(ctx context.Context, tx pgx.Tx, actor money.PersonID, b bills.Bill, sp *splits.Split) (on time.Time, moved, others []months.Month, err error) {
	before, err := s.billState(ctx, tx, b, sp)
	if err != nil {
		return time.Time{}, nil, nil, err
	}
	var since time.Time
	if sp != nil {
		since = sp.FromOn
	}
	if err := s.makeDue(ctx, tx, b, sp); err != nil {
		return time.Time{}, nil, nil, err
	}
	dues, err := bills.AllDues(ctx, tx, b, s.today(), since, nil)
	if err != nil {
		return time.Time{}, nil, nil, err
	}
	// A person can have moved one past another. The month of each is the scheduled one.
	slices.SortFunc(dues, func(a, b bills.Due) int { return a.ScheduledOn.Compare(b.ScheduledOn) })
	linked, err := splits.DueLinks(ctx, tx, b.ID)
	if err != nil {
		return time.Time{}, nil, nil, err
	}
	entries, err := s.splits.EntriesOf(ctx, tx, b.ID)
	if err != nil {
		return time.Time{}, nil, nil, err
	}
	private := func(d bills.Due) bool {
		if e, ok := entries[d.ID]; ok && d.ID != 0 {
			return sp == nil || e.GroupID != sp.GroupID
		}
		return sp != nil && !sp.Covers(d)
	}
	waits := func(d bills.Due) bool { return d.Actual == nil && !d.Closed && len(linked[d.ID]) == 0 && !private(d) }
	i := slices.IndexFunc(dues, waits)
	for _, d := range dues {
		if waits(d) {
			moved = append(moved, months.Of(d.ScheduledOn))
		}
	}
	for _, d := range dues {
		if m := months.Of(d.ScheduledOn); !slices.Contains(moved, m) {
			others = append(others, m)
		}
	}
	if i >= 0 {
		on = dues[i].ScheduledOn
	} else if n := len(dues); n > 0 && private(dues[n-1]) {
		// The split goes on after it.
		next, ok, err := bills.FirstFrom(ctx, tx, b, s.today(), dues[n-1].ScheduledOn.AddDate(0, 0, 1))
		if err != nil {
			return time.Time{}, nil, nil, err
		}
		if ok {
			on = next
		}
	}
	kept, err := keptDues(ctx, tx, actor, b, sp)
	if err != nil {
		return time.Time{}, nil, nil, err
	}
	if sp != nil {
		if err := s.splits.EndSplit(ctx, tx, actor, b); err != nil {
			return time.Time{}, nil, nil, err
		}
		if b, err = bills.Load(ctx, tx, b.ID); err != nil {
			return time.Time{}, nil, nil, err
		}
	}
	stop := s.today()
	if i >= 0 && dues[i].ScheduledOn.Before(stop) {
		stop = dues[i].ScheduledOn
	}
	from := stop
	for _, d := range dues {
		if waits(d) && d.On.Before(from) {
			from = d.On
		}
	}
	for _, d := range dues {
		if !waits(d) && d.On.Before(stop) {
			kept = append(kept, d.ID)
		}
	}
	if b, err = bills.Stop(ctx, tx, b, stop, from, kept); err != nil {
		return time.Time{}, nil, nil, err
	}
	after, err := s.billState(ctx, tx, b, nil)
	if err != nil {
		return time.Time{}, nil, nil, err
	}
	if err := s.recordBill(ctx, tx, &actor, splits.KindSharedStopped, before, after); err != nil {
		return time.Time{}, nil, nil, err
	}
	return on, moved, others, nil
}
