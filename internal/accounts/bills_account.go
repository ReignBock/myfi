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

// splitDue is a due date of an account's bill that a split covers or has an
// entry for, as it should be now. A stored one keeps in was what the database
// has.
type splitDue struct {
	bills.Due
	name     *string // its own, once it is paid
	was      bills.Due
	wasName  *string
	covered  bool        // by the running split: see of
	paid     money.Cents // the total of its payments
	links    int
	payer    int64 // who paid it, 0 for nobody, or unknownPayer
	entry    int64
	group    int64 // that has the entry
	settled  bool
	start    time.Time // payments count from this day on
	gone     bool      // the account no longer has it, or its balance ended it
	share    shareAmount
	wasShare shareAmount
	raised   bool // a payment gives it a higher amount again
	listed   bool // the account has it among its amounts due
	payoff   bool
	moved    bool             // see Due.Moved
	order    time.Time        // see Due.order
	onWay    []countedPayment // typed on the account, and yet to be linked
	paying   bool             // paid in full with those
	given    []accountPayment // its payments, as accountPlan gives them out
}

// of reports whether a split with the group, from the day from on, shares the stored
// due date: its entry, if it has one, is of that group. One that a split with another
// group kept when it ended stays with that group, and so do its payments.
func (d splitDue) of(group int64, from time.Time) bool {
	return !d.was.ScheduledOn.Before(from) && (d.entry == 0 || d.group == group)
}

// paidUp reports whether the due date is Paid another way, or its payments reach
// its amount. It then keeps its date and amount.
func (d splitDue) paidUp() bool {
	return d.Closed || d.links > 0 && d.Expected != nil && d.paid >= *d.Expected
}

// hidden reports whether the balance never gave the due date an amount: the ones before
// it take all that the account owes. It is stored for a payment that is linked late.
func (d splitDue) hidden() bool { return d.gone && d.was.Expected == nil }

// open reports whether the due date still waits for money.
func (d splitDue) open() bool { return !d.gone && !d.settled && d.Actual == nil && !d.Closed }

// kept reports whether a stored due date keeps its date: it has a payment, or
// was paid or closed.
func (d splitDue) kept() bool { return d.settled || d.links > 0 || d.was.Actual != nil || d.was.Closed }

// accountPlan is what the bill of an account's payment is due: private are the
// amounts due nobody shares, dues the rest in the order in which they take
// payments. privateWindows are the days whose payments count toward each of private. from is
// the start of the split. While it is to come it moves with the due day.
type accountPlan struct {
	private        []Due
	privateWindows []payWindow
	dues           []splitDue
	from           time.Time
	det            *Details
	pays           []accountPayment // those that giveOut gives out, since the first due date
}

