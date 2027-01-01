package accounts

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
	"github.com/ReignBock/myfi/internal/financeday"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
	"github.com/ReignBock/myfi/internal/splits"
)

// The payments of cards, loans and promotions as bills. An account has such a
// bill for as long as it has details: setting them makes it (followAccount), and
// a change that takes them ends it (endAccountBill). Its name and Paid from are
// the account's, and its due dates are the account's amounts due (due.go).
// Nobody changes the bill itself.
//
// A group can split the bill of a loan or promotion. From then on:
//
//   - The payer's finance days decide the amounts, for everyone.
//   - The due dates the split covers are stored, and have entries through this
//     month. syncSplit keeps them in line with the account until they are paid.
//   - A payment linked to the account names one due date it pays
//     (payment_links.bill_due_id): see givePayments. Money beyond the amount due
//     stays with it and is not shared.
//   - A due date is paid once its payments reach the amount due, or it is marked
//     Paid another way. It then keeps its name, date and amount.
//
// The finance day and the alerts list the due dates of the split in place of the
// amounts due they stand for (Due.shared). bills_account_pay.go says what each
// payment counts for.
//
// Lock order: the groups' rows, the bills' rows, then the accounts' rows in ID
// order. lockAccountBills takes the first two.

const (
	reasonCardSplit    = "A card payment cannot be split. Split the purchase instead."
	reasonNotDollars   = "Only a payment in US dollars can be split."
	reasonPayAccount   = "Link this as a payment to the account instead."
	reasonAccountSplit = "This account's payment is already split. End that split first."
	reasonOwnerSplits  = "Only the owner of the account can split its payment."
	reasonMonthSplit   = "A group already splits a month of this bill with the loan it became."
	loanOnly           = "Choose a loan or promotion with its details filled in."
)

// splitHorizon is how far ahead of today a payment finds its due date.
const splitHorizon = 62

// lockAccountBills locks the bills of the payments of these accounts, after the
// groups that split them. Accounts are locked after it. It is
// splits.ErrSplitChanged when a split began while this waited.
func lockAccountBills(ctx context.Context, tx pgx.Tx, accounts ...int64) error {
	groups, err := collectIDs(ctx, tx, `select id from split_groups where id in (select sp.group_id from bill_splits sp
		join bills b on b.id = sp.bill_id where b.account_id = any($1)) order by id for update`, accounts)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `select 1 from bills where account_id = any($1) order by id for update`, accounts); err != nil {
		return fmt.Errorf("lock the bills of accounts: %w", err)
	}
	now, err := collectIDs(ctx, tx, `select sp.group_id from bill_splits sp join bills b on b.id = sp.bill_id
		where b.account_id = any($1) and sp.ended_on is null`, accounts)
	if err != nil {
		return err
	}
	for g := range now {
		if !groups[g] {
			return splits.ErrSplitChanged
		}
	}
	return nil
}

// accountBill returns the bill of an account's payment and its running split,
// or false when it never had one. It can be stopped.
func accountBill(ctx context.Context, q querier, accountID int64) (bills.Bill, *splits.Split, bool, error) {
	var id int64
	err := q.QueryRow(ctx, `select id from bills where account_id = $1`, accountID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return bills.Bill{}, nil, false, nil
	}
	if err != nil {
		return bills.Bill{}, nil, false, fmt.Errorf("find the bill of account %d: %w", accountID, err)
	}
	b, err := bills.Load(ctx, q, id)
	if err != nil {
		return bills.Bill{}, nil, false, err
	}
	sp, err := splits.SplitOf(ctx, q, id)
	return b, sp, true, err
}

// ensureAccountBill returns the bill of the payment of a locked account with
// details. It makes it, or takes up again one that a split left as a record.
func (s *Service) ensureAccountBill(ctx context.Context, tx pgx.Tx, accountID int64) (bills.Bill, error) {
	b, _, ok, err := accountBill(ctx, tx, accountID)
	if err != nil {
		return bills.Bill{}, err
	}
	if ok {
		if b.Schedule.StoppedOn == nil {
			return b, nil
		}
		b.Schedule.StoppedOn = nil
		return bills.Save(ctx, tx, b)
	}
	a, err := s.readDueAccount(ctx, tx, accountID)
	if err != nil {
		return bills.Bill{}, err
	}
	det, err := readDetails(ctx, tx, accountID)
	if err != nil {
		return bills.Bill{}, err
	}
	if det == nil {
		return bills.Bill{}, fmt.Errorf("account %d has no details", accountID)
	}
	var owner int64
	if err := tx.QueryRow(ctx, `select owner_id from accounts where id = $1`, accountID).Scan(&owner); err != nil {
		return bills.Bill{}, fmt.Errorf("read the owner of account %d: %w", accountID, err)
	}
	return bills.Insert(ctx, tx, bills.Bill{Owner: money.PersonID(owner), AccountID: &accountID, Name: a.name,
		Schedule: bills.Schedule{First: dayInJanuary(a.createdAt.Year(), det.DueDay), Repeat: bills.Monthly}})
}

