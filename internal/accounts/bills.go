package accounts

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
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
	amountMessage     = "The amount must be 1 cent to $999,999,999.99."
	reasonStopped     = "This bill is stopped, so it cannot change."
	reasonBillPaid    = "This bill is already paid. Change the date on its due date instead."
	reasonDateTaken   = "This bill has another due date on that day. Choose another day."
	reasonHasPayment  = "This bill has a payment, so it cannot be deleted. Stop it instead."
	reasonHasEntry    = "This bill has a month shared with a group, so it cannot be deleted. Stop it instead."
	reasonPaidByLink  = "A linked transaction already pays this due date."
	billAccountNotice = "Choose an account that you can edit."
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
	if actor == b.Owner || member {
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
	}
	return fromSplits(err)
}

// BillInput is what a person enters for a bill. PaidFrom nil means no account.
// Actual and Split are for a new bill: Actual is what was already paid on its
// first due date, and a Split with no FromOn covers it from that date.
type BillInput struct {
	Name     string
	Expected money.Cents
	FirstOn  time.Time
	Repeat   bills.Repeat
	PaidFrom *int64
	Actual   *money.Cents       // Already paid
	Split    *splits.SplitInput // nil: not split
}

// check checks and cleans in. cur is the bill being changed, nil for a new one.
// An unchanged first date may be outside the window of a new one.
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
	in.FirstOn = dateOf(in.FirstOn)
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
	return in, checkAmount(in.Actual, "actualCents")
}

func checkAmount(c *money.Cents, field string) error {
	if c != nil && (*c < 1 || *c > money.MaxBillCents) {
		return &ValidationError{Field: field, Message: amountMessage}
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

// checkBillAccount locks an account and checks that the actor can edit it: a
// private bill may be paid from any of those. Any other account, one the actor
// cannot see included, is a ValidationError.
func checkBillAccount(ctx context.Context, tx pgx.Tx, actor money.PersonID, accountID int64) error {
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
	return nil
}

// changeBill runs fn in a transaction with the bill locked, after checking that
// allowed accepts the actor's rights. A bill the actor cannot see is
// ErrNotFound, and one they see with too few rights ErrForbidden.
func (s *Service) changeBill(ctx context.Context, actor money.PersonID, id int64, allowed func(BillRights) bool,
	fn func(tx pgx.Tx, b bills.Bill, sp *splits.Split, r BillRights) error) error {
	if s.splits == nil {
		return errNoSplits
	}
	return fromBills(pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		b, sp, err := splits.LockBill(ctx, tx, id)
		if err != nil {
			return err
		}
		r, err := s.billRights(ctx, tx, actor, b, sp)
		if err != nil {
			return err
		}
		if !r.See {
			return ErrNotFound
		}
		if !allowed(r) {
			return ErrForbidden
		}
		return fn(tx, b, sp, r)
	}))
}

// makeDue makes the due dates of a locked bill that are due by now, and the
// entries of its split.
func (s *Service) makeDue(ctx context.Context, tx pgx.Tx, b bills.Bill, sp *splits.Split) error {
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
// accounts of SetRecurringPaidFrom only.
func (s *Service) CreateBill(ctx context.Context, actor money.PersonID, in BillInput) (BillView, error) {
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
			if err := checkBillAccount(ctx, tx, actor, *in.PaidFrom); err != nil {
				return err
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
			if err := bills.SaveDue(ctx, tx, d, actor, s.now()); err != nil {
				return err
			}
		}
		var sp *splits.Split
		if in.Split != nil {
			share := *in.Split
			if share.FromOn.IsZero() {
				share.FromOn = in.FirstOn
			}
			share.FromOn = dateOf(share.FromOn)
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
		if err := s.recordBill(ctx, tx, actor, splits.KindSharedAdded, nil, &billState{b, sp}); err != nil {
			return err
		}
		if err := s.makeDue(ctx, tx, b, sp); err != nil {
			return err
		}
		out, _, err = s.viewBill(ctx, tx, actor, b.ID)
		return err
	}))
	if err != nil {
		return BillView{}, err
	}
	return out, nil
}

