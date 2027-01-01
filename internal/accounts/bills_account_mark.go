package accounts

import (
	"cmp"
	"context"
	"errors"
	"fmt"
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

// Paid another way on a due date of a loan or promotion, and its undo. A marked due date
// takes no payment, so a payment can count for another due date after either:
//
//   - The undo opens a due date. A payment that passed it by can go there.
//   - The mark closes one. Its payments go to the due dates that wait for them.
//
// A mark and an undo each remember what the payments paid before. While nothing else changed,
// the other one brings all of it back on a split account, and the same mark is offered.

// reasonMarkPaid refuses a mark that would change nothing.
const reasonMarkPaid = "This due date is paid, and its payment can count for no other one."

// markSplit marks the due date on on of an account's locked bill handled, for its running
// split sp, nil when there is none. A mark without effect is a ConflictError.
func (s *Service) markSplit(ctx context.Context, tx pgx.Tx, actor money.PersonID, b bills.Bill, sp *splits.Split, on time.Time, item DueItem) error {
	stored, err := readSplitDues(ctx, tx, b.ID)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(stored, func(d splitDue) bool { return !d.gone && d.On.Equal(on) })
	if i >= 0 {
		if err := splits.CheckOpen(ctx, tx, stored[i].ID); err != nil {
			return err
		}
	}
	if sp == nil {
		// A due date that an ended split kept is paid.
		if i >= 0 && stored[i].paidUp() {
			return &ConflictError{Reason: reasonMarkPaid}
		}
		return handleDue(ctx, tx, actor, *b.AccountID, on, item)
	}
	was, err := takeRemembered(ctx, tx, b, on, item)
	if err != nil {
		return err
	}
	if err := noteMark(ctx, tx, b, on, item); err != nil {
		return err
	}
	if was != nil {
		if err := handleDue(ctx, tx, actor, *b.AccountID, on, item); err != nil {
			return err
		}
		if err := s.bringMarkBack(ctx, tx, actor, b, sp, *was); err != nil {
			return err
		}
		return noteAfter(ctx, tx, b, on, 0, item)
	}
	var why change
	if i >= 0 && !stored[i].Closed {
		off, err := s.offDue(ctx, tx, b, sp, stored[i])
		if err != nil {
			return err
		}
		if stored[i].paidUp() {
			if len(off) == 0 {
				return &ConflictError{Reason: reasonMarkPaid}
			}
			if _, err := tx.Exec(ctx, `update bill_dues set closed_at = $2, closed_by = $3 where id = $1`, stored[i].ID, s.now(), int64(actor)); err != nil {
				return fmt.Errorf("mark due date %d: %w", stored[i].ID, err)
			}
		}
		if _, err := tx.Exec(ctx, `update payment_links set bill_due_id = null where id = any($1)`, off); err != nil {
			return fmt.Errorf("release the payments of due date %d: %w", stored[i].ID, err)
		}
		why = change{marked: stored[i].ID, off: off}
	}
	if err := handleDue(ctx, tx, actor, *b.AccountID, on, item); err != nil {
		return err
	}
	if err := s.givePayments(ctx, tx, &actor, b, sp, why); err != nil {
		return err
	}
	return noteAfter(ctx, tx, b, on, 0, item)
}

// storedDate returns the date of the stored due date that stands for an account's amount
// due on on, and its ID, or on and 0 when there is none. The dates differ once the due day
// changed: a due date that is paid or marked keeps its date.
func (s *Service) storedDate(ctx context.Context, q querier, b bills.Bill, on time.Time, item DueItem) (time.Time, int64, error) {
	stored, err := readSplitDues(ctx, q, b.ID)
	if err != nil {
		return on, 0, err
	}
	stored = slices.DeleteFunc(stored, func(d splitDue) bool { return d.gone })
	if i := slices.IndexFunc(stored, func(d splitDue) bool { return d.On.Equal(on) }); i >= 0 {
		return on, stored[i].ID, nil
	}
	if len(stored) == 0 {
		return on, 0, nil
	}
	a, err := s.readDueAccount(ctx, q, *b.AccountID)
	if err != nil {
		return on, 0, err
	}
	days, err := financeDaysOf(ctx, q, b.Owner)
	if err != nil {
		return on, 0, err
	}
	items, err := dueItems(ctx, q, a, days, s.today())
	if err != nil {
		return on, 0, err
	}
	for _, it := range items {
		if !it.DueOn.Equal(on) || it.Payoff != item.Payoff {
			continue
		}
		if i := slices.IndexFunc(stored, func(d splitDue) bool { return d.ID == it.dueID }); i >= 0 {
			return stored[i].On, stored[i].ID, nil
		}
	}
	return on, 0, nil
}

// offDue returns the links of the payments that leave the stored due date d of an
// account's bill once it is marked: see accountPlan.off.
func (s *Service) offDue(ctx context.Context, q querier, b bills.Bill, sp *splits.Split, d splitDue) ([]int64, error) {
	days, err := financeDaysOf(ctx, q, sp.Payer)
	if err != nil {
		return nil, err
	}
	p, err := s.planAccount(ctx, q, b, sp, days, s.today().AddDate(0, 0, splitHorizon))
	if err != nil {
		return nil, err
	}
	pays, err := accountPayments(ctx, q, *b.AccountID, sp.GroupID)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(p.dues, func(o splitDue) bool { return o.ID == d.ID })
	if i < 0 || !p.dues[i].takes() {
		return nil, nil
	}
	return p.off(i, pays), nil
}

// off returns the payments of the shared due date i that count for another one once it is
// marked Paid another way. All its payments can when they pay it in full and another one
// gets more by it. Of a part payment only those can that got the due date with no person's
// link, as after an undo: the rest was paid another way, and what a person linked is its
// part.
func (p accountPlan) off(i int, pays []accountPayment) []int64 {
	p.dues = slices.Clone(p.dues)
	d := &p.dues[i]
	full := d.paidUp()
	pays = slices.Clone(pays)
	var free []int64
	for k := range pays {
		if l := &pays[k]; l.dueID == d.ID && l.inGroup && (full || l.named().how != gotLinked) {
			free = append(free, l.id)
			l.dueID = 0
		}
	}
	if len(free) == 0 {
		return nil
	}
	d.Closed = true
	isFree := func(l accountPayment) bool { return slices.Contains(free, l.id) }
	_, before := p.privatePays(slices.DeleteFunc(slices.Clone(pays), isFree))
	takers, after := p.privatePays(pays)
	out := slices.DeleteFunc(slices.Clone(free), func(id int64) bool { return !slices.Contains(takers, id) })
	pays = p.release(pays, 0, nil)
	start := slices.Clone(p.dues)
	at, err := p.giveOut(slices.Clone(pays), change{})
	if err != nil || full && after <= before && !p.gains(start, pays, at) {
		return nil
	}
	for _, id := range free {
		if to, ok := at[id]; ok && to >= 0 {
			out = append(out, id)
		}
	}
	return out
}

// privatePays returns the payments without a due date that count for the amounts due nobody
// shares, and what they pay of them.
func (p accountPlan) privatePays(pays []accountPayment) (ids []int64, sum money.Cents) {
	left := p.privateLeft()
	for _, l := range pays {
		if l.dueID != 0 {
			continue
		}
		takes, total := p.privateTakes(left, l.paymentLink)
		for k := range left {
			left[k] -= takes[k]
		}
		if sum += total; total > 0 {
			ids = append(ids, l.id)
		}
	}
	return ids, sum
}

// gains reports whether the payments pay more of the amounts due once those in at move
// there. start are the due dates without them.
func (p accountPlan) gains(start []splitDue, pays []accountPayment, at placed) bool {
	was := placed{}
	for _, l := range pays {
		was[l.id] = slices.IndexFunc(start, func(d splitDue) bool { return l.dueID != 0 && d.ID == l.dueID })
	}
	now := maps.Clone(was)
	maps.Copy(now, at)
	sum := func(to placed) (n money.Cents) {
		for _, c := range p.credits(start, pays, to) {
			n += c
		}
		return n
	}
	before := sum(was)
	return sum(now) > before
}

// noteMark remembers what the payments of an account's locked bill pay before the due date
// on on is marked Paid another way, or its mark is taken back. The caller does that and then
// calls noteAfter.
func noteMark(ctx context.Context, tx pgx.Tx, b bills.Bill, on time.Time, item DueItem) error {
	if _, err := tx.Exec(ctx, `insert into undone_marks (account_id, due_on, payoff, links, dues, had, state)
		select $1, $8, $9, `+linksNow+`, `+duesNow+`, (select coalesce(jsonb_agg(to_jsonb(p)), '[]') from `+hadNow+`), ''
		on conflict (account_id, due_on, payoff) do update set links = excluded.links, dues = excluded.dues, had = excluded.had`,
		append(linkedArgs(b, takenOff{}, false), b.ID, on, item.Payoff)...); err != nil {
		return fmt.Errorf("remember the payments of bill %d: %w", b.ID, err)
	}
	return nil
}

// hadNow selects the rows p of payment_dues of the payments linked to account $1, for the
// due dates of its bill $7.
const hadNow = `payment_dues p join bill_dues d on d.id = p.bill_due_id and d.bill_id = $7
	join payment_links l on l.transaction_id = p.transaction_id and l.target_account_id = $1`

// noteAfter notes how a mark of the due date on on, or its undo, leaves the due dates and
// payments. dueID is its stored due date, 0 for none, which can have the date of a new due
// day now.
func noteAfter(ctx context.Context, tx pgx.Tx, b bills.Bill, on time.Time, dueID int64, item DueItem) error {
	now, err := stateOf(ctx, tx, b, takenOff{}, false)
	if err != nil {
		return err
	}
	to := on
	if err := tx.QueryRow(ctx, `select due_on from bill_dues where id = $1`, dueID).Scan(&to); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("read due date %d: %w", dueID, err)
	}
	if !to.Equal(on) {
		if _, err := tx.Exec(ctx, `delete from undone_marks where account_id = $1 and due_on = $2 and payoff = $3`, *b.AccountID, to, item.Payoff); err != nil {
			return fmt.Errorf("make room for a mark: %w", err)
		}
	}
	if _, err := tx.Exec(ctx, `update undone_marks set due_on = $4, state = $5 where account_id = $1 and due_on = $2 and payoff = $3`, *b.AccountID, on, item.Payoff, to, now); err != nil {
		return fmt.Errorf("note the payments of bill %d: %w", b.ID, err)
	}
	return nil
}