// dayInJanuary is the date an account's bill keeps its due day in: January has
// every day.
func dayInJanuary(year, day int) time.Time { return financeday.OnDate(day, year, time.January) }

// moveDueDay gives an account's locked bill the due day of the account's details.
func moveDueDay(ctx context.Context, tx pgx.Tx, b bills.Bill, day int) (bills.Bill, error) {
	if day == b.Schedule.DueDay() {
		return b, nil
	}
	b.Schedule.First, b.Schedule.Day = dayInJanuary(b.Schedule.First.Year(), day), day
	if _, err := tx.Exec(ctx, `update bills set first_on = $2, due_day = $3 where id = $1`, b.ID, b.Schedule.First, day); err != nil {
		return b, fmt.Errorf("move the due day of bill %d: %w", b.ID, err)
	}
	return b, nil
}

// followAccount brings the bill of an account's payment in line after the
// account's details, kind or name changed. The caller has locked the bill with
// lockAccountBills and then the account. change is what it does to the amounts a
// group shares, nil for nothing.
func (s *Service) followAccount(ctx context.Context, tx pgx.Tx, actor money.PersonID, accountID int64, change shareChange) error {
	det, err := readDetails(ctx, tx, accountID)
	if err != nil {
		return err
	}
	a, err := s.readDueAccount(ctx, tx, accountID)
	if err != nil {
		return err
	}
	if det == nil || !paymentKind(a.kind) {
		return s.endAccountBill(ctx, tx, actor, accountID)
	}
	b, err := s.ensureAccountBill(ctx, tx, accountID)
	if err != nil {
		return err
	}
	if b, err = moveDueDay(ctx, tx, b, det.DueDay); err != nil {
		return err
	}
	sp, err := splits.SplitOf(ctx, tx, b.ID)
	if err != nil || sp == nil {
		return err
	}
	if a.kind == KindCard {
		return s.finishSplit(ctx, tx, actor, b, sp)
	}
	if change != nil {
		if err := change(ctx, tx, b.ID); err != nil {
			return fmt.Errorf("change the shared amounts of bill %d: %w", b.ID, err)
		}
	}
	return s.syncSplit(ctx, tx, &actor, b, sp)
}

// endAccountBill ends the bill of an account that has no payments any more, and
// its split with it. The bill goes, unless it has stored due dates: these stay
// as a record under the name the bill has now, and the bill is stopped, so
// nobody sees it. The caller has locked the bill.
func (s *Service) endAccountBill(ctx context.Context, tx pgx.Tx, actor money.PersonID, accountID int64) error {
	b, sp, ok, err := accountBill(ctx, tx, accountID)
	if err != nil || !ok || b.Schedule.StoppedOn != nil {
		return err
	}
	if sp != nil {
		if err := s.finishSplit(ctx, tx, actor, b, sp); err != nil {
			return err
		}
	}
	today := s.today()
	b.Schedule.StoppedOn = &today
	if b, err = bills.Save(ctx, tx, b); err != nil {
		return err
	}
	return dropStopped(ctx, tx, b)
}

// dropStopped removes the stopped bill of an account's payment once it has no
// stored due date left to keep a record of.
func dropStopped(ctx context.Context, tx pgx.Tx, b bills.Bill) error {
	var kept bool
	if err := tx.QueryRow(ctx, `select exists (select 1 from bill_dues where bill_id = $1)`, b.ID).Scan(&kept); err != nil {
		return fmt.Errorf("check what bill %d holds: %w", b.ID, err)
	}
	if kept || b.Schedule.StoppedOn == nil {
		return nil
	}
	if err := splits.DropSplits(ctx, tx, b.ID); err != nil {
		return err
	}
	return bills.Delete(ctx, tx, b.ID)
}

// finishSplit ends the running split sp of an account's bill because of a change
// to the account, whoever made it. The rules of splits.EndSplit say which entries
// stay.
func (s *Service) finishSplit(ctx context.Context, tx pgx.Tx, actor money.PersonID, b bills.Bill, sp *splits.Split) error {
	if s.splits == nil {
		return errNoSplits
	}
	before, err := s.billState(ctx, tx, b, sp)
	if err != nil {
		return err
	}
	if err := s.syncSplit(ctx, tx, &actor, b, sp); err != nil {
		return err
	}
	return s.dropSplit(ctx, tx, &actor, b, sp, before)
}

