package splits

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
)

// MaxPayee is the most characters the name of an entry has.
const MaxPayee = 80

const (
	maxComment = 500
	// A bill's date may be from billMonthsBack months before today to
	// billMonthsAhead months after it, so a mistyped year is caught.
	billMonthsBack  = 24
	billMonthsAhead = 12
)

// Bill is a shared bill. Date is the bill's calendar date (00:00 UTC). Month is
// the month it counts in, which can be later than the month of Date. Expected
// is set for a bill made from a recurring bill; Actual is nil until the real
// amount is entered. DueID is the due date it shares and BillID the bill of that
// due date, both nil for a transaction split alone. RecurringBillID is BillID when
// the bill repeats, else nil.
// Portions are ordered by person ID. Revision goes up by one with every change.
type Bill struct {
	ID, GroupID, BillTypeID      int64
	BillTypeName, Payee, Comment string
	Payer                        money.PersonID
	Date                         time.Time
	Month                        months.Month
	Expected, Actual             *money.Cents
	RecurringBillID, DueID       *int64
	BillID                       *int64
	Portions                     []money.Portion
	Overdue                      bool
	Revision                     int64
	UpdatedAt                    time.Time
}

// BillInput is what a person enters for a bill. Portions nil means "use the
// bill type's percentages" on create, and "keep the bill's own" on an update
// that keeps the type.
type BillInput struct {
	BillTypeID int64
	Payee      string
	Payer      money.PersonID
	Date       time.Time
	Actual     *money.Cents
	Comment    string
	Portions   []money.Portion
}

// CreateBill enters a bill in the group. The bill counts in the first
// unsettled month on or after the month of its date. Actual is required.
// With Portions nil the bill copies its type's percentages. The type must be
// an active type of the group, and the payer a member. The date must be
// from 24 months before to 12 months after today in the install time zone.
func (s *Service) CreateBill(ctx context.Context, actor money.PersonID, groupID int64, in BillInput) (Bill, error) {
	var b Bill
	err := s.write(ctx, actor, groupID, func(tx pgx.Tx) (err error) {
		b, err = s.createBill(ctx, tx, actor, groupID, in)
		return err
	})
	return b, err
}

// createBill is CreateBill in tx, after the group is locked and the actor's
// membership checked. The bill does not repeat: it has one due date and the
// split that shares it.
func (s *Service) createBill(ctx context.Context, tx pgx.Tx, actor money.PersonID, groupID int64, in BillInput) (Bill, error) {
	v, err := s.newEntry(ctx, tx, groupID, in)
	if err != nil {
		return Bill{}, err
	}
	b, err := bills.Insert(ctx, tx, bills.Bill{Owner: v.payer, Name: v.payee, Schedule: bills.Schedule{First: v.date, Repeat: bills.Never}})
	if err != nil {
		return Bill{}, err
	}
	if _, err := bills.MakeDues(ctx, tx, b, s.today(), v.date); err != nil {
		return Bill{}, err
	}
	due, err := bills.StoreDue(ctx, tx, b, v.date)
	if err != nil {
		return Bill{}, err
	}
	if _, err := tx.Exec(ctx, `update bill_dues set actual_cents = $2, comment = $3 where id = $1`, due.ID, v.actual, v.comment); err != nil {
		return Bill{}, fmt.Errorf("set the due date's amount: %w", err)
	}
	if _, err := storeSplit(ctx, tx, b.ID, nil, SplitInput{GroupID: groupID, BillTypeID: v.billTypeID, Payer: v.payer,
		Portions: v.portions, FromOn: v.date}); err != nil {
		return Bill{}, err
	}
	v.dueID = &due.ID
	return s.insertEntry(ctx, tx, &actor, groupID, v)
}