// beforeMark is what noteMark remembered: had are the rows of payment_dues.
type beforeMark struct {
	paidBefore
	had []byte
}

// beforeDetails is what noteDetails remembered: also the details and the start of the split.
type beforeDetails struct {
	beforeMark
	details   Details
	splitFrom time.Time
}

// takeRemembered returns what noteMark remembered of the due date on on of an account's
// locked bill, and forgets it. It is nil when anything changed the payments or due dates
// since, or removed one of them for good.
func takeRemembered(ctx context.Context, tx pgx.Tx, b bills.Bill, on time.Time, item DueItem) (*beforeMark, error) {
	now, err := stateOf(ctx, tx, b, takenOff{}, false)
	if err != nil {
		return nil, err
	}
	var was beforeMark
	var state string
	var gone bool
	err = tx.QueryRow(ctx, `delete from undone_marks s where account_id = $1 and due_on = $2 and payoff = $3 returning links, dues, had, state, `+dueGone,
		*b.AccountID, on, item.Payoff).Scan(&was.links, &was.dues, &was.had, &state, &gone)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (state != now || gone) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read what the payments of bill %d paid before: %w", b.ID, err)
	}
	return &was, nil
}

// bringMarkBack brings the payments and due dates of an account's locked bill back to how
// they were before a mark or its undo.
func (s *Service) bringMarkBack(ctx context.Context, tx pgx.Tx, actor money.PersonID, b bills.Bill, sp *splits.Split, was beforeMark) error {
	moved, err := bringPaymentsBack(ctx, tx, b, was)
	if err != nil {
		return err
	}
	return s.syncMoved(ctx, tx, &actor, b, sp, moved)
}

