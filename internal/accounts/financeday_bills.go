package accounts

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/budget"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

// placedBill is a bill's due date with the panel it lands in for the viewer. A
// private one has no ID and no group, and its owner is its payer.
type placedBill struct {
	splits.PersonBill
	private bool
	// paidFrom is a private bill's Paid from, nil for none.
	paidFrom *int64
	linked   bool
	// loan is the loan or promotion account that a split payment is of, 0 for any other
	// bill. It is linked once it is paid: its payments can pay it in parts.
	loan int64
	// anon marks a bill of a group the viewer is not in, paid from an account
	// they see: it shows without names.
	anon bool
	// closed marks a bill that the viewer cannot open, though their group has this
	// due date: it shows without the bill.
	closed bool
	// panel is the index of the panel the bill lands in, -1 for none.
	panel int
	// account is the bill's paying account when the panel holds it, else 0. A
	// private bill's can be a card.
	account int64
	// byDefault says that the account is the payer's default, which nobody picked for
	// the bill.
	byDefault bool
	// pays is what the panel pays: the whole bill, or the viewer's share.
	pays money.Cents
	// share is the panel members' share of a split bill, counted in
	// Summary.Bills. The payments of a private bill count there instead.
	share money.Cents
	// kind is budget.ItemBill when the panel pays the whole bill, else
	// budget.ItemShare.
	kind string
}

// ref is the split entry's ID as items name it: 0 for one not made yet, for a
// private bill, and for a bill shown without names.
func (pl placedBill) ref() int64 {
	if pl.anon {
		return 0
	}
	return pl.ID
}

// group is the group of the split entry that ref names, 0 without one.
func (pl placedBill) group() int64 {
	if pl.ref() == 0 {
		return 0
	}
	return pl.GroupID
}

// billID is the bill the due date is of as items name it: 0 for a transaction
// split alone, and for a bill that the viewer cannot open.
func (pl placedBill) billID() int64 {
	if pl.anon || pl.closed || pl.BillID == nil {
		return 0
	}
	return *pl.BillID
}

// shown is the split entry as items show it: with the bill only for a viewer who
// can open it.
func (pl placedBill) shown() splits.Entry {
	e := pl.Entry
	if pl.closed {
		e.BillID, e.DueID, e.ScheduledOn = nil, nil, nil
	}
	return e
}

// paid reports whether the bill is paid: it has a payment, or a person marked it
// paid with a typed amount or Paid another way. The panel owes any other bill.
func (pl placedBill) paid() bool {
	return pl.linked || pl.Actual != nil
}

// pickedBills returns the bills for which the payer of a split, running or
// ended, picked an account the person owns or that is shared with them, hidden or
// not. Their due dates may land in the person's panels though the person is not in
// them: these are picked. The payoff of a promotion account can leave a savings account that
// nobody picked for its split. So payoffs has the other bills of promotions when the person
// and the promotion's owner both see a savings account, for the payoffs alone.
func pickedBills(ctx context.Context, q querier, person money.PersonID) (picked, payoffs []int64, err error) {
	err = collect(ctx, q, `select bill, bool_or(picked) from (select sp.bill_id as bill, true as picked from bill_splits sp join accounts a on a.id = sp.paid_from_account_id
		where a.removed_at is null
		  and (a.owner_id = $1 or exists (select 1 from account_shares s where s.account_id = a.id and s.person_id = $1))
		union
		select sp.bill_id, false from bill_splits sp join bills b on b.id = sp.bill_id join accounts p on p.id = b.account_id
		where p.kind = 'promotion' and exists (select 1 from accounts a
			where a.kind = 'savings' and `+seenAccount("$1")+` and `+seenAccount("p.owner_id")+`)) x
		group by bill order by bill`, int64(person), func(r pgx.Rows) error {
		var id int64
		var pick bool
		err := r.Scan(&id, &pick)
		if pick {
			picked = append(picked, id)
		} else {
			payoffs = append(payoffs, id)
		}
		return err
	})
	if err != nil {
		return nil, nil, fmt.Errorf("read picked bills: %w", err)
	}
	return picked, payoffs, nil
}