// newEntry checks what a person entered for a new bill and returns the entry
// it makes.
func (s *Service) newEntry(ctx context.Context, tx pgx.Tx, groupID int64, in BillInput) (entryValues, error) {
	bt, err := billTypeFor(ctx, tx, groupID, in.BillTypeID)
	if err != nil {
		return entryValues{}, err
	}
	v, err := checkBillInput(ctx, tx, groupID, in, nil, s.today())
	if err != nil {
		return entryValues{}, err
	}
	p := in.Portions
	if p == nil {
		if p, err = memberPortions(ctx, tx, groupID, bt.Portions); err != nil {
			return entryValues{}, err
		}
	}
	if err := checkPortions(ctx, tx, groupID, p); err != nil {
		return entryValues{}, err
	}
	settled, err := settledMonths(ctx, tx, groupID)
	if err != nil {
		return entryValues{}, err
	}
	return entryValues{billTypeID: in.BillTypeID, payee: v.payee, comment: v.comment, payer: in.Payer, date: v.date,
		month: months.Assign(months.Of(v.date), settled), actual: in.Actual, portions: p}, nil
}

// UpdateBill replaces what a person entered for a bill of the group. A bill
// missing, deleted, or in another group is ErrNotFound. A bill whose month
// is settled is a ConflictError. A new date moves the bill by the rule of
// CreateBill. A new type must be active; without Portions the bill then
// copies the new type's percentages. Without Portions and with the same
// type, the bill keeps its own, even when they name a removed member. A new
// payer must be a member; an unchanged payer need not be. Actual may be nil
// only for a bill with an expected amount. While the bill has linked
// transactions, Actual must equal their total: any other amount is a
// ConflictError. The expected amount never changes here. A new date must
// be in the window of CreateBill; an unchanged date need not be. A save that changes nothing writes nothing:
// the revision, the month's version, and the history stay as they were.
// For the payment of an account only the type, payer and percentages can change:
// anything else is a ConflictError.
func (s *Service) UpdateBill(ctx context.Context, actor money.PersonID, groupID, billID int64, in BillInput) (Bill, error) {
	var b Bill
	err := s.write(ctx, actor, groupID, func(tx pgx.Tx) (err error) {
		b, err = s.updateBill(ctx, tx, actor, groupID, billID, in)
		return err
	})
	return b, err
}

// updateBill is UpdateBill in tx, after the group is locked and the actor's
// membership checked.
func (s *Service) updateBill(ctx context.Context, tx pgx.Tx, actor money.PersonID, groupID, billID int64, in BillInput) (Bill, error) {
	cur, settled, err := s.editableBill(ctx, tx, groupID, billID)
	if err != nil {
		return Bill{}, err
	}
	pays, err := paysAccount(ctx, tx, cur)
	if err != nil {
		return Bill{}, err
	}
	p := in.Portions
	if in.BillTypeID != cur.BillTypeID {
		bt, err := billTypeFor(ctx, tx, groupID, in.BillTypeID)
		if err != nil {
			return Bill{}, err
		}
		if p == nil {
			if p, err = memberPortions(ctx, tx, groupID, bt.Portions); err != nil {
				return Bill{}, err
			}
		}
	}
	v, err := checkBillInput(ctx, tx, groupID, in, &cur, s.today())
	if err != nil {
		return Bill{}, err
	}
	if pays && (v.payee != cur.Payee || v.comment != cur.Comment || !v.date.Equal(cur.Date) || !sameCents(in.Actual, cur.Actual)) {
		return Bill{}, &ConflictError{Reason: ReasonAccountBill}
	}
	n, total, err := linkedTotal(ctx, tx, billID)
	if err != nil {
		return Bill{}, err
	}
	if n > 0 && (in.Actual == nil || *in.Actual != total) {
		return Bill{}, &ConflictError{Reason: ReasonLinkedActual}
	}
	switch {
	case p != nil:
		if err := checkPortions(ctx, tx, groupID, p); err != nil {
			return Bill{}, err
		}
	default:
		if p, err = keptPortions(ctx, tx, groupID, cur.Portions); err != nil {
			return Bill{}, err
		}
	}
	if sameBill(cur, in, v, p) {
		return cur, nil
	}
	next := valuesOf(cur)
	if cur.DueID != nil && !pays {
		if err := s.setDue(ctx, tx, cur, in, v, p); err != nil {
			return Bill{}, err
		}
		if next, err = syncedValues(ctx, tx, cur, settled); err != nil {
			return Bill{}, err
		}
	} else if !pays {
		next.payee, next.comment, next.date, next.actual = v.payee, v.comment, v.date, in.Actual
		if !v.date.Equal(cur.Date) {
			next.month = months.Assign(months.Of(v.date), settled)
		}
	}
	next.billTypeID, next.payer, next.portions = in.BillTypeID, in.Payer, p
	return s.updateEntry(ctx, tx, &actor, cur, next, true)
}

