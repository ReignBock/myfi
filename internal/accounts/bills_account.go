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
//     (payment_links.bill_due_id): the oldest one the split covers that is not
//     paid in full. Money beyond the amount due stays with it and is not shared.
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

// followAccount brings the bill of an account's payment in line after the
// account's details, kind or name changed. The caller has locked the bill with
// lockAccountBills and then the account.
func (s *Service) followAccount(ctx context.Context, tx pgx.Tx, actor money.PersonID, accountID int64) error {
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
	sp, err := splits.SplitOf(ctx, tx, b.ID)
	if err != nil || sp == nil {
		return err
	}
	if a.kind == KindCard {
		return s.finishSplit(ctx, tx, actor, b, sp)
	}
	return s.syncSplit(ctx, tx, &actor, b, sp)
}

// endAccountBill ends the bill of an account that has no payments any more, and
// its split with it. The bill goes, unless it has shared due dates: these stay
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
// shared due date left to keep a record of.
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
// entry, once no split covers them. Their payments stay linked to the account.
func releaseDues(ctx context.Context, tx pgx.Tx, billID int64) error {
	const free = `(select d.id from bill_dues d where d.bill_id = $1 and not exists (select 1 from split_entries e where e.bill_due_id = d.id))`
	for _, sql := range []string{
		`update payment_links set bill_due_id = null where bill_due_id in ` + free,
		`delete from bill_dues where id in ` + free,
	} {
		if _, err := tx.Exec(ctx, sql, billID); err != nil {
			return fmt.Errorf("remove the due dates of bill %d: %w", billID, err)
		}
	}
	return nil
}

// splitDue is a due date of an account's bill that a split covers or has an
// entry for, as it should be now. A stored one keeps in was what the database
// has.
type splitDue struct {
	bills.Due
	name    *string // its own, once it is paid
	was     bills.Due
	wasName *string
	covered bool        // by the running split
	paid    money.Cents // the total of its payments
	links   int
	entry   int64
	settled bool
	start   time.Time // payments count from this day on
	gone    bool
	// held is the synced balance that sets its amount, nil for none, and wasHeld
	// the stored one.
	held, wasHeld *heldBalance
}

// paidUp reports whether the due date is Paid another way, or its payments reach
// its amount. It then keeps its date and amount.
func (d splitDue) paidUp() bool {
	return d.Closed || d.links > 0 && d.Expected != nil && d.paid >= *d.Expected
}

// open reports whether the due date still waits for money.
func (d splitDue) open() bool { return !d.gone && !d.settled && d.Actual == nil && !d.Closed }

// kept reports whether a stored due date keeps its date: it has a payment, or
// was paid or closed.
func (d splitDue) kept() bool { return d.settled || d.links > 0 || d.was.Actual != nil || d.was.Closed }

// accountPlan is what the bill of an account's payment is due: private are the
// amounts due nobody shares, dues the rest. privateStarts are the days whose
// payments count toward private from then on. from is the start of the
// split, which moves with the due day.
type accountPlan struct {
	private       []Due
	privateStarts []time.Time
	dues          []splitDue
	from          time.Time
	det           *Details
}

