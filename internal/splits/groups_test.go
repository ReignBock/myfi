package splits_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
	"github.com/ReignBock/myfi/internal/splits"
	"github.com/ReignBock/myfi/internal/testdb"
)

// fixture is a service over a fresh database whose clock reads
// 2026-11-15 12:00 UTC.
type fixture struct {
	t   *testing.T
	ctx context.Context
	db  *pgxpool.Pool
	svc *splits.Service
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	pool := testdb.New(t)
	now := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	return &fixture{t: t, ctx: context.Background(), db: pool,
		svc: splits.NewService(pool, time.UTC, func() time.Time { return now }).
			WithAccessGroups([]string{"family"}, []string{"admins"})}
}

func (f *fixture) person(name string) money.PersonID {
	f.t.Helper()
	var id int64
	if err := f.db.QueryRow(f.ctx, `insert into people (sub, display_name, groups) values ($1, $1, '{family}') returning id`,
		name).Scan(&id); err != nil {
		f.t.Fatal(err)
	}
	return money.PersonID(id)
}

func (f *fixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.db.Exec(f.ctx, sql, args...); err != nil {
		f.t.Fatalf("%s: %v", sql, err)
	}
}

func (f *fixture) scalar(sql string, args ...any) int64 {
	f.t.Helper()
	var n int64
	if err := f.db.QueryRow(f.ctx, sql, args...).Scan(&n); err != nil {
		f.t.Fatalf("%s: %v", sql, err)
	}
	return n
}

// house creates "House" by the first person and adds the others.
func (f *fixture) house(creator money.PersonID, others ...money.PersonID) splits.Group {
	f.t.Helper()
	g, err := f.svc.CreateGroup(f.ctx, creator, "House")
	if err != nil {
		f.t.Fatal(err)
	}
	for _, p := range others {
		if g, err = f.svc.AddMember(f.ctx, creator, g.ID, p); err != nil {
			f.t.Fatal(err)
		}
	}
	return g
}

// billType inserts a bill type with the given portions by person.
func (f *fixture) billType(group int64, name string, portions map[money.PersonID]int) int64 {
	f.t.Helper()
	id := f.scalar(`insert into bill_types (group_id, name) values ($1, $2) returning id`, group, name)
	for p, bp := range portions {
		f.exec(`insert into bill_type_portions (bill_type_id, person_id, bp) values ($1, $2, $3)`, id, int64(p), bp)
	}
	return id
}

// bill inserts a bill in month (YYYY-MM-01) paid by payer with portions.
func (f *fixture) bill(group, billType int64, payer money.PersonID, month string, portions map[money.PersonID]int) int64 {
	f.t.Helper()
	id := f.scalar(`insert into split_entries (group_id, bill_type_id, payee, payer_id, bill_date, month, actual_cents)
		values ($1, $2, 'Utility Co', $3, $4::date, $4::date, 1000) returning id`, group, billType, int64(payer), month)
	for p, bp := range portions {
		f.exec(`insert into split_entry_portions (entry_id, person_id, bp) values ($1, $2, $3)`, id, int64(p), bp)
	}
	return id
}

// repeating adds a $900 monthly bill, split with the type's percentages, with
// SQL, so no due dates or entries are made yet. first is its first date.
func (f *fixture) repeating(group, billType int64, payee string, payer money.PersonID, first string) int64 {
	f.t.Helper()
	id := f.scalar(`insert into bills (owner_id, name, expected_cents, repeat, first_on, due_day, made_through)
		values ($1, $2, 90000, 'monthly', $3::date, extract(day from $3::date), $3::date - 1) returning id`, int64(payer), payee, first)
	split := f.scalar(`insert into bill_splits (bill_id, group_id, bill_type_id, payer_id, from_on)
		values ($1, $2, $3, $4, date_trunc('month', $5::date)) returning id`, id, group, billType, int64(payer), first)
	f.exec(`insert into bill_split_portions (split_id, person_id, bp) select $1, person_id, bp from bill_type_portions where bill_type_id = $2`,
		split, billType)
	return id
}

func (f *fixture) settle(group int64, month string, by money.PersonID) {
	f.t.Helper()
	f.exec(`insert into settled_months (group_id, month, settled_at, settled_by, transfers) values ($1, $2::date, now(), $3, '[]')`,
		group, month, int64(by))
}