// dropSplit ends the running split sp of an account's bill as it stands, without
// bringing it in line with the account first. before is the bill as it was. actor is nil
// when no person made the change.
func (s *Service) dropSplit(ctx context.Context, tx pgx.Tx, actor *money.PersonID, b bills.Bill, sp *splits.Split, before *billState) error {
	if err := s.splits.FinishSplit(ctx, tx, actor, *sp); err != nil {
		return err
	}
	if err := releaseDues(ctx, tx, b.ID); err != nil {
		return err
	}
	after, err := s.billState(ctx, tx, b, nil)
	if err != nil {
		return err
	}
	return s.recordBill(ctx, tx, actor, splits.KindSharedChanged, before, after)
}

// releaseDues removes the stored due dates of an account's bill that have no
// entry, once no split covers them. Their payments stay linked to the account. The
// ones that stay out of its splits stay for the next.
func releaseDues(ctx context.Context, tx pgx.Tx, billID int64) error {
	const free = `(select d.id from bill_dues d where d.bill_id = $1 and not d.unshared and not exists (select 1 from split_entries e where e.bill_due_id = d.id))`
	for _, sql := range []string{
		`update payment_links set bill_due_id = null where bill_due_id in ` + free,
		`delete from bill_dues where id in ` + free,
		`delete from changed_details where account_id = (select account_id from bills where id = $1)`,
	} {
		if _, err := tx.Exec(ctx, sql, billID); err != nil {
			return fmt.Errorf("remove the due dates of bill %d: %w", billID, err)
		}
	}
	return nil
}

// syncSplit brings the stored due dates of an account's bill and their entries in
// line with the account, for its running split sp, and stores those of this
// month. paid are the due dates that just got a payment, whose account's owner
// becomes their entry's payer. A due date whose month is settled never changes.
// actor is nil when no person made the change.
// The caller has locked the group, the bill and the account.
func (s *Service) syncSplit(ctx context.Context, tx pgx.Tx, actor *money.PersonID, b bills.Bill, sp *splits.Split, paid ...int64) error {
	p, err := s.syncDues(ctx, tx, actor, b, sp)
	if err != nil {
		return err
	}
	for _, d := range p.dues {
		if !d.covered || d.settled || d.gone || d.entry == 0 {
			continue
		}
		var payer *money.PersonID
		if slices.Contains(paid, d.ID) {
			if payer, _, err = splits.LinkedToDue(ctx, tx, sp.GroupID, d.ID); err != nil {
				return err
			}
		}
		if err := s.splits.SyncEntry(ctx, tx, actor, d.ID, payer); err != nil {
			return err
		}
	}
	return nil
}

// syncDues is syncSplit for the due dates alone, and makes the entries they lack. The
// entries that are there follow later, in one change, when a payment is about to be
// given to one of them or was just taken away. It returns the plan it stored.
func (s *Service) syncDues(ctx context.Context, tx pgx.Tx, actor *money.PersonID, b bills.Bill, sp *splits.Split) (accountPlan, error) {
	if s.splits == nil {
		return accountPlan{}, errNoSplits
	}
	days, err := financeDaysOf(ctx, tx, sp.Payer)
	if err != nil {
		return accountPlan{}, err
	}
	// A later due date can be stored too, when it is paid ahead.
	through := lastOfMonth(s.today())
	if err := tx.QueryRow(ctx, `select greatest($2::date, max(scheduled_on)) from bill_dues where bill_id = $1 and deleted_at is null`, b.ID, through).Scan(&through); err != nil {
		return accountPlan{}, fmt.Errorf("read the last due date of bill %d: %w", b.ID, err)
	}
	p, err := s.planAccount(ctx, tx, b, sp, days, through)
	if err != nil {
		return accountPlan{}, err
	}
	if err := s.storePlan(ctx, tx, actor, b, sp, p); err != nil {
		return accountPlan{}, err
	}
	_, err = s.splits.MakeEntries(ctx, tx, b, *sp)
	return p, err
}

// lastOfMonth is the last day of a day's month.
func lastOfMonth(day time.Time) time.Time { return months.Of(day).Next().FirstDay().AddDate(0, 0, -1) }

