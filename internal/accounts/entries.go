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

// Split entries by their IDs. The members of a group have equal rights over what
// they share, also over an entry whose bill or transaction they cannot open: one
// of a split that ended, and one of a transaction split alone. An entry that a
// running split covers changes with its due date: UpdateDue.

const (
	reasonRunningSplit = "Change this due date on its bill."
	reasonFixedAmount  = "The amount and the date come from the linked transaction."
	reasonPaidEntry    = "This is already paid. Clear the actual amount first."
)

// EntryView is a split entry as a member of its group sees it. Opens is what else
// they can open of it, and a link has its TransactionID only when they can edit
// that transaction's account.
type EntryView struct {
	splits.Entry
	Opens   EntryTarget
	Links   []splits.BillLink
	People  []splits.Member // the payer and those with a percentage
	Settled bool
	Can     EntryActions
}

// EntryActions is what a member can do with an entry now. Change covers its bill
// type and percentages, Text its name and comment, and Amount its actual amount
// and date.
type EntryActions struct{ Change, Payer, Text, Amount, Remove bool }

// EntryUpdate changes a split entry. A nil field stays as it is. ClearActual true
// removes the actual amount, so the entry waits to be paid.
type EntryUpdate struct {
	splits.EntryChange
	On          *time.Time
	Actual      *money.Cents
	ClearActual bool
}

// entryState is a split entry in a transaction, with the bill of its due date and
// that bill's running split, both nil for none.
type entryState struct {
	entry splits.Entry
	bill  *bills.Bill
	split *splits.Split
}

// governed reports whether the running split of the bill covers the entry.
func (e entryState) governed() bool {
	return e.split != nil && e.split.GroupID == e.entry.GroupID && !e.entry.ScheduledOn.Before(e.split.FromOn)
}

// linkedEntry reports whether a transaction gives the entry its amount and date.
func linkedEntry(links []splits.BillLink) bool { return len(links) > 0 }

// ReadEntry returns an entry of a group for any member. A missing or deleted entry,
// or one of a group the actor is not in, is ErrNotFound.
func (s *Service) ReadEntry(ctx context.Context, actor money.PersonID, groupID, id int64) (EntryView, error) {
	if s.splits == nil {
		return EntryView{}, errNoSplits
	}
	var out EntryView
	err := s.snapshot(ctx, func(tx pgx.Tx) error {
		if in, err := inGroup(ctx, tx, actor, groupID); err != nil {
			return err
		} else if !in {
			return ErrNotFound
		}
		st, err := s.loadEntry(ctx, tx, groupID, id)
		if err != nil {
			return err
		}
		out, err = s.entryView(ctx, tx, actor, st)
		return err
	})
	return out, fromBills(err)
}

func (s *Service) loadEntry(ctx context.Context, q querier, groupID, id int64) (entryState, error) {
	var st entryState
	var err error
	if st.entry, err = s.splits.LoadEntry(ctx, q, groupID, id); err != nil || st.entry.BillID == nil {
		return st, err
	}
	b, err := bills.Load(ctx, q, *st.entry.BillID)
	if err != nil {
		return st, err
	}
	st.bill = &b
	st.split, err = splits.SplitOf(ctx, q, b.ID)
	return st, err
}

func (s *Service) entryView(ctx context.Context, q querier, actor money.PersonID, st entryState) (EntryView, error) {
	e := st.entry
	v := EntryView{Entry: e}
	var err error
	if v.Links, err = splits.EntryLinks(ctx, q, e.ID); err != nil {
		return EntryView{}, err
	}
	linked := linkedEntry(v.Links)
	paidBy := slices.ContainsFunc(v.Links, func(l splits.BillLink) bool { return l.TransactionID != nil })
	if err := hideLinks(ctx, q, actor, v.Links, true, false); err != nil {
		return EntryView{}, err
	}
	targets, err := s.entryTargets(ctx, q, actor, []int64{e.ID}, s.billOpener(q, actor))
	if err != nil {
		return EntryView{}, err
	}
	v.Opens = targets[e.ID]
	ids := []money.PersonID{e.Payer}
	for _, p := range e.Portions {
		ids = append(ids, p.Person)
	}
	if v.People, err = splits.LoadPeople(ctx, q, ids); err != nil {
		return EntryView{}, err
	}
	if v.Settled, err = splits.MonthSettled(ctx, q, e.GroupID, e.Month); err != nil {
		return EntryView{}, err
	}
	if v.Settled || st.governed() {
		return v, nil
	}
	alone := st.bill == nil
	own := alone || st.bill.AccountID == nil // not the payment of an account
	v.Can = EntryActions{Change: true, Payer: alone || !paidBy, Text: own, Amount: own && !alone && !linked, Remove: own}
	return v, nil
}

