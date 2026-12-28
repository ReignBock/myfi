package splits

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/auth"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
)

// MaxMembers is the most people a split group can have.
const MaxMembers = 4

// maxGroupName is the longest group name, in characters.
const maxGroupName = 60

// Member is a person as other people see them. PictureURL is empty when the
// identity provider gave none.
type Member struct {
	ID         money.PersonID
	Name       string
	PictureURL string
}

// Group is a split group. Members are ordered by name. CurrentMonth is the
// earliest unsettled month with bills on or before this month, else the
// first unsettled month on or after this month, in the install time zone.
// It is never a settled month.
type Group struct {
	ID           int64
	Name         string
	Members      []Member
	CurrentMonth months.Month
}

// Me returns the actor's own person record. ErrNotFound means there is no
// such person.
func (s *Service) Me(ctx context.Context, actor money.PersonID) (Member, error) {
	var m Member
	err := s.db.QueryRow(ctx, `select id, display_name, coalesce(picture_url, '') from people where id = $1`,
		int64(actor)).Scan(&m.ID, &m.Name, &m.PictureURL)
	if errors.Is(err, pgx.ErrNoRows) {
		return Member{}, ErrNotFound
	}
	if err != nil {
		return Member{}, fmt.Errorf("load person %d: %w", actor, err)
	}
	return m, nil
}

// ListPeople returns every person with access, by name: access not removed,
// in a user group, and in no admin group (auth.PersonAccessSQL). These are
// the people who can be added to a group.
func (s *Service) ListPeople(ctx context.Context, _ money.PersonID) ([]Member, error) {
	rows, err := s.db.Query(ctx, `
		select p.id, p.display_name, coalesce(p.picture_url, '') from people p
		where `+auth.PersonAccessSQL(1, 2)+`
		order by p.display_name, p.id`, s.userGroups, s.adminGroups)
	if err != nil {
		return nil, fmt.Errorf("list people: %w", err)
	}
	out, err := pgx.CollectRows(rows, scanMember)
	if err != nil {
		return nil, fmt.Errorf("list people: %w", err)
	}
	return out, nil
}

func scanMember(row pgx.CollectableRow) (Member, error) {
	var m Member
	err := row.Scan(&m.ID, &m.Name, &m.PictureURL)
	return m, err
}

// CreateGroup creates a group with the actor as its only member.
func (s *Service) CreateGroup(ctx context.Context, actor money.PersonID, name string) (Group, error) {
	name, err := groupName(name)
	if err != nil {
		return Group{}, err
	}
	var g Group
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var id int64
		if err := tx.QueryRow(ctx, `insert into split_groups (name) values ($1) returning id`, name).Scan(&id); err != nil {
			return fmt.Errorf("insert group: %w", err)
		}
		if _, err := tx.Exec(ctx, `insert into group_members (group_id, person_id) values ($1, $2)`, id, int64(actor)); err != nil {
			return fmt.Errorf("insert creator: %w", err)
		}
		g, err = s.loadGroup(ctx, tx, id)
		if err != nil {
			return err
		}
		return s.record(ctx, tx, Event{GroupID: id, Actor: &actor, Kind: KindGroupCreated, After: groupRecord{Name: name}})
	})
	return g, err
}