// bringPaymentsBack brings back the marks of a bill, and which due date each payment pays or
// has paid. It returns the payments that moved.
func bringPaymentsBack(ctx context.Context, tx pgx.Tx, b bills.Bill, was beforeMark) ([]int64, error) {
	if _, err := tx.Exec(ctx, `update bill_dues d set closed_at = was.closed_at, closed_by = was.closed_by
		from jsonb_populate_recordset(null::bill_dues, $1) was where d.id = was.id`, was.dues); err != nil {
		return nil, fmt.Errorf("bring the marks of bill %d back: %w", b.ID, err)
	}
	moved, err := bringBack(ctx, tx, b, was.paidBefore)
	if err != nil {
		return nil, err
	}
	for _, sql := range []string{
		`delete from payment_dues p using bill_dues d, payment_links l where d.id = p.bill_due_id and d.bill_id = $2
			and l.transaction_id = p.transaction_id and l.target_account_id = $1 and $3::jsonb is not null`,
		`insert into payment_dues select was.* from jsonb_populate_recordset(null::payment_dues, $3) was
			join payment_links l on l.transaction_id = was.transaction_id and l.target_account_id = $1 join bill_dues d on d.id = was.bill_due_id and d.bill_id = $2`,
	} {
		if _, err := tx.Exec(ctx, sql, *b.AccountID, b.ID, was.had); err != nil {
			return nil, fmt.Errorf("remember the due dates of the payments of bill %d: %w", b.ID, err)
		}
	}
	return moved, nil
}

