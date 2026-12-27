package accounts

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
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
//     (payment_links.bill_due_id): the oldest one not paid in full. Money beyond
//     the amount due stays with it and is not shared.
//   - A due date is paid once its payments reach the amount due, or it is marked
//     Paid another way. It then keeps its name, date and amount.
//
// The account's own rules for what is paid and overdue do not change. The
// finance day and the alerts list the due dates of the split in place of the
// amounts due it covers (splitStarts).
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
	return s.syncSplit(ctx, tx, &actor, b, sp, true)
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
	if err := s.syncSplit(ctx, tx, &actor, b, sp, false); err != nil {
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
}

// open reports whether the due date still waits for money.
func (d splitDue) open() bool { return !d.gone && !d.settled && d.Actual == nil && !d.Closed }

// kept reports whether a stored due date keeps its date: it has a payment, or
// was paid or closed.
func (d splitDue) kept() bool { return d.settled || d.links > 0 || d.was.Actual != nil || d.was.Closed }

// accountPlan is what the bill of an account's payment is due: private are the
// amounts due that no split covers, dues the rest. from is the start of the
// split, which moves with the due day.
type accountPlan struct {
	private []Due
	dues    []splitDue
	from    time.Time
	det     *Details
}

// planAccount works out the due dates of an account's bill through a day, with
// the finance days days. With no split all of them are private, as DueFor has
// them. It changes nothing.
//
// Each amount due from the split's start on stands for one stored due date: the
// one on its date, else one of its month. A due date with a payment keeps its
// date, and the amount it had unless follow says that the account's details
// changed. An unpaid one without a payment moves to the account's date and
// amount, or goes when the account no longer has it.
func (s *Service) planAccount(ctx context.Context, q querier, b bills.Bill, sp *splits.Split, days financeday.Days, through time.Time, follow bool) (accountPlan, error) {
	var p accountPlan
	stored, err := readSplitDues(ctx, q, b.ID)
	if err != nil {
		return p, err
	}
	if p.det, err = readDetails(ctx, q, *b.AccountID); err != nil {
		return p, err
	}
	today := s.today()
	var items []Due
	monthEnd := months.Of(today).Next().FirstDay().AddDate(0, 0, -1)
	if p.det != nil {
		a, err := s.readDueAccount(ctx, q, *b.AccountID)
		if err != nil {
			return p, err
		}
		if sp == nil {
			items, err = dueItems(ctx, q, a, days, today)
		} else {
			items, err = s.paymentsThrough(ctx, q, b.Owner, a, p.det, days, monthEnd, through)
		}
		if err != nil {
			return p, err
		}
	}
	if sp != nil {
		p.from = sp.FromOn
		old := b.Schedule.First.Day()
		if m := months.Of(p.from); p.det != nil && p.det.DueDay != old && p.from.Equal(months.DueDate(m, old)) {
			p.from = months.DueDate(m, p.det.DueDay)
		}
		for i := range stored {
			stored[i].covered = !stored[i].was.ScheduledOn.Before(sp.FromOn)
		}
	}

	// Pair each amount due with a stored due date.
	pair := make([]int, len(items))
	taken := make([]bool, len(stored))
	for i := range pair {
		pair[i] = -1
	}
	match := func(fits func(Due, splitDue) bool) {
		for i, it := range items {
			for k, d := range stored {
				if pair[i] < 0 && !taken[k] && fits(it, d) {
					pair[i], taken[k] = k, true
				}
			}
		}
	}
	match(func(it Due, d splitDue) bool { return it.DueOn.Equal(d.was.ScheduledOn) })
	match(func(it Due, d splitDue) bool { return months.Of(it.DueOn) == months.Of(d.was.ScheduledOn) })

	of := map[int]Due{}
	for i, k := range pair {
		if k >= 0 {
			of[k] = items[i]
		}
	}
	window := today.AddDate(0, -11, 0) // older amounts due are not listed
	for k := range stored {
		d := &stored[k]
		if !d.covered || d.settled {
			continue
		}
		it, has := of[k]
		if !has && !d.kept() && p.det != nil && !d.was.ScheduledOn.Before(window) && !d.was.ScheduledOn.After(through) {
			d.gone = true
			continue
		}
		if paidUp := d.Closed || d.links > 0 && d.Expected != nil && d.paid >= *d.Expected; !paidUp && has {
			if d.links == 0 {
				d.ScheduledOn, d.On = it.DueOn, it.DueOn
			}
			if d.links == 0 || follow {
				d.Expected = &it.Amount
			}
			d.Closed = it.Handled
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
			continue
		}
		d := splitDue{Due: bills.Due{BillID: b.ID, ScheduledOn: it.DueOn, On: it.DueOn, Expected: &it.Amount, Closed: it.Handled}, covered: true}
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
	if d.Closed || d.links > 0 && d.Expected != nil && d.paid >= *d.Expected {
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
			(select coalesce(sum(abs(l.snap_amount_cents)), 0)::bigint from payment_links l where l.bill_due_id = d.id)
		from bill_dues d left join split_entries e on e.bill_due_id = d.id and e.deleted_at is null
		where d.bill_id = $1 and d.deleted_at is null order by d.scheduled_on`, billID)
	if err != nil {
		return nil, fmt.Errorf("list the shared due dates of bill %d: %w", billID, err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (splitDue, error) {
		var d splitDue
		err := r.Scan(&d.ID, &d.BillID, &d.ScheduledOn, &d.On, &d.Expected, &d.Actual, &d.Comment, &d.Closed, &d.name, &d.entry,
			&d.settled, &d.links, &d.paid)
		d.was, d.wasName = d.Due, d.name
		return d, err
	})
	if err != nil {
		return nil, fmt.Errorf("list the shared due dates of bill %d: %w", billID, err)
	}
	return out, nil
}

// paymentsThrough returns the amounts due of a loan or promotion account through
// a day: those through monthEnd, and later ones as the look-ahead counts them.
func (s *Service) paymentsThrough(ctx context.Context, q querier, owner money.PersonID, a dueAccount, det *Details, days financeday.Days,
	monthEnd, through time.Time) ([]Due, error) {
	today := s.today()
	items, err := dueItemsThrough(ctx, q, a, days, today, monthEnd)
	if err != nil {
		return nil, err
	}
	items = slices.DeleteFunc(items, func(d Due) bool { return d.DueOn.After(monthEnd) })
	if !through.After(monthEnd) {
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
	for _, l := range laterPayments(det, plans, escrow, left, monthEnd, through) {
		items = append(items, Due{AccountID: a.id, AccountName: a.name, Kind: a.kind, DueOn: l.on, Amount: l.amount, Predicted: l.predicted, Payoff: l.payoff != ""})
	}
	slices.SortStableFunc(items, func(a, b Due) int { return a.DueOn.Compare(b.DueOn) })
	return items, nil
}

// syncSplit brings the stored due dates of an account's bill and their entries in
// line with the account, for its running split sp, and stores those of this
// month. follow is as in planAccount. paid are the due dates that just got a payment,
// whose account's owner becomes their entry's payer. A due date whose month is
// settled never changes. actor is nil when no person made the change.
// The caller has locked the group, the bill and the account.
func (s *Service) syncSplit(ctx context.Context, tx pgx.Tx, actor *money.PersonID, b bills.Bill, sp *splits.Split, follow bool, paid ...int64) error {
	if s.splits == nil {
		return errNoSplits
	}
	days, err := financeDaysOf(ctx, tx, sp.Payer)
	if err != nil {
		return err
	}
	monthEnd := months.Of(s.today()).Next().FirstDay().AddDate(0, 0, -1)
	p, err := s.planAccount(ctx, tx, b, sp, days, monthEnd, follow)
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

// storePlan writes a plan's covered due dates, and the start of the split. New
// ones get their IDs in p.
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
		if !d.covered || d.settled || d.gone {
			continue
		}
		if d.ID == 0 {
			if err := tx.QueryRow(ctx, `insert into bill_dues (bill_id, scheduled_on, due_on, expected_cents) values ($1, $2, $2, $3) returning id`,
				b.ID, d.ScheduledOn, d.Expected).Scan(&d.ID); err != nil {
				return fmt.Errorf("make a due date of bill %d: %w", b.ID, err)
			}
			d.was = bills.Due{ID: d.ID, BillID: b.ID, ScheduledOn: d.ScheduledOn, On: d.On, Expected: d.Expected}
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

// freePayment is a payment of an account that pays no shared due date.
type freePayment struct {
	id int64
	paymentLink
}

// freePayments returns the payments of an account that pay no shared due date,
// oldest first, but the one with the ID except.
func freePayments(ctx context.Context, q querier, accountID, except int64) ([]freePayment, error) {
	rows, err := q.Query(ctx, `select l.id, l.snap_posted_on, abs(l.snap_amount_cents) from payment_links l
		left join transactions t on t.id = l.transaction_id
		where l.target_account_id = $1 and l.bill_due_id is null and l.id <> $2 and (t.id is null or t.source <> 'expected')
		order by l.snap_posted_on, l.id`, accountID, except)
	if err != nil {
		return nil, fmt.Errorf("list the payments of account %d: %w", accountID, err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (freePayment, error) {
		var f freePayment
		err := r.Scan(&f.id, &f.on, &f.amount)
		return f, err
	})
	if err != nil {
		return nil, fmt.Errorf("list the payments of account %d: %w", accountID, err)
	}
	return out, nil
}

// payPlacer places payments on the due dates of an account's bill. left is what each
// private amount due still needs, in the order of the plan.
type payPlacer struct {
	plan accountPlan
	left []money.Cents
	days financeday.Days
}

func newPayPlacer(p accountPlan, days financeday.Days) *payPlacer {
	x := &payPlacer{plan: p, days: days, left: make([]money.Cents, len(p.private))}
	for i, d := range p.private {
		if !d.Handled {
			x.left[i] = d.Amount
		}
	}
	return x
}

// private gives a payment to the private amounts due it fits, oldest first, and
// returns how much they take.
func (x *payPlacer) private(l paymentLink) money.Cents {
	rest := l.amount
	for i, d := range x.plan.private {
		if l.on.Before(startOf(d.DueOn, x.days, x.plan.det)) {
			continue
		}
		take := min(rest, x.left[i])
		x.left[i] -= take
		rest -= take
	}
	return l.amount - rest
}

// place returns the index of the shared due date a payment pays, or -1 for none.
// It is the oldest one that waits for money and counts payments of that day. A
// payment that private amounts due take at least half of stays private.
func (x *payPlacer) place(l paymentLink) int {
	if took := x.private(l); took*2 >= l.amount {
		return -1
	}
	for i := range x.plan.dues {
		d := &x.plan.dues[i]
		if d.covered && d.open() && !l.on.Before(d.start) {
			d.paid += l.amount
			d.links++
			d.settle("")
			return i
		}
	}
	return -1
}

// paySplit gives the new payment linkID of a locked account to the due date it
// pays, when a group splits the account's payment, and brings the entry in line.
func (s *Service) paySplit(ctx context.Context, tx pgx.Tx, actor money.PersonID, accountID, linkID int64, l paymentLink) error {
	b, sp, ok, err := accountBill(ctx, tx, accountID)
	if err != nil || !ok || sp == nil {
		return err
	}
	return s.placePayments(ctx, tx, &actor, b, sp, func(x *payPlacer) ([]freePayment, error) {
		free, err := freePayments(ctx, tx, accountID, linkID)
		for _, f := range free {
			x.private(f.paymentLink)
		}
		return []freePayment{{linkID, l}}, err
	})
}

// placePayments gives payments to the due dates of the running split sp that
// they pay, and brings the entries in line. read lists them, after it has placed
// those that stay private. A payment that the group cannot take is a
// ConflictError: see splits.LinkedToDue.
func (s *Service) placePayments(ctx context.Context, tx pgx.Tx, actor *money.PersonID, b bills.Bill, sp *splits.Split,
	read func(*payPlacer) ([]freePayment, error)) error {
	if s.splits == nil {
		return errNoSplits
	}
	days, err := financeDaysOf(ctx, tx, sp.Payer)
	if err != nil {
		return err
	}
	plan, err := s.planAccount(ctx, tx, b, sp, days, s.today().AddDate(0, 0, splitHorizon), false)
	if err != nil {
		return err
	}
	x := newPayPlacer(plan, days)
	pays, err := read(x)
	if err != nil {
		return err
	}
	var paid []int64
	for _, l := range pays {
		i := x.place(l.paymentLink)
		if i < 0 {
			continue
		}
		d := &x.plan.dues[i]
		if d.ID == 0 {
			if err := tx.QueryRow(ctx, `insert into bill_dues (bill_id, scheduled_on, due_on, expected_cents) values ($1, $2, $2, $3) returning id`,
				b.ID, d.ScheduledOn, d.Expected).Scan(&d.ID); err != nil {
				return fmt.Errorf("make a due date of bill %d: %w", b.ID, err)
			}
		}
		if _, err := tx.Exec(ctx, `update payment_links set bill_due_id = $2 where id = $1`, l.id, d.ID); err != nil {
			return fmt.Errorf("give payment %d its due date: %w", l.id, err)
		}
		paid = append(paid, d.ID)
	}
	for _, id := range paid {
		if _, _, err := splits.LinkedToDue(ctx, tx, sp.GroupID, id); err != nil {
			return err
		}
	}
	return s.syncSplit(ctx, tx, actor, b, sp, false, paid...)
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
		return s.syncSplit(ctx, tx, &actor, b, sp, false)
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
		return s.syncSplit(ctx, tx, &actor, b, &now, false)
	}
	return s.placePayments(ctx, tx, &actor, b, &now, func(*payPlacer) ([]freePayment, error) {
		return freePayments(ctx, tx, *b.AccountID, 0)
	})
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
	p, err := s.planAccount(ctx, tx, b, &splits.Split{GroupID: in.GroupID, Payer: in.Payer, FromOn: in.FromOn}, days, through.AddDate(0, 0, splitHorizon), false)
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
	p, err := s.planAccount(ctx, tx, b, &sp, days, through, false)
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
// line with its account, for splits.AccountBills. Each is done in its own
// transaction, and an error in one does not stop the others.
func (s *Service) MakeSplitDues(ctx context.Context) (int, error) {
	rows, err := s.db.Query(ctx, `select b.account_id from bills b join bill_splits sp on sp.bill_id = b.id and sp.ended_on is null
		where b.account_id is not null order by b.id`)
	if err != nil {
		return 0, fmt.Errorf("list split accounts: %w", err)
	}
	accts, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return 0, fmt.Errorf("list split accounts: %w", err)
	}
	made := 0
	var errs []error
	for _, id := range accts {
		n := 0
		err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
			n = 0
			if err := lockAccountBills(ctx, tx, id); err != nil {
				return err
			}
			if err := lockAccount(ctx, tx, id); err != nil {
				return err
			}
			b, sp, ok, err := accountBill(ctx, tx, id)
			if err != nil || !ok || sp == nil {
				return err
			}
			count := func(n *int) error {
				return tx.QueryRow(ctx, `select count(*) from split_entries e join bill_dues d on d.id = e.bill_due_id where d.bill_id = $1`, b.ID).Scan(n)
			}
			var was, is int
			if err := count(&was); err != nil {
				return fmt.Errorf("count the entries of bill %d: %w", b.ID, err)
			}
			if err := s.syncSplit(ctx, tx, nil, b, sp, false); err != nil {
				return err
			}
			if err := count(&is); err != nil {
				return fmt.Errorf("count the entries of bill %d: %w", b.ID, err)
			}
			n = max(0, is-was)
			return nil
		})
		// A split or account that changed just now is done by that change.
		if errors.Is(err, ErrNotFound) || errors.Is(err, splits.ErrSplitChanged) {
			s.log.LogAttrs(ctx, slog.LevelInfo, "split account skipped", slog.Int64("account_id", id), slog.Any("error", err))
			continue
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("account %d: %w", id, err))
			continue
		}
		made += n
	}
	return made, errors.Join(errs...)
}

// splitStarts returns when the running split of each account's payment starts,
// of those that a group splits. From that day on the split's due dates stand for
// the account's amounts due.
func splitStarts(ctx context.Context, q querier, accounts []int64) (map[int64]time.Time, error) {
	out := map[int64]time.Time{}
	err := collect(ctx, q, `select b.account_id, sp.from_on from bills b join bill_splits sp on sp.bill_id = b.id and sp.ended_on is null
		where b.account_id = any($1)`, accounts, func(r pgx.Rows) error {
		var id int64
		var from time.Time
		err := r.Scan(&id, &from)
		out[id] = from
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("read the splits of accounts: %w", err)
	}
	return out, nil
}

// coveredFrom reports whether a split that starts on starts[account] stands for
// the account's amount due on on.
func coveredFrom(starts map[int64]time.Time, account int64, on time.Time) bool {
	from, ok := starts[account]
	return ok && !on.Before(from)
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
	p, err := s.planAccount(ctx, q, b, sp, days, today.AddDate(0, 0, splitHorizon), false)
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

// onItsWay are the payments typed on loan and promotion accounts whose other
// side the bank has yet to report. That side is among the expected transactions,
// so the panel does not owe the same money again (otherside.go).
type onItsWay map[int64][]paymentLink

func newOnItsWay(ctx context.Context, q querier, bills map[int64]int64) (onItsWay, error) {
	out := onItsWay{}
	if err := collect(ctx, q, `select h.account_id, h.posted_on, h.amount_cents from transactions h join transactions e on e.other_side_id = h.id
		where h.account_id = any($1) and h.amount_cents > 0 order by h.posted_on, h.id`, slices.Collect(maps.Values(bills)), func(r pgx.Rows) error {
		var id int64
		var l paymentLink
		err := r.Scan(&id, &l.on, &l.amount)
		out[id] = append(out[id], l)
		return err
	}); err != nil {
		return nil, fmt.Errorf("read payments on their way: %w", err)
	}
	return out, nil
}

// take takes up to need from the payments on their way that count toward the
// account's due date on on, for the finance days of its payer.
func (w onItsWay) take(ctx context.Context, q querier, account int64, payer money.PersonID, on time.Time, need money.Cents) (money.Cents, error) {
	if len(w[account]) == 0 {
		return 0, nil
	}
	days, err := financeDaysOf(ctx, q, payer)
	if err != nil {
		return 0, err
	}
	det, err := readDetails(ctx, q, account)
	if err != nil {
		return 0, err
	}
	start, got := startOf(on, days, det), money.Cents(0)
	for i := range w[account] {
		l := &w[account][i]
		if l.on.Before(start) {
			continue
		}
		x := min(l.amount, need-got)
		l.amount -= x
		got += x
	}
	return got, nil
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
// account's bill from the month of the next due date not paid yet, with the same
// group, bill type, payer and percentages. The entered bill stops there. What is
// paid stays as it is, with its entries and transactions.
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

// stopFromUnpaid ends the split sp of a locked bill and stops the bill on its
// first due date not paid yet, in the split if it has one, overdue or not. That
// due date and the unpaid ones after it go. It returns its date, or false when
// nothing is left to pay.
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
	i := slices.IndexFunc(dues, func(d bills.Due) bool { return d.Actual == nil && !d.Closed && len(linked[d.ID]) == 0 })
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
	if err := s.recordBill(ctx, tx, actor, splits.KindSharedStopped, before, after); err != nil || i < 0 {
		return time.Time{}, false, err
	}
	return dues[i].On, true, nil
}