// paysAccount reports whether an entry shares the payment of a loan or
// promotion account, which sets all of it but its split.
func paysAccount(ctx context.Context, q querier, cur Bill) (bool, error) {
	if cur.BillID == nil {
		return false, nil
	}
	b, err := bills.Load(ctx, q, *cur.BillID)
	return b.AccountID != nil, err
}

// setDue gives the due date of cur what a person entered for it. A bill that
// does not repeat has only this one, so its first date and name change too, and
// so does its split while that is with the entry's group. On a repeating bill
// the change is for this due date alone.
func (s *Service) setDue(ctx context.Context, tx pgx.Tx, cur Bill, in BillInput, v billValues, p []money.Portion) error {
	var billID int64
	var scheduledOn time.Time
	if err := tx.QueryRow(ctx, `select bill_id, scheduled_on from bill_dues where id = $1`, *cur.DueID).Scan(&billID, &scheduledOn); err != nil {
		return fmt.Errorf("read due date %d: %w", *cur.DueID, err)
	}
	b, err := bills.Load(ctx, tx, billID)
	if err != nil {
		return err
	}
	var name *string
	switch {
	case b.Schedule.Repeat == bills.Never && b.Schedule.First.Equal(scheduledOn):
		b, err := bills.MoveDue(ctx, tx, b, *cur.DueID, v.date, s.today())
		if errors.Is(err, bills.ErrDateTaken) {
			return &ConflictError{Reason: "This bill has another due date on that day."}
		}
		if err != nil {
			return err
		}
		b.Name = v.payee
		if _, err := bills.Save(ctx, tx, b); err != nil {
			return err
		}
		sp, err := SplitOf(ctx, tx, billID)
		if err != nil {
			return err
		}
		if sp != nil && sp.GroupID == cur.GroupID {
			if _, err := storeSplit(ctx, tx, billID, sp, SplitInput{GroupID: sp.GroupID, BillTypeID: in.BillTypeID, Payer: in.Payer,
				Portions: p, FromOn: v.date}); err != nil {
				return err
			}
		}
	case b.Name != v.payee:
		name = &v.payee
	}
	if _, err := tx.Exec(ctx, `update bill_dues set name = $2, due_on = $3, actual_cents = $4, comment = $5 where id = $1`,
		*cur.DueID, name, v.date, in.Actual, v.comment); err != nil {
		return fmt.Errorf("update due date %d: %w", *cur.DueID, err)
	}
	return nil
}

// DeleteBill deletes a bill of the group. The row stays, marked deleted, and
// so does its due date, so an expected bill is never made again. Its links go,
// so their transactions can be linked again. The rules of UpdateBill for
// missing bills and settled months apply. The payment of an account cannot be
// deleted: a ConflictError.
func (s *Service) DeleteBill(ctx context.Context, actor money.PersonID, groupID, billID int64) error {
	return s.write(ctx, actor, groupID, func(tx pgx.Tx) error {
		return s.deleteBill(ctx, tx, actor, groupID, billID)
	})
}

// deleteBill is DeleteBill in tx, after the group is locked and the actor's
// membership checked.
func (s *Service) deleteBill(ctx context.Context, tx pgx.Tx, actor money.PersonID, groupID, billID int64) error {
	cur, _, err := s.editableBill(ctx, tx, groupID, billID)
	if err != nil {
		return err
	}
	if pays, err := paysAccount(ctx, tx, cur); err != nil {
		return err
	} else if pays {
		return &ConflictError{Reason: ReasonAccountBill}
	}
	if err := dropBillLinks(ctx, tx, actor, groupID, billID); err != nil {
		return err
	}
	if cur.DueID != nil {
		if _, err := tx.Exec(ctx, `update bill_dues set deleted_at = now() where id = $1`, *cur.DueID); err != nil {
			return fmt.Errorf("delete due date %d: %w", *cur.DueID, err)
		}
	}
	return s.deleteEntry(ctx, tx, &actor, cur)
}