func memberIDs(g splits.Group) []money.PersonID {
	out := make([]money.PersonID, 0, len(g.Members))
	for _, m := range g.Members {
		out = append(out, m.ID)
	}
	return out
}

func wantValidation(t *testing.T, err error, field string) {
	t.Helper()
	var ve *splits.ValidationError
	if !errors.As(err, &ve) || ve.Field != field {
		t.Fatalf("err = %v, want a validation error on %q", err, field)
	}
}

func wantConflict(t *testing.T, err error, reason string) {
	t.Helper()
	var ce *splits.ConflictError
	if !errors.As(err, &ce) || !strings.Contains(ce.Reason, reason) {
		t.Fatalf("err = %v, want a conflict naming %q", err, reason)
	}
}

func TestCreateGroupCreatorIsMember(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan := f.person("Jordan")
	g, err := f.svc.CreateGroup(f.ctx, jordan, "  House  ")
	if err != nil {
		t.Fatal(err)
	}
	if g.ID == 0 || g.Name != "House" {
		t.Fatalf("group = %+v", g)
	}
	if len(g.Members) != 1 || g.Members[0].ID != jordan || g.Members[0].Name != "Jordan" {
		t.Fatalf("members = %+v", g.Members)
	}
	if g.CurrentMonth != (months.Month{Year: 2026, Month: time.November}) {
		t.Fatalf("current month = %v", g.CurrentMonth)
	}
	got, err := f.svc.GetGroup(f.ctx, jordan, g.ID)
	if err != nil || got.Name != "House" || len(got.Members) != 1 {
		t.Fatalf("get = %+v, %v", got, err)
	}
	list, err := f.svc.ListGroups(f.ctx, jordan)
	if err != nil || len(list) != 1 || list[0].ID != g.ID {
		t.Fatalf("list = %+v, %v", list, err)
	}
}

func TestNameLength(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan := f.person("Jordan")
	for _, name := range []string{"", "   ", strings.Repeat("a", 61), strings.Repeat("é", 61)} {
		_, err := f.svc.CreateGroup(f.ctx, jordan, name)
		wantValidation(t, err, "name")
	}
	g, err := f.svc.CreateGroup(f.ctx, jordan, strings.Repeat("é", 60))
	if err != nil {
		t.Fatalf("60 runes refused: %v", err)
	}
	_, err = f.svc.RenameGroup(f.ctx, jordan, g.ID, strings.Repeat("b", 61))
	wantValidation(t, err, "name")
	r, err := f.svc.RenameGroup(f.ctx, jordan, g.ID, " Cabin ")
	if err != nil || r.Name != "Cabin" {
		t.Fatalf("rename = %+v, %v", r, err)
	}
}

func TestAddMemberGetsZeroInBillTypes(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan, casey := f.person("Jordan"), f.person("Casey")
	g := f.house(jordan)
	mortgage := f.billType(g.ID, "Mortgage", map[money.PersonID]int{jordan: 10000})
	archived := f.billType(g.ID, "Old", map[money.PersonID]int{jordan: 10000})
	f.exec(`update bill_types set archived_at = now() where id = $1`, archived)

	g, err := f.svc.AddMember(f.ctx, jordan, g.ID, casey)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(memberIDs(g), []money.PersonID{casey, jordan}) {
		t.Fatalf("members = %v, want Casey then Jordan", memberIDs(g))
	}
	for _, bt := range []int64{mortgage, archived} {
		if n := f.scalar(`select count(*) from bill_type_portions where bill_type_id = $1 and person_id = $2 and bp = 0`, bt, int64(casey)); n != 1 {
			t.Errorf("bill type %d: %d zero portions for Casey", bt, n)
		}
		if n := f.scalar(`select sum(bp) from bill_type_portions where bill_type_id = $1`, bt); n != 10000 {
			t.Errorf("bill type %d: portions add to %d", bt, n)
		}
	}
}

func TestAddMemberRules(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan, casey, removed := f.person("Jordan"), f.person("Casey"), f.person("Gone")
	f.exec(`update people set access_removed_at = now() where id = $1`, int64(removed))
	g := f.house(jordan, casey)

	again, err := f.svc.AddMember(f.ctx, jordan, g.ID, casey)
	if err != nil || len(again.Members) != 2 {
		t.Fatalf("adding a member twice: %+v, %v", again, err)
	}
	_, err = f.svc.AddMember(f.ctx, jordan, g.ID, removed)
	wantValidation(t, err, "personId")
	_, err = f.svc.AddMember(f.ctx, jordan, g.ID, 999999)
	wantValidation(t, err, "personId")
}

