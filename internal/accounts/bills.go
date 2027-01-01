package accounts

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
	"github.com/ReignBock/myfi/internal/splits"
)

// Bills. A bill belongs to the person who made it. Who else may see and change
// it follows from the account it is paid from, or, while a group splits it, from
// membership of that group: billRights decides. The rows are in the bills
// package, and splits and their entries in the splits package.
//
// Lock order: the groups' rows, then the bill's row, then account rows in ID
// order. splits.LockBill takes the first two.

const (
	maxBillName = 80
	// A new date may be from billMonthsBack months before today to
	// billMonthsAhead months after it, so a mistyped year is caught.
	billMonthsBack  = 24
	billMonthsAhead = 12
)

const (
	reasonStopped     = "This bill is stopped, so it cannot change."
	reasonBillPaid    = "This bill is already paid. Change the date on its due date instead."
	reasonDateTaken   = "This bill has another due date on that day. Choose another day."
	reasonHasPayment  = "This bill has a payment, so it cannot be deleted. Stop it instead."
	reasonUnlinkFirst = "A linked transaction pays this bill. Unlink it, then delete the bill."
	reasonClearFirst  = "This bill has an actual amount. Clear it, then delete the bill."
	reasonOpenFirst   = "This bill is marked Paid another way. Undo that, then delete the bill."
	reasonAmountOnDue = "This bill's due date is in another currency than the bill. Change it on the due date instead."
	reasonSplitOnDue  = "This bill's due date is already paid. Change its split on the due date instead."
	reasonHasEntry    = "This bill has a month shared with a group, so it cannot be deleted. Stop it instead."
	reasonPaidByLink  = "A linked transaction already pays this due date."
	reasonStaleBill   = "This bill changed. Check it and save again."
	billAccountNotice = "Choose an account that you can edit."
	reasonPrivateDue  = "The next due date is not split and holds details of its own. Choose a day before the split starts."
	reasonNotSplitDue = "This due date is not split. Choose a day before the split starts."
	reasonLeavesSplit = "This bill has a due date that is not split between that day and the start of the split. Choose a later day."
	ownerAccount      = "Choose an account that the bill's owner can edit too."
	reasonBillDollars = "Only a bill in US dollars can be split."
	dollarAccount     = "Only a bill in US dollars can be split. Choose an account in US dollars."
	reasonOnlyDue     = "This is the bill's only due date. Stop or delete the bill instead."
	reasonPaidDue     = "This due date is paid, so it cannot be removed."
	reasonRemovedDate = "The due date on that day was removed. Choose another day."
	needSplitStart    = "Choose the first due date to split."
	splitsEntry       = "A due date before this day is already split. Choose an earlier day."
)

// What a person is told when the reason is something they may not see.
const (
	reasonCannotChange = "You cannot change this due date."
	reasonCannotDelete = "This bill cannot be deleted. Stop it instead."
	reasonCannotUseDay = "This bill cannot use that day. Choose another day."
)

// BillRights is what one person may do with a bill. Edit covers the bill and
// its due dates, EditSplit the split, and End stopping and deleting the bill.
// Anonymous means the person sees only that the account pays a split bill, on
// which date and how much.
type BillRights struct{ See, Edit, EditSplit, End, Anonymous bool }

// billRights returns what the actor may do with the bill b, whose running split
// is sp, nil for none. Without any right See is false.
//
// The owner may do everything, but a split is for members of its group alone.
// While a group splits the bill, its members have equal rights over it, and
// anyone else who sees the account it is paid from sees it without names.
// Otherwise the rights on the account it is paid from decide.
//
// The bill of an account's payment is for the people who see that account, and
// for the members of the group that splits it. Nobody changes or ends it. Only
// the account's owner splits it, and then the members change the split. One that
// is stopped is only a record, which nobody sees.
func (s *Service) billRights(ctx context.Context, q querier, actor money.PersonID, b bills.Bill, sp *splits.Split) (BillRights, error) {
	if actor <= 0 {
		return BillRights{}, nil
	}
	member := false
	if sp != nil {
		var err error
		if member, err = inGroup(ctx, q, actor, sp.GroupID); err != nil {
			return BillRights{}, err
		}
	}
	if b.AccountID != nil && b.Schedule.StoppedOn != nil {
		return BillRights{}, nil
	}
	if b.AccountID != nil {
		have, err := rightsOn(ctx, q, actor, *b.AccountID)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return BillRights{}, err
		}
		if member || err == nil {
			return BillRights{See: true, EditSplit: member || sp == nil && have == RightsOwner}, nil
		}
		if sp == nil {
			return BillRights{}, nil
		}
	} else if actor == b.Owner || member {
		return BillRights{See: true, Edit: true, EditSplit: sp == nil || member, End: true}, nil
	}
	account := payingAccount(b, sp)
	if account == nil {
		return BillRights{}, nil
	}
	have, err := rightsOn(ctx, q, actor, *account)
	if errors.Is(err, ErrNotFound) {
		return BillRights{}, nil
	}
	if err != nil {
		return BillRights{}, err
	}
	if sp != nil {
		return BillRights{See: true, Anonymous: true}, nil
	}
	edit := have.atLeast(RightsEdit)
	return BillRights{See: true, Edit: edit, End: edit}, nil
}

