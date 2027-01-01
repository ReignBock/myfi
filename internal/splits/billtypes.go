package splits

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
)

// BillType is a kind of bill with default percentages that a new bill
// copies. Portions are ordered by person ID. UseCount is how often a
// person chose the type for a split: each split of a bill counts once, however often
// the bill repeats, and so does each transaction split alone. One that has no entries
// left, and makes none, does not count. An archived type is
// read-only.
type BillType struct {
	ID, GroupID int64
	Name        string
	Portions    []money.Portion
	Archived    bool
	UseCount    int
}

// ListBillTypes returns every bill type of the group. Active types come
// first, then archived ones. Each part is ordered by UseCount, most used
// first, then by name.
func (s *Service) ListBillTypes(ctx context.Context, actor money.PersonID, groupID int64) ([]BillType, error) {
	var out []BillType
	err := s.read(ctx, actor, groupID, func(tx pgx.Tx) error {
		var err error
		out, err = s.listBillTypes(ctx, tx, groupID)
		return err
	})
	return out, err
}

// CreateBillType creates a bill type. The portions must name every current
// member once and add up to 10000, else it is a ValidationError on
// "portions". A name that is not valid is a ValidationError on "name". A name
// already used in the group, even by an archived type, is a ConflictError.
// Names are compared without regard to case: "Electric" and "electric" are
// the same name.
func (s *Service) CreateBillType(ctx context.Context, actor money.PersonID, groupID int64, name string, p []money.Portion) (BillType, error) {
	var bt BillType
	err := s.write(ctx, actor, groupID, func(tx pgx.Tx) error {
		name, err := billTypeName(name)
		if err != nil {
			return err
		}
		if err := checkPortions(ctx, tx, groupID, p); err != nil {
			return err
		}
		if err := checkNameFree(ctx, tx, groupID, name, 0); err != nil {
			return err
		}
		var id int64
		if err := tx.QueryRow(ctx, `insert into bill_types (group_id, name) values ($1, $2) returning id`,
			groupID, name).Scan(&id); err != nil {
			return fmt.Errorf("insert bill type: %w", err)
		}
		if err := insertPortions(ctx, tx, id, p); err != nil {
			return err
		}
		bt, err = s.loadBillType(ctx, tx, id)
		if err != nil {
			return err
		}
		return s.record(ctx, tx, Event{GroupID: groupID, Actor: &actor, Kind: KindBillTypeCreated, After: billTypeRecordOf(bt)})
	})
	return bt, err
}

// UpdateBillType replaces the name and default percentages of a bill type
// of the group. A type missing or in another group is ErrNotFound.
// It never changes the portions of existing bills. A running split that had
// the type's old percentages takes the new ones for bills not made yet. The
// rules of CreateBillType apply. An archived type is a ConflictError. A type in
// a group the actor is not a member of is ErrNotFound.
func (s *Service) UpdateBillType(ctx context.Context, actor money.PersonID, groupID, id int64, name string, p []money.Portion) (BillType, error) {
	var bt BillType
	err := s.write(ctx, actor, groupID, func(tx pgx.Tx) error {
		cur, err := s.loadBillTypeIn(ctx, tx, groupID, id)
		if err != nil {
			return err
		}
		if cur.Archived {
			return &ConflictError{Reason: "This bill type is archived."}
		}
		name, err := billTypeName(name)
		if err != nil {
			return err
		}
		if err := checkPortions(ctx, tx, groupID, p); err != nil {
			return err
		}
		if err := checkNameFree(ctx, tx, groupID, name, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `update bill_types set name = $2 where id = $1`, id, name); err != nil {
			return fmt.Errorf("update bill type: %w", err)
		}
		if _, err := tx.Exec(ctx, `delete from bill_type_portions where bill_type_id = $1`, id); err != nil {
			return fmt.Errorf("clear bill type portions: %w", err)
		}
		if err := insertPortions(ctx, tx, id, p); err != nil {
			return err
		}
		if err := s.followPortions(ctx, tx, id, cur.Portions, p); err != nil {
			return err
		}
		bt, err = s.loadBillType(ctx, tx, id)
		if err != nil {
			return err
		}
		if before, after := billTypeRecordOf(cur), billTypeRecordOf(bt); !reflect.DeepEqual(before, after) {
			return s.record(ctx, tx, Event{GroupID: groupID, Actor: &actor, Kind: KindBillTypeUpdated, Before: before, After: after})
		}
		return nil
	})
	return bt, err
}