// GetBill returns a bill of the group for any member. A missing or deleted
// bill, a bill of another group, or a non-member is ErrNotFound.
func (s *Service) GetBill(ctx context.Context, actor money.PersonID, groupID, billID int64) (Bill, error) {
	var b Bill
	err := s.read(ctx, actor, groupID, func(tx pgx.Tx) (err error) {
		b, err = s.loadBillIn(ctx, tx, groupID, billID)
		return err
	})
	return b, err
}

// editableBill loads a bill of the group and the group's settled months, and
// locks the row in bills it belongs to. A bill in a settled month is a
// ConflictError.
func (s *Service) editableBill(ctx context.Context, tx pgx.Tx, groupID, billID int64) (Bill, map[months.Month]bool, error) {
	cur, err := s.loadBillIn(ctx, tx, groupID, billID)
	if err != nil {
		return Bill{}, nil, err
	}
	if cur.DueID != nil {
		if _, err := tx.Exec(ctx, `select 1 from bills where id = (select bill_id from bill_dues where id = $1) for update`, *cur.DueID); err != nil {
			return Bill{}, nil, fmt.Errorf("lock the bill of due date %d: %w", *cur.DueID, err)
		}
	}
	settled, err := settledMonths(ctx, tx, groupID)
	if err != nil {
		return Bill{}, nil, err
	}
	if settled[cur.Month] {
		return Bill{}, nil, &ConflictError{Reason: reasonSettledEntry}
	}
	return cur, settled, nil
}

// billValues are the checked and cleaned values of a BillInput.
type billValues struct {
	payee, comment string
	date           time.Time
}

// checkBillInput checks the payer, payee, date, amount, and comment. cur is
// the bill being changed, or nil for a new bill. A new payer must be a
// member; an unchanged one need not be, because a reopened month can hold
// bills of a person removed while it was settled. Actual may be nil only
// when cur has an expected amount. A new date must be from
// billMonthsBack months before today to billMonthsAhead months after it; an
// unchanged date need not be, so an old bill stays editable.
func checkBillInput(ctx context.Context, tx pgx.Tx, groupID int64, in BillInput, cur *Bill, today time.Time) (billValues, error) {
	var v billValues
	if cur == nil || in.Payer != cur.Payer {
		member, err := isMember(ctx, tx, groupID, in.Payer)
		if err != nil {
			return v, err
		}
		if !member {
			return v, &ValidationError{Field: "payerId", Message: "The payer must be a member of the group."}
		}
	}
	nilActual := cur != nil && cur.Expected != nil
	var err error
	if v.payee, err = payeeName(in.Payee); err != nil {
		return v, err
	}
	if in.Date.IsZero() {
		return v, &ValidationError{Field: "date", Message: "The date is required."}
	}
	v.date = time.Date(in.Date.Year(), in.Date.Month(), in.Date.Day(), 0, 0, 0, 0, time.UTC)
	if cur == nil || !v.date.Equal(cur.Date) {
		first, last := today.AddDate(0, -billMonthsBack, 0), today.AddDate(0, billMonthsAhead, 0)
		if v.date.Before(first) || v.date.After(last) {
			return v, &ValidationError{Field: "date", Message: fmt.Sprintf("The date must be from %s to %s.",
				first.Format(time.DateOnly), last.Format(time.DateOnly))}
		}
	}
	switch {
	case in.Actual == nil && !nilActual:
		return v, &ValidationError{Field: "actualCents", Message: "The amount is required."}
	case in.Actual != nil && (*in.Actual < 1 || *in.Actual > money.MaxBillCents):
		return v, &ValidationError{Field: "actualCents", Message: "The amount must be 1 cent to $999,999,999.99."}
	}
	v.comment = strings.TrimSpace(in.Comment)
	if utf8.RuneCountInString(v.comment) > maxComment {
		return v, &ValidationError{Field: "comment", Message: fmt.Sprintf("The comment must be at most %d characters.", maxComment)}
	}
	return v, nil
}

