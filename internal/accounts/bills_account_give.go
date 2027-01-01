package accounts

import (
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
// the stored due date it names, 0 for none, and pastDues those it has named so far, the
// latest first.
type accountPayment struct {
	payer    int64 // the owner of the account it is from, or unknownPayer
	inGroup  bool  // the payer is known and in the group
	pastDues []pastDue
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

// pastDue is a due date that a payment names or has named.
type pastDue struct {
	due int64
	seq int64  // when it got it or was unlinked from it, higher for later
	how string // gotLinked, gotFree, gotMoved or unlinked
}

// currentDue returns when the payment got the due date it names, and how.
func (l accountPayment) currentDue() pastDue {
	for _, h := range l.pastDues {
		if h.due == l.dueID {
			return h
		}
	}
	return pastDue{due: l.dueID, how: gotLinked}
}

// accountPayments returns the payments of an account by date, and those of one date
// by transaction. group is the one that splits its bill. One that counts for 0, since
// nobody knows what arrived, pays no due date and is left out. A payment's pastDues are the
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
			l.pastDues = append(l.pastDues, pastDue{due: due, seq: seqs[i], how: how[i]})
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
	if l.dueID == 0 || l.currentDue().how == gotFree {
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
	if err := s.placePayments(ctx, tx, actor, b, sp, func(p accountPlan) (accountPlan, placed, error) {
		pays, err := accountPayments(ctx, tx, *b.AccountID, sp.GroupID)
		if err != nil {
			return p, nil, err
		}
		board, out, err := p.giveAll(pays, why)
		for _, l := range pays {
			switch i, ok := out[l.id]; {
			case !ok || i < 0 || l.id == why.added:
			case why.how(l) == gotFree:
				free = append(free, l.id)
			default:
				moved = append(moved, l.id)
			}
		}
		return board, out, err
	}); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update payment_dues p set how = case when l.id = any($1::bigint[]) then $3 else $4 end from payment_links l
		where l.id = any($1::bigint[] || $2::bigint[]) and p.transaction_id = l.transaction_id and p.bill_due_id = l.bill_due_id`, free, moved, gotFree, gotMoved); err != nil {
		return fmt.Errorf("note how the payments of bill %d got their due dates: %w", b.ID, err)
	}
	return nil
}