// usablePaying returns the SQL test that account a can still pay for the person
// the SQL expression person names: checking or savings, in US dollars, not
// hidden or removed, and that person owns it or has edit rights on it.
func usablePaying(person string) string {
	return `a.kind in ('checking', 'savings') and a.currency = 'USD' and not a.hidden and a.removed_at is null
		and (a.owner_id = ` + person + ` or exists (select 1 from account_shares s
			where s.account_id = a.id and s.person_id = ` + person + ` and s.rights = 'edit'))`
}

// splitPicks returns the account that the payer of the running split of each of the
// bills picked for it, by bill, without those that can no longer pay.
func splitPicks(ctx context.Context, q querier, billIDs []int64) (map[int64]int64, error) {
	out, err := readPicks(ctx, q, `select sp.bill_id, a.id from bill_splits sp join accounts a on a.id = sp.paid_from_account_id
		where sp.ended_on is null and sp.bill_id = any($1) and `+usablePaying("sp.payer_id"), billIDs)
	if err != nil {
		return nil, fmt.Errorf("read picked paying accounts: %w", err)
	}
	return out, nil
}

// entryPicks returns the account that the payer of each of the split entries picked
// for its split, by entry, without those that can no longer pay. The split is the one
// in the entry's group that covers its due date, the running one first, then the
// newest.
func entryPicks(ctx context.Context, q querier, entryIDs []int64) (map[int64]int64, error) {
	out, err := readPicks(ctx, q, `select x.entry, a.id
		from (select distinct on (e.id) e.id as entry, sp.payer_id, sp.paid_from_account_id
			from split_entries e join bill_dues d on d.id = e.bill_due_id
			join bill_splits sp on sp.bill_id = d.bill_id and sp.group_id = e.group_id and sp.payer_id = e.payer_id
			where e.id = any($1)
			order by e.id, sp.from_on <= d.scheduled_on desc, sp.ended_on is null desc, sp.id desc) x
		join accounts a on a.id = x.paid_from_account_id
		where `+usablePaying("x.payer_id"), entryIDs)
	if err != nil {
		return nil, fmt.Errorf("read picked paying accounts of split entries: %w", err)
	}
	return out, nil
}

// readPicks reads rows of an ID and an account.
func readPicks(ctx context.Context, q querier, sql string, ids []int64) (map[int64]int64, error) {
	out := map[int64]int64{}
	err := collect(ctx, q, sql, ids, func(r pgx.Rows) error {
		var id, acct int64
		err := r.Scan(&id, &acct)
		out[id] = acct
		return err
	})
	return out, err
}

