package accounts

import (
	"context"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/budget"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

// placedBill is a split bill with the panel it lands in for the viewer.
type placedBill struct {
	splits.PersonBill
	linked bool
	// anon marks a bill of a group the viewer is not in, paid from an account
	// they see: it shows without names.
	anon bool
	// panel is the index of the panel the bill lands in, -1 for none.
	panel int
	// account is the bill's paying account when the panel holds it, else 0.
	account int64
	// pays is what the panel pays: the whole bill, or the viewer's share.
	pays money.Cents
	// share is the panel members' share, counted in Summary.Bills.
	share money.Cents
	// kind is budget.ItemBill when the panel pays the whole bill, else
	// budget.ItemShare.
	kind string
}

// ref is the bill's ID as items name it: 0 for a bill not made yet or one
// shown without names.
func (pl placedBill) ref() int64 {
	if pl.anon {
		return 0
	}
	return pl.ID
}

// recurring is the recurring bill the bill comes from as items name it: 0
// for none or for a bill shown without names.
func (pl placedBill) recurring() int64 {
	if pl.anon || pl.RecurringBillID == nil {
		return 0
	}
	return *pl.RecurringBillID
}

// owing reports whether the panel still owes the bill: nothing is linked to it,
// and it is dated on or after the finance day, or it has no actual amount yet.
// A bill with an actual amount dated before the finance day is taken to be in
// today's cash; the finance day before it listed it. On the upcoming finance
// day the current one decides: what is dated after it is not in today's cash
// yet.
func (b *dayBuilder) owing(pl placedBill) bool {
	from := b.fd.On
	if from.After(b.current) {
		from = b.current
	}
	return !pl.linked && (!pl.Date.Before(from) || pl.Actual == nil)
}

// pickedRecurring returns the recurring bills whose payer picked an account the
// person can see to pay them from. Their bills may land in the person's panels
// though the person is not in them.
func pickedRecurring(ctx context.Context, q querier, person money.PersonID) ([]int64, error) {
	var out []int64
	err := collect(ctx, q, `select sp.bill_id from bill_splits sp join bills b on b.id = sp.bill_id
			join accounts a on a.id = sp.paid_from_account_id
		where sp.ended_on is null and b.repeat <> 'never' and a.removed_at is null
		  and (a.owner_id = $1 or exists (select 1 from account_shares s where s.account_id = a.id and s.person_id = $1))
		order by 1`, int64(person), func(r pgx.Rows) error {
		var id int64
		err := r.Scan(&id)
		out = append(out, id)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("read picked recurring bills: %w", err)
	}
	return out, nil
}

// usablePaying returns the SQL test that account a can still pay for the person
// the SQL expression person names: checking or savings, in US dollars, not
// hidden or removed, and that person owns it or has edit rights on it.
func usablePaying(person string) string {
	return `a.kind in ('checking', 'savings') and a.currency = 'USD' and not a.hidden and a.removed_at is null
		and (a.owner_id = ` + person + ` or exists (select 1 from account_shares s
			where s.account_id = a.id and s.person_id = ` + person + ` and s.rights = 'edit'))`
}

// placeBills finds each bill's paying account and the panel it lands in for the
// viewer.
//
// The paying account is the account of the bill's first linked transaction,
// else the payer's pick for its recurring bill, else the payer's Mine default
// paying account. A pick or default that can no longer pay is read as none: the
// account must be checking or savings the payer can still edit, and a default
// must still be in the payer's Mine panel.
//
// When the viewer sees the paying account, the bill lands in its panel: the
// panel pays the whole bill, and its members' shares are its bills.
// Otherwise it lands in the viewer's Mine panel: the whole bill when the
// viewer is the payer, else the viewer's share. A viewer without a Mine
// panel gets one with no accounts for this (addMine). Other people's shares
// then land in panels of theirs the viewer does not see.
//
// others are bills of recurring bills whose payer picked an account the viewer
// sees. Those the viewer neither pays nor has a share in land in the panel of
// that account without names; the rest are in bills.
func (b *dayBuilder) placeBills(ctx context.Context, q querier, bills, others []splits.PersonBill) error {
	type unmade struct {
		recurring int64
		on        string
	}
	have, haveUnmade := map[int64]bool{}, map[unmade]bool{}
	all := make([]placedBill, 0, len(bills)+len(others))
	for _, pb := range bills {
		all = append(all, placedBill{PersonBill: pb})
		if pb.ID != 0 {
			have[pb.ID] = true
		} else if pb.RecurringBillID != nil {
			haveUnmade[unmade{*pb.RecurringBillID, pb.Date.Format("2006-01-02")}] = true
		}
	}
	for _, pb := range others {
		if have[pb.ID] || (pb.ID == 0 && pb.RecurringBillID != nil && haveUnmade[unmade{*pb.RecurringBillID, pb.Date.Format("2006-01-02")}]) {
			continue
		}
		all = append(all, placedBill{PersonBill: pb, anon: true})
	}

	var billIDs, dueIDs, recurringIDs, payers []int64
	for _, pl := range all {
		if pl.ID != 0 {
			billIDs = append(billIDs, pl.ID)
		} else if pl.DueID != nil {
			dueIDs = append(dueIDs, *pl.DueID)
		}
		if pl.RecurringBillID != nil {
			recurringIDs = append(recurringIDs, *pl.RecurringBillID)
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
			select l.id, l.transaction_id, e.id as entry, 0::bigint as due from bill_links l join split_entries e on `+linkOfEntry+` where e.id = any($1)
			union all
			select l.id, l.transaction_id, 0, l.bill_due_id from bill_links l where l.bill_due_id = any($2)
		) x left join transactions t on t.id = x.transaction_id order by x.id`, billIDs, dueIDs)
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
	type pickKey struct{ recurring, person int64 }
	picks := map[pickKey]int64{}
	err = collect(ctx, q, `select sp.bill_id, sp.payer_id, sp.paid_from_account_id
		from bill_splits sp join accounts a on a.id = sp.paid_from_account_id
		where sp.ended_on is null and sp.bill_id = any($1) and `+usablePaying("sp.payer_id"), recurringIDs, func(r pgx.Rows) error {
		var k pickKey
		var acct int64
		err := r.Scan(&k.recurring, &k.person, &acct)
		picks[k] = acct
		return err
	})
	if err != nil {
		return fmt.Errorf("read recurring paying accounts: %w", err)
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
	for k, pl := range all {
		acct, ok := linkAccount[targetOf(pl)]
		if !ok && pl.RecurringBillID != nil {
			acct, ok = picks[pickKey{*pl.RecurringBillID, int64(pl.Payer)}]
		}
		if !ok {
			acct, ok = defaults[pl.Payer]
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
		switch acct := paying[k]; {
		case acct != 0:
			i := b.panelOf[acct]
			pl.panel, pl.account, pl.pays = i, acct, whole
			if !pl.anon {
				for _, m := range b.panels[i].Members {
					pl.share += shares[m]
				}
			}
		case pl.anon:
			continue
		case b.mine >= 0:
			pl.panel, pl.share, pl.pays = b.mine, shares[b.actor], shares[b.actor]
			if pl.Payer == b.actor {
				pl.pays = whole
			} else {
				pl.kind = budget.ItemShare
			}
		}
		b.bills = append(b.bills, pl)
	}
	return nil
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