// termsNow is the SQL of a hash that names the terms of account $1.
const termsNow = `(select md5(concat_ws('; ', (select string_agg(concat_ws(' ', t.promotion_id, coalesce(t.from_month::text, '-'), t.due_day, t.rate_bp, coalesce(t.payment_cents, -1),
			t.card_payment, coalesce(t.payoff_on::text, '-'), t.payoff_listed, t.payoff_order), ', ' order by t.promotion_id, t.from_month)
		from due_terms t where t.account_id = $1 and t.replaced_on is null),
	(select string_agg(concat_ws(' ', k.promotion_id, k.due_on, k.amount_cents), ', ' order by k.id) from past_payoffs k where k.account_id = $1))))`

// noteDetails remembers an account's locked bill, its split sp and its details was before a
// change of the details, for startOfDay. The due dates name their entries.
func (s *Service) noteDetails(ctx context.Context, tx pgx.Tx, b bills.Bill, sp splits.Split, was Details) error {
	if _, err := tx.Exec(ctx, `delete from changed_details where account_id = $1`, *b.AccountID); err != nil {
		return fmt.Errorf("forget bill %d before its details change: %w", b.ID, err)
	}
	if _, err := tx.Exec(ctx, `insert into changed_details (account_id, changed_on, links, dues, had, terms, state, split_from, details)
		select $1, $8, `+linksNow+`, (select coalesce(jsonb_agg(to_jsonb(d) || jsonb_build_object('entry', e.id)), '[]')
				from bill_dues d left join split_entries e on e.bill_due_id = d.id and e.deleted_at is null where d.bill_id = $7),
			(select coalesce(jsonb_agg(to_jsonb(p)), '[]') from `+hadNow+`), `+termsNow+`, '', $9, $10`,
		append(linkedArgs(b, takenOff{}, false), b.ID, s.today(), sp.FromOn, was)...); err != nil {
		return fmt.Errorf("remember bill %d before its details change: %w", b.ID, err)
	}
	return nil
}