// placeBills finds each bill's paying account and the panel it lands in for the
// viewer.
//
// The paying account of an unpaid payoff of a promotion account is its payoff account, when
// the payer and the viewer both see that one (splitPayoffFrom). Of any other bill it is the
// account of its first linked transaction, else the payer's pick for the split, else the
// payer's Mine default paying account. A split entry made by a split that has ended keeps
// that split's pick. A pick or default that can no longer pay is read as none: the account
// must be checking or savings the payer can still edit, and a default must still
// be in the payer's Mine panel.
//
// When the viewer sees the paying account, the bill lands in its panel: the
// panel pays the whole bill, and its members' shares are its bills.
// Otherwise it lands in the viewer's Mine panel: the whole bill when the
// viewer is the payer, else the viewer's share. A viewer without a Mine
// panel gets one with no accounts for this (addMine). Other people's shares
// then land in panels of theirs the viewer does not see.
//
// others are split bills whose payer picked an account the viewer sees. Those the
// viewer neither pays nor has a share in land in the panel of that account
// without names; the rest are in bills. Of the bills payoffsOnly, others count only for a
// payoff that leaves its payoff account (pickedBills).
//
// private are the open due dates of private bills. The payer is the owner, and
// the pick is the bill's own Paid from, on any kind of account in the panels. While a
// group splits the bill its amounts are US dollars, and a pick in another currency is read as
// none.
func (b *dayBuilder) placeBills(ctx context.Context, q querier, bills, others []splits.PersonBill, payoffsOnly []int64, private []privateDue) error {
	type unmade struct {
		bill int64
		on   string
	}
	unmadeOf := func(pb splits.PersonBill) unmade { return unmade{*pb.BillID, pb.Date.Format(time.DateOnly)} }
	have, haveUnmade := map[int64]bool{}, map[unmade]bool{}
	all := make([]placedBill, 0, len(bills)+len(others)+len(private))
	opens := b.svc.billOpener(q, b.actor)
	for _, pb := range bills {
		pl := placedBill{PersonBill: pb}
		if pb.BillID != nil {
			ok, err := opens(ctx, *pb.BillID)
			if err != nil {
				return err
			}
			pl.closed = !ok
		}
		all = append(all, pl)
		if pb.ID != 0 {
			have[pb.ID] = true
		} else {
			haveUnmade[unmadeOf(pb)] = true
		}
	}
	for _, pb := range others {
		if have[pb.ID] || pb.ID == 0 && haveUnmade[unmadeOf(pb)] {
			continue
		}
		all = append(all, placedBill{PersonBill: pb, anon: true})
	}
	for _, d := range private {
		all = append(all, placedBill{private: true, paidFrom: d.bill.PaidFrom, PersonBill: splits.PersonBill{
			Entry:  splits.Entry{Payee: d.bill.Name, Payer: d.bill.Owner, Date: d.due.On, Expected: d.due.Expected, BillID: &d.bill.ID, ScheduledOn: &d.due.ScheduledOn},
			Shares: []money.Share{{Person: d.bill.Owner, Amount: *d.due.Expected}}}})
	}

	var entryIDs, dueIDs, billIDs, payers []int64
	for _, pl := range all {
		if pl.ID != 0 {
			entryIDs = append(entryIDs, pl.ID)
		} else if pl.DueID != nil {
			dueIDs = append(dueIDs, *pl.DueID)
		}
		if pl.BillID != nil {
			billIDs = append(billIDs, *pl.BillID)
		}
		payers = append(payers, int64(pl.Payer))
	}
	// A due date with no entry yet can have a payment too.
	type target struct{ entry, due int64 }
	targetOf := func(pl placedBill) target {
		if pl.ID == 0 && pl.DueID != nil {
			return target{due: *pl.DueID}
		}
		return target{entry: pl.ID}
	}
	linked, linkAccount := map[target]bool{}, map[target]int64{}
	rows, err := q.Query(ctx, `select x.entry, x.due, t.account_id from (
			select l.id, l.transaction_id, e.id as entry, 0::bigint as due from bill_links l join split_entries e on `+linkOfSplitEntry+` where e.id = any($1)
			union all
			select l.id, l.transaction_id, 0, l.bill_due_id from bill_links l where l.bill_due_id = any($2)
			union all
			select l.id, l.transaction_id, e.id, 0 from payment_links l join split_entries e on e.bill_due_id = l.bill_due_id
				where e.id = any($1)
			union all
			select l.id, l.transaction_id, 0, l.bill_due_id from payment_links l where l.bill_due_id = any($2)
		) x left join transactions t on t.id = x.transaction_id order by x.id`, entryIDs, dueIDs)
	if err != nil {
		return fmt.Errorf("read bill links: %w", err)
	}
	var to target
	var acct *int64
	if _, err := pgx.ForEachRow(rows, []any{&to.entry, &to.due, &acct}, func() error {
		linked[to] = true
		if _, ok := linkAccount[to]; !ok && acct != nil {
			linkAccount[to] = *acct
		}
		return nil
	}); err != nil {
		return fmt.Errorf("read bill links: %w", err)
	}
	loans := map[int64]int64{} // the account of each bill that is a payment of one
	if err := collect(ctx, q, `select id, account_id from bills where account_id is not null and id = any($1)`, billIDs, func(r pgx.Rows) error {
		var id, acct int64
		err := r.Scan(&id, &acct)
		loans[id] = acct
		return err
	}); err != nil {
		return fmt.Errorf("read the accounts of bills: %w", err)
	}
	payoffs, err := b.splitPayoffs(ctx, q, loans)
	if err != nil {
		return err
	}
	// What is paid of their due dates, by their payer.
	type payment struct {
		account int64
		payer   money.PersonID
	}
	paidOf := map[payment]map[string]money.Cents{}
	billPicks, err := splitPicks(ctx, q, billIDs)
	if err != nil {
		return err
	}
	picks, err := entryPicks(ctx, q, entryIDs)
	if err != nil {
		return err
	}
	defaults := map[money.PersonID]int64{}
	err = collect(ctx, q, `select b.members[1], b.default_account_id
		from budgets b join accounts a on a.id = b.default_account_id
		where cardinality(b.members) = 1 and b.members[1] = any($1) and a.owner_id = b.members[1]
		  and not exists (select 1 from account_shares s where s.account_id = a.id) and `+usablePaying("b.members[1]"), payers, func(r pgx.Rows) error {
		var person, acct int64
		err := r.Scan(&person, &acct)
		defaults[money.PersonID(person)] = acct
		return err
	})
	if err != nil {
		return fmt.Errorf("read default paying accounts: %w", err)
	}

	// The paying account of each bill, 0 when there is none or the viewer
	// does not see it.
	paying := make([]int64, len(all))
	needMine := false
	for k := range all {
		pl := &all[k]
		var acct int64
		var ok bool
		from, err := b.splitPayoffFrom(ctx, q, *pl, payoffs)
		if err != nil {
			return err
		}
		switch {
		case from != 0:
			acct, ok = from, true
		case pl.anon && slices.Contains(payoffsOnly, *pl.BillID):
			continue
		case !pl.private:
			if acct, ok = linkAccount[targetOf(*pl)]; !ok && pl.BillID != nil {
				if pl.ID != 0 {
					acct, ok = picks[pl.ID]
				} else {
					acct, ok = billPicks[*pl.BillID]
				}
			}
		case pl.paidFrom != nil:
			acct = *pl.paidFrom
			_, ok = b.panelOf[acct]
		}
		if !ok {
			acct, ok = defaults[pl.Payer]
			pl.byDefault = ok
		}
		if _, seen := b.panelOf[acct]; ok && seen {
			paying[k] = acct
		} else if !pl.anon && (pl.Payer == b.actor || slices.ContainsFunc(pl.Shares, func(s money.Share) bool { return s.Person == b.actor && s.Amount > 0 })) {
			needMine = true
		}
	}
	if needMine && b.mine < 0 {
		if err := b.addMine(ctx, q); err != nil {
			return err
		}
	}

	for k, pl := range all {
		pl.linked, pl.panel, pl.kind = linked[targetOf(pl)], -1, budget.ItemBill
		var whole money.Cents
		shares := map[money.PersonID]money.Cents{}
		for _, s := range pl.Shares {
			whole += s.Amount
			shares[s.Person] = s.Amount
		}
		// What is paid of a loan or promotion payment that still waits for the rest.
		var less money.Cents
		if pl.BillID != nil && loans[*pl.BillID] != 0 {
			pl.loan, pl.linked = loans[*pl.BillID], pl.Actual != nil
			if !pl.linked {
				key := payment{pl.loan, pl.Payer}
				if paidOf[key] == nil {
					if paidOf[key], err = b.svc.sharedPaid(ctx, q, key.account, key.payer); err != nil {
						return err
					}
				}
				less = min(paidOf[key][pl.Date.Format(time.DateOnly)], whole)
			}
		}
		switch acct := paying[k]; {
		case acct != 0:
			i := b.panelOf[acct]
			pl.panel, pl.account, pl.pays = i, acct, whole-less
			if !pl.anon && !pl.private {
				for _, m := range b.panels[i].Members {
					pl.share += shares[m]
				}
			}
		case pl.anon:
			continue
		case b.mine >= 0:
			pl.panel, pl.pays = b.mine, shares[b.actor]
			if !pl.private {
				pl.share = shares[b.actor]
			}
			if pl.Payer == b.actor {
				pl.pays = whole - less
			} else {
				pl.kind = budget.ItemShare
			}
		}
		b.bills = append(b.bills, pl)
	}
	return nil
}

