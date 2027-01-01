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
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

// accountPayment is a payment of an account whose bill a group splits. Its dueID is
// the stored due date it names, 0 for none, and had those it has named so far, the
// latest first.
type accountPayment struct {
	payer   int64 // the owner of the account it is from, or unknownPayer
	inGroup bool  // the payer is known and in the group
	had     []hadDue
	paymentLink
}

// unknownPayer is the payer of a payment when nobody knows who made it: its account was
// removed before myFi kept that. It is nobody else's payment.
const unknownPayer int64 = -1

// How a payment got a due date.
const (
	gotLinked = "linked"   // a person linked it
	gotFree   = "free"     // it counted for nobody, and the due date came free
	gotMoved  = "moved"    // it had another due date, and other payments changed
	unlinked  = "unlinked" // a person unlinked it from this one
)

// hadDue is a due date that a payment names or has named.
type hadDue struct {
	due int64
	seq int64  // when it got it or was unlinked from it, higher for later
	how string // gotLinked, gotFree, gotMoved or unlinked
}

// named returns when the payment got the due date it names, and how.
func (l accountPayment) named() hadDue {
	for _, h := range l.had {
		if h.due == l.dueID {
			return h
		}
	}
	return hadDue{due: l.dueID, how: gotLinked}
}

// accountPayments returns the payments of an account by date, and those of one date
// by transaction. group is the one that splits its bill. One that counts for 0, since
// nobody knows what arrived, pays no due date and is left out. A payment's had are the
// due dates of this account's bill only: what it paid of another bill stays there.
func accountPayments(ctx context.Context, q querier, accountID, group int64) ([]accountPayment, error) {
	rows, err := q.Query(ctx, `select l.id, coalesce(l.payer_id, $3),
			exists (select 1 from group_members m where m.group_id = $2 and m.person_id = l.payer_id),
			l.snap_posted_on, l.counted_cents, coalesce(l.bill_due_id, 0),
			coalesce(h.dues, '{}'), coalesce(h.seqs, '{}'), coalesce(h.how, '{}')
		from payment_links l left join transactions t on t.id = l.transaction_id
		left join lateral (select array_agg(p.bill_due_id order by p.seq desc) as dues, array_agg(p.seq order by p.seq desc) as seqs,
				array_agg(p.how order by p.seq desc) as how
			from payment_dues p join bill_dues d on d.id = p.bill_due_id join bills b on b.id = d.bill_id
			where p.transaction_id = l.transaction_id and b.account_id = l.target_account_id) h on true
		where l.target_account_id = $1 and l.counted_cents > 0 and (t.id is null or t.source <> 'expected')
		order by l.snap_posted_on, l.transaction_id, l.id`, accountID, group, unknownPayer)
	if err != nil {
		return nil, fmt.Errorf("list the payments of account %d: %w", accountID, err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (accountPayment, error) {
		var l accountPayment
		var dues, seqs []int64
		var how []string
		err := r.Scan(&l.id, &l.payer, &l.inGroup, &l.on, &l.amount, &l.dueID, &dues, &seqs, &how)
		for i, due := range dues {
			l.had = append(l.had, hadDue{due: due, seq: seqs[i], how: how[i]})
		}
		return l, err
	})
	if err != nil {
		return nil, fmt.Errorf("list the payments of account %d: %w", accountID, err)
	}
	return out, nil
}

// paySplit gives the new payment linkID of a locked account to the due date it
// pays, when a group splits the account's payment.
func (s *Service) paySplit(ctx context.Context, tx pgx.Tx, actor money.PersonID, accountID, linkID int64) error {
	b, sp, ok, err := accountBill(ctx, tx, accountID)
	if err != nil || !ok || sp == nil {
		return err
	}
	var payTx int64
	var again bool
	if err := tx.QueryRow(ctx, `select coalesce(l.transaction_id, 0), exists (select 1 from account_history h
			where h.account_id = l.target_account_id and h.action = $2 and h.before->>'kind' = $3 and h.before->>'transactionId' = l.transaction_id::text)
		from payment_links l where l.id = $1`, linkID, ActionUnlink, linkPayment).Scan(&payTx, &again); err != nil {
		return fmt.Errorf("read payment %d: %w", linkID, err)
	}
	if err := stillAsLeft(ctx, tx, b, takenOff{tx: payTx}, false); err != nil {
		return err
	}
	if err := linkedByPerson(ctx, tx, b, payTx); err != nil {
		return err
	}
	if err := rememberPaid(ctx, tx, b, takenOff{tx: payTx}, false); err != nil {
		return err
	}
	back, err := s.giveAsBefore(ctx, tx, &actor, b, sp)
	if err != nil {
		return err
	}
	if !back {
		if err := s.givePayments(ctx, tx, &actor, b, sp, change{added: linkID, again: again}); err != nil {
			return err
		}
	}
	// Only the next link takes back the due date that a payment was unlinked from. The
	// due date that the payment has now, it has by a person's link, also when it got that
	// one free before. Both are about this account's bill: a due date of another bill that
	// the payment was unlinked from still waits for it.
	if _, err := tx.Exec(ctx, `update payment_dues p set how = $2 from bill_dues d where p.transaction_id = $1 and d.id = p.bill_due_id and d.bill_id = $5
		and (p.how = $3 or p.bill_due_id = (select l.bill_due_id from payment_links l where l.id = $4))`, payTx, gotLinked, unlinked, linkID, b.ID); err != nil {
		return fmt.Errorf("end the wait of payment %d for its due date: %w", payTx, err)
	}
	return leaveAs(ctx, tx, b)
}

// linkedByPerson notes, in what the payments of an account's bill paid before, that a
// person linked the payment payTx since. A payment that was not unlinked since then is
// new to all of it: the payments no longer are the same, so all of it is forgotten.
func linkedByPerson(ctx context.Context, tx pgx.Tx, b bills.Bill, payTx int64) error {
	const has = `exists (select 1 from jsonb_array_elements(s.links) e where (e->>'transaction_id')::bigint = $2)`
	if _, err := tx.Exec(ctx, `delete from payment_states where account_id = $1
		and not exists (select 1 from payment_states s where s.account_id = $1 and `+has+`)`, *b.AccountID, payTx); err != nil {
		return fmt.Errorf("forget the payments of bill %d: %w", b.ID, err)
	}
	if _, err := tx.Exec(ctx, `update payment_states s set links = (select jsonb_agg(case when (e->>'transaction_id')::bigint = $2
			then e || jsonb_build_object('how', $3::text) else e end) from jsonb_array_elements(s.links) e)
		where s.account_id = $1 and `+has, *b.AccountID, payTx, gotLinked); err != nil {
		return fmt.Errorf("note the link of payment %d: %w", payTx, err)
	}
	return nil
}

// change is why the payments of an account are given out again: a payment was linked,
// or one was unlinked or corrected.
type change struct {
	added int64 // the payment just linked, 0 for none
	again bool  // it was linked to this account before

	marked int64   // the due date just marked Paid another way, 0 for none
	off    []int64 // the payments that the mark took off it
}

// how returns how the payment l gets another due date after the change: free when it
// counted for nobody or had its due date free, else moved.
func (c change) how(l accountPayment) string {
	if slices.Contains(c.off, l.id) {
		l.dueID = c.marked
	}
	if l.dueID == 0 || l.named().how == gotFree {
		return gotFree
	}
	return gotMoved
}

// takenOff is a payment that was just unlinked from an account.
type takenOff struct {
	tx, due int64 // due is the one it named, 0 for none
	on      time.Time
	amount  money.Cents
}

// The payments linked to account $1 as rows of (tx, id, day, cents, due). tx is linkKey.
// The payment $2 is left out, or it is added with $3 to $5 when $6 is set.
const linkedRows = `(select ` + linkKey + ` as tx, l.id, l.snap_posted_on as day, l.counted_cents as cents, l.bill_due_id as due
		from payment_links l where l.target_account_id = $1 and l.transaction_id is distinct from $2
	union all select $2::bigint, 0, $3::date, $4::bigint, nullif($5::bigint, 0) where $6::boolean)`

// linkKey is the SQL that names the payment l: its transaction, or once that is gone the
// link itself, which nobody can unlink and link again any more.
const linkKey = `coalesce(l.transaction_id, -l.id)`

// linkedArgs are the arguments of linkedRows.
func linkedArgs(b bills.Bill, p takenOff, was bool) []any {
	return []any{*b.AccountID, p.tx, p.on, int64(p.amount), p.due, was}
}

// stateOf returns the running split, due dates and payments of an account's bill b as one
// text to compare. It has all that a person can set on them: how the bill and each due date
// are split. The payer of a due date is the one a person gave it, whoever pays it. The
// payment p is left out, or with was set it counts as still linked.
func stateOf(ctx context.Context, q querier, b bills.Bill, p takenOff, was bool) (string, error) {
	var out string
	if err := q.QueryRow(ctx, `select concat((select `+bills.NameSQL+` from bills b where b.id = $7), '; ',
			(select concat_ws(' ', s.id, s.from_on, s.bill_type_id, s.payer_id,
					(select string_agg(concat_ws(':', p.person_id, p.bp), '/' order by p.person_id) from bill_split_portions p where p.split_id = s.id))
				from bill_splits s where s.bill_id = $7 and s.ended_on is null), '; ',
			(select string_agg(concat_ws(' ', d.id, d.scheduled_on, d.due_on, d.expected_cents, d.owed_cents, d.closed_at is not null, d.deleted_at is not null, d.unshared,
					e.group_id, e.bill_type_id, coalesce(e.payer_before_id, e.payer_id),
					(select string_agg(concat_ws(':', p.person_id, p.bp), '/' order by p.person_id) from split_entry_portions p where p.entry_id = e.id),
					exists (select 1 from settled_months m where m.group_id = e.group_id and m.month = e.month)), ', ' order by d.id)
				from bill_dues d left join split_entries e on e.bill_due_id = d.id and e.deleted_at is null where d.bill_id = $7),
			'; ', (select string_agg(concat_ws(' ', l.tx, l.day, l.cents, coalesce(l.due, 0)), ', ' order by l.tx, l.id) from `+linkedRows+` l))`,
		append(linkedArgs(b, p, was), b.ID)...).Scan(&out); err != nil {
		return "", fmt.Errorf("read the due dates and payments of bill %d: %w", b.ID, err)
	}
	return out, nil
}

// stillAsLeft forgets what the payments of an account's bill paid before, unless the
// due dates and payments are as the last link or unlink left them. The payment p was
// linked or, with was set, unlinked since.
func stillAsLeft(ctx context.Context, tx pgx.Tx, b bills.Bill, p takenOff, was bool) error {
	now, err := stateOf(ctx, tx, b, p, was)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `delete from payment_states where account_id = $1 and state <> $2`, *b.AccountID, now); err != nil {
		return fmt.Errorf("forget the payments of bill %d: %w", b.ID, err)
	}
	return nil
}