// sameTerms reports whether an account has the terms that noteDetails remembered.
func sameTerms(ctx context.Context, q querier, accountID int64) (bool, error) {
	var same bool
	if err := q.QueryRow(ctx, `select exists (select 1 from changed_details where account_id = $1 and terms = `+termsNow+`)`, accountID).Scan(&same); err != nil {
		return false, fmt.Errorf("compare the terms of account %d: %w", accountID, err)
	}
	return same, nil
}

// detailsBefore returns what noteDetails remembered of a locked bill today, while nothing
// but the details changed since, else nil.
func (s *Service) detailsBefore(ctx context.Context, tx pgx.Tx, b bills.Bill) (*beforeDetails, error) {
	now, err := stateOf(ctx, tx, b, takenOff{}, false)
	if err != nil {
		return nil, err
	}
	var was beforeDetails
	err = tx.QueryRow(ctx, `select links, dues, had, split_from, details from changed_details where account_id = $1 and changed_on = $2 and state = $3`, *b.AccountID, s.today(), now).
		Scan(&was.links, &was.dues, &was.had, &was.splitFrom, &was.details)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read bill %d before its details changed: %w", b.ID, err)
	}
	return &was, nil
}

// bringDetailsBack brings the due dates, the payments and the split sp of an account's
// locked bill back to what noteDetails remembered. The due dates made since then go with
// their entries. Those removed since come back with theirs, split as they were. The caller
// brings the other entries in line.
func (s *Service) bringDetailsBack(ctx context.Context, tx pgx.Tx, actor money.PersonID, b bills.Bill, sp splits.Split, was beforeDetails) error {
	entries, err := collectIDs(ctx, tx, `select e.id from bill_dues d join split_entries e on e.bill_due_id = d.id and e.deleted_at is null
		where d.bill_id = $1 and not exists (select 1 from jsonb_populate_recordset(null::bill_dues, $2) was where was.id = d.id)`, b.ID, was.dues)
	if err != nil {
		return fmt.Errorf("read the new entries of bill %d: %w", b.ID, err)
	}
	for _, id := range slices.Sorted(maps.Keys(entries)) {
		if err := s.splits.RemoveEntry(ctx, tx, &actor, sp.GroupID, id); err != nil {
			return err
		}
	}
	const made = `(select d.id from bill_dues d where d.bill_id = $1 and not exists (select 1 from jsonb_populate_recordset(null::bill_dues, $2) was where was.id = d.id))`
	for _, sql := range []string{
		`update payment_links set bill_due_id = null where bill_due_id in ` + made,
		`delete from bill_dues where id in ` + made,
	} {
		if _, err := tx.Exec(ctx, sql, b.ID, was.dues); err != nil {
			return fmt.Errorf("remove the new due dates of bill %d: %w", b.ID, err)
		}
	}
	for _, sql := range []string{
		// Off their dates first, so two can change places.
		`update bill_dues d set scheduled_on = was.scheduled_on + interval '100 years' from jsonb_populate_recordset(null::bill_dues, $1) was
			where d.id = was.id and d.scheduled_on <> was.scheduled_on`,
		`update bill_dues d set scheduled_on = was.scheduled_on, due_on = was.due_on from jsonb_populate_recordset(null::bill_dues, $1) was
			where d.id = was.id and d.scheduled_on <> was.scheduled_on`,
	} {
		if _, err := tx.Exec(ctx, sql, was.dues); err != nil {
			return fmt.Errorf("bring the due dates of bill %d back: %w", b.ID, err)
		}
	}
	type restored struct{ Due, Entry int64 }
	rows, err := tx.Query(ctx, `with back as (insert into bill_dues select was.* from jsonb_populate_recordset(null::bill_dues, $1) was
			where not exists (select 1 from bill_dues d where d.id = was.id) returning id)
		select id, was.entry from back join jsonb_to_recordset($1) was(id bigint, entry bigint) using (id) where was.entry is not null order by id`, was.dues)
	if err != nil {
		return fmt.Errorf("bring the removed due dates of bill %d back: %w", b.ID, err)
	}
	removed, err := pgx.CollectRows(rows, pgx.RowToStructByPos[restored])
	if err != nil {
		return fmt.Errorf("bring the removed due dates of bill %d back: %w", b.ID, err)
	}
	for _, r := range removed {
		if err := s.splits.BringEntryBack(ctx, tx, sp.GroupID, r.Entry, r.Due); err != nil {
			return err
		}
	}
	if _, err := splits.StartOn(ctx, tx, sp, was.splitFrom); err != nil {
		return err
	}
	_, err = bringPaymentsBack(ctx, tx, b, was.beforeMark)
	return err
}