func inGroup(ctx context.Context, q querier, actor money.PersonID, group int64) (bool, error) {
	var in bool
	if err := q.QueryRow(ctx, `select exists (select 1 from group_members where group_id = $1 and person_id = $2)`,
		group, int64(actor)).Scan(&in); err != nil {
		return false, fmt.Errorf("check group member: %w", err)
	}
	return in, nil
}

// payingAccount returns the account a bill is paid from: the payer's pick while
// a group splits it, else the owner's.
func payingAccount(b bills.Bill, sp *splits.Split) *int64 {
	if sp != nil {
		return sp.PaidFrom
	}
	return b.PaidFrom
}

// fromBills turns an error of the bills or splits package into this package's
// kind.
func fromBills(err error) error {
	switch {
	case errors.Is(err, bills.ErrNotFound):
		return ErrNotFound
	case errors.Is(err, bills.ErrPaid):
		return &ConflictError{Reason: reasonBillPaid}
	case errors.Is(err, bills.ErrDateTaken):
		return &ConflictError{Reason: reasonDateTaken}
	case errors.Is(err, bills.ErrDateRemoved):
		return &ConflictError{Reason: reasonRemovedDate}
	case errors.Is(err, bills.ErrPrivate):
		return &ConflictError{Reason: reasonPrivateDue}
	case errors.Is(err, splits.ErrLeavesSplit):
		return &ConflictError{Reason: reasonLeavesSplit}
	case errors.Is(err, bills.ErrKept):
		return &ConflictError{Reason: reasonCannotChange}
	}
	return fromSplits(err)
}

// BillInput is what a person enters for a bill. PaidFrom nil means no account.
// Actual and Split are for a new bill: Actual is what was already paid on its
// first due date, and a Split with no FromOn covers it from that date. Revision
// is for a change: that of the view the person was shown.
type BillInput struct {
	Name     string
	Expected money.Cents
	FirstOn  time.Time
	Repeat   bills.Repeat
	PaidFrom *int64
	Actual   *money.Cents       // Already paid
	Split    *splits.SplitInput // nil: not split
	Revision int64
}

// check checks and cleans in. cur is the bill being changed, as the person sees
// it, nil for a new one. An unchanged first date may be outside the window of a new one.
func (in BillInput) check(cur *bills.Bill, today time.Time) (BillInput, error) {
	in.Name = strings.TrimSpace(in.Name)
	if n := utf8.RuneCountInString(in.Name); n < 1 || n > maxBillName {
		return in, &ValidationError{Field: "name", Message: "A name is 1 to 80 characters."}
	}
	if err := checkAmount(&in.Expected, "expectedCents"); err != nil {
		return in, err
	}
	switch in.Repeat {
	case bills.Never, bills.Monthly, bills.Yearly:
	default:
		return in, &ValidationError{Field: "repeat", Message: "Choose never, monthly, or yearly."}
	}
	if in.FirstOn.IsZero() {
		return in, &ValidationError{Field: "firstOn", Message: "Enter the due date."}
	}
	in.FirstOn = months.DateOf(in.FirstOn)
	if cur == nil || !in.FirstOn.Equal(cur.Schedule.First) {
		if err := checkBillDate(in.FirstOn, today, "firstOn"); err != nil {
			return in, err
		}
	}
	if cur != nil && in.Actual != nil {
		return in, &ValidationError{Field: "actualCents", Message: "Enter the actual amount on the due date."}
	}
	if cur != nil && in.Split != nil {
		return in, &ValidationError{Field: "split", Message: "Change the split on its own."}
	}
	if in.Split != nil {
		if err := checkGroup(in.Split.GroupID); err != nil {
			return in, err
		}
	}
	return in, checkAmount(in.Actual, "actualCents")
}

// checkGroup checks that a person named a group to split with.
func checkGroup(id int64) error {
	if id <= 0 {
		return &ValidationError{Field: "groupId", Message: "Choose the group."}
	}
	return nil
}

func checkAmount(c *money.Cents, field string) error {
	if c != nil && (*c < 1 || *c > money.MaxBillCents) {
		return &ValidationError{Field: field, Message: money.AmountRange}
	}
	return nil
}

func checkBillDate(on, today time.Time, field string) error {
	first, last := today.AddDate(0, -billMonthsBack, 0), today.AddDate(0, billMonthsAhead, 0)
	if on.Before(first) || on.After(last) {
		return &ValidationError{Field: field, Message: fmt.Sprintf("The date must be from %s to %s.",
			first.Format(time.DateOnly), last.Format(time.DateOnly))}
	}
	return nil
}

