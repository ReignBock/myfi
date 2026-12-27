package accounts

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
	"github.com/ReignBock/myfi/internal/splits"
)

// BillStatus says whether a due date is paid.
type BillStatus string

// The statuses of a due date. Closed is Paid another way.
const (
	BillNotPaid BillStatus = "notPaid"
	BillOverdue BillStatus = "overdue"
	BillPaid    BillStatus = "paid"
	BillClosed  BillStatus = "closed"
)

// KindBill is the kind of a bill a person entered.
const KindBill = "bill"

// anonymousName is the name of a split bill for someone who may not know which
// it is.
const anonymousName = "Split bill"

// BillDue is one due date of a bill as one person sees it. A link keeps its
// TransactionID only when they can edit that transaction's account.
type BillDue struct {
	bills.Due
	Status BillStatus
	Links  []splits.BillLink
	Entry  *splits.Bill // nil when not split
}

// BillView is a bill as one person sees it. PaidFrom is the account it is paid
// from now: the payer's pick while a group splits it. It is nil for someone who
// cannot see that account. Next is the oldest due date not paid yet, nil when
// there is none, and OverdueCount how many are overdue.
//
// Someone who does not own the bill sees of a split one only what the split
// covers: Schedule.First is then the first date it covers. A due date with an
// entry of a group they are not in is left out. The comment of a due date with an
// entry is only for the owner and the entry's group.
//
// With Rights.Anonymous the bill has only its ID, amount and account, and the
// name Split bill, and its due dates have only their dates, amounts and status.
type BillView struct {
	bills.Bill
	Kind         string // "bill", "loan", "card", "promotion"
	PaidFromName string
	Split        *splits.Split
	GroupName    string
	Next         *BillDue
	OverdueCount int
	Rights       BillRights
}