// splitPayoff is the payoff account of a promotion account whose payment a group splits, and
// the days of its payoffs.
type splitPayoff struct {
	from int64
	on   []time.Time
}

// splitPayoffs reads the payoff accounts that the viewer sees, by the bill of the promotion
// account. loans has the account of each bill that is a payment of one.
func (b *dayBuilder) splitPayoffs(ctx context.Context, q querier, loans map[int64]int64) (map[int64]splitPayoff, error) {
	out := map[int64]splitPayoff{}
	for bill, acct := range loans {
		from, _, err := payoffAccountOf(ctx, q, b.reads, acct, nil)
		if err != nil {
			return nil, err
		}
		if from == nil {
			continue
		}
		if _, seen := b.panelOf[from.ID]; !seen {
			continue
		}
		a, err := b.svc.readDueAccount(ctx, q, acct)
		if err != nil {
			return nil, err
		}
		details, err := readDetails(ctx, q, acct)
		if err != nil {
			return nil, err
		}
		payoff := splitPayoff{from: from.ID}
		for _, p := range payoffsOf(a, details, nil) {
			payoff.on = append(payoff.on, p.on)
		}
		out[bill] = payoff
	}
	return out, nil
}

// splitPayoffFrom returns the payoff account that a bill leaves, 0 when it is not an unpaid
// payoff in payoffs, or when its payer does not see that account.
func (b *dayBuilder) splitPayoffFrom(ctx context.Context, q querier, pl placedBill, payoffs map[int64]splitPayoff) (int64, error) {
	if pl.private || pl.Actual != nil || pl.BillID == nil || pl.ScheduledOn == nil {
		return 0, nil
	}
	payoff := payoffs[*pl.BillID]
	if !slices.ContainsFunc(payoff.on, pl.ScheduledOn.Equal) {
		return 0, nil
	}
	sees, err := b.reads.of(ctx, q, pl.Payer)
	if err != nil || !slices.ContainsFunc(sees, func(a PayoffAccount) bool { return a.ID == payoff.from }) {
		return 0, err
	}
	return payoff.from, nil
}