// sameBill reports whether saving in, with its cleaned values v and its
// resolved portions p, would leave cur as it is.
func sameBill(cur Bill, in BillInput, v billValues, p []money.Portion) bool {
	if in.BillTypeID != cur.BillTypeID || in.Payer != cur.Payer || v.payee != cur.Payee ||
		v.comment != cur.Comment || !v.date.Equal(cur.Date) {
		return false
	}
	if (in.Actual == nil) != (cur.Actual == nil) || in.Actual != nil && *in.Actual != *cur.Actual {
		return false
	}
	sorted := slices.Clone(p)
	slices.SortFunc(sorted, func(a, b money.Portion) int { return cmp.Compare(a.Person, b.Person) })
	return slices.Equal(sorted, cur.Portions)
}

// payeeName trims spaces around a payee and checks its length.
func payeeName(payee string) (string, error) {
	payee = strings.TrimSpace(payee)
	if n := utf8.RuneCountInString(payee); n < 1 || n > MaxPayee {
		return "", &ValidationError{Field: "payee", Message: fmt.Sprintf("The payee must be 1 to %d characters.", MaxPayee)}
	}
	return payee, nil
}

// billTypeFor loads a bill type a bill may take: an active type of the
// group. Anything else is a ValidationError on "billTypeId".
func billTypeFor(ctx context.Context, tx pgx.Tx, groupID, id int64) (BillType, error) {
	bt, err := loadBillTypeIn(ctx, tx, groupID, id)
	if errors.Is(err, ErrNotFound) || err == nil && bt.Archived {
		return BillType{}, &ValidationError{Field: "billTypeId", Message: "Choose an active bill type of the group."}
	}
	return bt, err
}