// checkBillAccount locks an account and checks that the actor and the bill's
// owner can edit it: a private bill may be paid from any of those. Any other
// account, one the actor cannot see included, is a ValidationError.
func checkBillAccount(ctx context.Context, tx pgx.Tx, actor, owner money.PersonID, accountID int64) error {
	bad := &ValidationError{Field: "paidFromAccountId", Message: billAccountNotice}
	if err := lockAccount(ctx, tx, accountID); errors.Is(err, ErrNotFound) {
		return bad
	} else if err != nil {
		return err
	}
	if ok, err := canEdit(ctx, tx, actor, accountID); err != nil {
		return err
	} else if !ok {
		return bad
	}
	if ok, err := canEdit(ctx, tx, owner, accountID); err != nil {
		return err
	} else if !ok {
		return &ValidationError{Field: "paidFromAccountId", Message: ownerAccount}
	}
	return nil
}

// seesPart reports whether the actor, who sees the bill, sees only the due dates
// its running split sp covers, and of those none with an entry of a group they
// are not in. The rest is the owner's alone.
func seesPart(actor money.PersonID, b bills.Bill, sp *splits.Split) bool {
	return sp != nil && actor != b.Owner
}

// firstCovered returns the first date a running split covers, or its start when
// it covers none yet. It passes over a due date with another group's entry.
func (s *Service) firstCovered(ctx context.Context, q querier, b bills.Bill, sp splits.Split) (time.Time, error) {
	on, ok, err := s.splits.FirstToShare(ctx, q, b, sp.GroupID, sp.FromOn, false)
	if err != nil || !ok {
		return sp.FromOn, err
	}
	return on, nil
}

// firstSeen returns the first due date of the bill as the actor sees it.
func (s *Service) firstSeen(ctx context.Context, q querier, actor money.PersonID, b bills.Bill, sp *splits.Split) (time.Time, error) {
	if !seesPart(actor, b, sp) || !b.Schedule.First.Before(sp.FromOn) {
		return b.Schedule.First, nil
	}
	return s.firstCovered(ctx, q, b, *sp)
}

// hasPrivatePart reports whether the bill has due dates the actor does not see,
// from before its split.
func hasPrivatePart(ctx context.Context, q querier, actor money.PersonID, b bills.Bill, sp *splits.Split) (bool, error) {
	if !seesPart(actor, b, sp) {
		return false, nil
	}
	return bills.HasDue(ctx, q, b, time.Time{}, sp.FromOn.AddDate(0, 0, -1))
}

// keptDues returns the stored due dates of the bill that a change by the actor
// leaves as they are: those they do not see, and those with an entry of a group
// they are not in, once its split ended or its month is settled. Of an account's bill,
// whose split alone can change, they are only the latter: see dueToChange.
func keptDues(ctx context.Context, tx pgx.Tx, actor money.PersonID, b bills.Bill, sp *splits.Split) ([]int64, error) {
	kept, err := splits.ClosedDues(ctx, tx, actor, b.ID, sp)
	if err != nil || !seesPart(actor, b, sp) || b.AccountID != nil {
		return kept, err
	}
	rows, err := tx.Query(ctx, `select id from bill_dues where bill_id = $1 and scheduled_on < $2 order by id`, b.ID, sp.FromOn)
	if err != nil {
		return nil, fmt.Errorf("list due dates before the split: %w", err)
	}
	before, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, fmt.Errorf("list due dates before the split: %w", err)
	}
	private, err := splits.PrivateDues(ctx, tx, *sp)
	return slices.Concat(kept, before, private), err
}

// checkFirst checks a new first date for the bill from a person who sees only
// part of it: it may not be in a month before the first due date they see. The
// answer is the same whether a hidden due date is in the way or not.
func (s *Service) checkFirst(ctx context.Context, tx pgx.Tx, actor money.PersonID, b bills.Bill, sp *splits.Split, on time.Time, field string) error {
	private, err := hasPrivatePart(ctx, tx, actor, b, sp)
	if err != nil || !private {
		return err
	}
	seen, err := s.firstSeen(ctx, tx, actor, b, sp)
	if err != nil {
		return err
	}
	if from := months.Of(seen).FirstDay(); on.Before(from) {
		return &ValidationError{Field: field, Message: fmt.Sprintf("The date must be %s or later.", from.Format(time.DateOnly))}
	}
	return nil
}