// storePlan writes a plan's covered due dates through this month, those whose
// payments are about to count, those stored before, and the start of the split. New
// ones get their IDs in p.
func (s *Service) storePlan(ctx context.Context, tx pgx.Tx, actor *money.PersonID, b bills.Bill, sp *splits.Split, p accountPlan) error {
	for _, d := range p.dues {
		if !d.gone || d.settled {
			continue
		}
		if d.entry != 0 {
			if err := s.splits.RemoveEntry(ctx, tx, actor, sp.GroupID, d.entry); err != nil {
				return err
			}
		}
		if d.share.highest != nil && *d.share.highest > 0 {
			if d.ID == 0 {
				if d.On.After(lastOfMonth(s.today())) && d.start.After(s.today().AddDate(0, 0, shareWait)) {
					continue // not stored yet
				}
				if err := tx.QueryRow(ctx, `insert into bill_dues (bill_id, scheduled_on, due_on) values ($1, $2, $2) returning id`, b.ID, d.ScheduledOn).Scan(&d.ID); err != nil {
					return fmt.Errorf("make a due date of bill %d: %w", b.ID, err)
				}
			}
			if d.share.same(d.wasShare) {
				continue
			}
			if err := storeShare(ctx, tx, d.ID, d.share); err != nil {
				return fmt.Errorf("put away due date %d: %w", d.ID, err)
			}
			continue
		}
		if _, err := tx.Exec(ctx, `delete from bill_dues where id = $1`, d.ID); err != nil {
			return fmt.Errorf("remove due date %d: %w", d.ID, err)
		}
	}
	for i := range p.dues {
		d := &p.dues[i]
		if !d.covered || d.settled || d.gone {
			continue
		}
		if d.ID == 0 && d.On.After(lastOfMonth(s.today())) && d.start.After(s.today().AddDate(0, 0, shareWait)) {
			continue // not stored yet
		}
		if d.ID == 0 {
			if err := tx.QueryRow(ctx, `insert into bill_dues (bill_id, scheduled_on, due_on, expected_cents) values ($1, $2, $2, $3) returning id`,
				b.ID, d.ScheduledOn, d.Expected).Scan(&d.ID); err != nil {
				return fmt.Errorf("make a due date of bill %d: %w", b.ID, err)
			}
			d.was = bills.Due{ID: d.ID, BillID: b.ID, ScheduledOn: d.ScheduledOn, On: d.On, Expected: d.Expected}
		}
		if d.share.highest != nil && !d.share.same(d.wasShare) {
			if err := storeShare(ctx, tx, d.ID, d.share); err != nil {
				return fmt.Errorf("store the amount of due date %d: %w", d.ID, err)
			}
		}
		if sameDue(d.was, d.Due) && d.was.ScheduledOn.Equal(d.ScheduledOn) && equalPtr(d.wasName, d.name) {
			continue
		}
		by := b.Owner
		if actor != nil {
			by = *actor
		}
		if _, err := bills.SaveDue(ctx, tx, d.Due, by, s.now()); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `update bill_dues set scheduled_on = $2, name = $3 where id = $1`, d.ID, d.ScheduledOn, d.name); err != nil {
			return fmt.Errorf("move due date %d: %w", d.ID, err)
		}
	}
	if !p.from.Equal(sp.FromOn) {
		now, err := splits.StartOn(ctx, tx, *sp, p.from)
		if err != nil {
			return err
		}
		*sp = now
	}
	return nil
}

// afterPaymentUnlink brings the due dates of an account's locked bill in line after the
// payment p was unlinked. The entry of a split that has ended goes when it is no longer
// paid, and the running split shares the due date then. actor is nil when no person made
// the change.
func (s *Service) afterPaymentUnlink(ctx context.Context, tx pgx.Tx, actor *money.PersonID, accountID int64, p takenOff) error {
	b, sp, ok, err := accountBill(ctx, tx, accountID)
	if err != nil || !ok {
		return err
	}
	if p.due == 0 {
		if sp == nil {
			return nil
		}
		return s.giveWithout(ctx, tx, actor, b, sp, p)
	}
	dues, err := readSplitDues(ctx, tx, b.ID)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(dues, func(d splitDue) bool { return d.ID == p.due && !d.gone })
	if i < 0 {
		return nil
	}
	d := dues[i]
	if sp != nil && d.of(sp.GroupID, sp.FromOn) {
		return s.giveWithout(ctx, tx, actor, b, sp, p)
	}
	if d.settle(b.Name); d.Actual != nil || d.entry == 0 {
		return nil
	}
	return s.dropKept(ctx, tx, actor, b, sp, d)
}