// leaveAs notes how a link or an unlink leaves the due dates and payments of an
// account's bill.
func leaveAs(ctx context.Context, tx pgx.Tx, b bills.Bill) error {
	now, err := stateOf(ctx, tx, b, takenOff{}, false)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update payment_states set state = $2 where account_id = $1`, *b.AccountID, now); err != nil {
		return fmt.Errorf("note the payments of bill %d: %w", b.ID, err)
	}
	return nil
}

// The hash that names the payments in linkedRows.
const linkedHash = `(select md5(coalesce(string_agg(concat_ws(' ', l.tx, l.day, l.cents), ', ' order by l.tx), '')) from ` + linkedRows + ` l)`

// rememberPaid remembers for giveAsBefore what the payments of an account's locked bill pay
// now: those without p, or with was set those with it.
func rememberPaid(ctx context.Context, tx pgx.Tx, b bills.Bill, p takenOff, was bool) error {
	if _, err := tx.Exec(ctx, `insert into payment_states (account_id, payments, links, dues, state)
		select $1, `+linkedHash+`, `+linksNow+`, `+duesNow+`, ''
		on conflict (account_id, payments) do update set links = excluded.links, dues = excluded.dues`,
		append(linkedArgs(b, p, was), b.ID)...); err != nil {
		return fmt.Errorf("remember the payments of bill %d: %w", b.ID, err)
	}
	return nil
}

// giveWithout gives the payments of a locked account out again after p was unlinked. It
// remembers how everything was before, for giveAsBefore.
func (s *Service) giveWithout(ctx context.Context, tx pgx.Tx, actor *money.PersonID, b bills.Bill, sp *splits.Split, p takenOff) error {
	if err := stillAsLeft(ctx, tx, b, p, true); err != nil {
		return err
	}
	if err := rememberPaid(ctx, tx, b, p, true); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update payment_dues set seq = default, how = $3 where transaction_id = $1 and bill_due_id = $2`, p.tx, p.due, unlinked); err != nil {
		return fmt.Errorf("remember what payment %d was unlinked from: %w", p.tx, err)
	}
	back, err := s.giveAsBefore(ctx, tx, actor, b, sp)
	if err != nil {
		return err
	}
	if !back {
		if err := s.givePayments(ctx, tx, actor, b, sp, change{}); err != nil {
			return err
		}
	}
	return leaveAs(ctx, tx, b)
}