func TestFifthMemberRejected(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan := f.person("Jordan")
	g := f.house(jordan, f.person("Casey"), f.person("Riley"), f.person("Sam"))
	_, err := f.svc.AddMember(f.ctx, jordan, g.ID, f.person("Lee"))
	wantValidation(t, err, "personId")
	if n := f.scalar(`select count(*) from group_members where group_id = $1`, g.ID); n != 4 {
		t.Fatalf("%d members", n)
	}
}

func TestNonMemberGets404(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan, casey, riley := f.person("Jordan"), f.person("Casey"), f.person("Riley")
	g := f.house(jordan, casey)
	checks := map[string]func() error{
		"get":    func() error { _, err := f.svc.GetGroup(f.ctx, riley, g.ID); return err },
		"rename": func() error { _, err := f.svc.RenameGroup(f.ctx, riley, g.ID, "Mine"); return err },
		"add":    func() error { _, err := f.svc.AddMember(f.ctx, riley, g.ID, riley); return err },
		"remove": func() error { _, err := f.svc.RemoveMember(f.ctx, riley, g.ID, casey); return err },
		"none":   func() error { _, err := f.svc.GetGroup(f.ctx, jordan, g.ID+100); return err },
	}
	for name, check := range checks {
		if err := check(); !errors.Is(err, splits.ErrNotFound) {
			t.Errorf("%s: err = %v, want ErrNotFound", name, err)
		}
	}
	list, err := f.svc.ListGroups(f.ctx, riley)
	if err != nil || len(list) != 0 {
		t.Fatalf("Riley's groups = %+v, %v", list, err)
	}
	if n := f.scalar(`select count(*) from group_members where group_id = $1`, g.ID); n != 2 {
		t.Fatalf("%d members after Riley's attempts", n)
	}
}

func TestRemoveMemberBlocked(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		seed   func(f *fixture, g int64, jordan, casey money.PersonID)
		reason string
	}{
		"bill type portion": {
			seed: func(f *fixture, g int64, jordan, casey money.PersonID) {
				f.billType(g, "Mortgage", map[money.PersonID]int{jordan: 5000, casey: 5000})
			},
			reason: "has a non-zero portion in an active bill type",
		},
		"share in unsettled month": {
			seed: func(f *fixture, g int64, jordan, casey money.PersonID) {
				bt := f.billType(g, "Mortgage", map[money.PersonID]int{jordan: 10000, casey: 0})
				f.bill(g, bt, jordan, "2026-10-01", map[money.PersonID]int{jordan: 5000, casey: 5000})
			},
			reason: "has bills in an unsettled month",
		},
		"payment in unsettled month": {
			seed: func(f *fixture, g int64, jordan, casey money.PersonID) {
				bt := f.billType(g, "Mortgage", map[money.PersonID]int{jordan: 10000, casey: 0})
				f.bill(g, bt, casey, "2026-11-01", map[money.PersonID]int{jordan: 10000, casey: 0})
			},
			reason: "has bills in an unsettled month",
		},
		"share of a bill that repeats": {
			seed: func(f *fixture, g int64, jordan, casey money.PersonID) {
				bt := f.billType(g, "Mortgage", map[money.PersonID]int{jordan: 10000, casey: 0})
				bill := f.repeating(g, bt, "Bank", jordan, "2026-11-01")
				f.exec(`update bill_split_portions set bp = 5000 where split_id = (select id from bill_splits where bill_id = $1)`, bill)
			},
			reason: "has a share in a split bill. Change or end its split first.",
		},
		"usual payer": {
			seed: func(f *fixture, g int64, jordan, casey money.PersonID) {
				bt := f.billType(g, "Mortgage", map[money.PersonID]int{jordan: 10000, casey: 0})
				f.repeating(g, bt, "Bank", casey, "2026-11-01")
			},
			reason: "pays a split bill. Change or end its split first.",
		},
		"payer of a stopped bill with no entry": {
			seed: func(f *fixture, g int64, jordan, casey money.PersonID) {
				bt := f.billType(g, "Mortgage", map[money.PersonID]int{jordan: 10000, casey: 0})
				bill := f.repeating(g, bt, "Bank", casey, "2026-11-01")
				f.exec(`insert into bill_dues (bill_id, scheduled_on, due_on, expected_cents) values ($1, '2026-11-01', '2026-11-01', 90000)`, bill)
				f.exec(`update bills set stopped_on = '2026-11-02', made_through = '2026-11-30' where id = $1`, bill)
			},
			reason: "pays a split bill. Change or end its split first.",
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			jordan, casey := f.person("Jordan"), f.person("Casey")
			g := f.house(jordan, casey)
			c.seed(f, g.ID, jordan, casey)
			_, err := f.svc.RemoveMember(f.ctx, jordan, g.ID, casey)
			wantConflict(t, err, c.reason)
			if n := f.scalar(`select count(*) from group_members where group_id = $1`, g.ID); n != 2 {
				t.Fatalf("%d members after a blocked removal", n)
			}
		})
	}
}