// changeBill runs fn in a transaction with the bill locked, after checking that
// allowed accepts the actor's rights. A bill the actor cannot see is
// ErrNotFound, and one they see with too few rights ErrBillForbidden. What nobody
// may do with the bill of an account's payment is a ConflictError, but never for
// someone who sees the bill without names: it would tell what kind it is. groups
// are those it may be split with next, to lock with its own.
func (s *Service) changeBill(ctx context.Context, actor money.PersonID, id int64, allowed func(BillRights) bool,
	fn func(tx pgx.Tx, b bills.Bill, sp *splits.Split, r BillRights) error, groups ...int64) error {
	if s.splits == nil {
		return errNoSplits
	}
	return fromBills(pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		b, sp, changed := splits.LockBill(ctx, tx, id, groups...)
		if changed != nil && !errors.Is(changed, splits.ErrSplitChanged) {
			return changed
		}
		r, err := s.billRights(ctx, tx, actor, b, sp)
		if err != nil {
			return err
		}
		if !r.See {
			return ErrNotFound
		}
		if r.Anonymous {
			return ErrBillForbidden
		}
		if !allowed(r) {
			if b.AccountID != nil && !allowed(BillRights{See: true, EditSplit: true}) {
				return &ConflictError{Reason: splits.ReasonAccountBill}
			}
			return ErrBillForbidden
		}
		if changed != nil {
			return changed
		}
		err = fn(tx, b, sp, r)
		hidden := errors.Is(err, bills.ErrDateTaken) || errors.Is(err, bills.ErrDateRemoved) || errors.Is(err, bills.ErrPrivate) || errors.Is(err, splits.ErrLeavesSplit)
		if hidden && seesPart(actor, b, sp) {
			return &ConflictError{Reason: reasonCannotUseDay} // by a due date they may not see
		}
		return err
	}))
}

// makeDue makes the due dates of a locked bill that are due by now, and the
// entries of its split.
func (s *Service) makeDue(ctx context.Context, tx pgx.Tx, b bills.Bill, sp *splits.Split) error {
	if b.AccountID != nil {
		if sp == nil {
			return nil
		}
		return s.syncSplit(ctx, tx, nil, b, sp)
	}
	if _, err := bills.MakeDues(ctx, tx, b, s.today(), bills.MakeThrough(s.today())); err != nil {
		return err
	}
	if sp == nil {
		return nil
	}
	_, err := s.splits.MakeEntries(ctx, tx, b, *sp)
	return err
}

// CreateBill makes a bill of the actor's. PaidFrom is any account the actor can
// edit. With Split a group shares it from the start: the rules of
// splits.SetSplit apply. PaidFrom is then the owner's pick for when the split
// ends, and also the split's when the actor is its payer, which takes the
// accounts of SetSplitPaidFrom only. With a Split it must be in US dollars,
// whoever pays. Afterwards myFi looks for payments of it
// (matchBill), which the view does not have yet.
func (s *Service) CreateBill(ctx context.Context, actor money.PersonID, in BillInput) (BillView, error) {
	return s.createBill(ctx, actor, in, nil)
}

// createBill is CreateBill, with pay run on the new bill before it is stored. pay
// is nil or links a transaction of the account from.
func (s *Service) createBill(ctx context.Context, actor money.PersonID, in BillInput, pay func(tx pgx.Tx, b bills.Bill) error, from ...int64) (BillView, error) {
	if s.splits == nil {
		return BillView{}, errNoSplits
	}
	if err := requirePerson(ctx, s.db, actor); err != nil {
		return BillView{}, err
	}
	in, err := in.check(nil, s.today())
	if err != nil {
		return BillView{}, err
	}
	var out BillView
	err = fromBills(pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if in.Split != nil {
			if err := s.splits.LockGroupForLink(ctx, tx, actor, in.Split.GroupID); err != nil {
				return err
			}
		}
		if in.PaidFrom != nil {
			if _, err := tx.Exec(ctx, `select id from accounts where id = any($1) order by id for update`, append(from, *in.PaidFrom)); err != nil {
				return fmt.Errorf("lock the accounts of a new bill: %w", err)
			}
			if err := checkBillAccount(ctx, tx, actor, actor, *in.PaidFrom); err != nil {
				return err
			}
			if in.Split != nil {
				if ok, err := inDollars(ctx, tx, *in.PaidFrom); err != nil {
					return err
				} else if !ok {
					return &ValidationError{Field: "paidFromAccountId", Message: dollarAccount}
				}
			}
		}
		b, err := bills.Insert(ctx, tx, bills.Bill{Owner: actor, Name: in.Name, Expected: &in.Expected, PaidFrom: in.PaidFrom,
			Schedule: bills.Schedule{First: in.FirstOn, Repeat: in.Repeat}})
		if err != nil {
			return err
		}
		if in.Actual != nil {
			d, err := bills.StoreDue(ctx, tx, b, in.FirstOn)
			if err != nil {
				return err
			}
			d.Actual = in.Actual
			if _, err := bills.SaveDue(ctx, tx, d, actor, s.now()); err != nil {
				return err
			}
		}
		var sp *splits.Split
		if in.Split != nil {
			share := *in.Split
			if share.FromOn.IsZero() {
				share.FromOn = in.FirstOn
			}
			share.FromOn = months.DateOf(share.FromOn)
			set, err := s.splits.SetSplit(ctx, tx, actor, b, share)
			if err != nil {
				return err
			}
			sp = &set
			if in.PaidFrom != nil && sp.Payer == actor {
				if err := pickPaying(ctx, tx, actor, sp, in.PaidFrom, "paidFromAccountId"); err != nil {
					return err
				}
			}
		}
		added, err := s.billState(ctx, tx, b, sp)
		if err != nil {
			return err
		}
		if err := s.recordBill(ctx, tx, &actor, splits.KindSharedAdded, nil, added); err != nil {
			return err
		}
		if err := s.makeDue(ctx, tx, b, sp); err != nil {
			return err
		}
		if pay != nil {
			if err := pay(tx, b); err != nil {
				return err
			}
		}
		out, _, err = s.viewBill(ctx, tx, actor, b.ID)
		return err
	}))
	if err != nil {
		return BillView{}, err
	}
	s.matchBill(ctx, out.ID)
	return out, nil
}

