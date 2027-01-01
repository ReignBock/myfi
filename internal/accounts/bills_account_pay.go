package accounts

import (
	"context"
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

// What the payments of a loan or promotion account pay while a group splits its
// bill, and after. Each payment is on one side:
//
//   - One that names a stored due date (payment_links.bill_due_id) counts for that
//     one alone. bills_account_give.go says which one that is while the split runs.
//   - Any other counts for the due dates nobody shares, oldest first.
//
// So each cent counts once, and an older due date from before the split waits
// until no shared one does.

// sharedDues are the due dates of an account's payment that a group shares: the
// stored ones, and with from set, those its running split with group covers from that
// day on.
// apart are the months from then on that stay out of the split (bill_dues.unshared).
type sharedDues struct {
	rows  []splitDue
	from  *time.Time
	group int64
	apart []months.Month
	// payoff is the date of a promotion account's payoff, nil for none.
	payoff *time.Time
}

// readShared returns the shared due dates of an account's payment.
func readShared(ctx context.Context, q querier, accountID int64) (sharedDues, error) {
	var out sharedDues
	b, sp, ok, err := accountBill(ctx, q, accountID)
	if err != nil || !ok {
		return out, err
	}
	if sp != nil {
		out.from, out.group = &sp.FromOn, sp.GroupID
	}
	if out.rows, err = readSplitDues(ctx, q, b.ID); err != nil {
		return out, err
	}
	if out.apart, err = monthsApart(ctx, q, b.ID); err != nil {
		return out, err
	}
	terms, err := readTerms(ctx, q, accountID)
	if n := len(terms[0]); n > 0 {
		out.payoff = terms[0][n-1].payoffOn
	}
	return out, err
}

// monthsApart returns the months of an account's bill that stay out of its splits.
func monthsApart(ctx context.Context, q querier, billID int64) ([]months.Month, error) {
	var out []months.Month
	if err := collect(ctx, q, `select scheduled_on from bill_dues where bill_id = $1 and unshared order by scheduled_on`, billID, func(r pgx.Rows) error {
		var on time.Time
		err := r.Scan(&on)
		out = append(out, months.Of(on))
		return err
	}); err != nil {
		return nil, fmt.Errorf("list the months of bill %d that are not split: %w", billID, err)
	}
	return out, nil
}

// pair returns the index of the stored due date that stands for each of the
// account's due dates on, or -1: the one on its date, else one of its month that is not
// the payoff. Each stands for one.
func (s sharedDues) pair(on []time.Time) []int {
	out := make([]int, len(on))
	for i := range out {
		out[i] = -1
	}
	taken := make([]bool, len(s.rows))
	sameMonth := func(a, b time.Time) bool {
		return months.Of(a) == months.Of(b) && (s.payoff == nil || !b.Equal(*s.payoff))
	}
	for _, fits := range []func(a, b time.Time) bool{time.Time.Equal, sameMonth} {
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

// has reports whether a due date on on is stored, or the running split covers it.
func (s sharedDues) has(on time.Time) bool {
	return s.covers(on) || slices.ContainsFunc(s.rows, func(r splitDue) bool { return months.Of(r.was.ScheduledOn) == months.Of(on) })
}

// covers reports whether the running split covers a due date on on.
func (s sharedDues) covers(on time.Time) bool {
	return s.from != nil && !on.Before(*s.from) && !slices.Contains(s.apart, months.Of(on))
}

// countPayments fills in what is paid of the amounts due of a loan or promotion
// account, oldest first. links are its payments, oldest first. One on its way,
// typed on the account while the bank has yet to report its other side, is not
// linked yet, and counts for the due date it would go to.
func countPayments(items []Due, links []paymentLink, shared sharedDues, days financeday.Days, det *Details, today time.Time) {
	on := make([]time.Time, len(items))
	for i, d := range items {
		on[i] = d.DueOn
	}
	counts := windows(items, days, det)
	for i, k := range shared.pair(on) {
		d := &items[i]
		d.Paid, d.counted, d.shared = 0, nil, k >= 0 || shared.covers(d.DueOn)
		if k < 0 {
			continue
		}
		r := shared.rows[k]
		d.dueID, d.Settled = r.ID, r.settled
		if r.paidUp() && (r.settled || !shared.runs(k, d.DueOn)) { // it keeps its date
			d.DueOn = r.On
			d.FinanceDay, d.HasFinanceDay = financeday.For(d.DueOn, days)
		}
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
		if i >= 0 && counts[i].has(l.on) {
			items[i].count(l, min(l.amount, items[i].Amount-items[i].Paid))
		} else {
			free = append(free, l)
		}
	}
	for _, i := range byOrder(items) {
		d := &items[i]
		for k := range free {
			if d.shared || d.Handled || d.Paid == d.Amount {
				break
			}
			if free[k].amount > 0 && counts[i].has(free[k].on) {
				take := min(free[k].amount, d.Amount-d.Paid)
				d.count(free[k], take)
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

// startPayments gives the payments made before the split sp started to the due
// dates it covers. One stays with older due dates when these take as much of it
// as the shared one would: they already count it. So does one whose payer nobody knows.
// When one goes to a due date that needs only a part of it, all are given out by date.
func (s *Service) startPayments(ctx context.Context, tx pgx.Tx, actor money.PersonID, b bills.Bill, sp *splits.Split) error {
	spills := false
	if err := s.placePayments(ctx, tx, &actor, b, sp, func(p accountPlan) (map[int64]int, error) {
		pays, err := accountPayments(ctx, tx, *b.AccountID, sp.GroupID)
		if err != nil {
			return nil, err
		}
		pays = slices.DeleteFunc(pays, func(l accountPayment) bool { return l.dueID != 0 })
		out := map[int64]int{}
		p.giveMore(pays, out, true)
		spills = p.spills()
		return out, nil
	}); err != nil || !spills {
		return err
	}
	return s.givePayments(ctx, tx, &actor, b, sp, change{})
}

// spills reports whether a due date has more than it takes while another one is open.
func (p accountPlan) spills() bool {
	return slices.ContainsFunc(p.dues, func(d splitDue) bool { return d.takes() && d.Expected != nil && d.paid > d.own() }) &&
		slices.ContainsFunc(p.dues, func(d splitDue) bool { return d.covered && d.open() })
}

// giveMore gives each of the payments without a due date to the shared one it would go to,
// in at, when that takes more of it than the amounts due nobody shares. strict is as in
// target. Without it, as in a split that runs, a payment that counts for at least half stays.
func (p accountPlan) giveMore(pays []accountPayment, at map[int64]int, strict bool) {
	left := p.privateLeft()
	p.pays = p.sinceFirst(pays)
	for _, l := range pays {
		takes, total := p.privateTakes(left, l.paymentLink)
		// What the account owes today can leave a due date less than its payment, or nothing.
		i, _ := p.target(l, strict)
		if i >= 0 && l.payer != unknownPayer && min(l.amount, p.raisedBy(i, l)-p.dues[i].paid) > total && (strict || 2*total < l.amount) {
			p.take(i, l)
			at[l.id] = i
			continue
		}
		for i := range left {
			left[i] -= takes[i]
		}
	}
}

// placePayments gives payments to the due dates of the running split sp, and
// brings the entries in line. choose returns the index of the due date in the plan
// of each payment that changes, -1 for none. A payment that the group cannot take is a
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
	used := map[int]bool{}
	for _, i := range chosen {
		used[i] = true
	}
	for i := range plan.dues {
		d := &plan.dues[i]
		if d.ID == 0 && used[i] {
			if err := tx.QueryRow(ctx, `insert into bill_dues (bill_id, scheduled_on, due_on, expected_cents) values ($1, $2, $2, $3) returning id`,
				b.ID, d.ScheduledOn, d.Expected).Scan(&d.ID); err != nil {
				return fmt.Errorf("make a due date of bill %d: %w", b.ID, err)
			}
		}
		if d.raised {
			if _, err := tx.Exec(ctx, `update bill_dues set expected_cents = $2, unraised_cents = $3, deleted_at = null where id = $1`, d.ID, d.share.amount, d.share.unraised); err != nil {
				return fmt.Errorf("raise due date %d: %w", d.ID, err)
			}
		}
	}
	paid := map[int64]bool{}
	for link, i := range chosen {
		var due *int64
		if i >= 0 {
			due = &plan.dues[i].ID
			paid[*due] = true
		}
		if _, err := tx.Exec(ctx, `update payment_links set bill_due_id = $2 where id = $1`, link, due); err != nil {
			return fmt.Errorf("give payment %d its due date: %w", link, err)
		}
		if _, err := tx.Exec(ctx, `insert into payment_dues (transaction_id, bill_due_id)
			select transaction_id, bill_due_id from payment_links where id = $1 and transaction_id is not null and bill_due_id is not null
			on conflict (transaction_id, bill_due_id) do update set seq = default, how = 'linked'`, link); err != nil {
			return fmt.Errorf("remember the due date of payment %d: %w", link, err)
		}
	}
	for id := range paid {
		if _, _, err := splits.LinkedToDue(ctx, tx, sp.GroupID, id); err != nil {
			return err
		}
	}
	return s.syncSplit(ctx, tx, actor, b, sp, slices.Collect(maps.Keys(paid))...)
}

// followSplits brings the running splits that where selects in line with their
// accounts, each in its own transaction. where can name bill b and its split sp,
// with arg as $1. give gives their payments out again. It returns how many entries it
// made. An error in one does not stop the others.
func (s *Service) followSplits(ctx context.Context, where string, arg any, give bool) (int, []error) {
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
		n, err := s.followSplit(ctx, id, give)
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
	_, errs := s.followSplits(ctx, where, arg, false)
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