// ListGroups returns the actor's groups, by name.
func (s *Service) ListGroups(ctx context.Context, actor money.PersonID) ([]Group, error) {
	var out []Group
	err := s.snapshot(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			select g.id from split_groups g join group_members m on m.group_id = g.id
			where m.person_id = $1 order by g.name, g.id`, int64(actor))
		if err != nil {
			return fmt.Errorf("list groups: %w", err)
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return fmt.Errorf("list groups: %w", err)
		}
		out = make([]Group, 0, len(ids))
		for _, id := range ids {
			g, err := s.loadGroup(ctx, tx, id)
			if err != nil {
				return err
			}
			out = append(out, g)
		}
		return nil
	})
	return out, err
}

// GetGroup returns one of the actor's groups.
func (s *Service) GetGroup(ctx context.Context, actor money.PersonID, groupID int64) (Group, error) {
	var g Group
	err := s.read(ctx, actor, groupID, func(tx pgx.Tx) error {
		var err error
		g, err = s.loadGroup(ctx, tx, groupID)
		return err
	})
	return g, err
}

// RenameGroup changes the group's name. A non-member gets ErrNotFound even
// for a name that is not valid.
func (s *Service) RenameGroup(ctx context.Context, actor money.PersonID, groupID int64, name string) (Group, error) {
	var g Group
	err := s.write(ctx, actor, groupID, func(tx pgx.Tx) error {
		name, err := groupName(name)
		if err != nil {
			return err
		}
		var old string
		if err := tx.QueryRow(ctx, `select name from split_groups where id = $1`, groupID).Scan(&old); err != nil {
			return fmt.Errorf("read group name: %w", err)
		}
		if _, err := tx.Exec(ctx, `update split_groups set name = $2 where id = $1`, groupID, name); err != nil {
			return fmt.Errorf("rename group: %w", err)
		}
		g, err = s.loadGroup(ctx, tx, groupID)
		if err != nil || old == name {
			return err
		}
		return s.record(ctx, tx, Event{GroupID: groupID, Actor: &actor, Kind: KindGroupRenamed,
			Before: groupRecord{Name: old}, After: groupRecord{Name: name}})
	})
	return g, err
}

// AddMember adds person p to the group with 0% in every bill type and running
// split. Adding a current member changes nothing. A person who does not exist
// or has no access (see ListPeople), or a fifth member, is a ValidationError on
// personId.
func (s *Service) AddMember(ctx context.Context, actor money.PersonID, groupID int64, p money.PersonID) (Group, error) {
	var g Group
	err := s.write(ctx, actor, groupID, func(tx pgx.Tx) error {
		already, err := isMember(ctx, tx, groupID, p)
		if err != nil {
			return err
		}
		if !already {
			if err := s.addMember(ctx, tx, groupID, p); err != nil {
				return err
			}
			m, err := memberRecordOf(ctx, tx, p)
			if err != nil {
				return err
			}
			if err := s.record(ctx, tx, Event{GroupID: groupID, Actor: &actor, Kind: KindMemberAdded, After: m}); err != nil {
				return err
			}
		}
		g, err = s.loadGroup(ctx, tx, groupID)
		return err
	})
	return g, err
}

func (s *Service) addMember(ctx context.Context, tx pgx.Tx, groupID int64, p money.PersonID) error {
	var active bool
	err := tx.QueryRow(ctx, `select exists (select 1 from people p where p.id = $1 and `+auth.PersonAccessSQL(2, 3)+`)`,
		int64(p), s.userGroups, s.adminGroups).Scan(&active)
	if err != nil {
		return fmt.Errorf("check person: %w", err)
	}
	if !active {
		return &ValidationError{Field: "personId", Message: "No person with access has this ID."}
	}
	var count int
	if err := tx.QueryRow(ctx, `select count(*) from group_members where group_id = $1`, groupID).Scan(&count); err != nil {
		return fmt.Errorf("count members: %w", err)
	}
	if count >= MaxMembers {
		return &ValidationError{Field: "personId", Message: fmt.Sprintf("A group has at most %d members.", MaxMembers)}
	}
	if _, err := tx.Exec(ctx, `insert into group_members (group_id, person_id) values ($1, $2)`, groupID, int64(p)); err != nil {
		return fmt.Errorf("insert member: %w", err)
	}
	// Archived types get the row too, so one restored later still names
	// every member. A row left from an earlier membership keeps its value.
	if _, err := tx.Exec(ctx, `
		insert into bill_type_portions (bill_type_id, person_id, bp)
		select id, $2, 0 from bill_types where group_id = $1
		on conflict do nothing`, groupID, int64(p)); err != nil {
		return fmt.Errorf("insert zero portions: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		insert into bill_split_portions (split_id, person_id, bp)
		select id, $2, 0 from bill_splits where group_id = $1 and ended_on is null
		on conflict do nothing`, groupID, int64(p)); err != nil {
		return fmt.Errorf("insert zero split portions: %w", err)
	}
	return nil
}