// UpdateBill replaces what a person entered for a bill, but not its split or an
// actual amount. A new amount, first date or repeat applies to the unpaid due
// dates of today or later; each keeps an amount or date of its own. Earlier and
// paid ones keep what they had, and so does the name of an entry already made
// for one of them. The one due date of a bill that does not repeat moves while
// it is unpaid; a new date for a paid one is a ConflictError, as is any change
// to a stopped bill.
//
// PaidFrom replaces the account the view shows, so a person who cannot see that
// account gives nil and changes nothing. While a group splits the bill only its
// payer changes it: ErrForbidden for anyone else.
func (s *Service) UpdateBill(ctx context.Context, actor money.PersonID, id int64, in BillInput) (BillView, error) {
	var out BillView
	err := s.changeBill(ctx, actor, id, func(r BillRights) bool { return r.Edit }, func(tx pgx.Tx, b bills.Bill, sp *splits.Split, _ BillRights) error {
		in, err := in.check(&b, s.today())
		if err != nil {
			return err
		}
		if b.Schedule.StoppedOn != nil {
			return &ConflictError{Reason: reasonStopped}
		}
		old := billState{b, sp}
		if sp != nil {
			now := *sp
			sp = &now
		}
		if err := changePaying(ctx, tx, actor, &b, sp, in.PaidFrom); err != nil {
			return err
		}
		b.Name = in.Name
		if b, sp, err = s.reschedule(ctx, tx, actor, old.bill, b, sp, in); err != nil {
			return err
		}
		if err := s.recordBill(ctx, tx, actor, splits.KindSharedChanged, &old, &billState{b, sp}); err != nil {
			return err
		}
		if err := s.makeDue(ctx, tx, b, sp); err != nil {
			return err
		}
		out, _, err = s.viewBill(ctx, tx, actor, id)
		return err
	})
	if err != nil {
		return BillView{}, err
	}
	return out, nil
}

// reschedule saves b, the bill old with a new name and account, with the
// amount, first date and repeat of in, and brings its due dates and entries in
// line. It returns the bill and its split as they are now.
func (s *Service) reschedule(ctx context.Context, tx pgx.Tx, actor money.PersonID, old, b bills.Bill, sp *splits.Split, in BillInput) (
	bills.Bill, *splits.Split, error) {
	next := b.Schedule
	moved := !in.FirstOn.Equal(next.First) || in.Repeat != next.Repeat
	if moved {
		next = bills.Schedule{First: in.FirstOn, Repeat: in.Repeat}
	}
	changed := moved || b.Expected == nil || *b.Expected != in.Expected
	if !changed && b.Name == old.Name && equalID(b.PaidFrom, old.PaidFrom) {
		return b, sp, nil
	}
	if moved && sp != nil {
		now, err := splits.MoveStart(ctx, tx, old, next, *sp)
		if err != nil {
			return b, sp, err
		}
		sp = &now
	}
	aligned, err := bills.AlignDues(ctx, tx, old, &in.Expected, next, s.today())
	if err != nil {
		return b, sp, err
	}
	b.Expected = &in.Expected
	if changed {
		b, err = bills.Reschedule(ctx, tx, b, next, s.today())
	} else {
		b, err = bills.Save(ctx, tx, b)
	}
	if err != nil {
		return b, sp, err
	}
	return b, sp, s.splits.FollowBill(ctx, tx, actor, b, old.Name, sp, aligned)
}

// changePaying gives a bill the account a person entered, when it is not the
// one they see. It changes b for the caller to save, or the split sp itself.
func changePaying(ctx context.Context, tx pgx.Tx, actor money.PersonID, b *bills.Bill, sp *splits.Split, account *int64) error {
	shown, _, err := seenPaying(ctx, tx, actor, *b, sp)
	if err != nil || equalID(shown, account) {
		return err
	}
	if sp != nil {
		if sp.Payer != actor {
			return ErrForbidden
		}
		return pickPaying(ctx, tx, actor, sp, account, "paidFromAccountId")
	}
	if account != nil {
		if err := checkBillAccount(ctx, tx, actor, *account); err != nil {
			return err
		}
	} else if actor != b.Owner {
		// The account gives this person their rights on the bill.
		return &ValidationError{Field: "paidFromAccountId", Message: "Choose an account. Only the bill's owner can leave it empty."}
	}
	b.PaidFrom = account
	return nil
}