// giveAsBefore brings a locked account back to how it was when the same payments were
// linked before, if only links and unlinks changed it since. So payments that are
// linked and unlinked again, in any order, pay what they paid, and the due dates have
// the amounts they had. done reports whether it did.
func (s *Service) giveAsBefore(ctx context.Context, tx pgx.Tx, actor *money.PersonID, b bills.Bill, sp *splits.Split) (done bool, err error) {
	var was paidBefore
	var gone bool
	err = tx.QueryRow(ctx, `select s.links, s.dues, `+dueGone+`
		from payment_states s where s.account_id = $1 and s.payments = `+linkedHash,
		linkedArgs(b, takenOff{}, false)...).Scan(&was.links, &was.dues, &gone)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && gone {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read what the payments of bill %d paid before: %w", b.ID, err)
	}
	moved, err := bringBack(ctx, tx, b, was)
	if err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `insert into payment_dues (transaction_id, bill_due_id, how)
		select was.transaction_id, was.bill_due_id, was.how from jsonb_to_recordset($1) was(transaction_id bigint, bill_due_id bigint, how text)
		where was.transaction_id = any($2) and was.transaction_id > 0 and was.bill_due_id is not null
		on conflict (transaction_id, bill_due_id) do update set seq = default, how = excluded.how`, was.links, moved); err != nil {
		return false, fmt.Errorf("remember the due dates of the payments of bill %d: %w", b.ID, err)
	}
	if _, err := tx.Exec(ctx, `update payment_dues p set how = was.how from jsonb_to_recordset($1) was(transaction_id bigint, bill_due_id bigint, how text)
		where p.transaction_id = was.transaction_id and p.bill_due_id = was.bill_due_id`, was.links); err != nil {
		return false, fmt.Errorf("remember how the payments of bill %d got their due dates: %w", b.ID, err)
	}
	return true, s.syncMoved(ctx, tx, actor, b, sp, moved)
}