// noteDetailsAfter notes how a change of the details leaves the due dates and payments.
func noteDetailsAfter(ctx context.Context, tx pgx.Tx, b bills.Bill) error {
	now, err := stateOf(ctx, tx, b, takenOff{}, false)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update changed_details set state = $2 where account_id = $1`, *b.AccountID, now); err != nil {
		return fmt.Errorf("note bill %d after its details changed: %w", b.ID, err)
	}
	return nil
}

// undoneNow returns the due dates of an account's bill that a person marked or took a mark
// back from. Its value is true while the other one brings back what the payments paid.
func undoneNow(ctx context.Context, q querier, b bills.Bill) (map[handledKey]bool, error) {
	var out map[handledKey]bool
	rows := map[handledKey]string{} // the state to compare, "" once it cannot come back
	if err := collect(ctx, q, `select due_on, payoff, case when `+dueGone+` then '' else state end from undone_marks s where account_id = $1`, *b.AccountID, func(r pgx.Rows) error {
		var k handledKey
		var state string
		err := r.Scan(&k.on, &k.payoff, &state)
		rows[k] = state
		return err
	}); err != nil {
		return nil, fmt.Errorf("read the undone marks of bill %d: %w", b.ID, err)
	}
	if len(rows) == 0 {
		return out, nil
	}
	now, err := stateOf(ctx, q, b, takenOff{}, false)
	if err != nil {
		return nil, err
	}
	out = map[handledKey]bool{}
	for k, state := range rows {
		out[k] = state == now
	}
	return out, nil
}

// movable marks the amounts due whose mark would let a payment count for another one, as
// DueFor and accountDues offer it. They are past and paid. Someone took their mark back, or
// another one is overdue: a payment made some days late is no reason to offer it. items are
// those of the account, links its payments, counts the days whose payments count toward
// each item, and undone what undoneNow returns. It leaves out the due dates
// that a group shares.
func movable(items []Due, counts []payWindow, links []paymentLink, undone map[handledKey]bool, today time.Time) {
	for i := range items {
		d := &items[i]
		if d.shared || d.Handled || !d.Covered || d.OnFinanceDay || !d.DueOn.Before(today) {
			continue
		}
		same, was := undone[keyOf(d.DueOn, DueItem{Payoff: d.Payoff, PromotionID: d.PromotionID})]
		d.Movable = same || (was || slices.ContainsFunc(items, func(o Due) bool { return o.Overdue && !o.shared })) && frees(items, counts, links, i)
	}
}

// frees reports whether the other items get more of the payments links once items[i] is
// marked. counts are the days whose payments count toward each item.
func frees(items []Due, counts []payWindow, links []paymentLink, i int) bool {
	others := func(marked bool) (sum money.Cents) {
		left, items := slices.Clone(links), slices.Clone(items)
		for j := range items {
			d := &items[j]
			d.Paid, d.counted = 0, nil
		}
		for _, j := range byOrder(items) {
			d := items[j]
			if d.shared || d.Handled || marked && j == i {
				continue
			}
			for k := range left {
				if left[k].dueID == 0 && left[k].amount > 0 && d.Amount > 0 && counts[j].has(left[k].on) {
					take := min(left[k].amount, d.Amount)
					d.Amount -= take
					left[k].amount -= take
					if j != i {
						sum += take
					}
				}
			}
		}
		return sum
	}
	return others(true) > others(false)
}

func paidLinks(pays []accountPayment) []paymentLink {
	links := make([]paymentLink, len(pays))
	for i, l := range pays {
		links[i] = l.paymentLink
	}
	return links
}

// checkFrees refuses a mark on an account's regular payment due on on that would change
// nothing: it is paid, and its payments count for no other one without it. Its owner and
// the actor can have other finance days, so the mark can have an effect for either. Right
// after an undo the same mark is allowed.
func (s *Service) checkFrees(ctx context.Context, q querier, a dueAccount, actor money.PersonID, on time.Time) error {
	b, sp, ok, err := accountBill(ctx, q, a.id)
	if err != nil {
		return err
	}
	if !ok {
		sp = nil
	}
	det, err := readDetails(ctx, q, a.id)
	if err != nil {
		return err
	}
	pays, err := accountPayments(ctx, q, a.id, groupOf(sp))
	if err != nil {
		return err
	}
	viewers := []money.PersonID{actor}
	if ok {
		viewers = append(viewers, b.Owner)
		undone, err := undoneNow(ctx, q, b)
		if err != nil || undone[keyOf(on, DueItem{})] {
			return err
		}
	}
	for _, who := range viewers {
		days, err := financeDaysOf(ctx, q, who)
		if err != nil {
			return err
		}
		items, err := allDueItems(ctx, q, a, days, s.today())
		if err != nil {
			return err
		}
		i := slices.IndexFunc(items, func(d Due) bool { return d.DueOn.Equal(on) && !d.Payoff && !d.OnFinanceDay })
		if i < 0 || !items[i].Covered || frees(items, windows(items, days, det), paidLinks(pays), i) {
			return nil
		}
	}
	return &ConflictError{Reason: reasonMarkPaid}
}

// movableDues returns the stored due dates of an account's bill that movable marks among
// those that its running split covers.
func (p accountPlan) movableDues(pays []accountPayment, undone map[handledKey]bool, today time.Time) []int64 {
	var out []int64
	overdue := slices.ContainsFunc(p.dues, func(d splitDue) bool { return d.takes() && d.open() && d.On.Before(today) })
	for i, d := range p.dues {
		if !d.takes() || d.ID == 0 || !d.paidUp() || !d.On.Before(today) {
			continue
		}
		same, was := undone[keyOf(d.On, DueItem{Payoff: d.payoff})]
		if same {
			out = append(out, d.ID)
			continue
		}
		// Most are paid on time: no other due date can take their payments.
		late := (was || overdue) && slices.ContainsFunc(pays, func(l accountPayment) bool {
			return l.dueID == d.ID && slices.ContainsFunc(p.dues, func(o splitDue) bool {
				return o.takes() && o.ID != d.ID && (!l.on.Before(o.start) || slices.ContainsFunc(l.had, func(h hadDue) bool { return h.due == o.ID }))
			})
		})
		if late && len(p.off(i, pays)) > 0 {
			out = append(out, d.ID)
		}
	}
	return out
}

// markMovable fills in Movable of an account's amounts due, as a viewer with the finance
// days days has them. It says that a due date which is past and paid can be marked Paid
// another way: its payment then counts for another one, or an undo has just given it the
// payment. See movable.
func (s *Service) markMovable(ctx context.Context, q querier, a dueAccount, items []Due, days financeday.Days) error {
	today := s.today()
	if !slices.ContainsFunc(items, func(d Due) bool {
		return d.Covered && !d.Handled && !d.Settled && !d.OnFinanceDay && d.DueOn.Before(today)
	}) {
		return nil
	}
	b, sp, ok, err := accountBill(ctx, q, a.id)
	if err != nil {
		return err
	}
	if !ok {
		sp = nil
	}
	pays, err := accountPayments(ctx, q, a.id, groupOf(sp))
	if err != nil {
		return err
	}
	det, err := readDetails(ctx, q, a.id)
	if err != nil {
		return err
	}
	var undone map[handledKey]bool
	if ok {
		if undone, err = undoneNow(ctx, q, b); err != nil {
			return err
		}
	}
	movable(items, windows(items, days, det), paidLinks(pays), undone, today)
	if sp == nil || !slices.ContainsFunc(items, func(d Due) bool { return d.shared && d.Covered && !d.Handled && !d.Settled && d.DueOn.Before(today) }) {
		return nil
	}
	if days, err = financeDaysOf(ctx, q, sp.Payer); err != nil {
		return err
	}
	p, err := s.planAccount(ctx, q, b, sp, days, today.AddDate(0, 0, splitHorizon))
	if err != nil {
		return err
	}
	can := p.movableDues(pays, undone, today)
	for i := range items {
		items[i].Movable = items[i].Movable || items[i].dueID != 0 && slices.Contains(can, items[i].dueID)
	}
	return nil
}

// PaymentMove is a payment that an undo of Paid another way makes count for other due
// dates.
type PaymentMove struct {
	On     time.Time
	Amount money.Cents
	Yours  bool        // the viewer made it
	For    []time.Time // the due dates it then counts for, oldest first
}

// PreviewUnmark returns the payments that UnmarkHandled would move, oldest first. It
// changes nothing, and has the errors of UnmarkHandled.
func (s *Service) PreviewUnmark(ctx context.Context, actor money.PersonID, accountID int64, dueOn time.Time, item DueItem) ([]PaymentMove, error) {
	out := []PaymentMove{}
	undo := errors.New("only a preview")
	err := s.writePaying(ctx, actor, accountID, RightsEdit, func(tx pgx.Tx, _ Rights) error {
		before, err := s.paidDates(ctx, tx, actor, accountID)
		if err != nil {
			return err
		}
		if err := s.unmark(ctx, tx, actor, accountID, months.DateOf(dueOn), item); err != nil {
			return err
		}
		after, err := s.paidDates(ctx, tx, actor, accountID)
		if err != nil {
			return err
		}
		for id, m := range after {
			if !slices.EqualFunc(before[id].For, m.For, time.Time.Equal) {
				out = append(out, m)
			}
		}
		return undo
	})
	if err != nil && !errors.Is(err, undo) {
		return nil, err
	}
	slices.SortFunc(out, func(a, b PaymentMove) int {
		return cmp.Or(a.On.Compare(b.On), slices.CompareFunc(a.For, b.For, time.Time.Compare), cmp.Compare(a.Amount, b.Amount))
	})
	return out, nil
}

// paidDates returns the payments of an account by link, each with the due dates it counts
// for, as the actor's finance days have them.
func (s *Service) paidDates(ctx context.Context, q querier, actor money.PersonID, accountID int64) (map[int64]PaymentMove, error) {
	pays, err := accountPayments(ctx, q, accountID, 0)
	if err != nil {
		return nil, err
	}
	days, err := financeDaysOf(ctx, q, actor)
	if err != nil {
		return nil, err
	}
	a, err := s.readDueAccount(ctx, q, accountID)
	if err != nil {
		return nil, err
	}
	items, err := dueItems(ctx, q, a, days, s.today())
	if err != nil {
		return nil, err
	}
	dates := map[int64]time.Time{}
	if b, _, ok, err := accountBill(ctx, q, accountID); err != nil {
		return nil, err
	} else if ok {
		if err := collect(ctx, q, `select id, due_on from bill_dues where bill_id = $1`, b.ID, func(r pgx.Rows) error {
			var id int64
			var on time.Time
			err := r.Scan(&id, &on)
			dates[id] = on
			return err
		}); err != nil {
			return nil, fmt.Errorf("read the due dates of bill %d: %w", b.ID, err)
		}
	}
	out := make(map[int64]PaymentMove, len(pays))
	for _, l := range pays {
		m := PaymentMove{On: l.on, Amount: l.amount, Yours: l.payer == int64(actor)}
		if on, ok := dates[l.dueID]; ok {
			m.For = []time.Time{on}
		}
		out[l.id] = m
	}
	for _, d := range items {
		for _, c := range d.counted {
			if m, ok := out[c.id]; ok && !c.onWay && c.dueID == 0 {
				m.For = append(m.For, d.DueOn)
				out[c.id] = m
			}
		}
	}
	return out, nil
}
