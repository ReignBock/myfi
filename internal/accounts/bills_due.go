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

// DueInput changes one due date of a bill. A nil field stays as it is.
type DueInput struct {
	On       *time.Time
	Expected *money.Cents
	Actual   *money.Cents
	// ClearActual true removes the actual amount. Closed marks the due date
	// Paid another way, or opens it again with no actual amount.
	ClearActual, Closed *bool
	Comment             *string
	Split               splits.EntryChange // of its entry; Name and Comment mean nothing
}

// check checks and cleans in for the due date d.
func (in DueInput) check(d bills.Due, today time.Time) (DueInput, error) {
	if in.On != nil {
		on := months.DateOf(*in.On)
		in.On = &on
		if !on.Equal(d.On) {
			if err := checkBillDate(on, today, "dueOn"); err != nil {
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

// onlySplits reports whether in changes no more than how the entry is split.
func (in DueInput) onlySplits() bool {
	return !in.Split.Empty() && in.On == nil && in.Expected == nil && in.Actual == nil && in.ClearActual == nil && in.Closed == nil && in.Comment == nil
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

// errUnchanged takes back what a change that changes nothing stored.
var errUnchanged = errors.New("nothing changed")

// storeDue is bills.StoreDue for a day that a person gave. One that is not stored
// yet is in the window of a new date, so a mistyped year stores nothing.
func (s *Service) storeDue(ctx context.Context, tx pgx.Tx, b bills.Bill, scheduledOn time.Time) (bills.Due, error) {
	var stored bool
	if err := tx.QueryRow(ctx, `select exists (select 1 from bill_dues where bill_id = $1 and scheduled_on = $2)`, b.ID, scheduledOn).Scan(&stored); err != nil {
		return bills.Due{}, fmt.Errorf("find a due date of bill %d: %w", b.ID, err)
	}
	if !stored {
		if err := checkBillDate(scheduledOn, s.today(), "scheduledOn"); err != nil {
			return bills.Due{}, err
		}
	}
	return bills.StoreDue(ctx, tx, b, scheduledOn)
}

// UpdateDue changes one due date of a bill, named by the date it is scheduled
// on, and nothing else of the bill. A bill that does not repeat has only this
// one, so its date and expected amount change with it. The split entry of the
// due date follows; one in a settled month is a ConflictError, and so is one of
// a split that ended, for someone who is not in its group. An actual amount
// other than the linked transactions' total is one too. An expected amount in a
// change that puts the due date in another currency is a ValidationError. A date the bill is not
// due on, or one the actor does not see, is ErrNotFound, and one too far
// away a ValidationError. Of the payment of an account only how an entry is split
// can change. A change of nothing stores nothing.
func (s *Service) UpdateDue(ctx context.Context, actor money.PersonID, id int64, scheduledOn time.Time, in DueInput) (BillDue, error) {
	var out BillDue
	allowed := func(r BillRights) bool { return r.Edit || r.EditSplit && in.onlySplits() }
	view := func(tx pgx.Tx, scheduledOn time.Time) error {
		_, dues, err := s.viewBill(ctx, tx, actor, id)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(dues, func(d BillDue) bool { return d.ScheduledOn.Equal(scheduledOn) })
		if i < 0 {
			return fmt.Errorf("the due date of bill %d on %s is missing", id, scheduledOn.Format(time.DateOnly))
		}
		out = dues[i]
		out.People, err = peopleOf(ctx, tx, BillView{}, dues[i:i+1])
		return err
	}
	err := s.changeBill(ctx, actor, id, allowed, func(tx pgx.Tx, b bills.Bill, sp *splits.Split, r BillRights) error {
		if !in.Split.Empty() && !r.EditSplit {
			return ErrBillForbidden
		}
		d, err := s.dueToChange(ctx, tx, actor, b, sp, months.DateOf(scheduledOn))
		if err != nil {
			return err
		}
		in, err := in.check(d, s.today())
		if err != nil {
			return err
		}
		before, err := s.dueState(ctx, tx, b, sp, d)
		if err != nil {
			return err
		}
		next, err := in.apply(d, before.linked, before.shared)
		if err != nil {
			return err
		}
		changed := !sameDue(d, next)
		if !changed && in.Split.Empty() {
			if err := view(tx, d.ScheduledOn); err != nil {
				return err
			}
			return errUnchanged
		}
		kept, err := keptDues(ctx, tx, actor, b, sp)
		if err != nil {
			return err
		}
		if slices.Contains(kept, d.ID) {
			return &ConflictError{Reason: reasonCannotChange}
		}
		if changed {
			typed := in.Expected != nil && !money.Same(in.Expected, d.Expected)
			if b, sp, next, err = s.changeDue(ctx, tx, actor, b, sp, next); err != nil {
				return err
			}
			if typed {
				if err := s.checkCurrencyStays(ctx, tx, b, sp, before, next); err != nil {
					return err
				}
			}
		}
		if !in.Split.Empty() {
			if err := s.splits.SetEntrySplit(ctx, tx, actor, d.ID, in.Split); err != nil {
				return err
			}
		}
		if err := s.makeEntry(ctx, tx, b, sp, next); err != nil {
			return err
		}
		if err := s.recordDue(ctx, tx, actor, b, sp, before, next); err != nil {
			return err
		}
		return view(tx, next.ScheduledOn)
	})
	if errors.Is(err, errUnchanged) {
		return out, nil
	}
	if err != nil {
		return BillDue{}, err
	}
	s.matchBill(ctx, id)
	return out, nil
}

// checkCurrencyStays refuses an expected amount that a person typed for the due date
// d of b, before in another currency than it is in now that it is not paid any more.
func (s *Service) checkCurrencyStays(ctx context.Context, tx pgx.Tx, b bills.Bill, sp *splits.Split, before dueRecord, d bills.Due) error {
	now, err := s.dueState(ctx, tx, b, sp, d)
	if err != nil || now.Currency == before.Currency {
		return err
	}
	currency := now.Currency
	if currency == usd {
		currency = "US dollars"
	}
	return &ValidationError{Field: "expectedCents", Message: fmt.Sprintf(
		"Once it is not paid, this due date is in %s, as its bill is. Save that first, then enter the expected amount.", currency)}
}

// changeDue stores the due date d of the bill b, whose running split is sp, and
// brings its entry in line. It returns them as they are then.
func (s *Service) changeDue(ctx context.Context, tx pgx.Tx, actor money.PersonID, b bills.Bill, sp *splits.Split, d bills.Due) (
	bills.Bill, *splits.Split, bills.Due, error) {
	only := b.IsOnly(d)
	var err error
	if only {
		if b, sp, err = s.moveOnly(ctx, tx, actor, b, sp, d); err != nil {
			return b, sp, d, err
		}
	}
	if d, err = bills.SaveDue(ctx, tx, d, actor, s.now()); err != nil {
		return b, sp, d, err
	}
	if only {
		if b, err = s.followOnly(ctx, tx, b, sp, d); err != nil {
			return b, sp, d, err
		}
	}
	return b, sp, d, s.splits.SyncEntry(ctx, tx, &actor, d.ID, nil)
}

// followOnly saves a bill that does not repeat with the expected amount of its one
// due date d. An amount in another currency than the bill's is not the bill's.
func (s *Service) followOnly(ctx context.Context, tx pgx.Tx, b bills.Bill, sp *splits.Split, d bills.Due) (bills.Bill, error) {
	_, entry, err := splits.EntryOfDue(ctx, tx, d.ID)
	if err != nil {
		return b, err
	}
	currency, err := currencyOf(ctx, tx, b, sp)
	if err != nil {
		return b, err
	}
	if d.Expected != nil && dueCurrency(d, entry != 0 || sp.Covers(d), currency) == currency {
		b.Expected = d.Expected
	}
	return bills.Save(ctx, tx, b)
}

// makeEntry makes the entry of the due date d, just changed, when the split sp of
// the bill b covers it and it is due by now.
func (s *Service) makeEntry(ctx context.Context, tx pgx.Tx, b bills.Bill, sp *splits.Split, d bills.Due) error {
	if !sp.Covers(d) {
		return nil
	}
	_, err := s.splits.MakeEntries(ctx, tx, b, *sp)
	return err
}

// RemoveDue takes one due date that nobody has paid out of a bill, for good: no
// change of the bill gives it that day again. Its split entry goes with it. The
// bill goes on. The due date of a bill that does not repeat is the whole bill,
// which StopBill or DeleteBill ends: a ConflictError, as is a due date that is
// paid, linked, Paid another way or in a settled month, and one the actor may not
// change. A date the bill is not due on, or one the actor does not see, is
// ErrNotFound.
func (s *Service) RemoveDue(ctx context.Context, actor money.PersonID, id int64, scheduledOn time.Time) error {
	var suggested map[int64]bool // the transactions it was suggested for
	err := s.changeBill(ctx, actor, id, func(r BillRights) bool { return r.Edit }, func(tx pgx.Tx, b bills.Bill, sp *splits.Split, _ BillRights) error {
		d, err := s.dueToChange(ctx, tx, actor, b, sp, months.DateOf(scheduledOn))
		if err != nil {
			return err
		}
		before, err := s.dueState(ctx, tx, b, sp, d)
		if err != nil {
			return err
		}
		if b.IsOnly(d) {
			return &ConflictError{Reason: reasonOnlyDue}
		}
		if before.linked || d.Actual != nil || d.Closed {
			return &ConflictError{Reason: reasonPaidDue}
		}
		kept, err := keptDues(ctx, tx, actor, b, sp)
		if err != nil {
			return err
		}
		if slices.Contains(kept, d.ID) {
			return &ConflictError{Reason: reasonCannotChange}
		}
		group, entry, err := splits.EntryOfDue(ctx, tx, d.ID)
		if err != nil {
			return err
		}
		if entry != 0 {
			if err := splits.CheckOpen(ctx, tx, d.ID); err != nil {
				return err
			}
			if err := s.splits.RemoveEntry(ctx, tx, &actor, group, entry); err != nil {
				return err
			}
		}
		if err := bills.RemoveDue(ctx, tx, d.ID); err != nil {
			return err
		}
		if suggested, err = collectIDs(ctx, tx, `delete from suggestions where target_kind = 'bill' and target_id = $1 returning transaction_id`, d.ID); err != nil {
			return err
		}
		if err := recordBillHistory(ctx, tx, b.ID, &actor, splits.KindSharedDueRemoved, before, nil); err != nil {
			return err
		}
		if before.group == 0 {
			return nil
		}
		return s.splits.RecordDue(ctx, tx, actor, splits.KindSharedDueRemoved, before.group, &before.DueRecord, nil)
	})
	if err != nil {
		return err
	}
	// Another due date may be the only fit now.
	for _, tx := range slices.Sorted(maps.Keys(suggested)) {
		s.suggestQuietly(ctx, tx)
	}
	return nil
}

// dueToChange returns the due date of a locked bill scheduled on a day, which it
// stores first when only the schedule gives it. One the actor does not see is
// ErrNotFound.
func (s *Service) dueToChange(ctx context.Context, tx pgx.Tx, actor money.PersonID, b bills.Bill, sp *splits.Split, scheduledOn time.Time) (bills.Due, error) {
	if !seesPart(actor, b, sp) {
		return s.storeDue(ctx, tx, b, scheduledOn)
	}
	if scheduledOn.Before(sp.FromOn) {
		if b.AccountID == nil {
			return bills.Due{}, ErrNotFound
		}
		// Someone who sees the account sees these on its bill.
		if _, err := rightsOn(ctx, tx, actor, *b.AccountID); err != nil {
			return bills.Due{}, err
		}
	}
	d, err := s.storeDue(ctx, tx, b, scheduledOn)
	if err != nil {
		return bills.Due{}, err
	}
	hidden, err := hiddenDues(ctx, tx, actor, b, sp)
	if err == nil && slices.Contains(hidden, d.ID) {
		err = ErrNotFound
	}
	return d, err
}

// sameDue reports whether two states of a due date are the same.
func sameDue(a, b bills.Due) bool {
	return a.On.Equal(b.On) && money.Same(a.Expected, b.Expected) && money.Same(a.Actual, b.Actual) && a.Comment == b.Comment && a.Closed == b.Closed
}

// moveOnly gives a bill that does not repeat the date of its one due date d, for
// followOnly to save, and starts its split no later than that date. A due date
// from before the split does not move into it, and one with an entry does not
// leave it: a ConflictError.
func (s *Service) moveOnly(ctx context.Context, tx pgx.Tx, actor money.PersonID, b bills.Bill, sp *splits.Split, d bills.Due) (bills.Bill, *splits.Split, error) {
	if !d.On.Equal(b.Schedule.First) {
		var shared []int64
		var err error
		if sp != nil {
			if err := s.checkFirst(ctx, tx, actor, b, sp, d.On, "dueOn"); err != nil {
				return b, sp, err
			}
			if d.ScheduledOn.Before(sp.FromOn) && !d.On.Before(sp.FromOn) {
				return b, sp, &ConflictError{Reason: reasonNotSplitDue}
			}
			if shared, err = splits.SharedDues(ctx, tx, *sp); err != nil {
				return b, sp, err
			}
			now, err := splits.MoveStart(ctx, tx, b, bills.Schedule{First: d.On, Repeat: bills.Never}, s.today(), *sp, nil)
			if err != nil {
				return b, sp, err
			}
			if seesPart(actor, b, sp) && d.On.Before(now.FromOn) {
				return b, sp, &ConflictError{Reason: reasonCannotUseDay}
			}
			sp = &now
		}
		if b, err = bills.MoveDue(ctx, tx, b, d.ID, d.On, s.today()); err != nil {
			return b, sp, err
		}
		if sp != nil {
			if err := splits.CheckShared(ctx, tx, *sp, shared); err != nil {
				return b, sp, err
			}
		}
	}
	return b, sp, nil
}
