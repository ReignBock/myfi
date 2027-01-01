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

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
)

// MaxPayee is the most characters the name of an entry has.
const MaxPayee = 80

const (
	maxComment = 500
	// A transaction's date may be from billMonthsBack months before today to
	// billMonthsAhead months after it, so nothing counts in a month far from it.
	billMonthsBack  = 24
	billMonthsAhead = 12
)

// Entry is a payment in a group's month: one due date of a split bill, or a
// transaction split alone. Date is its calendar date (00:00 UTC). Month is the
// month it counts in, which can be later than the month of Date. Expected is
// that of its due date; Actual is nil until it is paid. DueID is the due date it
// shares, ScheduledOn the day that names it and BillID its bill, all nil for a
// transaction split alone. Portions are ordered by person ID. Revision goes up
// by one with every change.
type Entry struct {
	ID, GroupID, BillTypeID      int64
	BillTypeName, Payee, Comment string
	Payer                        money.PersonID
	Date                         time.Time
	Month                        months.Month
	Expected, Actual             *money.Cents
	DueID, BillID                *int64
	ScheduledOn                  *time.Time
	Portions                     []money.Portion
	Overdue                      bool
	Revision                     int64
	UpdatedAt                    time.Time
}

// EntryInput is the split of a transaction alone. Date and Actual are the
// transaction's. Portions nil means the bill type's percentages.
type EntryInput struct {
	BillTypeID    int64
	Name, Comment string
	Payer         money.PersonID
	Date          time.Time
	Actual        money.Cents
	Portions      []money.Portion
}

// CreateEntry splits a transaction alone, in tx: it makes an entry with no due
// date behind it. The entry counts in the first unsettled month on or after the
// month of its date, which must be from 24 months before to 12 months after today.
// The type must be an active type of the group, and the payer a member. The caller
// has called LockGroupForLink, and links the transaction.
func (s *Service) CreateEntry(ctx context.Context, tx pgx.Tx, actor money.PersonID, groupID int64, in EntryInput) (Entry, error) {
	bt, err := s.billTypeFor(ctx, tx, groupID, in.BillTypeID)
	if err != nil {
		return Entry{}, err
	}
	v := entryValues{billTypeID: bt.ID, payer: in.Payer, portions: in.Portions, actual: &in.Actual,
		date: time.Date(in.Date.Year(), in.Date.Month(), in.Date.Day(), 0, 0, 0, 0, time.UTC)}
	if err := checkPayer(ctx, tx, groupID, in.Payer); err != nil {
		return Entry{}, err
	}
	if v.payee, err = CheckName(in.Name); err != nil {
		return Entry{}, err
	}
	if v.comment, err = CheckComment(in.Comment); err != nil {
		return Entry{}, err
	}
	first, last := s.today().AddDate(0, -billMonthsBack, 0), s.today().AddDate(0, billMonthsAhead, 0)
	if v.date.Before(first) || v.date.After(last) {
		return Entry{}, &ValidationError{Field: "date", Message: fmt.Sprintf("The date must be from %s to %s.",
			first.Format(time.DateOnly), last.Format(time.DateOnly))}
	}
	if err := checkLinkedTotal(in.Actual); err != nil {
		return Entry{}, err
	}
	if v.portions == nil {
		if v.portions, err = memberPortions(ctx, tx, groupID, bt.Portions); err != nil {
			return Entry{}, err
		}
	}
	if err := checkPortions(ctx, tx, groupID, v.portions); err != nil {
		return Entry{}, err
	}
	settled, err := settledMonths(ctx, tx, groupID)
	if err != nil {
		return Entry{}, err
	}
	v.month = months.Assign(months.Of(v.date), settled)
	return s.insertEntry(ctx, tx, &actor, groupID, v, KindBillCreated)
}

// EntryChange is what a member of the group can correct on an entry. A nil field
// stays as it is. Another BillTypeID with Portions nil gives the entry that type's
// percentages, and with TypePortions so does the type it has. Name and Comment are only for
// a transaction split alone: any other entry has those of its due date.
type EntryChange struct {
	BillTypeID    *int64
	Payer         *money.PersonID
	Portions      []money.Portion
	TypePortions  bool
	Name, Comment *string
}

// Empty reports whether in changes nothing.
func (in EntryChange) Empty() bool {
	return in.BillTypeID == nil && in.Payer == nil && in.Portions == nil && in.Name == nil && in.Comment == nil
}