func TestRemoveLastBlockerThenSucceeds(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan, casey := f.person("Jordan"), f.person("Casey")
	g := f.house(jordan, casey)
	mortgage := f.billType(g.ID, "Mortgage", map[money.PersonID]int{jordan: 5000, casey: 5000})
	bill := f.bill(g.ID, mortgage, casey, "2026-10-01", map[money.PersonID]int{jordan: 5000, casey: 5000})
	repeating := f.repeating(g.ID, mortgage, "Bank", casey, "2026-11-01")

	steps := []struct {
		reason string
		clear  func()
	}{
		{"active bill type", func() {
			f.exec(`update bill_type_portions set bp = case when person_id = $2 then 10000 else 0 end where bill_type_id = $1`, mortgage, int64(jordan))
		}},
		{"unsettled month", func() { f.settle(g.ID, "2026-10-01", jordan) }},
		{"pays a split bill", func() {
			f.exec(`update bills set stopped_on = '2026-11-02', made_through = '2026-11-30' where id = $1`, repeating)
		}},
	}
	for _, s := range steps {
		_, err := f.svc.RemoveMember(f.ctx, jordan, g.ID, casey)
		wantConflict(t, err, s.reason)
		s.clear()
	}
	got, err := f.svc.RemoveMember(f.ctx, jordan, g.ID, casey)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(memberIDs(got), []money.PersonID{jordan}) {
		t.Fatalf("members = %v", memberIDs(got))
	}
	// Casey's zero portion leaves the bill type. The settled bill keeps hers.
	if n := f.scalar(`select count(*) from bill_type_portions where person_id = $1`, int64(casey)); n != 0 {
		t.Fatalf("%d bill type portions left for Casey", n)
	}
	if n := f.scalar(`select count(*) from split_entry_portions where entry_id = $1 and person_id = $2`, bill, int64(casey)); n != 1 {
		t.Fatalf("settled bill lost Casey's portion")
	}
	if _, err := f.svc.GetGroup(f.ctx, casey, g.ID); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("removed member still reads the group: %v", err)
	}
}

func TestRemoveSelfAndLastMember(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan, casey := f.person("Jordan"), f.person("Casey")
	g := f.house(jordan, casey)
	got, err := f.svc.RemoveMember(f.ctx, casey, g.ID, casey)
	if err != nil || !slices.Equal(memberIDs(got), []money.PersonID{jordan}) {
		t.Fatalf("remove self: %+v, %v", got, err)
	}
	_, err = f.svc.RemoveMember(f.ctx, jordan, g.ID, jordan)
	wantConflict(t, err, "group needs at least one member")
	if _, err := f.svc.RemoveMember(f.ctx, jordan, g.ID, casey); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("removing a non-member: %v", err)
	}
}