// planAccount works out the due dates of an account's bill through a day, with
// the finance days days. With no split all but the kept entries are private, as
// DueFor has them. It changes nothing.
//
// Each amount due stands for one stored due date: see sharedDues.pair. One paid in
// full keeps its date and amount. Any other has the account's amount as it is now,
// and moves to the account's date while it has no payment, or goes when the
// account no longer has it. The split's start moves with the due day, but never
// past a due date it covers. waiting are payments about to be given to a due date.
func (s *Service) planAccount(ctx context.Context, q querier, b bills.Bill, sp *splits.Split, days financeday.Days, through time.Time, waiting ...int64) (accountPlan, error) {
	var p accountPlan
	stored, err := readSplitDues(ctx, q, b.ID)
	if err != nil {
		return p, err
	}
	if p.det, err = readDetails(ctx, q, *b.AccountID); err != nil {
		return p, err
	}
	today := s.today()
	shared := sharedDues{rows: stored, waiting: waiting}
	if sp != nil {
		p.from = sp.FromOn
		old := b.Schedule.First.Day()
		if m := months.Of(p.from); p.det != nil && p.det.DueDay != old && p.from.Equal(months.DueDate(m, old)) {
			p.from = months.DueDate(m, p.det.DueDay)
		}
		for i := range stored {
			stored[i].covered = !stored[i].was.ScheduledOn.Before(sp.FromOn)
			if stored[i].covered && stored[i].kept() && stored[i].was.ScheduledOn.Before(p.from) {
				p.from = stored[i].was.ScheduledOn
			}
		}
		shared.from = &p.from
	}
	var items []Due
	if p.det != nil {
		a, err := s.readDueAccount(ctx, q, *b.AccountID)
		if err != nil {
			return p, err
		}
		if items, err = s.paymentsThrough(ctx, q, b.Owner, a, p.det, days, shared, through); err != nil {
			return p, err
		}
	}

	on := make([]time.Time, len(items))
	for i, it := range items {
		on[i] = it.DueOn
	}
	pair := shared.pair(on)
	of := map[int]Due{}
	for i, k := range pair {
		if k >= 0 {
			of[k] = items[i]
		}
	}
	window := today.AddDate(0, -11, 0) // older amounts due are not listed
	for k := range stored {
		d := &stored[k]
		if !d.covered {
			continue
		}
		it, has := of[k]
		if has {
			d.held = it.held // also of a paid one: it can lose its payment
		}
		if d.settled {
			continue
		}
		if !has && !d.kept() && p.det != nil && !d.was.ScheduledOn.Before(window) && !d.was.ScheduledOn.After(through) {
			d.gone = true
			continue
		}
		if has && it.later && d.links > 0 && it.now < *d.Expected {
			has = false // its payments are in the balance this amount comes from
		}
		if has && !d.paidUp() {
			if d.links == 0 {
				d.ScheduledOn, d.On = it.DueOn, it.DueOn
			}
			d.Expected, d.Closed = &it.now, it.Handled
		}
		d.settle(b.Name)
		if d.ScheduledOn.Before(p.from) {
			p.from = d.ScheduledOn
		}
	}
	for i, it := range items {
		if pair[i] >= 0 {
			continue
		}
		if sp == nil || it.DueOn.Before(p.from) {
			p.private = append(p.private, it)
			p.privateStarts = append(p.privateStarts, startOf(it.DueOn, days, p.det))
			continue
		}
		d := splitDue{Due: bills.Due{BillID: b.ID, ScheduledOn: it.DueOn, On: it.DueOn, Expected: &it.now, Closed: it.Handled}, covered: true, held: it.held}
		d.settle(b.Name)
		stored = append(stored, d)
	}
	for i := range stored {
		stored[i].start = startOf(stored[i].On, days, p.det)
	}
	slices.SortFunc(stored, func(a, b splitDue) int { return a.On.Compare(b.On) })
	p.dues = stored
	return p, nil
}

// settle gives the due date its actual amount, the amount due, once it is Paid
// another way or its payments reach that. It then keeps the name it has.
func (d *splitDue) settle(name string) {
	d.Actual = nil
	if d.paidUp() {
		d.Actual = d.Expected
		if d.name == nil {
			d.name = &name
		}
		return
	}
	d.name = nil
}

// startOf is the first day whose payments count toward the amount due on on, as
// dueItemsThrough has it.
func startOf(on time.Time, days financeday.Days, det *Details) time.Time {
	if fd, ok := financeday.For(on, days); ok || det == nil {
		return fd
	}
	return dueDateBefore(det.DueDay, on)
}