// UpdateBill replaces what a person entered for a bill, but not its split or an
// actual amount. in.Revision is that of the view they were shown: when the bill
// changed since, it is a ConflictError.
//
// A new amount, first date or repeat applies to the unpaid due dates of today or
// later, by the rules of bills.AlignDues once the bill has started: the next due
// date never becomes overdue, and after it nothing is due before the new first
// date. A bill that has not started moves whole, as bills.MoveWhole says. Earlier
// and paid due dates keep what they had, and so does the name of an entry already
// made for one of them. A first date sent back as it was shown keeps the day the
// bill repeats on, also when the date shown is on another one.
//
// When the bill stops repeating, its upcoming due date moves to the new first
// date, and the other unpaid ones of today or later go with their entries. The
// one due date of a bill that does not repeat moves while it is unpaid; a new
// date for a paid one is a ConflictError, as is any change to a stopped bill, and
// one to an entry in a settled month. The due dates of keptDues stay as they are.
// One from before the split never moves into it: see bills.ToMove. One with an
// entry that would leave the split is a ConflictError.
//
// The amount is in the currency of the account it is saved with, or without one in the
// currency that the bill has. When an account brings another currency, every unpaid
// due date takes the amount, overdue or not: bills.Save.
//
// PaidFrom replaces the account the view shows, and nil clears it. A person who
// cannot see that account gives nil and changes nothing. While a group splits
// the bill only its payer changes it: ErrForbidden for anyone else. The view
// returned has no Rights when the change took the actor's.
func (s *Service) UpdateBill(ctx context.Context, actor money.PersonID, id int64, in BillInput) (BillView, error) {
	var out BillView
	err := s.changeBill(ctx, actor, id, func(r BillRights) bool { return r.Edit }, func(tx pgx.Tx, b bills.Bill, sp *splits.Split, r BillRights) error {
		if in.Revision != b.Revision {
			return &ConflictError{Reason: reasonStaleBill}
		}
		shown := b
		var err error
		if shown.Schedule.First, err = s.firstSeen(ctx, tx, actor, b, sp); err != nil {
			return err
		}
		in, err := in.check(&shown, s.today())
		if err != nil {
			return err
		}
		if b.Schedule.StoppedOn != nil {
			return &ConflictError{Reason: reasonStopped}
		}
		before, err := s.billState(ctx, tx, b, sp)
		if err != nil {
			return err
		}
		next := bills.Schedule{First: in.FirstOn, Repeat: in.Repeat}
		if in.FirstOn.Equal(shown.Schedule.First) && in.Repeat == b.Schedule.Repeat {
			next = b.Schedule
		} else {
			// The bill keeps the day it was given, also when a shorter month has it on its
			// last day: with its first date, or with a new repeat from any of its dates.
			first, day := shown.Schedule.First, b.Schedule.DueDay()
			own := in.FirstOn.Equal(first) || in.Repeat != b.Schedule.Repeat && len(b.Schedule.Dates(in.FirstOn, in.FirstOn)) > 0
			if own && months.DueDate(months.Of(in.FirstOn), day).Equal(in.FirstOn) {
				next.Day = day
			} else if in.FirstOn.Equal(first) && in.Repeat == bills.Monthly {
				next.First, next.Day, next.From = b.Schedule.First, day, &first
			}
			if err := s.checkFirst(ctx, tx, actor, b, sp, in.FirstOn, "firstOn"); err != nil {
				return err
			}
		}
		if sp != nil {
			now := *sp
			sp = &now
		}
		picked, err := changePaying(ctx, tx, actor, &b, sp, in.PaidFrom)
		if err != nil {
			return err
		}
		b.Name = in.Name
		var shared []int64
		if sp != nil {
			if shared, err = splits.SharedDues(ctx, tx, *sp); err != nil {
				return err
			}
		}
		if b, sp, err = s.reschedule(ctx, tx, actor, before.bill, b, sp, in.Expected, next, picked); err != nil {
			return err
		}
		if sp != nil {
			if err := splits.CheckShared(ctx, tx, *sp, shared); err != nil {
				return err
			}
		}
		after, err := s.billState(ctx, tx, b, sp)
		if err != nil {
			return err
		}
		if err := s.recordBill(ctx, tx, &actor, splits.KindSharedChanged, before, after); err != nil {
			return err
		}
		if err := s.makeDue(ctx, tx, b, sp); err != nil {
			return err
		}
		b, sp, now, err := s.readBill(ctx, tx, actor, id)
		if err != nil {
			return err
		}
		if now.See {
			r = now
		}
		if out, _, err = s.billView(ctx, tx, actor, b, sp, r); err != nil {
			return err
		}
		out.Rights = now
		return nil
	})
	if err != nil {
		return BillView{}, err
	}
	s.matchBill(ctx, id)
	return out, nil
}