// changeEntry runs fn in a transaction with an entry of the group, which the actor
// is a member of. It locks the groups and the bill first. An entry in a settled
// month, or one that a running split covers, is a ConflictError.
func (s *Service) changeEntry(ctx context.Context, actor money.PersonID, groupID, id int64, fn func(tx pgx.Tx, st entryState) error) error {
	if s.splits == nil {
		return errNoSplits
	}
	var bill *int64
	err := s.db.QueryRow(ctx, `select d.bill_id from split_entries e join group_members m on m.group_id = e.group_id and m.person_id = $3
		left join bill_dues d on d.id = e.bill_due_id
		where e.id = $1 and e.group_id = $2 and e.deleted_at is null`, id, groupID, int64(actor)).Scan(&bill)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("read split entry %d: %w", id, err)
	}
	return fromBills(pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if bill != nil {
			if _, _, err := splits.LockBill(ctx, tx, *bill, groupID); err != nil {
				return err
			}
		}
		if _, err := s.splits.LockEntryForLink(ctx, tx, actor, groupID, id); err != nil {
			return err
		}
		st, err := s.loadEntry(ctx, tx, groupID, id)
		if err != nil {
			return err
		}
		if !equalID(bill, st.entry.BillID) {
			return splits.ErrSplitChanged
		}
		if st.governed() {
			return &ConflictError{Reason: reasonRunningSplit}
		}
		return fn(tx, st)
	}))
}

// ChangeEntry changes an entry of a group for any member, by the rules of
// splits.ChangeEntry, and returns it. The amount and date that a transaction gives
// do not change here: a ConflictError. The name, comment, amount and date of an
// entry of a due date are those of the due date, which takes them too. The payment
// of an account has none of them to change: a ConflictError. So is an entry in a
// settled month, and one that a running split covers.
func (s *Service) ChangeEntry(ctx context.Context, actor money.PersonID, groupID, id int64, in EntryUpdate) (EntryView, error) {
	var out EntryView
	err := s.changeEntry(ctx, actor, groupID, id, func(tx pgx.Tx, st entryState) error {
		e := st.entry
		dated := in.On != nil && !months.DateOf(*in.On).Equal(e.Date) || in.Actual != nil && !equalCents(in.Actual, e.Actual) ||
			in.ClearActual && e.Actual != nil
		if dated {
			links, err := splits.EntryLinks(ctx, tx, id)
			if err != nil {
				return err
			}
			if st.bill == nil || linkedEntry(links) {
				return &ConflictError{Reason: reasonFixedAmount}
			}
		}
		if st.bill != nil {
			if err := s.changeEntryDue(ctx, tx, actor, st, in); err != nil {
				var v *ValidationError
				if errors.As(err, &v) && v.Field == "dueOn" { // which an entry calls its date
					return &ValidationError{Field: "date", Message: v.Message}
				}
				return err
			}
		}
		if _, err := s.splits.ChangeEntry(ctx, tx, actor, groupID, id, in.EntryChange); err != nil {
			return err
		}
		st, err := s.loadEntry(ctx, tx, groupID, id)
		if err != nil {
			return err
		}
		out, err = s.entryView(ctx, tx, actor, st)
		return err
	})
	if err != nil {
		return EntryView{}, err
	}
	return out, nil
}

// changeEntryDue gives the due date of an entry the name, comment, amount and date
// of in, and brings the entry in line.
func (s *Service) changeEntryDue(ctx context.Context, tx pgx.Tx, actor money.PersonID, st entryState, in EntryUpdate) error {
	e, b := st.entry, *st.bill
	d, _, err := bills.LoadDue(ctx, tx, *e.DueID)
	if err != nil {
		return err
	}
	before, err := s.dueState(ctx, tx, b, st.split, d)
	if err != nil {
		return err
	}
	changed, err := DueInput{On: in.On, Actual: in.Actual, ClearActual: &in.ClearActual, Comment: in.Comment}.check(d, s.today())
	if err != nil {
		return err
	}
	next, err := changed.apply(d, before.linked, true)
	if err != nil {
		return err
	}
	name := e.Payee
	if in.Name != nil {
		if name, err = splits.CheckName(*in.Name); err != nil {
			return err
		}
	}
	if sameDue(d, next) && name == e.Payee {
		return nil
	}
	if b.AccountID != nil {
		return &ConflictError{Reason: splits.ReasonAccountBill}
	}
	if name != e.Payee {
		if err := bills.NameDue(ctx, tx, d.ID, name); err != nil {
			return err
		}
	}
	b, sp, next, err := s.changeDue(ctx, tx, actor, b, st.split, next)
	if err != nil {
		if errors.Is(err, bills.ErrDateTaken) || errors.Is(err, bills.ErrDateRemoved) {
			return &ConflictError{Reason: reasonCannotUseDay} // by a due date they may not see
		}
		return err
	}
	return s.recordDue(ctx, tx, actor, b, sp, before, next)
}