// RemoveMember removes member p, who may be the actor. It is a
// ConflictError when p is the last member, has a non-zero portion in an
// active bill type, has a share or a payment in a bill of an unsettled month,
// or pays or has a share in a split bill that repeats and is not stopped. A non-member is
// ErrNotFound.
func (s *Service) RemoveMember(ctx context.Context, actor money.PersonID, groupID int64, p money.PersonID) (Group, error) {
	var g Group
	err := s.write(ctx, actor, groupID, func(tx pgx.Tx) error {
		member, err := isMember(ctx, tx, groupID, p)
		if err != nil {
			return err
		}
		if !member {
			return ErrNotFound
		}
		if err := s.removable(ctx, tx, groupID, p); err != nil {
			return err
		}
		gone, err := memberRecordOf(ctx, tx, p)
		if err != nil {
			return err
		}
		// Zero portions go with the member. Non-zero ones can remain only in
		// archived types, which keep them as history.
		if _, err := tx.Exec(ctx, `
			delete from bill_type_portions
			where person_id = $2 and bp = 0
			  and bill_type_id in (select id from bill_types where group_id = $1)`, groupID, int64(p)); err != nil {
			return fmt.Errorf("delete zero portions: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			delete from bill_split_portions
			where person_id = $2 and bp = 0
			  and split_id in (select id from bill_splits where group_id = $1 and ended_on is null)`, groupID, int64(p)); err != nil {
			return fmt.Errorf("delete zero split portions: %w", err)
		}
		if _, err := tx.Exec(ctx, `delete from group_members where group_id = $1 and person_id = $2`, groupID, int64(p)); err != nil {
			return fmt.Errorf("delete member: %w", err)
		}
		if err := s.record(ctx, tx, Event{GroupID: groupID, Actor: &actor, Kind: KindMemberRemoved, Before: gone}); err != nil {
			return err
		}
		g, err = s.loadGroup(ctx, tx, groupID)
		return err
	})
	return g, err
}

// removable returns a ConflictError naming the first rule that keeps member p
// in the group, or nil.
func (s *Service) removable(ctx context.Context, tx pgx.Tx, groupID int64, p money.PersonID) error {
	var (
		name                                   string
		members                                int
		portion, unsettled, usualPayer, shares bool
	)
	err := tx.QueryRow(ctx, `
		select
			(select display_name from people where id = $2),
			(select count(*) from group_members where group_id = $1),
			exists (
				select 1 from bill_type_portions btp join bill_types bt on bt.id = btp.bill_type_id
				where bt.group_id = $1 and bt.archived_at is null and btp.person_id = $2 and btp.bp <> 0),
			exists (
				select 1 from split_entries b
				where b.group_id = $1 and b.deleted_at is null
				  and not exists (select 1 from settled_months s where s.group_id = b.group_id and s.month = b.month)
				  and (b.payer_id = $2 or exists (
				      select 1 from split_entry_portions bp where bp.entry_id = b.id and bp.person_id = $2 and bp.bp <> 0))),
			exists (
				select 1 from bill_splits sp join bills b on b.id = sp.bill_id
				where sp.group_id = $1 and sp.payer_id = $2 and sp.ended_on is null and `+makesEntries(s.today())+`),
			exists (
				select 1 from bill_split_portions p join bill_splits sp on sp.id = p.split_id join bills b on b.id = sp.bill_id
				where sp.group_id = $1 and p.person_id = $2 and p.bp <> 0 and sp.ended_on is null and `+makesEntries(s.today())+`)`,
		groupID, int64(p)).Scan(&name, &members, &portion, &unsettled, &usualPayer, &shares)
	if err != nil {
		return fmt.Errorf("check removal: %w", err)
	}
	switch {
	case members <= 1:
		return &ConflictError{Reason: "A group needs at least one member."}
	case portion:
		return &ConflictError{Reason: name + " has a non-zero portion in an active bill type."}
	case unsettled:
		return &ConflictError{Reason: name + " has bills in an unsettled month."}
	case usualPayer:
		return &ConflictError{Reason: name + " pays a bill that repeats. Change its split or stop it first."}
	case shares:
		return &ConflictError{Reason: name + " has a share in a bill that repeats. Change its split or stop it first."}
	}
	return nil
}

// groupName trims spaces around name and checks its length.
func groupName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > maxGroupName {
		return "", &ValidationError{Field: "name", Message: fmt.Sprintf("The name must be 1 to %d characters.", maxGroupName)}
	}
	return name, nil
}

// loadGroup reads the group, its members, and its current month.
func (s *Service) loadGroup(ctx context.Context, q querier, id int64) (Group, error) {
	g := Group{ID: id}
	err := q.QueryRow(ctx, `select name from split_groups where id = $1`, id).Scan(&g.Name)
	if errors.Is(err, pgx.ErrNoRows) {
		return Group{}, ErrNotFound
	}
	if err != nil {
		return Group{}, fmt.Errorf("load group %d: %w", id, err)
	}
	if g.CurrentMonth, err = s.currentMonth(ctx, q, id); err != nil {
		return Group{}, err
	}
	rows, err := q.Query(ctx, `
		select p.id, p.display_name, coalesce(p.picture_url, '')
		from group_members m join people p on p.id = m.person_id
		where m.group_id = $1 order by p.display_name, p.id`, id)
	if err != nil {
		return Group{}, fmt.Errorf("load members of group %d: %w", id, err)
	}
	if g.Members, err = pgx.CollectRows(rows, scanMember); err != nil {
		return Group{}, fmt.Errorf("load members of group %d: %w", id, err)
	}
	return g, nil
}

// currentMonth returns the group's current month, as Group.CurrentMonth
// describes it.
func (s *Service) currentMonth(ctx context.Context, q querier, id int64) (months.Month, error) {
	this := s.thisMonth()
	var first *time.Time
	err := q.QueryRow(ctx, `
		select min(b.month) from split_entries b
		where b.group_id = $1 and b.deleted_at is null and b.month <= $2
		  and not exists (select 1 from settled_months s where s.group_id = b.group_id and s.month = b.month)`,
		id, this.FirstDay()).Scan(&first)
	if err != nil {
		return months.Month{}, fmt.Errorf("load current month of group %d: %w", id, err)
	}
	if first != nil {
		return months.Of(*first), nil
	}
	return firstUnsettledFrom(ctx, q, id, this)
}

// firstUnsettledFrom returns the first month on or after from that the group
// has not settled.
func firstUnsettledFrom(ctx context.Context, q querier, group int64, from months.Month) (months.Month, error) {
	rows, err := q.Query(ctx, `select month from settled_months where group_id = $1 and month >= $2`, group, from.FirstDay())
	if err != nil {
		return months.Month{}, fmt.Errorf("load settled months of group %d: %w", group, err)
	}
	days, err := pgx.CollectRows(rows, pgx.RowTo[time.Time])
	if err != nil {
		return months.Month{}, fmt.Errorf("load settled months of group %d: %w", group, err)
	}
	settled := make(map[months.Month]bool, len(days))
	for _, d := range days {
		settled[months.Of(d)] = true
	}
	return months.Assign(from, settled), nil
}