// reschedule saves b, the bill old with a new name and account, with a new
// amount and schedule, and brings its due dates and entries in line. picked says
// that its split has a new paying account. It returns the bill and its split as
// they are now.
func (s *Service) reschedule(ctx context.Context, tx pgx.Tx, actor money.PersonID, old, b bills.Bill, sp *splits.Split,
	expected money.Cents, next bills.Schedule, picked bool) (bills.Bill, *splits.Split, error) {
	moved := !next.First.Equal(old.Schedule.First) || next.Repeat != old.Schedule.Repeat
	changed := moved || old.Expected == nil || *old.Expected != expected
	if !changed && !picked && b.Name == old.Name && money.Same(b.PaidFrom, old.PaidFrom) && b.Currency == old.Currency {
		return b, sp, nil
	}
	b.Expected = &expected
	var aligned []int64
	var err error
	if changed {
		// What was due before today, or is not the actor's to change, stays as
		// the bill was.
		through := s.today().AddDate(0, 0, -1)
		if seesPart(actor, old, sp) && sp.FromOn.After(s.today()) {
			through = sp.FromOn.AddDate(0, 0, -1)
		}
		if _, err := bills.MakeDues(ctx, tx, old, s.today(), through); err != nil {
			return b, sp, err
		}
		made, err := bills.Load(ctx, tx, old.ID)
		if err != nil {
			return b, sp, err
		}
		old.MadeThrough, b.MadeThrough = made.MadeThrough, made.MadeThrough
	}
	kept, err := keptDues(ctx, tx, actor, old, sp)
	if err != nil {
		return b, sp, err
	}
	if changed {
		foreign, only, err := foreignDues(ctx, tx, b, sp)
		if err != nil {
			return b, sp, err
		}
		if only && next.Repeat == bills.Never && !slices.Contains(kept, foreign[0]) {
			return b, sp, &ConflictError{Reason: reasonAmountOnDue}
		}
		kept = append(kept, foreign...)
	}
	whole := false
	if moved && next.Repeat != bills.Never && len(kept) == 0 {
		started, err := bills.Started(ctx, tx, old, s.today())
		if err != nil {
			return b, sp, err
		}
		whole = !started
	}
	switch {
	case whole && sp != nil:
		on, err := bills.InPlace(ctx, tx, old, next, sp.FromOn)
		if err != nil {
			return b, sp, err
		}
		now, err := splits.StartOn(ctx, tx, *sp, on)
		if err != nil {
			return b, sp, err
		}
		sp = &now
	case moved && sp != nil:
		private, err := hasPrivatePart(ctx, tx, actor, old, sp)
		if err != nil {
			return b, sp, err
		}
		now, err := splits.MoveStart(ctx, tx, old, next, s.today(), *sp, kept)
		if err != nil {
			return b, sp, err
		}
		if private && next.Repeat == bills.Never && next.First.Before(now.FromOn) {
			return b, sp, &ConflictError{Reason: reasonCannotUseDay}
		}
		sp = &now
	}
	var shared time.Time // the start of the split
	if sp != nil {
		shared = sp.FromOn
	}
	if whole {
		var made time.Time
		if aligned, made, err = bills.MoveWhole(ctx, tx, old, &expected, next, s.today()); err != nil {
			return b, sp, err
		}
		b.MadeThrough = &made
	} else if changed {
		if today := s.today(); moved && next.Repeat != bills.Never && next.First.Before(today) && (next.From == nil || next.From.Before(today)) {
			next.From = &today // nothing new is due before today
		}
		if aligned, err = bills.AlignDues(ctx, tx, old, &expected, next, s.today(), shared, kept); err != nil {
			return b, sp, err
		}
	}
	if changed && next.Repeat == bills.Never {
		if err := s.dropOthers(ctx, tx, actor, old, sp, next, kept); err != nil {
			return b, sp, err
		}
	}
	if moved || changed && next.Repeat == bills.Never {
		b, err = bills.Reschedule(ctx, tx, b, next, s.today(), shared, append(aligned, kept...))
	} else {
		b, err = bills.Save(ctx, tx, b)
	}
	if err != nil {
		return b, sp, err
	}
	return b, sp, s.splits.FollowBill(ctx, tx, actor, b, old.Name, aligned, kept)
}