// ListBills returns the bills the actor can see, by the date of the oldest due
// date not paid yet, then those with none left to pay, by name. A bill that does
// not repeat and has no due date left that the actor sees is not in the list;
// GetBill still reads it.
func (s *Service) ListBills(ctx context.Context, actor money.PersonID) ([]BillView, error) {
	if s.splits == nil {
		return nil, errNoSplits
	}
	out := []BillView{}
	err := s.snapshot(ctx, func(tx pgx.Tx) error {
		if err := requirePerson(ctx, tx, actor); err != nil {
			return err
		}
		var ids []int64
		err := collect(ctx, tx, `select b.id from bills b
			left join bill_splits sp on sp.bill_id = b.id and sp.ended_on is null
			left join accounts a on a.id = case when sp.id is null then b.paid_from_account_id else sp.paid_from_account_id end
			where b.owner_id = $1 or a.owner_id = $1
			  or exists (select 1 from group_members m where m.group_id = sp.group_id and m.person_id = $1)
			  or exists (select 1 from account_shares s where s.account_id in (a.id, b.account_id) and s.person_id = $1)
			order by b.id`, int64(actor), func(r pgx.Rows) error {
			var id int64
			err := r.Scan(&id)
			ids = append(ids, id)
			return err
		})
		if err != nil {
			return fmt.Errorf("list bills: %w", err)
		}
		for _, id := range ids {
			b, sp, r, err := s.readBill(ctx, tx, actor, id)
			if err != nil {
				return err
			}
			if !r.See {
				continue
			}
			v, dues, err := s.billView(ctx, tx, actor, b, sp, r)
			if err != nil {
				return err
			}
			if b.Schedule.Repeat == bills.Never && len(dues) == 0 {
				continue
			}
			out = append(out, v)
		}
		return nil
	})
	if err != nil {
		return nil, fromBills(err)
	}
	slices.SortStableFunc(out, func(a, b BillView) int {
		if (a.Next == nil) != (b.Next == nil) {
			if a.Next == nil {
				return 1
			}
			return -1
		}
		if a.Next != nil {
			if c := a.Next.On.Compare(b.Next.On); c != 0 {
				return c
			}
		}
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}

// GetBill returns a bill the actor can see and its due dates, oldest first:
// every one so far, and the next. A member of the group that splits it, who
// does not own it, sees those the split covers, except one with an entry of a
// group they are not in. Someone who sees the bill without names sees every one
// the split covers. The bill of an account's payment has its account's amounts
// due: see accountDues. A bill the actor cannot see is ErrNotFound.
func (s *Service) GetBill(ctx context.Context, actor money.PersonID, id int64) (BillView, []BillDue, error) {
	if s.splits == nil {
		return BillView{}, nil, errNoSplits
	}
	var v BillView
	var dues []BillDue
	err := s.snapshot(ctx, func(tx pgx.Tx) (err error) {
		v, dues, err = s.viewBill(ctx, tx, actor, id)
		return err
	})
	if err != nil {
		return BillView{}, nil, fromBills(err)
	}
	return v, dues, nil
}

// readBill reads a bill, its running split and the actor's rights on it.
func (s *Service) readBill(ctx context.Context, q querier, actor money.PersonID, id int64) (bills.Bill, *splits.Split, BillRights, error) {
	b, err := bills.Load(ctx, q, id)
	if err != nil {
		return bills.Bill{}, nil, BillRights{}, err
	}
	sp, err := splits.SplitOf(ctx, q, id)
	if err != nil {
		return bills.Bill{}, nil, BillRights{}, err
	}
	r, err := s.billRights(ctx, q, actor, b, sp)
	return b, sp, r, err
}

// viewBill is GetBill in a transaction.
func (s *Service) viewBill(ctx context.Context, q querier, actor money.PersonID, id int64) (BillView, []BillDue, error) {
	b, sp, r, err := s.readBill(ctx, q, actor, id)
	if err != nil {
		return BillView{}, nil, err
	}
	if !r.See {
		return BillView{}, nil, ErrNotFound
	}
	return s.billView(ctx, q, actor, b, sp, r)
}

// seenPaying returns the account a bill is paid from and its shown name, or nil
// when there is none or the actor cannot see it.
func seenPaying(ctx context.Context, q querier, actor money.PersonID, b bills.Bill, sp *splits.Split) (*int64, string, error) {
	id := payingAccount(b, sp)
	if id == nil {
		return nil, "", nil
	}
	var name string
	var seen bool
	if err := q.QueryRow(ctx, `select coalesce(a.display_name, a.name), a.removed_at is null and (a.owner_id = $2 or (not a.hidden
			and exists (select 1 from account_shares s where s.account_id = a.id and s.person_id = $2)))
		from accounts a where a.id = $1`, *id, int64(actor)).Scan(&name, &seen); err != nil {
		return nil, "", fmt.Errorf("read the paying account: %w", err)
	}
	if !seen {
		return nil, "", nil
	}
	return id, name, nil
}

// billView returns the bill b and its due dates as the actor, with rights r,
// sees them.
func (s *Service) billView(ctx context.Context, q querier, actor money.PersonID, b bills.Bill, sp *splits.Split, r BillRights) (
	BillView, []BillDue, error) {
	var since time.Time
	var held []int64
	var err error
	if b.AccountID != nil {
		return s.accountView(ctx, q, actor, b, sp, r)
	}
	if seesPart(actor, b, sp) {
		since = sp.FromOn
		if !r.Anonymous {
			if held, err = splits.HeldDues(ctx, q, actor, b.ID); err != nil {
				return BillView{}, nil, err
			}
		}
	}
	dues, err := bills.AllDues(ctx, q, b, s.today(), since, held)
	if err != nil {
		return BillView{}, nil, err
	}
	list := make([]BillDue, 0, len(dues))
	linked, err := splits.DueLinks(ctx, q, b.ID)
	if err != nil {
		return BillView{}, nil, err
	}
	for _, d := range dues {
		list = append(list, BillDue{Due: d, Status: statusOf(d, len(linked[d.ID]) > 0, s.today()), Links: linked[d.ID]})
	}
	v := BillView{Bill: b, Kind: KindBill, Rights: r}
	if seesPart(actor, b, sp) && !r.Anonymous {
		if v.Schedule.First, err = s.firstSeen(ctx, q, actor, b, sp); err != nil {
			return BillView{}, nil, err
		}
		v.Schedule.From, v.MadeThrough = nil, nil
	}
	return s.fillView(ctx, q, actor, b, sp, v, list)
}

// accountView is billView for the bill of an account's payment. Someone who does
// not see the account, in the group that splits its payment, sees the due dates
// the split covers and nothing of the account but its name.
func (s *Service) accountView(ctx context.Context, q querier, actor money.PersonID, b bills.Bill, sp *splits.Split, r BillRights) (
	BillView, []BillDue, error) {
	dues, err := s.accountDues(ctx, q, actor, b, sp)
	if err != nil {
		return BillView{}, nil, err
	}
	_, err = rightsOn(ctx, q, actor, *b.AccountID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return BillView{}, nil, err
	}
	sees := err == nil
	v := BillView{Bill: b, Rights: r}
	if err := q.QueryRow(ctx, `select kind from accounts where id = $1`, *b.AccountID).Scan(&v.Kind); err != nil {
		return BillView{}, nil, fmt.Errorf("read account %d: %w", *b.AccountID, err)
	}
	if v.Bill, err = s.withFirst(ctx, q, v.Bill); err != nil {
		return BillView{}, nil, err
	}
	v.MadeThrough = nil
	if !sees && sp != nil {
		v.AccountID, v.Schedule.First = nil, sp.FromOn
		held, err := splits.HeldDues(ctx, q, actor, b.ID)
		if err != nil {
			return BillView{}, nil, err
		}
		dues = slices.DeleteFunc(dues, func(d BillDue) bool {
			return d.ScheduledOn.Before(sp.FromOn) || !r.Anonymous && d.ID != 0 && slices.Contains(held, d.ID)
		})
	}
	links, err := splits.DueLinks(ctx, q, b.ID)
	if err != nil {
		return BillView{}, nil, err
	}
	for i := range dues {
		dues[i].Links = links[dues[i].ID]
		if v.Expected == nil && (dues[i].Status == BillOverdue || dues[i].Status == BillNotPaid) {
			v.Expected = dues[i].Expected
		}
	}
	return s.fillView(ctx, q, actor, b, sp, v, dues)
}

// fillView completes the view v of the bill b, and its due dates, each with its
// status and every link, for the actor.
func (s *Service) fillView(ctx context.Context, q querier, actor money.PersonID, b bills.Bill, sp *splits.Split, v BillView, dues []BillDue) (
	BillView, []BillDue, error) {
	r := v.Rights
	var err error
	if v.PaidFrom, v.PaidFromName, err = seenPaying(ctx, q, actor, b, sp); err != nil {
		return BillView{}, nil, err
	}
	var entries map[int64]splits.Bill
	if r.Anonymous {
		v.Bill, v.Kind = bills.Bill{ID: b.ID, Name: anonymousName, Expected: v.Expected, PaidFrom: v.PaidFrom}, KindBill
	} else {
		if sp != nil && (r.EditSplit || actor == b.Owner) {
			seen := *sp
			seen.PaidFrom = v.PaidFrom
			v.Split = &seen
			if err := q.QueryRow(ctx, `select name from split_groups where id = $1`, sp.GroupID).Scan(&v.GroupName); err != nil {
				return BillView{}, nil, fmt.Errorf("read the name of group %d: %w", sp.GroupID, err)
			}
		}
		if entries, err = s.splits.EntriesOf(ctx, q, b.ID); err != nil {
			return BillView{}, nil, err
		}
	}
	member := map[int64]bool{}
	out := []BillDue{}
	for _, x := range dues {
		d := x.Due
		if r.Anonymous {
			x.Links = nil
			x.Due = bills.Due{BillID: d.BillID, ScheduledOn: d.ScheduledOn, On: d.On, Expected: d.Expected, Actual: d.Actual}
			out = append(out, x)
			continue
		}
		in, shared := false, false // in the group that splits this due date
		if e, ok := entries[d.ID]; ok {
			shared = true
			var known bool
			if in, known = member[e.GroupID]; !known {
				if in, err = inGroup(ctx, q, actor, e.GroupID); err != nil {
					return BillView{}, nil, err
				}
				member[e.GroupID] = in
			}
			if in || actor == b.Owner {
				x.Entry = &e
			} else {
				x.Comment = ""
			}
		} else if sp != nil && !d.ScheduledOn.Before(sp.FromOn) {
			in, shared = r.EditSplit, true
		}
		if err := hideLinks(ctx, q, actor, x.Links, in, actor == b.Owner && !shared); err != nil {
			return BillView{}, nil, err
		}
		out = append(out, x)
	}
	for i := range out {
		if out[i].Status == BillOverdue {
			v.OverdueCount++
		}
		if v.Next == nil && (out[i].Status == BillOverdue || out[i].Status == BillNotPaid) {
			v.Next = &out[i]
		}
	}
	return v, out, nil
}

// statusOf returns the status of a due date. linked says a transaction pays it.
func statusOf(d bills.Due, linked bool, today time.Time) BillStatus {
	switch {
	case d.Closed && !linked:
		return BillClosed
	case linked || d.Actual != nil:
		return BillPaid
	case months.Overdue(d.On, today, false):
		return BillOverdue
	}
	return BillNotPaid
}