// followPortions gives the running splits of a bill type that have its old
// percentages the new ones.
func (s *Service) followPortions(ctx context.Context, tx pgx.Tx, billTypeID int64, old, p []money.Portion) error {
	rows, err := tx.Query(ctx, `select sp.id from bill_splits sp join bills b on b.id = sp.bill_id
		where sp.bill_type_id = $1 and sp.ended_on is null and `+owesEntries(s.today())+` order by sp.id`, billTypeID)
	if err != nil {
		return fmt.Errorf("list splits of bill type: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return fmt.Errorf("list splits of bill type: %w", err)
	}
	for _, id := range ids {
		has, err := splitPortions(ctx, tx, id)
		if err != nil {
			return err
		}
		if !slices.Equal(has, old) {
			continue
		}
		if err := setSplitPortions(ctx, tx, id, p); err != nil {
			return err
		}
	}
	return nil
}

// ArchiveBillType archives a bill type. Archiving an archived type changes
// nothing. A type that a running split still makes entries with is a
// ConflictError: those would otherwise copy percentages that no longer fit the
// members. A type in a group the actor is not a member of
// is ErrNotFound.
func (s *Service) ArchiveBillType(ctx context.Context, actor money.PersonID, groupID, id int64) error {
	return s.write(ctx, actor, groupID, func(tx pgx.Tx) error {
		bt, err := s.loadBillTypeIn(ctx, tx, groupID, id)
		if err != nil {
			return err
		}
		if bt.Archived {
			return nil
		}
		var used bool
		if err := tx.QueryRow(ctx, `select exists (select 1 from bill_splits sp join bills b on b.id = sp.bill_id
			where sp.bill_type_id = $1 and sp.ended_on is null and `+owesEntries(s.today())+`)`, id).Scan(&used); err != nil {
			return fmt.Errorf("check the bills of bill type: %w", err)
		}
		if used {
			return &ConflictError{Reason: "A split bill uses this type. Change or end its split first."}
		}
		if _, err := tx.Exec(ctx, `update bill_types set archived_at = now() where id = $1 and archived_at is null`, id); err != nil {
			return fmt.Errorf("archive bill type: %w", err)
		}
		after := billTypeRecordOf(bt)
		after.Archived = true
		return s.record(ctx, tx, Event{GroupID: groupID, Actor: &actor, Kind: KindBillTypeArchived,
			Before: billTypeRecordOf(bt), After: after})
	})
}

// billTypeName trims spaces around name and checks its length.
func billTypeName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > maxGroupName {
		return "", &ValidationError{Field: "name", Message: fmt.Sprintf("The name must be 1 to %d characters.", maxGroupName)}
	}
	return name, nil
}

// checkPortions reports a ValidationError on "portions" unless p names every
// current member of the group once and adds up to 10000.
func checkPortions(ctx context.Context, tx pgx.Tx, groupID int64, p []money.Portion) error {
	if err := money.ValidatePortions(p); err != nil {
		return &ValidationError{Field: "portions", Message: "The percentages must be 0 to 100 each, one per person, and add up to 100."}
	}
	rows, err := tx.Query(ctx, `select person_id from group_members where group_id = $1`, groupID)
	if err != nil {
		return fmt.Errorf("load members: %w", err)
	}
	members, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return fmt.Errorf("load members: %w", err)
	}
	named := make([]int64, 0, len(p))
	for _, x := range p {
		named = append(named, int64(x.Person))
	}
	slices.Sort(members)
	slices.Sort(named)
	if !slices.Equal(members, named) {
		return &ValidationError{Field: "portions", Message: "The percentages must name every member of the group once, and nobody else."}
	}
	return nil
}

// checkNameFree reports a ConflictError when another bill type of the group,
// archived or not, has the name in any case. except is the ID of the type
// being changed.
func checkNameFree(ctx context.Context, tx pgx.Tx, groupID int64, name string, except int64) error {
	var taken bool
	err := tx.QueryRow(ctx, `select exists (select 1 from bill_types where group_id = $1 and lower(name) = lower($2) and id <> $3)`,
		groupID, name, except).Scan(&taken)
	if err != nil {
		return fmt.Errorf("check bill type name: %w", err)
	}
	if taken {
		return &ConflictError{Reason: "A bill type with this name already exists."}
	}
	return nil
}

func insertPortions(ctx context.Context, tx pgx.Tx, id int64, p []money.Portion) error {
	for _, x := range p {
		if _, err := tx.Exec(ctx, `insert into bill_type_portions (bill_type_id, person_id, bp) values ($1, $2, $3)`,
			id, int64(x.Person), int32(x.BP)); err != nil {
			return fmt.Errorf("insert bill type portion: %w", err)
		}
	}
	return nil
}