// reopenDue brings the due dates of an account's locked bill in line after the one of
// the day on is no longer Paid another way. See afterPaymentUnlink.
func (s *Service) reopenDue(ctx context.Context, tx pgx.Tx, actor money.PersonID, b bills.Bill, sp *splits.Split, on time.Time) error {
	dues, err := readSplitDues(ctx, tx, b.ID)
	if err != nil {
		return err
	}
	if i := slices.IndexFunc(dues, func(d splitDue) bool { return d.Closed && d.On.Equal(on) }); i >= 0 {
		d := dues[i]
		if err := splits.CheckOpen(ctx, tx, d.ID); err != nil {
			return err
		}
		d.Closed = false
		d.settle(b.Name) // its payments can cover it
		if _, err := tx.Exec(ctx, `update bill_dues set closed_at = null, actual_cents = $2, name = $3 where id = $1`, d.ID, d.Actual, d.name); err != nil {
			return fmt.Errorf("open due date %d again: %w", d.ID, err)
		}
		if d.Actual == nil && d.entry != 0 && (sp == nil || !d.of(sp.GroupID, sp.FromOn)) {
			return s.dropKept(ctx, tx, &actor, b, sp, d)
		}
	}
	if sp == nil {
		return nil
	}
	return s.givePayments(ctx, tx, &actor, b, sp, change{})
}