// RemoveEntry takes an entry out of its group's month, for any member. The rules
// of ChangeEntry say which. The due date of a split that ended goes on with its
// bill, as its owner's alone, with what was paid, in US dollars. No split that runs
// takes it, only one that the owner starts later. A transaction split alone is not
// split any more, and can be linked again.
func (s *Service) RemoveEntry(ctx context.Context, actor money.PersonID, groupID, id int64) error {
	var alone int64
	err := s.changeEntry(ctx, actor, groupID, id, func(tx pgx.Tx, st entryState) error {
		if st.bill == nil {
			if err := tx.QueryRow(ctx, `select coalesce(max(transaction_id), 0) from bill_links where entry_id = $1`, id).Scan(&alone); err != nil {
				return fmt.Errorf("read the transaction of entry %d: %w", id, err)
			}
			return s.splits.DeleteEntry(ctx, tx, actor, groupID, id)
		}
		if st.bill.AccountID != nil {
			return &ConflictError{Reason: splits.ReasonAccountBill}
		}
		d, _, err := bills.LoadDue(ctx, tx, *st.entry.DueID)
		if err != nil {
			return err
		}
		before, err := s.dueState(ctx, tx, *st.bill, st.split, d)
		if err != nil {
			return err
		}
		if err := s.splits.RemoveEntry(ctx, tx, &actor, groupID, id); err != nil {
			return err
		}
		if err := bills.Unshare(ctx, tx, d.ID); err != nil {
			return err
		}
		if d, _, err = bills.LoadDue(ctx, tx, d.ID); err != nil {
			return err
		}
		return s.recordDue(ctx, tx, actor, *st.bill, st.split, before, d)
	})
	if err != nil {
		return err
	}
	if alone != 0 {
		// As after Unlink.
		s.suggestQuietly(ctx, alone)
	}
	return nil
}

// EntryToLink is an unpaid split entry that a member can link a transaction to by
// itself: LinkToEntry. Name is the entry's own, not what its bill is called now.
type EntryToLink struct {
	GroupID, EntryID int64
	GroupName, Name  string
	On               time.Time
	Expected         *money.Cents
}

// EntriesToLink lists the unpaid entries, of splits that ended, of the actor's
// groups whose due date they do not see on its bill, by date. One in a settled month
// takes no payment, and one of an account's payment is paid on that account.
func (s *Service) EntriesToLink(ctx context.Context, actor money.PersonID) ([]EntryToLink, error) {
	if s.splits == nil {
		return nil, errNoSplits
	}
	out := []EntryToLink{}
	err := s.snapshot(ctx, func(tx pgx.Tx) error {
		if err := requirePerson(ctx, tx, actor); err != nil {
			return err
		}
		type row struct {
			EntryToLink
			bill      int64
			scheduled time.Time
		}
		rows, err := tx.Query(ctx, `select e.group_id, e.id, g.name, e.payee, e.bill_date, e.expected_cents, d.bill_id, d.scheduled_on
			from split_entries e join split_groups g on g.id = e.group_id
			join group_members m on m.group_id = e.group_id and m.person_id = $1
			join bill_dues d on d.id = e.bill_due_id join bills b on b.id = d.bill_id and b.account_id is null
			where e.deleted_at is null and `+waiting+`
			  and not exists (select 1 from settled_months s where s.group_id = e.group_id and s.month = e.month)
			order by e.bill_date, e.id`, int64(actor))
		if err != nil {
			return fmt.Errorf("list entries to link: %w", err)
		}
		got, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (row, error) {
			var x row
			err := r.Scan(&x.GroupID, &x.EntryID, &x.GroupName, &x.Name, &x.On, &x.Expected, &x.bill, &x.scheduled)
			return x, err
		})
		if err != nil {
			return fmt.Errorf("list entries to link: %w", err)
		}
		for _, x := range got {
			b, sp, r, err := s.readBill(ctx, tx, actor, x.bill)
			if err != nil {
				return err
			}
			if r.See && !r.Anonymous && (!seesPart(actor, b, sp) || !x.scheduled.Before(sp.FromOn)) {
				continue // LinkToDue takes it
			}
			out = append(out, x.EntryToLink)
		}
		return nil
	})
	return out, fromBills(err)
}

// LinkToEntry links a transaction to an unpaid entry of a split that ended, for a
// member of its group, whether they see its bill or not. The entry pays its due date
// by the rules of LinkToDue. A missing entry, or one of a group the actor is not in,
// is ErrNotFound. One that is paid, in a settled month, or of a running split, whose
// bill takes the link, is a ConflictError, and so is the payment of an account.
func (s *Service) LinkToEntry(ctx context.Context, actor money.PersonID, txID, groupID, id int64) error {
	acct, err := accountOfTransaction(ctx, s.db, txID)
	if err != nil {
		return err
	}
	return s.changeEntry(ctx, actor, groupID, id, func(tx pgx.Tx, st entryState) error {
		links, err := splits.EntryLinks(ctx, tx, id)
		if err != nil {
			return err
		}
		switch {
		case st.bill != nil && st.bill.AccountID != nil:
			return &ConflictError{Reason: splits.ReasonAccountBill}
		case st.bill == nil || linkedEntry(links):
			return &ConflictError{Reason: reasonPaidByLink}
		case st.entry.Actual != nil:
			return &ConflictError{Reason: reasonPaidEntry}
		}
		return s.linkToDueTx(ctx, tx, &actor, txID, acct, *st.entry.DueID, false)
	})
}