// readSplitDues returns the stored due dates of an account's bill, oldest first.
func readSplitDues(ctx context.Context, q querier, billID int64) ([]splitDue, error) {
	rows, err := q.Query(ctx, `select d.id, d.bill_id, d.scheduled_on, d.due_on, d.expected_cents, d.actual_cents, d.comment,
			d.closed_at is not null, d.name, coalesce(e.id, 0),
			exists (select 1 from settled_months m where m.group_id = e.group_id and m.month = e.month),
			(select count(*) from payment_links l where l.bill_due_id = d.id),
			(select coalesce(sum(abs(l.snap_amount_cents)), 0)::bigint from payment_links l where l.bill_due_id = d.id),
			d.owed_on, coalesce(d.owed_cents, 0), coalesce(d.owed_seen_cents, 0)
		from bill_dues d left join split_entries e on e.bill_due_id = d.id and e.deleted_at is null
		where d.bill_id = $1 and d.deleted_at is null order by d.scheduled_on`, billID)
	if err != nil {
		return nil, fmt.Errorf("list the shared due dates of bill %d: %w", billID, err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (splitDue, error) {
		var d splitDue
		var owedOn *time.Time
		var h heldBalance
		err := r.Scan(&d.ID, &d.BillID, &d.ScheduledOn, &d.On, &d.Expected, &d.Actual, &d.Comment, &d.Closed, &d.name, &d.entry,
			&d.settled, &d.links, &d.paid, &owedOn, &h.owed, &h.seen)
		if owedOn != nil {
			h.on = *owedOn
			d.held = &h
		}
		d.was, d.wasName, d.wasHeld = d.Due, d.name, d.held
		return d, err
	})
	if err != nil {
		return nil, fmt.Errorf("list the shared due dates of bill %d: %w", billID, err)
	}
	return out, nil
}

// paymentsThrough returns the amounts due of a loan or promotion account through
// a day, with what is paid of them: those the account lists, and later ones as
// the look-ahead counts them. shared are the due dates a group shares.
func (s *Service) paymentsThrough(ctx context.Context, q querier, owner money.PersonID, a dueAccount, det *Details, days financeday.Days,
	shared sharedDues, through time.Time) ([]Due, error) {
	today := s.today()
	split := shared.from != nil
	last, _ := financeday.Current(today, days)
	if split {
		last = lastOfMonth(today)
	}
	items, links, err := amountsDue(ctx, q, a, days, today, last, shared)
	if err != nil {
		return nil, err
	}
	if split {
		// One of next month counts from its finance day on, when that has come.
		items = slices.DeleteFunc(items, func(d Due) bool { return d.DueOn.After(last) && startOf(d.DueOn, days, det).After(today) })
		if n := len(items); n > 0 && items[n-1].DueOn.After(last) {
			last = items[n-1].DueOn
		}
	}
	countPayments(items, links, shared, days, det, today)
	if !split || !through.After(last) {
		return items, nil
	}
	acct, err := getAccount(ctx, q, owner, a.id, today)
	if err != nil {
		return nil, err
	}
	plans, err := readPlans(ctx, q, a, days, today)
	if err != nil {
		return nil, err
	}
	var escrow []Escrow
	if a.kind == KindLoan {
		if escrow, err = readEscrow(ctx, q, a.id); err != nil {
			return nil, err
		}
	}
	owed := owedOf(acct.Balance)
	left := &owed
	if acct.BalanceOn.IsZero() {
		left = nil
	}
	for _, d := range items {
		if !d.Covered && !d.Handled {
			owed -= toLoan(d.Amount-d.Paid, escrowOn(escrow, d.DueOn))
		}
	}
	for _, l := range laterPayments(det, plans, escrow, left, last, through) {
		items = append(items, Due{AccountID: a.id, AccountName: a.name, Kind: a.kind, DueOn: l.on, Amount: l.amount, now: l.amount, Predicted: l.predicted, Payoff: l.payoff != "", later: true})
	}
	slices.SortStableFunc(items, func(a, b Due) int { return a.DueOn.Compare(b.DueOn) })
	return items, nil
}

// syncSplit brings the stored due dates of an account's bill and their entries in
// line with the account, for its running split sp, and stores those of this
// month. paid are the due dates that just got a payment, whose account's owner
// becomes their entry's payer. A due date whose month is settled never changes.
// actor is nil when no person made the change.
// The caller has locked the group, the bill and the account.
func (s *Service) syncSplit(ctx context.Context, tx pgx.Tx, actor *money.PersonID, b bills.Bill, sp *splits.Split, paid ...int64) error {
	return s.syncSplitFor(ctx, tx, actor, b, sp, nil, paid)
}

// syncSplitFor is syncSplit while the payments waiting are linked to the account
// but not given to a due date yet.
func (s *Service) syncSplitFor(ctx context.Context, tx pgx.Tx, actor *money.PersonID, b bills.Bill, sp *splits.Split, waiting, paid []int64) error {
	if s.splits == nil {
		return errNoSplits
	}
	days, err := financeDaysOf(ctx, tx, sp.Payer)
	if err != nil {
		return err
	}
	// A later due date can be stored too, when it is paid ahead.
	through := lastOfMonth(s.today())
	if err := tx.QueryRow(ctx, `select greatest($2::date, max(scheduled_on)) from bill_dues where bill_id = $1 and deleted_at is null`, b.ID, through).Scan(&through); err != nil {
		return fmt.Errorf("read the last due date of bill %d: %w", b.ID, err)
	}
	p, err := s.planAccount(ctx, tx, b, sp, days, through, waiting...)
	if err != nil {
		return err
	}
	if err := s.storePlan(ctx, tx, actor, b, sp, p); err != nil {
		return err
	}
	if _, err := s.splits.MakeEntries(ctx, tx, b, *sp); err != nil {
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

// lastOfMonth is the last day of a day's month.
func lastOfMonth(day time.Time) time.Time { return months.Of(day).Next().FirstDay().AddDate(0, 0, -1) }

// storePlan writes a plan's covered due dates through this month, those stored
// before, and the start of the split. One of next month is stored from its finance
// day on when it has a balance to hold. New ones get their IDs in p.
func (s *Service) storePlan(ctx context.Context, tx pgx.Tx, actor *money.PersonID, b bills.Bill, sp *splits.Split, p accountPlan) error {
	for _, d := range p.dues {
		if !d.gone {
			continue
		}
		if d.entry != 0 {
			if err := s.splits.RemoveEntry(ctx, tx, actor, sp.GroupID, d.entry); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `delete from bill_dues where id = $1`, d.ID); err != nil {
			return fmt.Errorf("remove due date %d: %w", d.ID, err)
		}
	}
	for i := range p.dues {
		d := &p.dues[i]
		if !d.covered || d.gone {
			continue
		}
		if d.ID != 0 && !d.held.same(d.wasHeld) {
			if err := storeHeld(ctx, tx, d.ID, d.held); err != nil {
				return err
			}
		}
		if d.settled {
			continue
		}
		if d.ID == 0 && d.On.After(lastOfMonth(s.today())) && (d.held == nil || d.held.on.After(s.today())) {
			continue // not stored yet
		}
		if d.ID == 0 {
			if err := tx.QueryRow(ctx, `insert into bill_dues (bill_id, scheduled_on, due_on, expected_cents) values ($1, $2, $2, $3) returning id`,
				b.ID, d.ScheduledOn, d.Expected).Scan(&d.ID); err != nil {
				return fmt.Errorf("make a due date of bill %d: %w", b.ID, err)
			}
			d.was = bills.Due{ID: d.ID, BillID: b.ID, ScheduledOn: d.ScheduledOn, On: d.On, Expected: d.Expected}
			if err := storeHeld(ctx, tx, d.ID, d.held); err != nil {
				return err
			}
		}
		if sameDue(d.was, d.Due) && d.was.ScheduledOn.Equal(d.ScheduledOn) && equalPtr(d.wasName, d.name) {
			continue
		}
		by := b.Owner
		if actor != nil {
			by = *actor
		}
		if err := bills.SaveDue(ctx, tx, d.Due, by, s.now()); err != nil {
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
	if p.det != nil && p.det.DueDay != b.Schedule.First.Day() {
		if _, err := tx.Exec(ctx, `update bills set first_on = $2 where id = $1`, b.ID, dayInJanuary(b.Schedule.First.Year(), p.det.DueDay)); err != nil {
			return fmt.Errorf("move the due day of bill %d: %w", b.ID, err)
		}
	}
	return nil
}

// storeHeld stores the synced balance that sets the amount of a due date.
func storeHeld(ctx context.Context, tx pgx.Tx, dueID int64, h *heldBalance) error {
	var on *time.Time
	var owed, seen *money.Cents
	if h != nil {
		on, owed, seen = &h.on, &h.owed, &h.seen
	}
	if _, err := tx.Exec(ctx, `update bill_dues set owed_on = $2, owed_cents = $3, owed_seen_cents = $4 where id = $1`, dueID, on, owed, seen); err != nil {
		return fmt.Errorf("store the balance of due date %d: %w", dueID, err)
	}
	return nil
}

// afterPaymentUnlink brings the due date dueID, of an account's locked bill, in
// line after it lost a payment. The entry of a split that has ended goes when it
// is no longer paid.
func (s *Service) afterPaymentUnlink(ctx context.Context, tx pgx.Tx, actor money.PersonID, accountID, dueID int64) error {
	b, sp, ok, err := accountBill(ctx, tx, accountID)
	if err != nil || !ok {
		return err
	}
	dues, err := readSplitDues(ctx, tx, b.ID)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(dues, func(d splitDue) bool { return d.ID == dueID })
	if i < 0 {
		return nil
	}
	d := dues[i]
	group, entry, err := splits.EntryOfDue(ctx, tx, dueID)
	if err != nil {
		return err
	}
	if sp != nil && !d.ScheduledOn.Before(sp.FromOn) && (entry == 0 || group == sp.GroupID) {
		return s.syncSplit(ctx, tx, &actor, b, sp)
	}
	if d.settle(b.Name); d.Actual != nil || entry == 0 {
		return nil
	}
	if err := s.splits.RemoveEntry(ctx, tx, &actor, group, entry); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update payment_links set bill_due_id = null where bill_due_id = $1`, dueID); err != nil {
		return fmt.Errorf("release the payments of due date %d: %w", dueID, err)
	}
	if _, err := tx.Exec(ctx, `delete from bill_dues where id = $1`, dueID); err != nil {
		return fmt.Errorf("remove due date %d: %w", dueID, err)
	}
	return dropStopped(ctx, tx, b)
}

// splitAccount is SplitBill for the bill b of an account's payment, whose running
// split is sp. A split that starts takes the payments already linked to the
// account for the due dates it covers. Groups count US dollars, so the payment of
// an account in another currency cannot be split.
func (s *Service) splitAccount(ctx context.Context, tx pgx.Tx, actor money.PersonID, b bills.Bill, sp *splits.Split, in splits.SplitInput) error {
	a, err := s.readDueAccount(ctx, tx, *b.AccountID)
	if err != nil {
		return err
	}
	if a.kind == KindCard {
		return &ConflictError{Reason: reasonCardSplit}
	}
	if acct, err := readLinkAccount(ctx, tx, a.id); err != nil {
		return err
	} else if acct.currency != usd {
		return &ConflictError{Reason: reasonNotDollars}
	}
	if err := lockWithPaying(ctx, tx, b); err != nil {
		return err
	}
	switch {
	case !in.FromOn.IsZero():
		in.FromOn = dateOf(in.FromOn)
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
		if err := s.endSplit(ctx, tx, actor, b, sp); err != nil {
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
	if err := s.recordBill(ctx, tx, actor, splits.KindSharedChanged, before, after); err != nil {
		return err
	}
	if !starts {
		return s.syncSplit(ctx, tx, &actor, b, &now)
	}
	return s.startPayments(ctx, tx, actor, b, &now)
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
func (s *Service) firstToSplit(ctx context.Context, tx pgx.Tx, b bills.Bill, in splits.SplitInput) (time.Time, bool, error) {
	days, err := financeDaysOf(ctx, tx, in.Payer)
	if err != nil {
		return time.Time{}, false, err
	}
	through := s.today()
	if in.FromOn.After(through) {
		through = in.FromOn
	}
	pays, err := freePayments(ctx, tx, *b.AccountID)
	if err != nil {
		return time.Time{}, false, err
	}
	p, err := s.planAccount(ctx, tx, b, &splits.Split{GroupID: in.GroupID, Payer: in.Payer, FromOn: in.FromOn}, days, through.AddDate(0, 0, splitHorizon), idsOf(pays)...)
	if err != nil {
		return time.Time{}, false, err
	}
	for _, d := range p.dues {
		if d.gone || d.ScheduledOn.Before(in.FromOn) {
			continue
		}
		group, _, err := splits.EntryOfDue(ctx, tx, d.ID)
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
// line with its account, for splits.AccountBills.
func (s *Service) MakeSplitDues(ctx context.Context) (int, error) {
	made, errs := s.followSplits(ctx, `b.id > $1`, 0)
	return made, errors.Join(errs...)
}

// followSplit brings the running split of an account's payment, if it has one, in
// line with the account, in its own transaction. It returns how many entries it
// made.
func (s *Service) followSplit(ctx context.Context, accountID int64) (int, error) {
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
// finance days, and one with the running split sp by its payer's. It checks no
// rights: the caller leaves out what the viewer may not see, and fills in links
// and entries.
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
	out := []BillDue{}
	for _, d := range p.private {
		x := BillDue{Due: bills.Due{BillID: b.ID, ScheduledOn: d.DueOn, On: d.DueOn, Expected: &d.Amount, Closed: d.Handled}, Status: BillNotPaid}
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
	for _, d := range p.dues {
		if !d.gone {
			out = append(out, BillDue{Due: d.Due, Status: statusOf(d.Due, false, today)})
		}
	}
	slices.SortStableFunc(out, func(a, b BillDue) int { return cmp.Or(a.On.Compare(b.On), a.ScheduledOn.Compare(b.ScheduledOn)) })
	if sp == nil {
		return out, nil
	}
	// Of what is not stored yet only the next one is listed.
	next := false
	return slices.DeleteFunc(out, func(d BillDue) bool {
		if d.On.Before(today) || d.Status != BillNotPaid {
			return false
		}
		later := next && d.ID == 0
		next = true
		return later
	}), nil
}

// withFirst returns the bill of an account's payment with the first due date
// since the account was added as its first.
func (s *Service) withFirst(ctx context.Context, q querier, b bills.Bill) (bills.Bill, error) {
	a, err := s.readDueAccount(ctx, q, *b.AccountID)
	if err != nil {
		return b, err
	}
	created, day := dateOf(a.createdAt), b.Schedule.First.Day()
	m := months.Of(created)
	if months.DueDate(m, day).Before(created) {
		m = m.Next()
	}
	b.Schedule.First = months.DueDate(m, day)
	return b, nil
}

// MoveBillToAccount makes a bill a person entered the payment of a loan or
// promotion account: This is a loan payment. The bill's split goes on with the
// account's bill from the month of the first due date after the last paid one, with
// the same group, bill type, payer and percentages. The entered bill stops, and
// its unpaid due dates go. What is paid stays as it is, with its entries and
// transactions. The account's own due dates before the move are Paid another way
// in the months the entered bill was. In a month neither paid, the account's
// stays as it is.
//
// It needs edit rights on both, and membership of the group for a split bill. An
// account that is no loan or promotion with details is a ValidationError on
// accountId, and one whose payment is split already a ConflictError. It returns
// the account's bill.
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
		switch {
		case !r.See:
			return ErrNotFound
		case b.AccountID != nil:
			return &ConflictError{Reason: splits.ReasonAccountBill}
		case !r.Edit || !r.End || sp != nil && !r.EditSplit:
			return ErrForbidden
		case changed != nil:
			return changed
		case b.Schedule.StoppedOn != nil:
			return &ConflictError{Reason: reasonStopped}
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
		a, err := s.readDueAccount(ctx, tx, accountID)
		if err != nil {
			return err
		}
		det, err := readDetails(ctx, tx, accountID)
		if err != nil {
			return err
		}
		if a.kind != KindLoan && a.kind != KindPromotion || det == nil {
			return &ValidationError{Field: "accountId", Message: loanOnly}
		}
		if sp != nil && cur != nil {
			return &ConflictError{Reason: reasonAccountSplit}
		}
		on, unpaid, err := s.stopFromUnpaid(ctx, tx, actor, b, sp)
		if err != nil {
			return err
		}
		if err := s.closePaidMonths(ctx, tx, actor, a, billID, on, unpaid); err != nil {
			return err
		}
		if sp != nil && unpaid {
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

// closePaidMonths marks the due dates of a loan or promotion account Paid another
// way in the months that the bill billID paid or closed, before the month of on.
// With unpaid false there is no such end.
func (s *Service) closePaidMonths(ctx context.Context, tx pgx.Tx, actor money.PersonID, a dueAccount, billID int64, on time.Time, unpaid bool) error {
	paid := map[months.Month]bool{}
	if err := collect(ctx, tx, `select d.due_on from bill_dues d where d.bill_id = $1 and d.deleted_at is null
		and (d.actual_cents is not null or d.closed_at is not null or exists (select 1 from bill_links l where l.bill_due_id = d.id))`, billID, func(r pgx.Rows) error {
		var day time.Time
		err := r.Scan(&day)
		paid[months.Of(day)] = true
		return err
	}); err != nil {
		return fmt.Errorf("read the paid due dates of bill %d: %w", billID, err)
	}
	days, err := financeDaysOf(ctx, tx, actor)
	if err != nil {
		return err
	}
	items, err := dueItems(ctx, tx, a, days, s.today())
	if err != nil {
		return err
	}
	for _, d := range items {
		m := months.Of(d.DueOn)
		if !paid[m] || d.shared || d.Payoff || d.Covered || d.Handled || unpaid && !m.Before(months.Of(on)) {
			continue
		}
		if err := handleDue(ctx, tx, actor, a.id, d.DueOn, DueItem{}); err != nil {
			return err
		}
	}
	return nil
}

// stopFromUnpaid ends the split sp of a locked bill and stops the bill on its
// first due date not paid yet, in the split if it has one, overdue or not. That
// due date and the unpaid ones after it go. It returns the date of the first
// unpaid one after the last paid one, or false when nothing is left to pay.
func (s *Service) stopFromUnpaid(ctx context.Context, tx pgx.Tx, actor money.PersonID, b bills.Bill, sp *splits.Split) (time.Time, bool, error) {
	before, err := s.billState(ctx, tx, b, sp)
	if err != nil {
		return time.Time{}, false, err
	}
	var since time.Time
	if sp != nil {
		since = sp.FromOn
	}
	if err := s.makeDue(ctx, tx, b, sp); err != nil {
		return time.Time{}, false, err
	}
	dues, err := bills.AllDues(ctx, tx, b, s.today(), since, nil)
	if err != nil {
		return time.Time{}, false, err
	}
	linked, err := splits.DueLinks(ctx, tx, b.ID)
	if err != nil {
		return time.Time{}, false, err
	}
	waits := func(d bills.Due) bool { return d.Actual == nil && !d.Closed && len(linked[d.ID]) == 0 }
	i := slices.IndexFunc(dues, waits)
	next := len(dues)
	for next > 0 && waits(dues[next-1]) {
		next--
	}
	if sp != nil {
		if err := s.splits.EndSplit(ctx, tx, actor, b); err != nil {
			return time.Time{}, false, err
		}
	}
	stop := s.today()
	if i >= 0 && dues[i].ScheduledOn.Before(stop) {
		stop = dues[i].ScheduledOn
	}
	if b, err = bills.Stop(ctx, tx, b, stop, stop, nil); err != nil {
		return time.Time{}, false, err
	}
	after, err := s.billState(ctx, tx, b, nil)
	if err != nil {
		return time.Time{}, false, err
	}
	if err := s.recordBill(ctx, tx, actor, splits.KindSharedStopped, before, after); err != nil || next == len(dues) {
		return time.Time{}, false, err
	}
	return dues[next].On, true, nil
}