// dropKept removes the due date d of an account's locked bill, whose entry a split that
// ended has kept, once it is no longer paid. The running split sp shares it then.
func (s *Service) dropKept(ctx context.Context, tx pgx.Tx, actor *money.PersonID, b bills.Bill, sp *splits.Split, d splitDue) error {
	if err := s.splits.RemoveEntry(ctx, tx, actor, d.group, d.entry); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update payment_links set bill_due_id = null where bill_due_id = $1`, d.ID); err != nil {
		return fmt.Errorf("release the payments of due date %d: %w", d.ID, err)
	}
	if _, err := tx.Exec(ctx, `delete from bill_dues where id = $1`, d.ID); err != nil {
		return fmt.Errorf("remove due date %d: %w", d.ID, err)
	}
	if sp != nil {
		return s.givePayments(ctx, tx, actor, b, sp, change{})
	}
	return dropStopped(ctx, tx, b)
}

// splitAccount is SplitBill for the bill b of an account's payment, whose running
// split is sp. A split that starts takes the payments already linked to the
// account for the due dates it covers. Groups count US dollars, so the payment of
// an account in another currency cannot be split.
func (s *Service) splitAccount(ctx context.Context, tx pgx.Tx, actor money.PersonID, b bills.Bill, sp *splits.Split, in splits.SplitInput) error {
	if err := checkSplittable(ctx, tx, b, sp, in.GroupID); err != nil {
		return err
	}
	if err := lockWithPaying(ctx, tx, b); err != nil {
		return err
	}
	switch {
	case !in.FromOn.IsZero():
		in.FromOn = months.DateOf(in.FromOn)
	case sp == nil:
		return &ValidationError{Field: "fromOn", Message: needSplitStart}
	default:
		in.FromOn = sp.FromOn
	}
	if sp != nil && in.FromOn.Before(sp.FromOn) {
		return &ValidationError{Field: "fromOn", Message: fmt.Sprintf("The date must be %s or later.", sp.FromOn.Format(time.DateOnly))}
	}
	if member, err := inGroup(ctx, tx, actor, in.GroupID); err != nil {
		return err
	} else if !member {
		return ErrNotFound
	}
	before, err := s.billState(ctx, tx, b, sp)
	if err != nil {
		return err
	}
	starts := sp == nil || sp.GroupID != in.GroupID
	newPayer := starts || sp.Payer != in.Payer
	var shared []int64
	if sp != nil && !starts {
		if shared, err = splits.SharedDues(ctx, tx, *sp); err != nil {
			return err
		}
	} else if sp != nil {
		if b, err = s.endSplit(ctx, tx, actor, b, sp); err != nil {
			return err
		}
	}
	if starts {
		apart, err := sharedOnMoved(ctx, tx, *b.AccountID)
		if err != nil {
			return err
		}
		if err := leaveOut(ctx, tx, b, nil, apart); err != nil {
			return err
		}
	}
	on, ok, err := s.firstToSplit(ctx, tx, b, in)
	if err != nil {
		return err
	}
	if !ok {
		return &ValidationError{Field: "fromOn", Message: splits.MessageNoDueDate}
	}
	in.FromOn = on
	now, err := s.splits.SplitAccountBill(ctx, tx, actor, b, in)
	if err != nil {
		return err
	}
	if !starts {
		if err := splits.CheckShared(ctx, tx, now, shared); errors.Is(err, splits.ErrLeavesSplit) {
			return &ValidationError{Field: "fromOn", Message: splitsEntry}
		} else if err != nil {
			return err
		}
	}
	if newPayer && now.Payer == b.Owner && b.PaidFrom != nil {
		if err := keepPaying(ctx, tx, &now, *b.PaidFrom); err != nil {
			return err
		}
	}
	if b, err = bills.Save(ctx, tx, b); err != nil {
		return err
	}
	after, err := s.billState(ctx, tx, b, &now)
	if err != nil {
		return err
	}
	if err := s.recordBill(ctx, tx, &actor, splits.KindSharedChanged, before, after); err != nil {
		return err
	}
	if !starts {
		return s.syncSplit(ctx, tx, &actor, b, &now)
	}
	return s.startPayments(ctx, tx, actor, b, &now)
}

// checkSplitAccount checks that a group can split the payment of an account.
func checkSplitAccount(ctx context.Context, q querier, accountID int64) error {
	a, err := readLinkAccount(ctx, q, accountID)
	switch {
	case err != nil:
		return err
	case a.kind == KindCard:
		return &ConflictError{Reason: reasonCardSplit}
	case a.currency != usd:
		return &ConflictError{Reason: reasonNotDollars}
	}
	return nil
}

// lockWithPaying locks the account a bill is the payment of, and the one it is
// paid from.
func lockWithPaying(ctx context.Context, tx pgx.Tx, b bills.Bill) error {
	if _, err := tx.Exec(ctx, `select 1 from accounts where id = $1 or id = $2 order by id for update`, b.AccountID, b.PaidFrom); err != nil {
		return fmt.Errorf("lock the accounts of bill %d: %w", b.ID, err)
	}
	return nil
}

// firstToSplit returns the first due date of an account's bill from in.FromOn on
// that a split can cover: one with no entry of another group.
func (s *Service) firstToSplit(ctx context.Context, q querier, b bills.Bill, in splits.SplitInput) (time.Time, bool, error) {
	days, err := financeDaysOf(ctx, q, in.Payer)
	if err != nil {
		return time.Time{}, false, err
	}
	through := s.today()
	if in.FromOn.After(through) {
		through = in.FromOn
	}
	p, err := s.planAccount(ctx, q, b, &splits.Split{GroupID: in.GroupID, Payer: in.Payer, FromOn: in.FromOn}, days, through.AddDate(0, 0, splitHorizon))
	if err != nil {
		return time.Time{}, false, err
	}
	for _, d := range p.dues {
		if d.gone || d.ScheduledOn.Before(in.FromOn) {
			continue
		}
		group, _, err := splits.EntryOfDue(ctx, q, d.ID)
		if err != nil {
			return time.Time{}, false, err
		}
		if group == 0 || group == in.GroupID {
			return d.ScheduledOn, true, nil
		}
	}
	return time.Time{}, false, nil
}

// SplitDues returns the due dates that the running split sp of an account's bill
// covers, through a day, for splits.AccountBills.
func (s *Service) SplitDues(ctx context.Context, tx pgx.Tx, b bills.Bill, sp splits.Split, through time.Time) ([]bills.Due, error) {
	days, err := financeDaysOf(ctx, tx, sp.Payer)
	if err != nil {
		return nil, err
	}
	p, err := s.planAccount(ctx, tx, b, &sp, days, through)
	if err != nil {
		return nil, err
	}
	out := []bills.Due{}
	for _, d := range p.dues {
		if d.covered && !d.gone {
			out = append(out, d.Due)
		}
	}
	return out, nil
}

// MakeSplitDues brings the due dates and entries of every split account bill in
// line with its account, for splits.AccountBills. It gives the payments out again too: a due
// date that leaves the list can free some.
func (s *Service) MakeSplitDues(ctx context.Context) (int, error) {
	made, errs := s.followSplits(ctx, `b.id > $1`, 0, true)
	if err := s.forgetChanges(ctx); err != nil {
		errs = append(errs, err)
	}
	return made, errors.Join(errs...)
}

// followSplit brings the running split of an account's payment, if it has one, in
// line with the account, in its own transaction. Groups count US dollars, so the split
// ends when the account is in another currency by now. give gives its payments out again.
// It returns how many entries it made.
func (s *Service) followSplit(ctx context.Context, accountID int64, give bool) (int, error) {
	made := 0
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		made = 0
		if err := lockAccountBills(ctx, tx, accountID); err != nil {
			return err
		}
		if err := lockAccount(ctx, tx, accountID); err != nil {
			return err
		}
		b, sp, ok, err := accountBill(ctx, tx, accountID)
		if err != nil || !ok || sp == nil {
			return err
		}
		if ok, err := inDollars(ctx, tx, accountID); err != nil {
			return err
		} else if !ok {
			before, err := s.billState(ctx, tx, b, sp)
			if err != nil {
				return err
			}
			return s.dropSplit(ctx, tx, nil, b, sp, before)
		}
		count := func(n *int) error {
			if err := tx.QueryRow(ctx, `select count(*) from split_entries e join bill_dues d on d.id = e.bill_due_id where d.bill_id = $1`, b.ID).Scan(n); err != nil {
				return fmt.Errorf("count the entries of bill %d: %w", b.ID, err)
			}
			return nil
		}
		var was, is int
		if err := count(&was); err != nil {
			return err
		}
		if err := s.syncSplit(ctx, tx, nil, b, sp); err != nil {
			return err
		}
		if give {
			if err := s.givePayments(ctx, tx, nil, b, sp, change{}); err != nil {
				return err
			}
		}
		if err := count(&is); err != nil {
			return err
		}
		made = max(0, is-was)
		return nil
	})
	// A split or account that changed just now is done by that change.
	if errors.Is(err, ErrNotFound) || errors.Is(err, splits.ErrSplitChanged) {
		s.log.LogAttrs(ctx, slog.LevelInfo, "split account skipped", slog.Int64("account_id", accountID), slog.Any("error", err))
		return 0, nil
	}
	return made, err
}

// accountDues returns the due dates of the bill b of an account's payment, oldest
// first: every one so far, and the next. A private bill has them by the viewer's
// finance days, and one with the running split sp by its payer's. A card's bill also has
// the payments that count toward no due date: see aloneOnCard. It checks no
// rights: the caller leaves out what the viewer may not see, and fills in entries
// and the linked payments of the stored ones. These have only those on their way.
func (s *Service) accountDues(ctx context.Context, q querier, viewer money.PersonID, b bills.Bill, sp *splits.Split) ([]BillDue, error) {
	if sp != nil {
		viewer = sp.Payer
	}
	days, err := financeDaysOf(ctx, q, viewer)
	if err != nil {
		return nil, err
	}
	today := s.today()
	p, err := s.planAccount(ctx, q, b, sp, days, today.AddDate(0, 0, splitHorizon))
	if err != nil {
		return nil, err
	}
	items := slices.Clone(p.private)
	for _, d := range p.dues {
		items = append(items, Due{counted: d.onWay})
	}
	alone, err := s.aloneOnCard(ctx, q, *b.AccountID, p.private)
	if err != nil {
		return nil, err
	}
	for _, c := range alone {
		items = append(items, Due{counted: []countedPayment{c}})
	}
	paid, err := countedLinks(ctx, q, *b.AccountID, items)
	if err != nil {
		return nil, err
	}
	pays, err := accountPayments(ctx, q, *b.AccountID, groupOf(sp))
	if err != nil {
		return nil, err
	}
	links := make([]paymentLink, len(pays))
	for i, l := range pays {
		links[i] = l.paymentLink
	}
	undone, err := undoneNow(ctx, q, b)
	if err != nil {
		return nil, err
	}
	movable(p.private, p.privateWindows, links, undone, today)
	can := p.movableDues(pays, undone, today)
	out := []BillDue{}
	for i, d := range p.private {
		if d.OnFinanceDay && d.Covered || d.older {
			continue // among alone, or not listed
		}
		x := BillDue{Links: paid[i], Payoff: d.Payoff, Due: bills.Due{BillID: b.ID, ScheduledOn: d.DueOn, On: d.DueOn, Expected: &d.Amount, Closed: d.Handled,
			Unshared: sp != nil && !d.DueOn.Before(p.from)}, Status: BillNotPaid, AmountDue: &d, moved: d.Moved, movable: d.Movable}
		switch {
		case d.Handled:
			x.Status = BillClosed
		case d.Covered:
			x.Status, x.Actual = BillPaid, &d.Amount
		case d.Overdue:
			x.Status = BillOverdue
		}
		out = append(out, x)
	}
	for i, d := range p.dues {
		if d.gone {
			continue
		}
		if d.paying && d.Actual == nil {
			// Paid for the person, as DueFor has it. The entry waits for the bank.
			d.Actual = d.Expected
		}
		out = append(out, BillDue{Due: d.Due, Status: statusOf(d.Due, false, today), Links: paid[len(p.private)+i], Payoff: d.payoff, listed: d.listed, moved: d.moved, movable: slices.Contains(can, d.ID)})
	}
	number := 0
	for i, c := range alone {
		if number++; i > 0 && !c.on.Equal(alone[i-1].on) {
			number = 1
		}
		out = append(out, BillDue{Due: bills.Due{BillID: b.ID, ScheduledOn: c.on, On: c.on, Actual: &c.amount}, Status: BillPaid,
			Links: paid[len(p.private)+len(p.dues)+i], PaymentNumber: number})
	}
	slices.SortStableFunc(out, func(a, b BillDue) int { return cmp.Or(a.On.Compare(b.On), a.ScheduledOn.Compare(b.ScheduledOn)) })
	if sp == nil {
		return out, nil
	}
	// Of what has no entry yet only the next one is listed.
	next := false
	return slices.DeleteFunc(out, func(d BillDue) bool {
		if d.On.Before(today) || d.Status != BillNotPaid {
			return false
		}
		later := next && (d.ID == 0 || d.On.After(lastOfMonth(today)))
		next = true
		return later
	}), nil
}

// aloneOnCard returns the payments of a card, or the parts of them, that count toward none
// of its due dates, oldest first, as far back as these go: extra payments, and what is paid
// on top of an amount due. items are its amounts due. The payment of a finance day is among
// them once it is made, since that day is no due date and leaves the list when it is past.
// Any other account has none: what is paid on top of a loan's payment is no bill.
func (s *Service) aloneOnCard(ctx context.Context, q querier, accountID int64, items []Due) ([]countedPayment, error) {
	a, err := s.readDueAccount(ctx, q, accountID)
	if err != nil || a.kind != KindCard {
		return nil, err
	}
	links, err := countingPayments(ctx, q, accountID)
	if err != nil {
		return nil, err
	}
	var out []countedPayment
	for _, l := range links {
		left := l.amount
		for _, d := range items {
			if d.OnFinanceDay && d.Covered {
				continue
			}
			for _, c := range d.counted {
				if c.id == l.id && c.onWay == l.onWay {
					left -= c.amount
				}
			}
		}
		if left > 0 && !l.on.Before(dueFloor(s.today())) {
			out = append(out, countedPayment{l, left})
		}
	}
	return out, nil
}

// groupOf returns the group of a split, 0 for none.
func groupOf(sp *splits.Split) int64 {
	if sp == nil {
		return 0
	}
	return sp.GroupID
}

// countedLinks returns the payments that count toward each of the amounts due of an
// account, oldest first, each with the part that counts there.
func countedLinks(ctx context.Context, q querier, accountID int64, items []Due) ([][]splits.BillLink, error) {
	type source struct {
		id    int64
		onWay bool
	}
	out := make([][]splits.BillLink, len(items))
	if !slices.ContainsFunc(items, func(d Due) bool { return len(d.counted) > 0 }) {
		return out, nil
	}
	of := map[source]splits.BillLink{}
	if err := collect(ctx, q, `select l.id, false, l.snap_posted_on, l.snap_description, coalesce(a.display_name, a.name, l.snap_account_name),
			l.automatic, l.transaction_id, l.owner_sees
		from payment_links l left join transactions t on t.id = l.transaction_id left join accounts a on a.id = t.account_id
		where l.target_account_id = $1
		union all
		select h.id, true, h.posted_on, h.description, coalesce(a.display_name, a.name), false, h.id, false
		from transactions h join accounts a on a.id = h.account_id
		where h.account_id = $1 and exists (select 1 from transactions e where e.other_side_id = h.id)`, accountID, func(r pgx.Rows) error {
		var k source
		var l splits.BillLink
		err := r.Scan(&k.id, &k.onWay, &l.PostedOn, &l.Description, &l.AccountName, &l.Automatic, &l.TransactionID, &l.OwnerSees)
		of[k] = l
		return err
	}); err != nil {
		return nil, fmt.Errorf("list the payments of account %d: %w", accountID, err)
	}
	for i, d := range items {
		for _, c := range d.counted {
			l := of[source{c.id, c.onWay}]
			l.Amount = -c.amount
			out[i] = append(out[i], l)
		}
	}
	return out, nil
}

// withFirst returns the bill of an account's payment with the first due date
// since the account was added as its first.
func (s *Service) withFirst(ctx context.Context, q querier, b bills.Bill) (bills.Bill, error) {
	a, err := s.readDueAccount(ctx, q, *b.AccountID)
	if err != nil {
		return b, err
	}
	det, err := readDetails(ctx, q, *b.AccountID)
	if err != nil || det == nil {
		return b, err
	}
	created := months.DateOf(a.createdAt)
	for m := months.Of(created); ; m = m.Next() {
		if on, ok := det.dates().on(m); ok && !on.Before(created) {
			b.Schedule.First = on
			return b, nil
		}
	}
}