// dollarDues returns the private due dates through end that wait for a payment in US
// dollars, of the bills that where selects: see privateDues.
func (s *Service) dollarDues(ctx context.Context, q querier, actor money.PersonID, today, end time.Time, where string, args ...any) ([]privateDue, error) {
	out, err := s.privateDues(ctx, q, actor, func(x bills.Bill) ([]bills.Due, error) {
		return bills.Dues(ctx, q, x, today, time.Time{}, end)
	}, where, args...)
	return slices.DeleteFunc(out, func(d privateDue) bool { return dueCurrency(d.due, false, usd) != usd }), err
}

// addMine puts a Mine panel with no accounts first, for a viewer whose
// accounts are all shared, so their bills still land in a panel they see.
// It has the Mine panel's spending amount of today and no default paying
// account.
func (b *dayBuilder) addMine(ctx context.Context, q querier) error {
	var name string
	if err := q.QueryRow(ctx, `select display_name from people where id = $1`, int64(b.actor)).Scan(&name); err != nil {
		return fmt.Errorf("read the viewer's name: %w", err)
	}
	mine := Panel{Members: []money.PersonID{b.actor}, MemberNames: []string{name}, Accounts: []Account{}, CanEdit: true,
		PaySources: []PaySource{}}
	id, _, err := budgetOf(ctx, q, mine.Members)
	if err != nil {
		return err
	}
	if id != 0 {
		amounts, err := amountsOf(ctx, q, id)
		if err != nil {
			return err
		}
		mine.SpendingAmount = amountAt(amounts, b.today)
	}
	b.panels = append([]Panel{mine}, b.panels...)
	for acct, i := range b.panelOf {
		b.panelOf[acct] = i + 1
	}
	b.mine = 0
	return nil
}
