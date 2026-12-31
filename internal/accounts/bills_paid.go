package accounts

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
)

// PaidBill is one paid due date as the bill's own page shows it to a person. Bill is that
// bill. GroupName and Portions say how a group split it: empty when none did, or the
// person may not see it. The name is for the members of the group, and for the owner of the
// bill while the group splits it.
type PaidBill struct {
	Bill      BillView
	Due       BillDue
	GroupName string
	Portions  []money.Portion
}

// Amount is what the due date came to: PaidAmount, else for one Paid another way what was
// due. estimate says that this is predicted. It is nil when the page shows no amount.
func (p PaidBill) Amount() (amount *money.Cents, estimate bool) {
	if c := p.Due.PaidAmount(); c != nil {
		return c, false
	}
	return p.Due.Expected, p.Due.Expected != nil && p.Due.AmountDue != nil && p.Due.AmountDue.Predicted
}

// PaidTotal adds up paid amounts, by currency.
type PaidTotal map[string]money.Cents

// PaidMonth is what was paid of the due dates of one month, by date and then by name.
// CardPayments is the total of the cards' own bills, nil without one, and BillsPaid that of
// every other. The two are never added up: a card payment can hold bills charged to the
// card. First and Last are the first and last month with something paid, from
// firstPaidMonth on, or this month where that is earlier or later.
type PaidMonth struct {
	Month, First, Last      months.Month
	Bills                   []PaidBill
	BillsPaid, CardPayments PaidTotal
}

// firstPaidMonth is the first month in which the due dates of cards, loans and promotions
// are all there: see dueFloor.
func firstPaidMonth(today time.Time) months.Month {
	floor := dueFloor(today)
	m := months.Of(floor)
	if floor.Equal(m.FirstDay()) {
		return m
	}
	return m.Next()
}

// PaidBills returns the paid due dates of a month, nil for this one, of every bill the actor
// can see. They are those that GetBill calls paid or Paid another way, and show as much. A
// due date is in the month it was due.
func (s *Service) PaidBills(ctx context.Context, actor money.PersonID, month *months.Month) (PaidMonth, error) {
	if s.splits == nil {
		return PaidMonth{}, errNoSplits
	}
	today := s.today()
	thisMonth, from := months.Of(today), firstPaidMonth(today)
	out := PaidMonth{Month: thisMonth, First: thisMonth, Last: thisMonth, Bills: []PaidBill{}, BillsPaid: PaidTotal{}}
	if month != nil {
		out.Month = *month
	}
	var paid []PaidBill
	err := s.snapshot(ctx, func(tx pgx.Tx) (err error) {
		if err = requirePerson(ctx, tx, actor); err != nil {
			return err
		}
		if out.Month.Before(from) {
			return &ValidationError{Field: "month", Message: fmt.Sprintf("Enter a month as YYYY-MM, %s or later.", from)}
		}
		paid, err = s.allPaid(ctx, tx, actor, from)
		return err
	})
	if err != nil {
		return PaidMonth{}, fromBills(err)
	}
	for _, p := range paid {
		m := months.Of(p.Due.On)
		if m.Before(out.First) {
			out.First = m
		}
		if out.Last.Before(m) {
			out.Last = m
		}
		if m == out.Month {
			out.add(p)
		}
	}
	slices.SortStableFunc(out.Bills, func(a, b PaidBill) int {
		return cmp.Or(a.Due.On.Compare(b.Due.On), cmp.Compare(a.Bill.Name, b.Bill.Name), cmp.Compare(a.Bill.ID, b.Bill.ID))
	})
	return out, nil
}

// add puts a paid due date in the month, and its amount in its total.
func (m *PaidMonth) add(p PaidBill) {
	m.Bills = append(m.Bills, p)
	total := m.BillsPaid
	if p.Bill.Kind == KindCard {
		if m.CardPayments == nil {
			m.CardPayments = PaidTotal{}
		}
		total = m.CardPayments
	}
	if c, _ := p.Amount(); c != nil {
		total[p.Due.Currency] += *c
	}
}

// allPaid returns the paid due dates from a month on of every bill the actor can see, in
// any order. A loan's or promotion's month can be Paid another way because it stays on a
// bill that moved to the account. That one is left out for someone who sees the month on
// the bill, so its money is there once.
func (s *Service) allPaid(ctx context.Context, tx pgx.Tx, actor money.PersonID, from months.Month) ([]PaidBill, error) {
	var out, onOther []PaidBill               // onOther: those whose month stays on a bill that moved
	var accounts []int64                      // of each of onOther
	seen := map[int64]map[months.Month]bool{} // the months the actor sees, by bill
	groups := map[int64]string{}
	if err := s.visibleBills(ctx, tx, actor, func(b bills.Bill, v BillView, dues []BillDue) error {
		seen[b.ID] = map[months.Month]bool{}
		for _, d := range dues {
			seen[b.ID][months.Of(d.ScheduledOn)] = true
			if d.Status != BillPaid && d.Status != BillClosed || months.Of(d.On).Before(from) {
				continue
			}
			p, err := toPaidBill(ctx, tx, actor, v, d, groups)
			if err != nil {
				return err
			}
			if d.moved && d.Status == BillClosed && b.AccountID != nil {
				onOther, accounts = append(onOther, p), append(accounts, *b.AccountID)
			} else {
				out = append(out, p)
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	movedBills := map[int64][]int64{} // by account
	if err := collect(ctx, tx, `select moved_to_account_id, id from bills where moved_to_account_id = any($1)`, accounts, func(r pgx.Rows) error {
		var account, bill int64
		err := r.Scan(&account, &bill)
		movedBills[account] = append(movedBills[account], bill)
		return err
	}); err != nil {
		return nil, fmt.Errorf("list the bills that moved: %w", err)
	}
	for i, p := range onOther {
		month := months.Of(p.Due.ScheduledOn)
		if !slices.ContainsFunc(movedBills[accounts[i]], func(bill int64) bool { return seen[bill][month] }) {
			out = append(out, p)
		}
	}
	return out, nil
}

// toPaidBill returns the paid due date d of the bill v with how it is split: as its entry
// says, else as the running split that covers it. groups has the names read so far for the
// actor.
func toPaidBill(ctx context.Context, q querier, actor money.PersonID, v BillView, d BillDue, groups map[int64]string) (PaidBill, error) {
	p := PaidBill{Bill: v, Due: d}
	if d.Entry == nil {
		if !d.EntryHidden && v.Split.Covers(d.Due) {
			p.GroupName, p.Portions = v.GroupName, v.Split.Portions
		}
		return p, nil
	}
	if v.Split != nil && v.Split.GroupID == d.Entry.GroupID {
		p.GroupName, p.Portions = v.GroupName, d.Entry.Portions
		return p, nil
	}
	name, ok := groups[d.Entry.GroupID]
	if !ok {
		if err := q.QueryRow(ctx, `select case when exists (select 1 from group_members m where m.group_id = g.id and m.person_id = $2) then name else '' end
			from split_groups g where id = $1`, d.Entry.GroupID, int64(actor)).Scan(&name); err != nil {
			return PaidBill{}, fmt.Errorf("read the name of group %d: %w", d.Entry.GroupID, err)
		}
		groups[d.Entry.GroupID] = name
	}
	p.GroupName, p.Portions = name, d.Entry.Portions
	return p, nil
}