func TestCurrentMonth(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan := f.person("Jordan")
	g := f.house(jordan)
	bt := f.billType(g.ID, "Mortgage", map[money.PersonID]int{jordan: 10000})
	month := func() months.Month {
		t.Helper()
		got, err := f.svc.GetGroup(f.ctx, jordan, g.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got.CurrentMonth
	}
	nov, oct, sep := months.Month{Year: 2026, Month: 11}, months.Month{Year: 2026, Month: 10}, months.Month{Year: 2026, Month: 9}
	f.bill(g.ID, bt, jordan, "2026-12-01", map[money.PersonID]int{jordan: 10000})
	if got := month(); got != nov {
		t.Fatalf("only a future bill: %v, want %v", got, nov)
	}
	f.bill(g.ID, bt, jordan, "2026-09-01", map[money.PersonID]int{jordan: 10000})
	f.bill(g.ID, bt, jordan, "2026-10-01", map[money.PersonID]int{jordan: 10000})
	if got := month(); got != sep {
		t.Fatalf("September unsettled: %v, want %v", got, sep)
	}
	f.settle(g.ID, "2026-09-01", jordan)
	if got := month(); got != oct {
		t.Fatalf("September settled: %v, want %v", got, oct)
	}
	f.exec(`update split_entries set deleted_at = now() where month = '2026-10-01'`)
	if got := month(); got != nov {
		t.Fatalf("October bill deleted: %v, want %v", got, nov)
	}
}

func TestListPeople(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	riley, casey, gone := f.person("Riley"), f.person("Casey"), f.person("Gone")
	f.exec(`update people set access_removed_at = now(), picture_url = 'https://pictures.example/c.png' where id = $1`, int64(gone))
	f.exec(`update people set picture_url = 'https://pictures.example/c.png' where id = $1`, int64(casey))
	people, err := f.svc.ListPeople(f.ctx, riley)
	if err != nil {
		t.Fatal(err)
	}
	if len(people) != 2 || people[0].ID != casey || people[1].ID != riley {
		t.Fatalf("people = %+v", people)
	}
	if people[0].PictureURL != "https://pictures.example/c.png" || people[1].PictureURL != "" {
		t.Fatalf("pictures = %q %q", people[0].PictureURL, people[1].PictureURL)
	}
}

func TestMe(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan := f.person("Jordan")
	m, err := f.svc.Me(f.ctx, jordan)
	if err != nil || m.ID != jordan || m.Name != "Jordan" {
		t.Fatalf("me = %+v, %v", m, err)
	}
	if _, err := f.svc.Me(f.ctx, 999999); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("missing person: %v", err)
	}
}

func TestCurrentMonthSkipsSettled(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan := f.person("Jordan")
	g := f.house(jordan)
	f.settle(g.ID, "2026-11-01", jordan)
	got, err := f.svc.GetGroup(f.ctx, jordan, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	if want := (months.Month{Year: 2026, Month: time.December}); got.CurrentMonth != want {
		t.Fatalf("this month settled: %v, want %v", got.CurrentMonth, want)
	}
	f.settle(g.ID, "2026-12-01", jordan)
	got, err = f.svc.GetGroup(f.ctx, jordan, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	if want := (months.Month{Year: 2027, Month: time.January}); got.CurrentMonth != want {
		t.Fatalf("this and next month settled: %v, want %v", got.CurrentMonth, want)
	}
}

// A person row stays after sign-in moves the login into an admin group or
// out of every user group. Such a person is not listed and cannot join.
func TestPeopleOutsideUserGroupsHaveNoAccess(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan, admin, outsider := f.person("Jordan"), f.person("Avery"), f.person("Outsider")
	f.exec(`update people set groups = '{admins,family}' where id = $1`, int64(admin))
	f.exec(`update people set groups = '{other}' where id = $1`, int64(outsider))
	people, err := f.svc.ListPeople(f.ctx, jordan)
	if err != nil {
		t.Fatal(err)
	}
	if len(people) != 1 || people[0].ID != jordan {
		t.Fatalf("people = %+v, want only Jordan", people)
	}
	g := f.house(jordan)
	for _, p := range []money.PersonID{admin, outsider} {
		_, err := f.svc.AddMember(f.ctx, jordan, g.ID, p)
		wantValidation(t, err, "personId")
	}
}

func TestServiceWithoutAccessGroupsListsNobody(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan := f.person("Jordan")
	svc := splits.NewService(f.db, time.UTC, time.Now)
	people, err := svc.ListPeople(f.ctx, jordan)
	if err != nil || len(people) != 0 {
		t.Fatalf("people = %+v, %v", people, err)
	}
}

func TestRenameByNonMemberIsNotFoundBeforeValidation(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan, riley := f.person("Jordan"), f.person("Riley")
	g := f.house(jordan)
	if _, err := f.svc.RenameGroup(f.ctx, riley, g.ID, ""); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}