// paidBefore is what the payments of an account's bill paid at one time. links are the
// payments, each with its due date and how it got it, and dues the rows of bill_dues.
type paidBefore struct{ links, dues []byte }

// The SQL that selects links and dues of paidBefore from linkedRows, with the bill as $7.
const (
	linksNow = `(select coalesce(jsonb_agg(jsonb_build_object('transaction_id', l.tx, 'bill_due_id', l.due, 'how', coalesce(p.how, 'linked'))), '[]')
			from ` + linkedRows + ` l left join payment_dues p on p.transaction_id = l.tx and p.bill_due_id = l.due)`
	duesNow = `(select coalesce(jsonb_agg(to_jsonb(d)), '[]') from bill_dues d where d.bill_id = $7)`
)

// dueGone is the SQL test that a payment in the links of the remembered row s paid a due
// date that was removed since and cannot come back, so neither can the row's state: the
// running split does not cover it, or another one has its place.
const dueGone = `exists (select 1 from jsonb_to_recordset(s.links) l(bill_due_id bigint)
	left join jsonb_populate_recordset(null::bill_dues, s.dues) was on was.id = l.bill_due_id
	where l.bill_due_id is not null and not exists (select 1 from bill_dues d where d.id = l.bill_due_id)
		and (not exists (select 1 from bill_splits r where r.bill_id = was.bill_id and r.ended_on is null and r.from_on <= was.scheduled_on)
			or exists (select 1 from bill_dues d where d.bill_id = was.bill_id and d.scheduled_on = was.scheduled_on)))`

// bringBack gives the due dates of an account's locked bill the amounts they had, and its
// payments the due dates they had. It returns the payments that this moves, by linkKey.
func bringBack(ctx context.Context, tx pgx.Tx, b bills.Bill, was paidBefore) ([]int64, error) {
	// A paid due date that is not in the details any more goes with its last payment.
	if _, err := tx.Exec(ctx, `insert into bill_dues select was.* from jsonb_populate_recordset(null::bill_dues, $1) was
		where not exists (select 1 from bill_dues d where d.id = was.id)
			and exists (select 1 from jsonb_to_recordset($2) l(bill_due_id bigint) where l.bill_due_id = was.id)`, was.dues, was.links); err != nil {
		return nil, fmt.Errorf("bring the removed due dates of bill %d back: %w", b.ID, err)
	}
	if _, err := tx.Exec(ctx, `update bill_dues d set expected_cents = was.expected_cents, actual_cents = was.actual_cents, name = was.name, deleted_at = was.deleted_at,
			highest_cents = was.highest_cents, highest_on = was.highest_on, unraised_cents = was.unraised_cents, lower_on = was.lower_on, higher_on = was.higher_on,
			owed_cents = was.owed_cents
		from jsonb_populate_recordset(null::bill_dues, $1) was where d.id = was.id`, was.dues); err != nil {
		return nil, fmt.Errorf("bring the due dates of bill %d back: %w", b.ID, err)
	}
	// One made since then has no share to keep, so the plan can end it.
	if _, err := tx.Exec(ctx, `update bill_dues d set highest_cents = null, highest_on = null, unraised_cents = null, lower_on = null, higher_on = null
		where d.bill_id = $1 and not exists (select 1 from jsonb_populate_recordset(null::bill_dues, $2) was where was.id = d.id)`, b.ID, was.dues); err != nil {
		return nil, fmt.Errorf("clear the new due dates of bill %d: %w", b.ID, err)
	}
	moved, err := collectIDs(ctx, tx, `update payment_links l set bill_due_id = was.bill_due_id
		from jsonb_to_recordset($2) was(transaction_id bigint, bill_due_id bigint)
		where l.target_account_id = $1 and `+linkKey+` = was.transaction_id and l.bill_due_id is distinct from was.bill_due_id
		returning `+linkKey, *b.AccountID, was.links)
	if err != nil {
		return nil, fmt.Errorf("bring the payments of bill %d back: %w", b.ID, err)
	}
	return slices.Collect(maps.Keys(moved)), nil
}

// syncMoved is syncSplit after the payments moved, by linkKey, got other due dates.
func (s *Service) syncMoved(ctx context.Context, tx pgx.Tx, actor *money.PersonID, b bills.Bill, sp *splits.Split, moved []int64) error {
	paid, err := collectIDs(ctx, tx, `select l.bill_due_id from payment_links l where l.target_account_id = $1 and `+linkKey+` = any($2) and l.bill_due_id is not null`,
		*b.AccountID, moved)
	if err != nil {
		return fmt.Errorf("read what the payments of bill %d pay: %w", b.ID, err)
	}
	return s.syncSplit(ctx, tx, actor, b, sp, slices.Collect(maps.Keys(paid))...)
}