// foreignDues returns the unpaid due dates of the bill b that are in another
// currency than the bill, so its amount is not theirs: those with an entry of a
// split that ended. only says that the first is the one due date of a bill that
// does not repeat.
func foreignDues(ctx context.Context, tx pgx.Tx, b bills.Bill, sp *splits.Split) (ids []int64, only bool, err error) {
	if currency, err := currencyOf(ctx, tx, b, sp); err != nil || currency == usd {
		return nil, false, err
	}
	err = collect(ctx, tx, `select d.id, b.repeat = 'never' and d.scheduled_on = b.first_on as sole from bill_dues d join bills b on b.id = d.bill_id
		where b.id = $1 and `+waiting+` and exists (select 1 from split_entries e where e.bill_due_id = d.id and e.deleted_at is null)
		order by sole desc, d.id`, b.ID, func(r pgx.Rows) error {
		var id int64
		var is bool
		err := r.Scan(&id, &is)
		ids, only = append(ids, id), only || is
		return err
	})
	if err != nil {
		return nil, false, fmt.Errorf("list the due dates of bill %d in another currency: %w", b.ID, err)
	}
	return ids, only, nil
}

// dropOthers prepares the bill old for a change to next, which does not repeat:
// the unpaid due dates of today or later that do not become its one date lose
// their entries. An entry the actor may not change refuses it.
func (s *Service) dropOthers(ctx context.Context, tx pgx.Tx, actor money.PersonID, old bills.Bill, sp *splits.Split, next bills.Schedule, kept []int64) error {
	var shared, seen time.Time
	if sp != nil {
		shared = sp.FromOn
	}
	if seesPart(actor, old, sp) {
		seen = sp.FromOn
	}
	if err := s.splits.CheckUnsettled(ctx, tx, actor, old.ID, seen, sp); err != nil || old.Schedule.Repeat == bills.Never {
		return err
	}
	only, _, err := bills.ToMove(ctx, tx, old, next, s.today(), shared, kept)
	if err != nil {
		return err
	}
	return s.removeUnpaid(ctx, tx, actor, old.ID, append([]int64{only.ID}, kept...))
}

// removeUnpaid deletes the entries of a bill's unpaid due dates of today or
// later, those in except aside, in every group and month that is not settled.
func (s *Service) removeUnpaid(ctx context.Context, tx pgx.Tx, actor money.PersonID, billID int64, except []int64) error {
	entries, err := s.splits.EntriesOf(ctx, tx, billID)
	if err != nil {
		return err
	}
	groups := map[int64]bool{}
	for _, e := range entries {
		groups[e.GroupID] = true
	}
	for _, g := range slices.Sorted(maps.Keys(groups)) {
		if err := s.splits.RemoveUnpaid(ctx, tx, &actor, billID, g, s.today(), except); err != nil {
			return err
		}
	}
	return nil
}

// changePaying gives a bill the account a person entered, when it is not the
// one they see. It changes b for the caller to save, or the split sp itself,
// which it reports. A bill without an account stays in the currency it was in.
func changePaying(ctx context.Context, tx pgx.Tx, actor money.PersonID, b *bills.Bill, sp *splits.Split, account *int64) (bool, error) {
	shown, _, err := seenPaying(ctx, tx, actor, *b, sp)
	if err != nil || money.Same(shown, account) {
		return false, err
	}
	if sp != nil {
		if sp.Payer != actor {
			return false, ErrBillForbidden
		}
		return true, pickPaying(ctx, tx, actor, sp, account, "paidFromAccountId")
	}
	if account != nil {
		if err := checkBillAccount(ctx, tx, actor, b.Owner, *account); err != nil {
			return false, err
		}
	} else if b.Currency, err = currencyOf(ctx, tx, *b, nil); err != nil {
		return false, err
	}
	b.PaidFrom = account
	return false, nil
}

// StopBill stops a bill today, so nothing is due from today on. Paid and
// overdue due dates stay. The unpaid ones of today or later go, with their
// entries, except those of keptDues. For a person who sees only part of the bill
// it stops no earlier than its split starts. Stopping a bill stopped by then
// changes nothing.
func (s *Service) StopBill(ctx context.Context, actor money.PersonID, id int64) error {
	return s.changeBill(ctx, actor, id, func(r BillRights) bool { return r.End }, func(tx pgx.Tx, b bills.Bill, sp *splits.Split, _ BillRights) error {
		on := s.today()
		if seesPart(actor, b, sp) && sp.FromOn.After(on) {
			on = sp.FromOn
		}
		if b.Schedule.StoppedOn != nil && !b.Schedule.StoppedOn.After(on) {
			return nil
		}
		before, err := s.billState(ctx, tx, b, sp)
		if err != nil {
			return err
		}
		kept, err := keptDues(ctx, tx, actor, b, sp)
		if err != nil {
			return err
		}
		if err := s.removeUnpaid(ctx, tx, actor, b.ID, kept); err != nil {
			return err
		}
		if b, err = bills.Stop(ctx, tx, b, on, s.today(), kept); err != nil {
			return err
		}
		after, err := s.billState(ctx, tx, b, sp)
		if err != nil {
			return err
		}
		if err := s.recordBill(ctx, tx, &actor, splits.KindSharedStopped, before, after); err != nil {
			return err
		}
		// Dates before today that were not made yet are overdue.
		return s.makeDue(ctx, tx, b, sp)
	})
}