// ChangeEntry changes an entry of the group in tx. A missing or deleted one is
// ErrNotFound, and one in a settled month a ConflictError. A new type must be
// active and a new payer a member. The owner of the account that pays a due date is
// its payer: another one is a ConflictError. Percentages must name every member
// once and add up to 100%. A change of nothing stores nothing. The caller has
// locked the group and checked that the actor is a member.
func (s *Service) ChangeEntry(ctx context.Context, tx pgx.Tx, actor money.PersonID, groupID, id int64, in EntryChange) (Entry, error) {
	cur, _, err := s.editableEntry(ctx, tx, groupID, id)
	if err != nil {
		return Entry{}, err
	}
	v := valuesOf(cur)
	if in.BillTypeID != nil && (in.TypePortions || *in.BillTypeID != cur.BillTypeID) {
		var bt BillType
		if *in.BillTypeID == cur.BillTypeID {
			bt, err = s.loadBillTypeIn(ctx, tx, groupID, cur.BillTypeID)
		} else {
			bt, err = s.billTypeFor(ctx, tx, groupID, *in.BillTypeID)
		}
		if err != nil {
			return Entry{}, err
		}
		v.billTypeID = bt.ID
		if in.Portions == nil {
			if in.Portions, err = memberPortions(ctx, tx, groupID, bt.Portions); err != nil {
				return Entry{}, err
			}
		}
	}
	if in.Payer != nil && *in.Payer != cur.Payer {
		if err := checkPayer(ctx, tx, groupID, *in.Payer); err != nil {
			return Entry{}, err
		}
		if cur.DueID != nil {
			if owner, err := payingOwner(ctx, tx, *cur.DueID); err != nil {
				return Entry{}, err
			} else if owner != nil {
				return Entry{}, &ConflictError{Reason: reasonLinkedPayer}
			}
		}
		v.payer = *in.Payer
		if err := rememberPayer(ctx, tx, id, nil); err != nil {
			return Entry{}, err
		}
	}
	if in.Portions != nil {
		if err := checkPortions(ctx, tx, groupID, in.Portions); err != nil {
			return Entry{}, err
		}
		v.portions = slices.Clone(in.Portions)
		slices.SortFunc(v.portions, func(a, b money.Portion) int { return cmp.Compare(a.Person, b.Person) })
	}
	if cur.DueID == nil {
		if in.Name != nil {
			if v.payee, err = CheckName(*in.Name); err != nil {
				return Entry{}, err
			}
		}
		if in.Comment != nil {
			if v.comment, err = CheckComment(*in.Comment); err != nil {
				return Entry{}, err
			}
		}
	}
	if v.equal(valuesOf(cur)) && slices.Equal(v.portions, cur.Portions) {
		return cur, nil
	}
	return s.updateEntry(ctx, tx, &actor, cur, v)
}

// DeleteEntry deletes the entry of a transaction split alone in tx, and its link,
// so the transaction can be linked again. The rules of ChangeEntry apply, but an
// entry of a due date is only for RemoveEntry.
func (s *Service) DeleteEntry(ctx context.Context, tx pgx.Tx, actor money.PersonID, groupID, id int64) error {
	cur, _, err := s.editableEntry(ctx, tx, groupID, id)
	if err != nil {
		return err
	}
	if err := dropEntryLinks(ctx, tx, actor, groupID, id); err != nil {
		return err
	}
	return s.deleteEntry(ctx, tx, &actor, cur)
}

// LoadEntry returns an entry of the group in tx. A missing or deleted one, or one
// of another group, is ErrNotFound. It checks no rights.
func (s *Service) LoadEntry(ctx context.Context, q querier, groupID, id int64) (Entry, error) {
	return s.loadEntryIn(ctx, q, groupID, id)
}

// editableEntry loads an entry of the group and the group's settled months, and
// locks the bill it belongs to. An entry in a settled month is a ConflictError.
func (s *Service) editableEntry(ctx context.Context, tx pgx.Tx, groupID, id int64) (Entry, map[months.Month]bool, error) {
	cur, err := s.loadEntryIn(ctx, tx, groupID, id)
	if err != nil {
		return Entry{}, nil, err
	}
	if cur.BillID != nil {
		if _, err := tx.Exec(ctx, `select 1 from bills where id = $1 for update`, *cur.BillID); err != nil {
			return Entry{}, nil, fmt.Errorf("lock bill %d: %w", *cur.BillID, err)
		}
	}
	settled, err := settledMonths(ctx, tx, groupID)
	if err != nil {
		return Entry{}, nil, err
	}
	if settled[cur.Month] {
		return Entry{}, nil, &ConflictError{Reason: reasonSettledEntry}
	}
	return cur, settled, nil
}

// checkPayer checks that a person is a member of the group.
func checkPayer(ctx context.Context, q querier, groupID int64, payer money.PersonID) error {
	ok, err := isMember(ctx, q, groupID, payer)
	if err != nil {
		return err
	}
	if !ok {
		return &ValidationError{Field: "payerId", Message: "The payer must be a member of the group."}
	}
	return nil
}

// CheckComment trims spaces around the comment of an entry and checks its length.
func CheckComment(c string) (string, error) {
	c = strings.TrimSpace(c)
	if utf8.RuneCountInString(c) > maxComment {
		return "", &ValidationError{Field: "comment", Message: fmt.Sprintf("The comment must be at most %d characters.", maxComment)}
	}
	return c, nil
}

