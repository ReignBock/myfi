package accounts

import (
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

// SplitBill splits a bill with a group from in.FromOn on, or changes its running
// split: the group, bill type, payer, percentages and start. The bill itself
// stays as it is. Only its owner splits a bill, or moves its split to another group:
// ErrBillForbidden for anyone else. Any member of the group may change the rest of the
// split. The actor must be a member of in.GroupID. The rules of splits.SetSplit apply.
//
// Entries already made stay as they are, except the one of a bill that does not
// repeat: changeOnly. A split with another group ends the one with the first, as
// EndBillSplit does, and takes the due dates that the first group keeps no entry
// for.
//
// A running split never starts earlier, so no due date from before it becomes
// shared, nor so late that one with an entry leaves it: a ValidationError. A
// zero FromOn keeps the start, and in.KeepRest what else is left out. A start on a
// due date with another group's entry moves to the next without one. The account the
// bill is paid from stays while its payer does and a split can be paid from it.
//
// The payment of a card cannot be split, nor can a split with another group start
// on a bill in another currency: a ConflictError.
func (s *Service) SplitBill(ctx context.Context, actor money.PersonID, billID int64, in splits.SplitInput) (BillView, error) {
	var out BillView
	err := s.changeBill(ctx, actor, billID, func(r BillRights) bool { return r.EditSplit }, func(tx pgx.Tx, b bills.Bill, sp *splits.Split, _ BillRights) error {
		in := in.Over(sp)
		if err := checkGroup(in.GroupID); err != nil {
			return err
		}
		if sp != nil && sp.GroupID != in.GroupID && actor != b.Owner {
			return ErrBillForbidden
		}
		if b.AccountID != nil {
			if err := s.splitAccount(ctx, tx, actor, b, sp, in); err != nil {
				return err
			}
			var err error
			out, _, err = s.viewBill(ctx, tx, actor, billID)
			return err
		}
		if err := checkSplittable(ctx, tx, b, sp, in.GroupID); err != nil {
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
		before, err := s.billState(ctx, tx, b, sp)
		if err != nil {
			return err
		}
		starts := sp == nil || sp.GroupID != in.GroupID
		payer, account := b.Owner, b.PaidFrom
		var shared []int64
		if sp != nil {
			payer, account = sp.Payer, sp.PaidFrom
			if shared, err = splits.SharedDues(ctx, tx, *sp); err != nil {
				return err
			}
		}
		if starts {
			if member, err := inGroup(ctx, tx, actor, in.GroupID); err != nil {
				return err
			} else if !member {
				return ErrNotFound
			}
			if sp != nil {
				if b, err = s.endSplit(ctx, tx, actor, b, sp); err != nil {
					return err
				}
			}
		}
		// A new split, which the owner starts, takes the due dates that the owner alone has.
		on, ok, err := s.splits.FirstToShare(ctx, tx, b, in.GroupID, in.FromOn, starts)
		if err != nil {
			return err
		}
		if !ok {
			return &ValidationError{Field: "fromOn", Message: splits.MessageNoDueDate}
		}
		in.FromOn = on
		if starts {
			if err := bills.ShareFrom(ctx, tx, b.ID, on); err != nil {
				return err
			}
		}
		now, err := s.splits.SetSplit(ctx, tx, actor, b, in)
		if err != nil {
			return err
		}
		if !starts {
			if err := splits.CheckShared(ctx, tx, now, shared); errors.Is(err, splits.ErrLeavesSplit) {
				return &ValidationError{Field: "fromOn", Message: splitsEntry}
			} else if err != nil {
				return err
			}
			if err := s.changeOnly(ctx, tx, actor, b, *sp, now); err != nil {
				return err
			}
		} else if now.Payer == payer && account != nil {
			if err := keepPaying(ctx, tx, &now, *account); err != nil {
				return err
			}
		}
		// The revision goes up, so a form opened before this cannot save.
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
		if err := s.makeDue(ctx, tx, b, &now); err != nil {
			return err
		}
		out, _, err = s.viewBill(ctx, tx, actor, billID)
		return err
	}, in.GroupID)
	if err != nil {
		return BillView{}, err
	}
	return out, nil
}

// changeOnly gives the entry of the one due date of a bill that does not repeat a
// new payer, bill type or percentages of the bill's split, which was was and is now.
// Once that due date is paid or its month settled, it is a ConflictError.
func (s *Service) changeOnly(ctx context.Context, tx pgx.Tx, actor money.PersonID, b bills.Bill, was, now splits.Split) error {
	if b.Schedule.Repeat != bills.Never || was.Payer == now.Payer && was.BillTypeID == now.BillTypeID && slices.Equal(was.Portions, now.Portions) {
		return nil
	}
	entries, err := s.splits.EntriesOf(ctx, tx, b.ID)
	if err != nil {
		return err
	}
	for id, e := range entries {
		if e.GroupID != now.GroupID || !e.ScheduledOn.Equal(b.Schedule.First) {
			continue
		}
		d, _, err := bills.LoadDue(ctx, tx, id)
		if err != nil {
			return err
		}
		// It says first what the due date refuses too: a settled month or a linked payer.
		if err := s.splits.SetEntrySplit(ctx, tx, actor, id, splits.EntryChange{BillTypeID: &now.BillTypeID, Payer: &now.Payer, Portions: now.Portions}); err != nil {
			return err
		}
		if d.Actual != nil || d.Closed {
			return &ConflictError{Reason: reasonSplitOnDue}
		}
	}
	return nil
}

// checkSplittable checks that a group can split the bill b, whose running split
// is sp. Groups count in US dollars, so a split with a group does not start on a
// bill in another currency, and not on one that moved to an account whose group shares one
// of its months already. The one that a group has can still change.
func checkSplittable(ctx context.Context, q querier, b bills.Bill, sp *splits.Split, group int64) error {
	if sp != nil && sp.GroupID == group {
		return nil
	}
	if b.AccountID != nil {
		return checkSplitAccount(ctx, q, *b.AccountID)
	}
	if sp == nil {
		if currency, err := currencyOf(ctx, q, b, nil); err != nil {
			return err
		} else if currency != usd {
			return &ConflictError{Reason: reasonBillDollars}
		}
	}
	if shared, err := sharedOnAccount(ctx, q, b.ID); err != nil {
		return err
	} else if shared {
		return &ConflictError{Reason: reasonMonthSplit}
	}
	paying := []*int64{b.PaidFrom}
	if sp != nil {
		paying = append(paying, sp.PaidFrom)
	}
	for _, id := range paying {
		if id == nil {
			continue
		}
		if ok, err := inDollars(ctx, q, *id); err != nil {
			return err
		} else if !ok {
			return &ConflictError{Reason: reasonBillDollars}
		}
	}
	return nil
}

// inDollars reports whether an account is in US dollars.
func inDollars(ctx context.Context, q querier, accountID int64) (bool, error) {
	a, err := readLinkAccount(ctx, q, accountID)
	return a.currency == usd, err
}

// canSplit reports whether SplitBill can split the bill b, whose running split is
// sp, or change its split, for an actor with the right to. It needs a due date from
// the split's start on that a group can cover: that of the split, or for the owner any of
// theirs or one that they make.
func (s *Service) canSplit(ctx context.Context, q querier, actor money.PersonID, b bills.Bill, sp *splits.Split) (bool, error) {
	var refused *ConflictError
	var group int64
	if sp != nil {
		group = sp.GroupID
	}
	if err := checkSplittable(ctx, q, b, sp, group); errors.As(err, &refused) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	groups := []int64{0} // no group's ID: a due date that has no entry
	if actor != b.Owner {
		groups = []int64{group}
	} else if err := collect(ctx, q, `select group_id from group_members where person_id = $1 order by group_id`, int64(actor), func(r pgx.Rows) error {
		var id int64
		err := r.Scan(&id)
		groups = append(groups, id)
		return err
	}); err != nil {
		return false, fmt.Errorf("list groups: %w", err)
	}
	in := splits.SplitInput{Payer: actor}
	if b.AccountID != nil {
		in.FromOn = s.today().AddDate(-1, 0, 0) // no older amount due is listed
	}
	if sp != nil {
		in.Payer, in.FromOn = sp.Payer, sp.FromOn
	}
	for _, in.GroupID = range groups {
		var ok bool
		var err error
		if b.AccountID != nil {
			_, ok, err = s.firstToSplit(ctx, q, b, in)
		} else {
			_, ok, err = s.splits.FirstToShare(ctx, q, b, in.GroupID, in.FromOn, in.GroupID != group)
		}
		if err != nil || ok {
			return ok, err
		}
	}
	return false, nil
}

// endSplit ends the running split sp of a locked bill and returns the bill as it is
// then. It makes the entries that are due by now first, so a payment made ahead of
// its month still counts.
func (s *Service) endSplit(ctx context.Context, tx pgx.Tx, actor money.PersonID, b bills.Bill, sp *splits.Split) (bills.Bill, error) {
	if err := s.makeDue(ctx, tx, b, sp); err != nil {
		return b, err
	}
	if err := s.splits.EndSplit(ctx, tx, actor, b); err != nil {
		return b, err
	}
	if b.AccountID != nil {
		return b, releaseDues(ctx, tx, b.ID)
	}
	return bills.Load(ctx, tx, b.ID)
}

// EndBillSplit ends a bill's running split, for a member of its group. The rules
// of splits.EndSplit say which entries stay. The bill goes on as its owner's,
// paid from the owner's own pick. A bill that no group splits is ErrNotSplit.
//
// The view returned has only the bill's ID and no Rights when the actor sees the
// bill no longer.
func (s *Service) EndBillSplit(ctx context.Context, actor money.PersonID, billID int64) (BillView, error) {
	var out BillView
	err := s.changeBill(ctx, actor, billID, func(r BillRights) bool { return r.EditSplit }, func(tx pgx.Tx, b bills.Bill, sp *splits.Split, _ BillRights) error {
		if sp == nil {
			return ErrNotSplit
		}
		before, err := s.billState(ctx, tx, b, sp)
		if err != nil {
			return err
		}
		if b, err = s.endSplit(ctx, tx, actor, b, sp); err != nil {
			return err
		}
		if b, err = bills.Save(ctx, tx, b); err != nil {
			return err
		}
		after, err := s.billState(ctx, tx, b, nil)
		if err != nil {
			return err
		}
		if err := s.recordBill(ctx, tx, &actor, splits.KindSharedChanged, before, after); err != nil {
			return err
		}
		out, _, err = s.viewBill(ctx, tx, actor, billID)
		if errors.Is(err, ErrNotFound) {
			out = BillView{Bill: bills.Bill{ID: billID}, Kind: KindBill}
			return nil
		}
		return err
	})
	if err != nil {
		return BillView{}, err
	}
	return out, nil
}

// SetSplitPaidFrom picks the account the actor pays a split bill from, or clears
// the pick when accountID is nil. Only the split's payer can: anyone else who
// sees the bill gets ErrForbidden. The rules of pickPaying apply. A bill that no
// group splits is ErrNotSplit: UpdateBill changes the owner's own pick.
func (s *Service) SetSplitPaidFrom(ctx context.Context, actor money.PersonID, billID int64, accountID *int64) error {
	return s.changeBill(ctx, actor, billID, func(r BillRights) bool { return r.EditSplit }, func(tx pgx.Tx, b bills.Bill, sp *splits.Split, _ BillRights) error {
		switch {
		case sp == nil:
			return ErrNotSplit
		case sp.Payer != actor:
			return ErrBillForbidden
		}
		if err := pickPaying(ctx, tx, actor, sp, accountID, "paidFromAccountId"); err != nil {
			return err
		}
		_, err := bills.Save(ctx, tx, b)
		return err
	})
}