// billTypeSelect returns the SQL that selects bill types on the day today. The split of a
// bill counts while it has entries to make, or an entry that is not deleted. A later split
// of the bill has those of its due dates.
func billTypeSelect(today time.Time) string {
	return `
	select bt.id, bt.group_id, bt.name, bt.archived_at is not null,
		(select count(*) from bill_splits sp join bills b on b.id = sp.bill_id
			where sp.bill_type_id = bt.id and (sp.ended_on is null and ` + owesEntries(today) + `
				or exists (select 1 from bill_dues d join split_entries e on e.bill_due_id = d.id and e.deleted_at is null and e.group_id = sp.group_id
					where d.bill_id = b.id and sp.from_on <= d.scheduled_on and not exists (select 1 from bill_splits o
						where o.bill_id = b.id and o.id > sp.id and o.from_on <= d.scheduled_on))))
			+ (select count(*) from split_entries e where e.bill_type_id = bt.id and e.deleted_at is null and e.bill_due_id is null)
	from bill_types bt`
}

func scanBillType(row pgx.CollectableRow) (BillType, error) {
	var bt BillType
	err := row.Scan(&bt.ID, &bt.GroupID, &bt.Name, &bt.Archived, &bt.UseCount)
	return bt, err
}

// loadBillTypeIn loads a bill type that must belong to the group, else
// ErrNotFound.
func (s *Service) loadBillTypeIn(ctx context.Context, q querier, groupID, id int64) (BillType, error) {
	bt, err := s.loadBillType(ctx, q, id)
	if err != nil {
		return BillType{}, err
	}
	if bt.GroupID != groupID {
		return BillType{}, ErrNotFound
	}
	return bt, nil
}

func (s *Service) loadBillType(ctx context.Context, q querier, id int64) (BillType, error) {
	rows, err := q.Query(ctx, billTypeSelect(s.today())+` where bt.id = $1`, id)
	if err != nil {
		return BillType{}, fmt.Errorf("load bill type %d: %w", id, err)
	}
	bt, err := pgx.CollectOneRow(rows, scanBillType)
	if errors.Is(err, pgx.ErrNoRows) {
		return BillType{}, ErrNotFound
	}
	if err != nil {
		return BillType{}, fmt.Errorf("load bill type %d: %w", id, err)
	}
	if bt.Portions, err = loadPortions(ctx, q, `bt.id = $1`, id); err != nil {
		return BillType{}, err
	}
	return bt, nil
}

func (s *Service) listBillTypes(ctx context.Context, q querier, groupID int64) ([]BillType, error) {
	rows, err := q.Query(ctx, billTypeSelect(s.today())+` where bt.group_id = $1
		order by bt.archived_at is not null, 5 desc, bt.name, bt.id`, groupID)
	if err != nil {
		return nil, fmt.Errorf("list bill types: %w", err)
	}
	out, err := pgx.CollectRows(rows, scanBillType)
	if err != nil {
		return nil, fmt.Errorf("list bill types: %w", err)
	}
	all, err := loadPortionsByType(ctx, q, groupID)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Portions = all[out[i].ID]
	}
	return out, nil
}

func loadPortions(ctx context.Context, q querier, where string, arg any) ([]money.Portion, error) {
	rows, err := q.Query(ctx, `select btp.person_id, btp.bp from bill_type_portions btp
		join bill_types bt on bt.id = btp.bill_type_id where `+where+` order by btp.person_id`, arg)
	if err != nil {
		return nil, fmt.Errorf("load bill type portions: %w", err)
	}
	out, err := pgx.CollectRows(rows, scanPortion)
	if err != nil {
		return nil, fmt.Errorf("load bill type portions: %w", err)
	}
	return out, nil
}

func scanPortion(row pgx.CollectableRow) (money.Portion, error) {
	var person int64
	var bp int32
	err := row.Scan(&person, &bp)
	return money.Portion{Person: money.PersonID(person), BP: money.BasisPoints(bp)}, err
}

func loadPortionsByType(ctx context.Context, q querier, groupID int64) (map[int64][]money.Portion, error) {
	rows, err := q.Query(ctx, `select btp.bill_type_id, btp.person_id, btp.bp from bill_type_portions btp
		join bill_types bt on bt.id = btp.bill_type_id where bt.group_id = $1 order by btp.person_id`, groupID)
	if err != nil {
		return nil, fmt.Errorf("load bill type portions: %w", err)
	}
	defer rows.Close()
	out := map[int64][]money.Portion{}
	for rows.Next() {
		var id, person int64
		var bp int32
		if err := rows.Scan(&id, &person, &bp); err != nil {
			return nil, fmt.Errorf("load bill type portions: %w", err)
		}
		out[id] = append(out[id], money.Portion{Person: money.PersonID(person), BP: money.BasisPoints(bp)})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("load bill type portions: %w", err)
	}
	return out, nil
}