// groupMembers returns the current members of the group.
func groupMembers(ctx context.Context, tx pgx.Tx, groupID int64) (map[money.PersonID]bool, error) {
	rows, err := tx.Query(ctx, `select person_id from group_members where group_id = $1`, groupID)
	if err != nil {
		return nil, fmt.Errorf("load members: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, fmt.Errorf("load members: %w", err)
	}
	out := make(map[money.PersonID]bool, len(ids))
	for _, id := range ids {
		out[money.PersonID(id)] = true
	}
	return out, nil
}

// memberPortions returns a type's portions for a new bill: the rows of
// current members. The caller checks the result with checkPortions.
func memberPortions(ctx context.Context, tx pgx.Tx, groupID int64, p []money.Portion) ([]money.Portion, error) {
	members, err := groupMembers(ctx, tx, groupID)
	if err != nil {
		return nil, err
	}
	out := make([]money.Portion, 0, len(p))
	for _, x := range p {
		if members[x.Person] {
			out = append(out, x)
		}
	}
	return out, nil
}

// keptPortions returns a bill's own portions for an edit that gives none:
// all of them except 0% rows of people who are no longer members.
func keptPortions(ctx context.Context, tx pgx.Tx, groupID int64, p []money.Portion) ([]money.Portion, error) {
	members, err := groupMembers(ctx, tx, groupID)
	if err != nil {
		return nil, err
	}
	out := make([]money.Portion, 0, len(p))
	for _, x := range p {
		if x.BP != 0 || members[x.Person] {
			out = append(out, x)
		}
	}
	return out, nil
}

// setBillPortions replaces the portions of a bill.
func setBillPortions(ctx context.Context, tx pgx.Tx, billID int64, p []money.Portion) error {
	if _, err := tx.Exec(ctx, `delete from split_entry_portions where entry_id = $1`, billID); err != nil {
		return fmt.Errorf("clear bill portions: %w", err)
	}
	for _, x := range p {
		if _, err := tx.Exec(ctx, `insert into split_entry_portions (entry_id, person_id, bp) values ($1, $2, $3)`,
			billID, int64(x.Person), int32(x.BP)); err != nil {
			return fmt.Errorf("insert bill portion: %w", err)
		}
	}
	return nil
}

// settledMonths returns the group's settled months.
func settledMonths(ctx context.Context, q querier, groupID int64) (map[months.Month]bool, error) {
	rows, err := q.Query(ctx, `select month from settled_months where group_id = $1`, groupID)
	if err != nil {
		return nil, fmt.Errorf("load settled months: %w", err)
	}
	days, err := pgx.CollectRows(rows, pgx.RowTo[time.Time])
	if err != nil {
		return nil, fmt.Errorf("load settled months: %w", err)
	}
	out := make(map[months.Month]bool, len(days))
	for _, d := range days {
		out[months.Of(d)] = true
	}
	return out, nil
}

// loadBillIn loads a bill of the group that is not deleted, else
// ErrNotFound.
func (s *Service) loadBillIn(ctx context.Context, q querier, groupID, id int64) (Bill, error) {
	var (
		b                Bill
		month            time.Time
		expected, actual *int64
		payer            int64
	)
	err := q.QueryRow(ctx, `
		select b.id, b.group_id, b.bill_type_id, bt.name, b.payee, b.comment, b.payer_id, b.bill_date, b.month,
			b.expected_cents, b.actual_cents, r.id, b.bill_due_id, d.bill_id, b.revision, b.updated_at
		from split_entries b join bill_types bt on bt.id = b.bill_type_id
		left join bill_dues d on d.id = b.bill_due_id
		left join bills r on r.id = d.bill_id and r.repeat <> 'never' and r.account_id is null
		where b.id = $1 and b.group_id = $2 and b.deleted_at is null`, id, groupID,
	).Scan(&b.ID, &b.GroupID, &b.BillTypeID, &b.BillTypeName, &b.Payee, &b.Comment, &payer, &b.Date, &month,
		&expected, &actual, &b.RecurringBillID, &b.DueID, &b.BillID, &b.Revision, &b.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Bill{}, ErrNotFound
	}
	if err != nil {
		return Bill{}, fmt.Errorf("load bill %d: %w", id, err)
	}
	b.Payer = money.PersonID(payer)
	b.Month = months.Of(month)
	b.Expected, b.Actual = centsPtr(expected), centsPtr(actual)
	rows, err := q.Query(ctx, `select person_id, bp from split_entry_portions where entry_id = $1 order by person_id`, id)
	if err != nil {
		return Bill{}, fmt.Errorf("load bill portions: %w", err)
	}
	if b.Portions, err = pgx.CollectRows(rows, scanPortion); err != nil {
		return Bill{}, fmt.Errorf("load bill portions: %w", err)
	}
	b.Overdue = billOverdue(b, months.Today(s.now(), s.loc))
	return b, nil
}

func centsPtr(v *int64) *money.Cents {
	if v == nil {
		return nil
	}
	c := money.Cents(*v)
	return &c
}

// billOverdue reports whether a bill with no actual amount is past its due
// date. The due date is the bill's date.
func billOverdue(b Bill, today time.Time) bool {
	return months.Overdue(b.Date, today, b.Actual != nil)
}

// billRecord is a bill as the history stores it, in Before and After. The
// field order and names are fixed, so equal bills give equal JSON.
type billRecord struct {
	ID              int64          `json:"id"`
	BillTypeID      int64          `json:"billTypeId"`
	Payee           string         `json:"payee"`
	PayerID         int64          `json:"payerId"`
	Date            string         `json:"date"`
	Month           string         `json:"month"`
	ExpectedCents   *int64         `json:"expectedCents"`
	ActualCents     *int64         `json:"actualCents"`
	Comment         string         `json:"comment"`
	RecurringBillID *int64         `json:"recurringBillId"`
	Portions        []portionEntry `json:"portions"`
}

type portionEntry struct {
	PersonID int64 `json:"personId"`
	BP       int   `json:"bp"`
}

func recordOf(b Bill) billRecord {
	r := billRecord{ID: b.ID, BillTypeID: b.BillTypeID, Payee: b.Payee, PayerID: int64(b.Payer),
		Date: b.Date.Format(time.DateOnly), Month: b.Month.String(), Comment: b.Comment,
		RecurringBillID: b.RecurringBillID, Portions: make([]portionEntry, 0, len(b.Portions))}
	if b.Expected != nil {
		e := int64(*b.Expected)
		r.ExpectedCents = &e
	}
	if b.Actual != nil {
		a := int64(*b.Actual)
		r.ActualCents = &a
	}
	for _, p := range b.Portions {
		r.Portions = append(r.Portions, portionEntry{PersonID: int64(p.Person), BP: int(p.BP)})
	}
	return r
}