// planAccount works out the due dates of an account's bill through a day, with
// the finance days days. With no split all but the kept entries are private, as
// DueFor has them. It changes nothing.
//
// Each amount due stands for one stored due date: see sharedDues.pair. A past one that is
// paid in full keeps its date and amount. Any other has the amount of shareAmount.next. One
// to come, or without a payment, moves to the account's date, or goes when the account no
// longer has it. The split's start never moves past a due date it covers.
func (s *Service) planAccount(ctx context.Context, q querier, b bills.Bill, sp *splits.Split, days financeday.Days, through time.Time) (accountPlan, error) {
	var p accountPlan
	stored, err := readSplitDues(ctx, q, b.ID)
	if err != nil {
		return p, err
	}
	if p.det, err = readDetails(ctx, q, *b.AccountID); err != nil {
		return p, err
	}
	today := s.today()
	var payoff *time.Time
	if p.det != nil {
		payoff = p.det.term().payoffOn
	}
	shared := sharedDues{rows: stored, payoff: payoff}
	if shared.apart, err = monthsApart(ctx, q, b.ID); err != nil {
		return p, err
	}
	if sp != nil {
		p.from = sp.FromOn
		if on, ok := p.movedStart(*sp, payoff, today); ok {
			p.from = on
		}
		for i := range stored {
			stored[i].covered = stored[i].of(sp.GroupID, sp.FromOn)
			if stored[i].covered && stored[i].kept() && stored[i].was.ScheduledOn.Before(p.from) {
				p.from = stored[i].was.ScheduledOn
			}
		}
		shared.from, shared.group = &p.from, sp.GroupID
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
	floor := dueFloor(today)
	for k := range stored {
		d := &stored[k]
		it, has := of[k]
		d.onWay, d.paying = it.counted, it.Covered
		d.moved = it.Moved
		d.order = d.On
		if has {
			d.order = it.order
		}
		d.listed, d.payoff = has, it.Payoff || payoff != nil && d.ScheduledOn.Equal(*payoff)
		if !d.covered || d.settled {
			continue
		}
		if it.share != nil {
			d.share = *it.share
			d.gone = d.share.amount == 0
			amount := d.share.amount // not a pointer into stored, which is sorted below
			d.Expected = &amount
		}
		if d.gone {
			if d.hidden() && !has && p.det != nil {
				d.share = shareAmount{}
			}
			continue
		}
		if !has && !d.kept() && p.det != nil && !d.was.ScheduledOn.Before(floor) && !d.was.ScheduledOn.After(through) {
			d.gone, d.share = true, shareAmount{}
			continue
		}
		if toCome := !d.ScheduledOn.Before(today); has && (toCome || !d.paidUp()) {
			if toCome || d.links == 0 {
				d.ScheduledOn, d.On = it.DueOn, it.DueOn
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
		if it.Amount == 0 {
			if it.share != nil && it.share.highest != nil && *it.share.highest > 0 {
				stored = append(stored, splitDue{Due: bills.Due{BillID: b.ID, ScheduledOn: it.DueOn, On: it.DueOn}, covered: true, listed: true, payoff: it.Payoff, gone: true, order: it.order, share: *it.share})
			}
			continue
		}
		if !shared.covers(it.DueOn) {
			p.private = append(p.private, it)
			p.privateWindows = append(p.privateWindows, it.window(days, p.det))
			continue
		}
		d := splitDue{Due: bills.Due{BillID: b.ID, ScheduledOn: it.DueOn, On: it.DueOn, Expected: &it.Amount, Closed: it.Handled}, covered: true, listed: true, payoff: it.Payoff, moved: it.Moved,
			order: it.order, onWay: it.counted, paying: it.Covered}
		if it.share != nil {
			d.share = *it.share
		}
		d.settle(b.Name)
		stored = append(stored, d)
	}
	for i := range stored {
		stored[i].start = startOf(stored[i].On, days, p.det)
	}
	slices.SortStableFunc(stored, func(a, b splitDue) int { return cmp.Or(a.order.Compare(b.order), a.On.Compare(b.On)) })
	p.dues = stored
	return p, nil
}

// movedStart returns the start of the split sp when its due day has changed since. A start
// that is past stays, and so does one on the payoff date payoff. It never moves past a payoff
// that the split covers.
func (p accountPlan) movedStart(sp splits.Split, payoff *time.Time, today time.Time) (time.Time, bool) {
	if p.det == nil || sp.ID == 0 || sp.FromOn.Before(today) || payoff != nil && payoff.Equal(sp.FromOn) {
		return time.Time{}, false
	}
	on, ok := p.det.dates().on(months.Of(sp.FromOn))
	if ok && payoff != nil && !payoff.Before(sp.FromOn) && on.After(*payoff) {
		on = *payoff
	}
	return on, ok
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
	return det.dates().before(on)
}

// readSplitDues returns the stored due dates of an account's bill, oldest first,
// with those its balance ended (gone), and without those that stay out of its splits.
func readSplitDues(ctx context.Context, q querier, billID int64) ([]splitDue, error) {
	rows, err := q.Query(ctx, `select d.id, d.bill_id, d.scheduled_on, d.due_on, d.expected_cents, d.actual_cents, d.comment,
			d.closed_at is not null, d.name, coalesce(e.id, 0), coalesce(e.group_id, 0),
			exists (select 1 from settled_months m where m.group_id = e.group_id and m.month = e.month),
			(select count(*) from payment_links l where l.bill_due_id = d.id and l.counted_cents > 0),
			(select coalesce(min(coalesce(l.payer_id, $2)), 0) from payment_links l where l.bill_due_id = d.id and l.counted_cents > 0),
			(select coalesce(sum(l.counted_cents), 0)::bigint from payment_links l where l.bill_due_id = d.id),
			d.highest_cents, d.highest_on, d.unraised_cents, d.lower_on, d.higher_on, d.owed_cents, d.deleted_at is not null
		from bill_dues d left join split_entries e on e.bill_due_id = d.id and e.deleted_at is null
		where d.bill_id = $1 and not d.unshared order by d.scheduled_on`, billID, unknownPayer)
	if err != nil {
		return nil, fmt.Errorf("list the shared due dates of bill %d: %w", billID, err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (splitDue, error) {
		var d splitDue
		err := r.Scan(&d.ID, &d.BillID, &d.ScheduledOn, &d.On, &d.Expected, &d.Actual, &d.Comment, &d.Closed, &d.name, &d.entry, &d.group,
			&d.settled, &d.links, &d.payer, &d.paid, &d.share.highest, &d.share.highestOn, &d.share.unraised, &d.share.lowerOn, &d.share.higherOn, &d.share.owed, &d.gone)
		if !d.gone && d.Expected != nil {
			d.share.amount = *d.Expected
		}
		d.was, d.wasName, d.wasShare = d.Due, d.name, d.share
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
	soon := today.AddDate(0, 0, shareWait)
	if split {
		if last = lastOfMonth(today); soon.After(last) {
			last = soon
		}
	}
	items, links, err := amountsDue(ctx, q, a, det, days, today, last, shared)
	if err != nil {
		return nil, err
	}
	if split {
		// One after this month counts once its payments are about to.
		last = lastOfMonth(today)
		items = slices.DeleteFunc(items, func(d Due) bool { return d.DueOn.After(last) && startOf(d.DueOn, days, det).After(soon) })
		if n := len(items); n > 0 && items[n-1].DueOn.After(last) {
			last = items[n-1].DueOn
		}
	}
	if a.kind != KindCard { // amountsDue counts those of a card
		if err := countShared(ctx, q, a, det, items, links, shared, days, today); err != nil {
			return nil, err
		}
	}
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
	handled, err := readHandled(ctx, q, a.id)
	if err != nil {
		return nil, err
	}
	for _, l := range laterPayments(det, plans, escrow, left, last, through) {
		d := Due{AccountID: a.id, AccountName: a.name, Kind: a.kind, DueOn: l.on, order: l.on, Amount: l.amount, Predicted: l.predicted, Payoff: l.payoff != ""}
		d.Moved, d.Handled = handled[keyOf(d.DueOn, DueItem{Payoff: d.Payoff})]
		items = append(items, d)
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
// It needs edit rights on both, and for a split bill membership of the group and an account
// of the actor's own. An
// account that is no loan or promotion with details is a ValidationError on
// accountId. For a split bill, one whose payment is split already or is in another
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
	for _, d := range items {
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
