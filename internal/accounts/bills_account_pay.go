package accounts

import (
	"context"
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

// What the payments of a loan or promotion account pay while a group splits its
// bill, and after. Each payment is on one side:
//
//   - One that names a stored due date (payment_links.bill_due_id) counts for that
//     one alone. While the split runs, a new payment names the oldest due date the
//     split covers that is not paid in full and counts payments of its day. With
//     none open, it names the oldest one that the balance lowered or ended, if it
//     raises that one again.
//   - Any other counts for the due dates nobody shares, oldest first.
//
// So each cent counts once, and an older due date from before the split waits
// until no shared one does.

// sharedDues are the due dates of an account's payment that a group shares: the
// stored ones, and with from set, those its running split covers from that day on.
type sharedDues struct {
	rows []splitDue
	from *time.Time
}

// readShared returns the shared due dates of an account's payment.
func readShared(ctx context.Context, q querier, accountID int64) (sharedDues, error) {
	var out sharedDues
	b, sp, ok, err := accountBill(ctx, q, accountID)
	if err != nil || !ok {
		return out, err
	}
	if sp != nil {
		out.from = &sp.FromOn
	}
	out.rows, err = readSplitDues(ctx, q, b.ID)
	return out, err
}

// pair returns the index of the stored due date that stands for each of the
// account's due dates on, or -1: the one on its date, else one of its month. Each
// stands for one.
func (s sharedDues) pair(on []time.Time) []int {
	out := make([]int, len(on))
	for i := range out {
		out[i] = -1
	}
	taken := make([]bool, len(s.rows))
	for _, fits := range []func(a, b time.Time) bool{time.Time.Equal, func(a, b time.Time) bool { return months.Of(a) == months.Of(b) }} {
		for i, d := range on {
			for k, r := range s.rows {
				if out[i] < 0 && !taken[k] && fits(d, r.was.ScheduledOn) {
					out[i], taken[k] = k, true
				}
			}
		}
	}
	return out
}

// covers reports whether the running split covers a due date on on.
func (s sharedDues) covers(on time.Time) bool { return s.from != nil && !on.Before(*s.from) }

// countPayments fills in what is paid of the amounts due of a loan or promotion
// account, oldest first. links are its payments, oldest first. One on its way,
// typed on the account while the bank has yet to report its other side, is not
// linked yet, and counts for the due date it would go to.
func countPayments(items []Due, links []paymentLink, shared sharedDues, days financeday.Days, det *Details, today time.Time) {
	on := make([]time.Time, len(items))
	starts := make([]time.Time, len(items))
	for i, d := range items {
		on[i], starts[i] = d.DueOn, startOf(d.DueOn, days, det)
	}
	for i, k := range shared.pair(on) {
		d := &items[i]
		d.Paid, d.shared = 0, k >= 0 || shared.covers(d.DueOn)
		if k < 0 {
			continue
		}
		r := shared.rows[k]
		d.dueID = r.ID
		switch {
		case r.Closed:
			d.Handled = true
			fallthrough
		case r.paidUp(): // it keeps the amount it was paid with
			if d.share == nil {
				d.Amount = *r.Expected
			}
		}
		d.Paid = min(r.paid, d.Amount)
	}
	var free []paymentLink
	for _, l := range links {
		if l.dueID != 0 {
			continue
		}
		i := -1
		if l.onWay {
			i = slices.IndexFunc(items, func(d Due) bool { return d.shared && !d.Handled && d.Paid < d.Amount })
		}
		if i >= 0 && !l.on.Before(starts[i]) {
			items[i].Paid = min(items[i].Paid+l.amount, items[i].Amount)
		} else {
			free = append(free, l)
		}
	}
	for i := range items {
		d := &items[i]
		for k := range free {
			if d.shared || d.Handled || d.Paid == d.Amount {
				break
			}
			if !free[k].on.Before(starts[i]) {
				take := min(free[k].amount, d.Amount-d.Paid)
				d.Paid += take
				free[k].amount -= take
			}
		}
		d.Covered = d.Paid >= d.Amount
		d.Overdue = d.DueOn.Before(today) && !d.Covered && !d.Handled
	}
}

// sharedPaid returns what is paid of each shared due date of an account's payment
// so far, by its date, for the payer whose finance days decide.
func (s *Service) sharedPaid(ctx context.Context, q querier, accountID int64, payer money.PersonID) (map[string]money.Cents, error) {
	a, err := s.readDueAccount(ctx, q, accountID)
	if err != nil {
		return nil, err
	}
	days, err := financeDaysOf(ctx, q, payer)
	if err != nil {
		return nil, err
	}
	items, err := dueItems(ctx, q, a, days, s.today())
	if err != nil {
		return nil, err
	}
	stored, err := readShared(ctx, q, accountID)
	if err != nil {
		return nil, err
	}
	out, dates := map[string]money.Cents{}, map[int64]string{}
	for _, r := range stored.rows {
		if r.gone {
			continue
		}
		dates[r.ID] = r.On.Format(time.DateOnly)
		out[dates[r.ID]] = r.paid
	}
	for _, d := range items {
		if !d.shared {
			continue
		}
		on, ok := dates[d.dueID]
		if !ok {
			on = d.DueOn.Format(time.DateOnly)
		}
		out[on] = max(out[on], d.Paid)
	}
	return out, nil
}

// freePayment is a payment of an account that names no shared due date.
type freePayment struct {
	id int64
	paymentLink
}

// freePayments returns the payments of an account that name no shared due date,
// oldest first.
func freePayments(ctx context.Context, q querier, accountID int64) ([]freePayment, error) {
	rows, err := q.Query(ctx, `select l.id, l.snap_posted_on, abs(l.snap_amount_cents) from payment_links l
		left join transactions t on t.id = l.transaction_id
		where l.target_account_id = $1 and l.bill_due_id is null and (t.id is null or t.source <> 'expected')
		order by l.snap_posted_on, l.id`, accountID)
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

// next returns the index of the shared due date a payment made on on goes to, or
// -1 for none: the oldest one the split covers that is not paid in full and
// counts payments of that day.
func (p accountPlan) next(on time.Time) int {
	return slices.IndexFunc(p.dues, func(d splitDue) bool { return d.covered && d.open() && !on.Before(d.start) })
}

// take gives a payment to the shared due date i.
func (p accountPlan) take(i int, l paymentLink) {
	d := &p.dues[i]
	d.paid += l.amount
	d.links++
	d.settle("")
}

// paySplit gives the new payment linkID of a locked account to the due date it
// pays, when a group splits the account's payment, and brings the entry in line.
// It first brings the split in line with the account, so the payment meets the
// amount due as it is now.
func (s *Service) paySplit(ctx context.Context, tx pgx.Tx, actor money.PersonID, accountID, linkID int64, l paymentLink) error {
	b, sp, ok, err := accountBill(ctx, tx, accountID)
	if err != nil || !ok || sp == nil {
		return err
	}
	if err := s.syncSplit(ctx, tx, &actor, b, sp); err != nil {
		return err
	}
	var payer int64
	if err := tx.QueryRow(ctx, `select a.owner_id from payment_links l join transactions t on t.id = l.transaction_id
		join accounts a on a.id = t.account_id where l.id = $1`, linkID).Scan(&payer); err != nil {
		return fmt.Errorf("read who made payment %d: %w", linkID, err)
	}
	return s.placePayments(ctx, tx, &actor, b, sp, func(p accountPlan) (map[int64]int, error) {
		i := p.next(l.on)
		if i < 0 {
			var amount money.Cents
			if i, amount = p.lowered(l, payer); i >= 0 {
				p.dues[i].share.amount, p.dues[i].raised = amount, true
			}
		}
		return map[int64]int{linkID: i}, nil
	})
}

// startPayments gives the payments made before the split sp started to the due
// dates it covers. One stays with older due dates when these take as much of it
// as the shared one would: they already count it.
func (s *Service) startPayments(ctx context.Context, tx pgx.Tx, actor money.PersonID, b bills.Bill, sp *splits.Split) error {
	return s.placePayments(ctx, tx, &actor, b, sp, func(p accountPlan) (map[int64]int, error) {
		pays, err := freePayments(ctx, tx, *b.AccountID)
		if err != nil {
			return nil, err
		}
		left := make([]money.Cents, len(p.private))
		for i, d := range p.private {
			if !d.Handled {
				left[i] = d.Amount
			}
		}
		out := map[int64]int{}
		for _, l := range pays {
			rest, takes := l.amount, make([]money.Cents, len(left))
			for i := range left {
				if !l.on.Before(p.privateStarts[i]) {
					takes[i] = min(rest, left[i])
					rest -= takes[i]
				}
			}
			if i := p.next(l.on); i >= 0 && min(l.amount, *p.dues[i].Expected-p.dues[i].paid) > l.amount-rest {
				p.take(i, l.paymentLink)
				out[l.id] = i
				continue
			}
			for i := range left {
				left[i] -= takes[i]
			}
		}
		return out, nil
	})
}

// placePayments gives payments to the due dates of the running split sp, and
// brings the entries in line. choose returns the index of each payment's due date
// in the plan, -1 for none. A payment that the group cannot take is a
// ConflictError: see splits.LinkedToDue.
func (s *Service) placePayments(ctx context.Context, tx pgx.Tx, actor *money.PersonID, b bills.Bill, sp *splits.Split,
	choose func(accountPlan) (map[int64]int, error)) error {
	if s.splits == nil {
		return errNoSplits
	}
	days, err := financeDaysOf(ctx, tx, sp.Payer)
	if err != nil {
		return err
	}
	plan, err := s.planAccount(ctx, tx, b, sp, days, s.today().AddDate(0, 0, splitHorizon))
	if err != nil {
		return err
	}
	chosen, err := choose(plan)
	if err != nil {
		return err
	}
	var paid []int64
	for link, i := range chosen {
		if i < 0 {
			continue
		}
		d := &plan.dues[i]
		if d.ID == 0 {
			if err := tx.QueryRow(ctx, `insert into bill_dues (bill_id, scheduled_on, due_on, expected_cents) values ($1, $2, $2, $3) returning id`,
				b.ID, d.ScheduledOn, d.Expected).Scan(&d.ID); err != nil {
				return fmt.Errorf("make a due date of bill %d: %w", b.ID, err)
			}
		}
		if d.raised {
			if _, err := tx.Exec(ctx, `update bill_dues set expected_cents = $2, deleted_at = null where id = $1`, d.ID, d.share.amount); err != nil {
				return fmt.Errorf("raise due date %d: %w", d.ID, err)
			}
		}
		if _, err := tx.Exec(ctx, `update payment_links set bill_due_id = $2 where id = $1`, link, d.ID); err != nil {
			return fmt.Errorf("give payment %d its due date: %w", link, err)
		}
		paid = append(paid, d.ID)
	}
	for _, id := range paid {
		if _, _, err := splits.LinkedToDue(ctx, tx, sp.GroupID, id); err != nil {
			return err
		}
	}
	return s.syncSplit(ctx, tx, actor, b, sp, paid...)
}

// followSplits brings the running splits that where selects in line with their
// accounts, each in its own transaction. where can name bill b and its split sp,
// with arg as $1. It returns how many entries it made. An error in one does not
// stop the others.
func (s *Service) followSplits(ctx context.Context, where string, arg any) (int, []error) {
	rows, err := s.db.Query(ctx, `select b.account_id from bills b join bill_splits sp on sp.bill_id = b.id and sp.ended_on is null
		where b.account_id is not null and `+where+` order by b.id`, arg)
	if err != nil {
		return 0, []error{fmt.Errorf("list split accounts: %w", err)}
	}
	accts, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return 0, []error{fmt.Errorf("list split accounts: %w", err)}
	}
	made := 0
	var errs []error
	for _, id := range accts {
		n, err := s.followSplit(ctx, id)
		if err != nil {
			errs = append(errs, fmt.Errorf("account %d: %w", id, err))
		}
		made += n
	}
	return made, errs
}

// followSplitsQuietly is followSplits right after a change to a balance, escrow or
// finance days, which decide the amounts due. The change is stored, so a failure
// is logged, never returned: the hourly run makes up for it.
func (s *Service) followSplitsQuietly(ctx context.Context, where string, arg any) {
	if s.splits == nil {
		return
	}
	_, errs := s.followSplits(ctx, where, arg)
	for _, err := range errs {
		if ctx.Err() == nil {
			s.log.LogAttrs(ctx, slog.LevelError, "bringing a split account in line failed", slog.Any("error", err))
		}
	}
}

const (
	ofAccounts   = `b.account_id = any($1::bigint[])`
	ofPayer      = `sp.payer_id = $1`
	ofConnection = `b.account_id in (select id from accounts where connection_id = $1)`
)