// givePayments gives the payments of a locked account to the due dates of its
// running split sp, and brings the entries in line. It runs after each link, unlink and
// correction. actor is nil when no person made the change.
//
// A payment goes whole to the oldest due date that is not paid in full and counts
// payments of its day. With none open, it goes to the oldest one that the balance
// lowered or ended, if it raises that one again. One that no due date can take names
// none. accountPlan.giveOut says when a payment that has a due date gets another.
//
// It first brings the due dates in line with the account, so the payments meet the
// amounts due as they are now.
func (s *Service) givePayments(ctx context.Context, tx pgx.Tx, actor *money.PersonID, b bills.Bill, sp *splits.Split, why change) error {
	if _, err := s.syncDues(ctx, tx, actor, b, sp); err != nil {
		return err
	}
	free, moved := []int64{}, []int64{}
	if err := s.placePayments(ctx, tx, actor, b, sp, func(p accountPlan) (map[int64]int, error) {
		pays, err := accountPayments(ctx, tx, *b.AccountID, sp.GroupID)
		if err != nil {
			return nil, err
		}
		out, err := p.giveAll(pays, why)
		for _, l := range pays {
			switch i, ok := out[l.id]; {
			case !ok || i < 0 || l.id == why.added:
			case why.how(l) == gotFree:
				free = append(free, l.id)
			default:
				moved = append(moved, l.id)
			}
		}
		return out, err
	}); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update payment_dues p set how = case when l.id = any($1::bigint[]) then $3 else $4 end from payment_links l
		where l.id = any($1::bigint[] || $2::bigint[]) and p.transaction_id = l.transaction_id and p.bill_due_id = l.bill_due_id`, free, moved, gotFree, gotMoved); err != nil {
		return fmt.Errorf("note how the payments of bill %d got their due dates: %w", b.ID, err)
	}
	return nil
}

// giveAll releases the payments and gives them out. One that counts for an amount due nobody
// shares goes to a shared due date instead when that takes more of it.
func (p accountPlan) giveAll(pays []accountPayment, why change) (placed, error) {
	dues := slices.Clone(p.dues)
	var shared []int64
	for {
		out, err := p.giveOut(p.release(slices.Clone(pays), why.added, shared), why)
		if err != nil {
			return nil, err
		}
		if i, ok := out[why.added]; why.added != 0 && (!ok || i < 0) {
			// It pays an amount due nobody shares, or none. A later payment that paid that one
			// before is free now.
			why = change{}
		} else {
			more := placed{}
			p.giveMore(slices.DeleteFunc(slices.Clone(pays), func(l accountPayment) bool {
				i, ok := out[l.id]
				return ok && i >= 0 || !ok && l.dueID != 0 || !l.inGroup || slices.Contains(shared, l.id)
			}), more, false)
			if len(more) == 0 {
				return out, nil
			}
			shared = slices.AppendSeq(shared, maps.Keys(more))
		}
		copy(p.dues, dues)
	}
}

// placed is the index of the due date that each payment is given to, by the payment's
// ID, -1 for none.
type placed map[int64]int

// giveOut gives out the payments, and returns those that change. Each payment keeps
// the due date it has. Three things change that:
//
//   - The payment just linked gets a due date: see add.
//   - One without a due date goes to the oldest one open to it. It passes by a due date
//     that another person pays: see fill.
//   - All go by date, when nobody has less that way: see byDate.
//
// So a payment counts for nobody only when no due date is open to it. What a person's
// payments pay gets less only by what that person's own unlink or correction takes
// away. One thing more can take from it: a payment that is linked again takes its due
// date back from one that got it free. See add and giveBack.
func (p accountPlan) giveOut(pays []accountPayment, why change) (placed, error) {
	slices.SortStableFunc(pays, func(a, b accountPayment) int { return a.on.Compare(b.on) })
	p.pays = p.sinceFirst(pays)
	was := placed{}
	for _, l := range pays {
		was[l.id] = -1
		if l.dueID != 0 {
			was[l.id] = slices.IndexFunc(p.dues, func(d splitDue) bool { return d.ID == l.dueID })
		}
	}
	start := slices.Clone(p.dues)
	out := was
	if i := slices.IndexFunc(pays, func(l accountPayment) bool { return l.id == why.added }); i >= 0 {
		var err error
		if out, err = p.add(start, pays, was, pays[i], why.again); err != nil {
			return nil, err
		}
	}
	out = p.arrange(start, pays, out)
	p.put(start, pays, out)
	maps.DeleteFunc(out, func(id int64, i int) bool {
		return i == was[id] && (i < 0 || p.dues[i].ID != 0)
	})
	return out, nil
}

// sinceFirst returns the payments since the ones of the first shared due date count.
func (p accountPlan) sinceFirst(pays []accountPayment) []accountPayment {
	var first *time.Time
	for _, d := range p.dues {
		if d.covered && (first == nil || d.start.Before(*first)) {
			first = &d.start
		}
	}
	if first == nil {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(pays), func(l accountPayment) bool { return l.on.Before(*first) })
}

// arrange gives the payments without a due date in at to those still open, and all out
// by date, until nothing changes. A payment that going by date leaves without a due
// date gets one that is still open in the end.
func (p accountPlan) arrange(start []splitDue, pays []accountPayment, at placed) placed {
	for range len(pays) + 1 {
		at = p.fill(start, pays, at)
		next := at
		if got := p.byDate(start, pays, at, 0); got != nil {
			next = got
		}
		for _, l := range pays {
			if next[l.id] >= 0 {
				continue
			}
			if got := p.byDate(start, pays, next, l.id); got != nil && got[l.id] >= 0 {
				next = got
				break
			}
		}
		if maps.Equal(next, at) {
			break
		}
		at = next
	}
	return p.fill(start, pays, at)
}

// add gives the payment l, which was just linked, a due date beside those in at. One
// that was unlinked from a due date gets that one back if it can: see giveBack. Nobody
// has less for that than before the link. Its own payer has no less in total or in due
// dates that are paid in full. Each other person has no less in total, but for what
// their payments paid that got a due date free and give it back now. Else all go by
// date with it, when nobody has less that way than before the link: see byDate. Else
// each stays, and it goes to the oldest due date open to it. When another person pays
// that one, it is refused, unless again says that it was linked to the account before:
// then it passes that due date by, as fill has it.
func (p accountPlan) add(start []splitDue, pays []accountPayment, at placed, l accountPayment, again bool) (placed, error) {
	if i := slices.IndexFunc(l.had, func(h hadDue) bool { return h.how == unlinked }); i >= 0 {
		if got := p.giveBack(start, pays, at, l, l.had[i].due, l.had[i].seq); got != nil {
			// A payment that moved here and does not go back must find another due date. Else
			// all stay, and l goes like a new payment.
			after := p.arrange(start, pays, got)
			lost := slices.ContainsFunc(pays, func(o accountPayment) bool { return got[o.id] < 0 && after[o.id] < 0 && o.named().how == gotMoved })
			now := p.credits(start, pays, after)
			full := p.paidInFull(l.payer)
			// What a payment paid that got its due date free, and gives it back now, does not
			// count as its payer's.
			firm := maps.Clone(at)
			for _, o := range pays {
				if o.named().how == gotFree && got[o.id] < 0 && after[o.id] != at[o.id] {
					firm[o.id] = -1
				}
			}
			for who, was := range p.credits(start, pays, firm) {
				lost = lost || who != l.payer && now[who] < was
			}
			was := p.credits(start, pays, at)[l.payer]
			if !lost && now[l.payer] >= was && full >= p.paidInFull(l.payer) {
				return got, nil
			}
		}
	}
	if got := p.byDate(start, pays, at, l.id); got != nil && got[l.id] >= 0 {
		return got, nil
	}
	p.put(start, pays, at)
	i, refused := p.target(l, true)
	if refused && !again {
		return nil, &ConflictError{Reason: splits.ReasonOneOwner}
	}
	out := maps.Clone(at)
	if !refused {
		out[l.id] = i
	}
	return out, nil
}

// put starts the due dates over from start, with the payments on those at has.
func (p accountPlan) put(start []splitDue, pays []accountPayment, at placed) {
	copy(p.dues, start)
	for i := range p.dues {
		p.dues[i].given = slices.Clip(p.dues[i].given)
	}
	for _, l := range pays {
		if i := at[l.id]; i >= 0 {
			p.take(i, l)
		}
	}
}

// fill gives the payments without a due date in at to those still open.
func (p accountPlan) fill(start []splitDue, pays []accountPayment, at placed) placed {
	p.put(start, pays, at)
	out := maps.Clone(at)
	got, _ := p.give(slices.DeleteFunc(slices.Clone(pays), func(l accountPayment) bool { return at[l.id] >= 0 }), false)
	maps.Copy(out, got)
	return out
}

// credits returns what each person's payments pay of the amounts due, with the payments
// on the due dates that at has. Money beyond a due date's amount counts for nobody.
func (p accountPlan) credits(start []splitDue, pays []accountPayment, at placed) map[int64]money.Cents {
	p.put(start, pays, at)
	return p.credit()
}

// credit is credits for the payments as the due dates have them now.
func (p accountPlan) credit() map[int64]money.Cents {
	out := map[int64]money.Cents{}
	for _, d := range p.dues {
		if d.takes() && d.links > 0 && d.Expected != nil {
			out[d.payer] += min(d.paid, *d.Expected)
		}
	}
	return out
}

// paidInFull returns how many due dates the payments of who reach the amount of, as the
// due dates have them now.
func (p accountPlan) paidInFull(who int64) int {
	n := 0
	for _, d := range p.dues {
		if d.takes() && d.links > 0 && d.payer == who && d.Expected != nil && d.paid >= *d.Expected {
			n++
		}
	}
	return n
}

// byDate gives out the payments that have a due date in at, and the payment added, by
// date: the oldest first, each to the oldest due date open to it. One that finds none
// counts for nobody. It is nil unless that is as good for each person as at is: no two
// people meet on a due date, and the person's payments pay at least as much of the
// amounts due as they do where at has them. While the amounts due are the same, they
// pay at least as many due dates in full too: a payment that the bank gave an earlier
// date can count for a later due date only, and must not leave it half paid.
//
// This is the one rule for giving payments out again, whatever the reason: a link, an
// unlink, a correction or a new month, of one person's payments or of two. While
// nothing stands against it, the payments are where they are when each is linked on
// its day, in any order of linking.
func (p accountPlan) byDate(start []splitDue, pays []accountPayment, at placed, added int64) placed {
	p.put(start, nil, nil)
	got, err := p.give(slices.DeleteFunc(slices.Clone(pays), func(o accountPayment) bool { return at[o.id] < 0 && o.id != added }), true)
	if err != nil {
		return nil
	}
	now := p.credit()
	full, owed := map[int64]int{}, map[money.Cents]bool{}
	for _, d := range p.dues {
		if d.takes() && d.links > 0 && d.Expected != nil {
			full[d.payer], owed[*d.Expected] = p.paidInFull(d.payer), true
		}
	}
	credits := p.credits(start, pays, at)
	for _, d := range p.dues {
		if d.takes() && d.links > 0 && d.Expected != nil {
			owed[*d.Expected] = true
		}
	}
	for who, was := range credits {
		if now[who] < was || len(owed) == 1 && full[who] < p.paidInFull(who) {
			return nil
		}
	}
	out := maps.Clone(at)
	maps.Copy(out, got)
	return out
}

// giveBack puts l on the due date that it had until left, a place in the order of
// hadDue.seq. The payments that got it after that without a person's link lose it: those
// that got it when it came free, and those that moved there. One that moved goes back to
// the due date it came from in the same way. The caller finds the others a due date. It
// is nil when another person pays the due date with a payment that a person linked, or
// when the payments that keep it pay it in full.
func (p accountPlan) giveBack(start []splitDue, pays []accountPayment, at placed, l accountPayment, due, left int64) placed {
	i := slices.IndexFunc(p.dues, func(d splitDue) bool { return d.ID == due && d.takes() })
	if i < 0 {
		return nil
	}
	out := maps.Clone(at)
	var moved []accountPayment
	for _, o := range pays {
		n := o.named()
		if o.id == l.id || o.dueID != due || at[o.id] != i || n.seq <= left {
			continue
		}
		switch n.how {
		case gotMoved:
			out[o.id] = -1
			moved = append(moved, o)
		case gotFree:
			out[o.id] = -1
		}
	}
	p.put(start, pays, out)
	if d := p.dues[i]; d.payer != 0 && d.payer != l.payer || !d.open() {
		return nil
	}
	out[l.id] = i
	for _, o := range moved {
		// had[0] is the one it moved to, had[1] the one it had before.
		if len(o.had) < 2 {
			continue
		}
		if got := p.giveBack(start, pays, out, o, o.had[1].due, o.had[0].seq); got != nil {
			out = got
		}
	}
	return out
}

// release takes the payments off the due dates that wait for them and returns those
// to give out again. A payment stays where it is when it names a due date that is
// settled, marked Paid another way or not in the running split, when it counts for
// an amount due nobody shares and is not in shared, or when its payer has left the
// group or is unknown.
func (p accountPlan) release(pays []accountPayment, added int64, shared []int64) []accountPayment {
	for i := range p.dues {
		if d := &p.dues[i]; d.takes() {
			d.paid, d.links, d.payer = 0, 0, 0
			d.settle("")
		}
	}
	left := p.privateLeft()
	return slices.DeleteFunc(pays, func(l accountPayment) bool {
		if l.id == added || slices.Contains(shared, l.id) {
			return false
		}
		if l.dueID != 0 {
			i := slices.IndexFunc(p.dues, func(d splitDue) bool { return d.ID == l.dueID })
			if i < 0 || !p.dues[i].takes() {
				return true
			}
			if !l.inGroup {
				p.take(i, l)
			}
			return !l.inGroup
		}
		takes, total := p.privateTakes(left, l.paymentLink)
		for i := range left {
			left[i] -= takes[i]
		}
		return total > 0 || !l.inGroup
	})
}

// give gives payments, oldest first, to the due dates that take them. Among the
// payments of one date, a due date takes the one nearest to its own amount.
//
// One person pays a due date. With strict set, a payment that finds another
// person's is a ConflictError. Else it passes that one by.
func (p accountPlan) give(pays []accountPayment, strict bool) (placed, error) {
	type choice struct {
		pay, due int
		refused  int         // 1 when another person pays the due date
		off      money.Cents // how far the payment is from the due date's own amount
	}
	out := placed{}
	for pays = slices.Clone(pays); len(pays) > 0; {
		var best *choice
		for k, l := range pays {
			if !l.on.Equal(pays[0].on) {
				break
			}
			i, refused := p.target(l, strict)
			if i < 0 {
				continue
			}
			c := choice{pay: k, due: i, off: abs(l.amount - p.dues[i].own())}
			if refused {
				c.refused = 1
			}
			if best == nil || cmp.Or(c.due-best.due, c.refused-best.refused, cmp.Compare(c.off, best.off)) < 0 {
				best = &c
			}
		}
		if best == nil {
			out[pays[0].id] = -1 // the rest of the date finds no due date
			pays = pays[1:]
			continue
		}
		if best.refused == 1 {
			return nil, &ConflictError{Reason: splits.ReasonOneOwner}
		}
		l := pays[best.pay]
		p.take(best.due, l)
		out[l.id] = best.due
		pays = slices.Delete(pays, best.pay, best.pay+1)
	}
	return out, nil
}

// target returns the index of the due date that the payment l goes to, -1 for none:
// the oldest one open, else the oldest one it raises. With strict set, refused says
// that another person pays the oldest one open. Any other due date of another
// person takes none. The finance days can change after a payment was linked, so it
// also counts for the due dates it has named so far.
func (p accountPlan) target(l accountPayment, strict bool) (i int, refused bool) {
	other := func(d splitDue) bool { return d.payer != 0 && d.payer != l.payer }
	counts := func(d splitDue) bool {
		return !l.on.Before(d.start) || d.ID != 0 && (l.dueID == d.ID || slices.ContainsFunc(l.had, func(h hadDue) bool { return h.due == d.ID }))
	}
	for i, d := range p.dues {
		if d.covered && d.open() && counts(d) && (strict || !other(d)) {
			return i, other(d)
		}
	}
	for i, d := range p.dues {
		if d.takes() && counts(d) && !other(d) && p.raisedBy(i, l) > d.share.amount {
			return i, false
		}
	}
	return -1, false
}

// take gives a payment to the shared due date i, which it can raise.
func (p accountPlan) take(i int, l accountPayment) {
	d := &p.dues[i]
	if amount := p.raisedBy(i, l); amount > d.share.amount {
		d.share, d.raised, d.gone = d.share.raise(amount), true, false
		d.Expected = &amount
	}
	d.paid += l.amount
	d.links++
	d.given = append(d.given, l)
	d.payer = cmp.Or(d.payer, l.payer)
	d.settle("")
}

// raisedBy returns the amount of the due date i once it has the payment l too.
func (p accountPlan) raisedBy(i int, l accountPayment) money.Cents {
	d := p.dues[i]
	if d.share.result == nil || d.share.highest == nil {
		return d.share.amount
	}
	links := []paymentLink{l.paymentLink}
	for _, g := range d.given {
		links = append(links, g.paymentLink)
	}
	// The payments not given out lowered the balance too.
	taken := d.share.private
	for _, o := range p.pays {
		if o.id != l.id {
			taken -= toLoan(o.amount, d.share.escrow)
		}
	}
	for _, e := range p.dues {
		for _, g := range e.given {
			if slices.ContainsFunc(p.pays, func(o accountPayment) bool { return o.id == g.id }) {
				taken += toLoan(g.amount, d.share.escrow)
			}
		}
	}
	taken = min(taken, d.share.private)
	for _, e := range p.dues[:i] {
		if e.takes() && !e.gone && e.share.result != nil && e.paid < e.share.amount {
			taken += toLoan(e.share.amount-e.paid, e.share.escrow)
		}
	}
	return d.share.raised(d.share.result(taken, links), d.paid+l.amount, d.share.early(links))
}

// takes reports whether payments can go to the due date.
func (d splitDue) takes() bool { return d.covered && !d.settled && !d.Closed }

// own is the due date's own amount: the most it can be, whatever the balance made of
// it since.
func (d splitDue) own() money.Cents {
	if d.share.highest != nil {
		return *d.share.highest
	}
	return *d.Expected
}

// privateLeft returns what the amounts due nobody shares can take of payments.
func (p accountPlan) privateLeft() []money.Cents {
	left := make([]money.Cents, len(p.private))
	for i, d := range p.private {
		if !d.Handled {
			left[i] = d.Amount
		}
	}
	return left
}

// privateTakes returns what each amount due nobody shares takes of a payment when
// it can still take left, and the total.
func (p accountPlan) privateTakes(left []money.Cents, l paymentLink) (takes []money.Cents, total money.Cents) {
	takes = make([]money.Cents, len(left))
	for _, i := range byOrder(p.private) {
		if p.privateWindows[i].has(l.on) {
			takes[i] = min(l.amount-total, left[i])
			total += takes[i]
		}
	}
	return takes, total
}