// CheckName trims spaces around the name of an entry and checks its length.
func CheckName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > MaxPayee {
		return "", &ValidationError{Field: "name", Message: fmt.Sprintf("A name is 1 to %d characters.", MaxPayee)}
	}
	return name, nil
}

// billTypeFor loads a bill type an entry may take: an active type of the
// group. Anything else is a ValidationError on "billTypeId".
func (s *Service) billTypeFor(ctx context.Context, tx pgx.Tx, groupID, id int64) (BillType, error) {
	bt, err := s.loadBillTypeIn(ctx, tx, groupID, id)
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

// memberPortions returns a type's portions for an entry: the rows of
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

// setEntryPortions replaces the percentages of an entry.
func setEntryPortions(ctx context.Context, tx pgx.Tx, entryID int64, p []money.Portion) error {
	if _, err := tx.Exec(ctx, `delete from split_entry_portions where entry_id = $1`, entryID); err != nil {
		return fmt.Errorf("clear bill portions: %w", err)
	}
	for _, x := range p {
		if _, err := tx.Exec(ctx, `insert into split_entry_portions (entry_id, person_id, bp) values ($1, $2, $3)`,
			entryID, int64(x.Person), int32(x.BP)); err != nil {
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

// MonthSettled reports whether a month of the group is settled.
func MonthSettled(ctx context.Context, q querier, groupID int64, m months.Month) (bool, error) {
	settled, err := settledMonths(ctx, q, groupID)
	return settled[m], err
}

// loadEntryIn loads an entry of the group that is not deleted, else
// ErrNotFound.
func (s *Service) loadEntryIn(ctx context.Context, q querier, groupID, id int64) (Entry, error) {
	var (
		b                Entry
		month            time.Time
		expected, actual *int64
		payer            int64
	)
	err := q.QueryRow(ctx, `
		select b.id, b.group_id, b.bill_type_id, bt.name, b.payee, b.comment, b.payer_id, b.bill_date, b.month,
			b.expected_cents, b.actual_cents, b.bill_due_id, d.bill_id, d.scheduled_on, b.revision, b.updated_at
		from split_entries b join bill_types bt on bt.id = b.bill_type_id
		left join bill_dues d on d.id = b.bill_due_id
		where b.id = $1 and b.group_id = $2 and b.deleted_at is null`, id, groupID,
	).Scan(&b.ID, &b.GroupID, &b.BillTypeID, &b.BillTypeName, &b.Payee, &b.Comment, &payer, &b.Date, &month,
		&expected, &actual, &b.DueID, &b.BillID, &b.ScheduledOn, &b.Revision, &b.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Entry{}, ErrNotFound
	}
	if err != nil {
		return Entry{}, fmt.Errorf("load entry %d: %w", id, err)
	}
	b.Payer = money.PersonID(payer)
	b.Month = months.Of(month)
	b.Expected, b.Actual = centsPtr(expected), centsPtr(actual)
	rows, err := q.Query(ctx, `select person_id, bp from split_entry_portions where entry_id = $1 order by person_id`, id)
	if err != nil {
		return Entry{}, fmt.Errorf("load entry portions: %w", err)
	}
	if b.Portions, err = pgx.CollectRows(rows, scanPortion); err != nil {
		return Entry{}, fmt.Errorf("load entry portions: %w", err)
	}
	b.Overdue = entryOverdue(b, months.Today(s.now(), s.loc))
	return b, nil
}

func centsPtr(v *int64) *money.Cents {
	if v == nil {
		return nil
	}
	c := money.Cents(*v)
	return &c
}

// entryOverdue reports whether an entry with no actual amount is past its date.
func entryOverdue(b Entry, today time.Time) bool {
	return months.Overdue(b.Date, today, b.Actual != nil)
}

// entryRecord is an entry as the history stores it, in Before and After. The
// field order and names are fixed, so equal entries give equal JSON.
type entryRecord struct {
	ID            int64          `json:"id"`
	BillTypeID    int64          `json:"billTypeId"`
	Payee         string         `json:"payee"`
	PayerID       int64          `json:"payerId"`
	Date          string         `json:"date"`
	Month         string         `json:"month"`
	ExpectedCents *int64         `json:"expectedCents"`
	ActualCents   *int64         `json:"actualCents"`
	Comment       string         `json:"comment"`
	Portions      []portionEntry `json:"portions"`
}

type portionEntry struct {
	PersonID int64 `json:"personId"`
	BP       int   `json:"bp"`
}

func recordOf(b Entry) entryRecord {
	r := entryRecord{ID: b.ID, BillTypeID: b.BillTypeID, Payee: b.Payee, PayerID: int64(b.Payer),
		Date: b.Date.Format(time.DateOnly), Month: b.Month.String(), Comment: b.Comment,
		Portions: make([]portionEntry, 0, len(b.Portions))}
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