// StopBill stops a bill today, so nothing is due from today on. Paid and
// overdue due dates stay. The unpaid ones of today or later go, with their
// entries. Stopping a stopped bill changes nothing.
func (s *Service) StopBill(ctx context.Context, actor money.PersonID, id int64) error {
	return s.changeBill(ctx, actor, id, func(r BillRights) bool { return r.End }, func(tx pgx.Tx, b bills.Bill, sp *splits.Split, _ BillRights) error {
		if b.Schedule.StoppedOn != nil {
			return nil
		}
		old := billState{b, sp}
		if sp != nil {
			if err := s.splits.RemoveUnpaid(ctx, tx, actor, *sp, s.today()); err != nil {
				return err
			}
		}
		b, err := bills.Stop(ctx, tx, b, s.today())
		if err != nil {
			return err
		}
		if err := s.recordBill(ctx, tx, actor, splits.KindSharedStopped, &old, &billState{b, sp}); err != nil {
			return err
		}
		// Dates before today that were not made yet are overdue.
		return s.makeDue(ctx, tx, b, sp)
	})
}

// DeleteBill deletes a bill that holds nothing, with its history. One with a
// payment, an actual amount, a due date Paid another way or a split entry is a
// ConflictError: it can only be stopped. A group that splits the bill keeps a
// record of it.
func (s *Service) DeleteBill(ctx context.Context, actor money.PersonID, id int64) error {
	return s.changeBill(ctx, actor, id, func(r BillRights) bool { return r.End }, func(tx pgx.Tx, b bills.Bill, sp *splits.Split, _ BillRights) error {
		var paid, shared bool
		if err := tx.QueryRow(ctx, `select
				coalesce(bool_or(d.actual_cents is not null or d.closed_at is not null
					or exists (select 1 from bill_links l where l.bill_due_id = d.id)), false),
				coalesce(bool_or(exists (select 1 from split_entries e where e.bill_due_id = d.id and e.deleted_at is null)), false)
			from bill_dues d where d.bill_id = $1 and d.deleted_at is null`, id).Scan(&paid, &shared); err != nil {
			return fmt.Errorf("check what bill %d holds: %w", id, err)
		}
		switch {
		case paid:
			return &ConflictError{Reason: reasonHasPayment}
		case shared:
			return &ConflictError{Reason: reasonHasEntry}
		}
		if sp != nil {
			if err := s.splits.RecordBill(ctx, tx, actor, splits.KindSharedRemoved, *sp, &b, nil); err != nil {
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

// DueInput changes one due date of a bill. A nil field stays as it is.
type DueInput struct {
	On       *time.Time
	Expected *money.Cents
	Actual   *money.Cents
	// ClearActual true removes the actual amount. Closed marks the due date
	// Paid another way, or opens it again with no actual amount.
	ClearActual, Closed *bool
	Comment             *string
	Portions            []money.Portion // this entry's own percentages
}

// check checks and cleans in for the due date d.
func (in DueInput) check(d bills.Due, today time.Time) (DueInput, error) {
	if in.On != nil {
		on := dateOf(*in.On)
		in.On = &on
		if !on.Equal(d.On) {
			if err := checkBillDate(on, today, "on"); err != nil {
				return in, err
			}
		}
	}
	if err := checkAmount(in.Expected, "expectedCents"); err != nil {
		return in, err
	}
	if err := checkAmount(in.Actual, "actualCents"); err != nil {
		return in, err
	}
	if in.Actual != nil && in.clears() {
		return in, &ValidationError{Field: "actualCents", Message: "Enter an actual amount or clear it, not both."}
	}
	if in.Comment != nil {
		c := strings.TrimSpace(*in.Comment)
		in.Comment = &c
		if utf8.RuneCountInString(c) > maxComment {
			return in, &ValidationError{Field: "comment", Message: "A comment is at most 500 characters."}
		}
	}
	return in, nil
}

func (in DueInput) clears() bool { return in.ClearActual != nil && *in.ClearActual }

// apply returns d with the changes of in. linked says that a transaction pays
// it, whose amount then is the actual one. shared says that a group splits it:
// Paid another way then gives it the expected amount as its actual one, which
// the group settles.
func (in DueInput) apply(d bills.Due, linked, shared bool) (bills.Due, error) {
	if linked && (in.clears() || in.Actual != nil && (d.Actual == nil || *in.Actual != *d.Actual)) {
		return d, &ConflictError{Reason: splits.ReasonLinkedActual}
	}
	if in.On != nil {
		d.On = *in.On
	}
	if in.Expected != nil {
		d.Expected = in.Expected
	}
	if in.Comment != nil {
		d.Comment = *in.Comment
	}
	if in.clears() {
		d.Actual, d.Closed = nil, false
	}
	if in.Closed != nil && *in.Closed != d.Closed {
		if *in.Closed && linked {
			return d, &ConflictError{Reason: reasonPaidByLink}
		}
		d.Closed = *in.Closed
		if !d.Closed && !linked {
			d.Actual = nil
		}
	}
	if in.Actual != nil {
		d.Actual = in.Actual
	}
	if d.Closed && shared && d.Actual == nil {
		if d.Expected == nil {
			return d, &ValidationError{Field: "actualCents", Message: "Enter the amount that was paid."}
		}
		d.Actual = d.Expected
	}
	return d, nil
}

// UpdateDue changes one due date of a bill, named by the date it is scheduled
// on, and nothing else of the bill. A bill that does not repeat has only this
// one, so its date and expected amount change with it. The split entry of the
// due date follows; one in a settled month is a ConflictError. An actual amount
// other than the linked transactions' total is one too. A date the bill is not
// due on, or one before the split that the actor sees the bill through, is
// ErrNotFound.
func (s *Service) UpdateDue(ctx context.Context, actor money.PersonID, id int64, scheduledOn time.Time, in DueInput) (BillDue, error) {
	var out BillDue
	err := s.changeBill(ctx, actor, id, func(r BillRights) bool { return r.Edit }, func(tx pgx.Tx, b bills.Bill, sp *splits.Split, r BillRights) error {
		scheduledOn := dateOf(scheduledOn)
		if !seesDue(actor, b, sp, scheduledOn) {
			return ErrNotFound
		}
		if in.Portions != nil && !r.EditSplit {
			return ErrForbidden
		}
		d, err := bills.StoreDue(ctx, tx, b, scheduledOn)
		if err != nil {
			return err
		}
		in, err := in.check(d, s.today())
		if err != nil {
			return err
		}
		before, err := s.dueState(ctx, tx, b, d)
		if err != nil {
			return err
		}
		next, err := in.apply(d, before.linked, before.Split != nil || sp != nil && !scheduledOn.Before(sp.FromOn))
		if err != nil {
			return err
		}
		if splits.DueRecordOf(b, next) != splits.DueRecordOf(b, d) {
			if b.Schedule.Repeat == bills.Never && b.Schedule.First.Equal(d.ScheduledOn) {
				if b, sp, err = s.moveOnly(ctx, tx, b, sp, next); err != nil {
					return err
				}
				next.ScheduledOn = next.On
			}
			if err := bills.SaveDue(ctx, tx, next, actor, s.now()); err != nil {
				return err
			}
			if err := s.splits.SyncEntry(ctx, tx, &actor, d.ID, nil); err != nil {
				return err
			}
		}
		if in.Portions != nil {
			if err := s.splits.SetEntryPortions(ctx, tx, actor, d.ID, in.Portions); err != nil {
				return err
			}
		}
		if sp != nil && !next.ScheduledOn.Before(sp.FromOn) {
			if _, err := s.splits.MakeEntries(ctx, tx, b, *sp); err != nil {
				return err
			}
		}
		if err := s.recordDue(ctx, tx, actor, b, sp, before, next); err != nil {
			return err
		}
		_, dues, err := s.viewBill(ctx, tx, actor, id)
		if err != nil {
			return err
		}
		for _, x := range dues {
			if x.ScheduledOn.Equal(next.ScheduledOn) {
				out = x
				return nil
			}
		}
		return fmt.Errorf("due date %d of bill %d is missing", d.ID, id)
	})
	if err != nil {
		return BillDue{}, err
	}
	return out, nil
}

// moveOnly gives a bill that does not repeat the date and expected amount of
// its one due date d, and starts its split no later than that date.
func (s *Service) moveOnly(ctx context.Context, tx pgx.Tx, b bills.Bill, sp *splits.Split, d bills.Due) (bills.Bill, *splits.Split, error) {
	if !d.On.Equal(b.Schedule.First) {
		if sp != nil {
			now, err := splits.MoveStart(ctx, tx, b, bills.Schedule{First: d.On, Repeat: bills.Never}, *sp)
			if err != nil {
				return b, sp, err
			}
			sp = &now
		}
		var err error
		if b, err = bills.MoveDue(ctx, tx, b, d.ID, d.On, s.today()); err != nil {
			return b, sp, err
		}
	}
	if d.Expected != nil {
		b.Expected = d.Expected
	}
	b, err := bills.Save(ctx, tx, b)
	return b, sp, err
}