// DeleteBill deletes a bill that holds nothing, with its history. One with a
// payment, an actual amount, a due date Paid another way or a split entry is a
// ConflictError: it can only be stopped. So is one with something the actor does
// not see, and then the reason does not say what. A group that splits the bill
// keeps a record of it.
//
// The unpaid entry of a bill that does not repeat goes with it, for a member of its
// group while its month is not settled. While such a bill is paid, the reason says
// what to undo first.
func (s *Service) DeleteBill(ctx context.Context, actor money.PersonID, id int64) error {
	return s.changeBill(ctx, actor, id, func(r BillRights) bool { return r.End }, func(tx pgx.Tx, b bills.Bill, sp *splits.Split, _ BillRights) error {
		if refused, err := whyKept(ctx, tx, actor, b, sp); err != nil {
			return err
		} else if refused != "" {
			return &ConflictError{Reason: refused}
		}
		entries, err := s.splits.EntriesOf(ctx, tx, id)
		if err != nil {
			return err
		}
		for _, e := range entries { // the one of a bill that does not repeat
			if err := s.splits.RemoveEntry(ctx, tx, &actor, e.GroupID, e.ID); err != nil {
				return err
			}
		}
		if sp != nil {
			before, err := s.billState(ctx, tx, b, sp)
			if err != nil {
				return err
			}
			if err := s.splits.RecordBill(ctx, tx, &actor, splits.KindSharedRemoved, sp.GroupID, before.shared(), nil); err != nil {
				return err
			}
		}
		for _, sql := range []string{
			`delete from suggestions where target_kind = 'bill' and target_id in (select id from bill_dues where bill_id = $1)`,
			`delete from auto_confirm where target_kind = 'bill' and target_id = $1`,
		} {
			if _, err := tx.Exec(ctx, sql, id); err != nil {
				return fmt.Errorf("remove what names bill %d: %w", id, err)
			}
		}
		if err := splits.DropSplits(ctx, tx, id); err != nil {
			return err
		}
		return bills.Delete(ctx, tx, id)
	})
}

// whyKept returns why the actor, who may end the bill, cannot delete it, or "" when
// they can: see DeleteBill.
func whyKept(ctx context.Context, q querier, actor money.PersonID, b bills.Bill, sp *splits.Split) (string, error) {
	private, err := hasPrivatePart(ctx, q, actor, b, sp)
	if err != nil {
		return "", err
	}
	var seen time.Time
	if private {
		seen = sp.FromOn
	}
	hidden, err := hiddenDues(ctx, q, actor, b, sp)
	if err != nil {
		return "", err
	}
	// A group's entry is named only to its members. free says that it can go with a
	// bill that does not repeat, and sole that the bill has only its one due date. stuck
	// says that only transactions of removed accounts are linked: no one can unlink them.
	var linked, stuck, typed, closed, made, shared, free, others, sole bool
	if err := q.QueryRow(ctx, `select coalesce(bool_or(x.linked and not x.hidden), false),
			coalesce(bool_or(x.linked and not x.hidden), false) and not coalesce(bool_or(x.present and not x.hidden), false), coalesce(bool_or(x.typed and not x.hidden), false),
			coalesce(bool_or(x.closed and not x.hidden), false), coalesce(bool_or(x.made), false),
			coalesce(bool_or(x.made and x.member), false), coalesce(bool_and(x.free) filter (where x.made), false),
			coalesce(bool_or(x.hidden or x.made and not x.member), false), count(*) = 1 and coalesce(bool_and(x.only), false)
		from (select exists (select 1 from bill_links l where l.bill_due_id = d.id) as linked,
				exists (select 1 from bill_links l where l.bill_due_id = d.id and l.transaction_id is not null) as present, d.actual_cents is not null as typed,
				d.closed_at is not null as closed, d.id = any($4::bigint[]) as hidden, e.id is not null as made,
				m.person_id is not null as member, b.repeat = 'never' and d.scheduled_on = b.first_on as only,
				m.person_id is not null and not `+splits.SettledSQL+` as free
			from bill_dues d join bills b on b.id = d.bill_id
			left join split_entries e on e.bill_due_id = d.id and e.deleted_at is null
			left join group_members m on m.group_id = e.group_id and m.person_id = $2
			where d.bill_id = $1 and d.deleted_at is null and d.scheduled_on >= $3) x`, b.ID, int64(actor), seen, append([]int64{}, hidden...)).
		Scan(&linked, &stuck, &typed, &closed, &made, &shared, &free, &others, &sole); err != nil {
		return "", fmt.Errorf("check what bill %d holds: %w", b.ID, err)
	}
	paid := linked || typed || closed
	if sole && !others && !private && !stuck && (!made || free) {
		switch {
		case linked:
			return reasonUnlinkFirst, nil
		case closed:
			return reasonOpenFirst, nil
		case typed:
			return reasonClearFirst, nil
		}
		return "", nil
	}
	switch {
	case paid:
		return reasonHasPayment, nil
	case shared:
		return reasonHasEntry, nil
	case others || private:
		return reasonCannotDelete, nil
	}
	return "", nil
}
