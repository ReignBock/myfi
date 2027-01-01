package admin_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ReignBock/myfi/internal/admin"
	"github.com/ReignBock/myfi/internal/api/apitest"
	"github.com/ReignBock/myfi/internal/api/gen"
	"github.com/ReignBock/myfi/internal/auth"
	"github.com/ReignBock/myfi/internal/db"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/testdb"
	"github.com/ReignBock/myfi/internal/version"
)

var avery = admin.Actor{Sub: "admin|avery", Name: "Admin Avery"}

type problemBody struct {
	Status int    `json:"status"`
	Detail string `json:"detail"`
	Field  string `json:"field"`
}

func wantStatus(t *testing.T, res *apitest.Response, status int) {
	t.Helper()
	if res.Status != status {
		t.Fatalf("status = %d, want %d: %s", res.Status, status, res.Body)
	}
}

func wantProblem(t *testing.T, res *apitest.Response, status int) problemBody {
	t.Helper()
	if res.Status != status || res.ContentType != "application/problem+json" {
		t.Fatalf("status = %d, type %q, want %d problem: %s", res.Status, res.ContentType, status, res.Body)
	}
	var p problemBody
	res.Decode(&p)
	return p
}

// fixture is a split group of Jordan and Casey with one bill type and one
// bill of 12345 cents that Jordan paid.
type fixture struct {
	group, billType, bill, entry int64
}

func house(t *testing.T, e *apitest.Env, jordan, casey money.PersonID) fixture {
	t.Helper()
	var f fixture
	var g struct {
		ID int64 `json:"id"`
	}
	res := e.As(jordan).Do("POST", "/api/v1/groups", map[string]any{"name": "House"})
	wantStatus(t, res, 201)
	res.Decode(&g)
	f.group = g.ID
	wantStatus(t, e.As(jordan).Do("POST", fmt.Sprintf("/api/v1/groups/%d/members", f.group), map[string]any{"personId": casey}), 200)
	res = e.As(jordan).Do("POST", fmt.Sprintf("/api/v1/groups/%d/bill-types", f.group), map[string]any{
		"name":     "Rent",
		"portions": []map[string]any{{"personId": jordan, "bp": 5000}, {"personId": casey, "bp": 5000}},
	})
	wantStatus(t, res, 201)
	res.Decode(&g)
	f.billType = g.ID
	res = e.As(jordan).Do("POST", "/api/v1/bills", map[string]any{
		"name": "Landlord", "firstOn": "2026-11-01", "repeat": "never", "expectedCents": 12345, "actualCents": 12345,
		"split": map[string]any{"groupId": f.group, "billTypeId": f.billType, "payerId": jordan},
	})
	wantStatus(t, res, 201)
	res.Decode(&g)
	f.bill = g.ID
	if err := e.DB.QueryRow(context.Background(), `select id from split_entries where group_id = $1`, f.group).Scan(&f.entry); err != nil {
		t.Fatal(err)
	}
	return f
}

// addSession stores a session for the person, as sign-in would.
func addSession(t *testing.T, pool *pgxpool.Pool, p money.PersonID) {
	t.Helper()
	_, err := pool.Exec(context.Background(), `
		insert into sessions (id_hash, kind, person_id, expires_at)
		values (sha256(gen_random_uuid()::text::bytea), 'person', $1, now() + interval '90 days')`, int64(p))
	if err != nil {
		t.Fatal(err)
	}
}

func count(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

// operations lists the embedded spec's operations as method and path, with
// the operation's tags.
type operation struct {
	method, path string
	tags         []string
}

func operations(t *testing.T) []operation {
	t.Helper()
	doc, err := gen.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	var out []operation
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			out = append(out, operation{method: method, path: path, tags: op.Tags})
		}
	}
	if len(out) == 0 {
		t.Fatal("no operations in the embedded spec")
	}
	return out
}

// fill replaces each path parameter with a value from values, or "1".
func fill(path string, values map[string]string) string {
	for strings.Contains(path, "{") {
		i, j := strings.Index(path, "{"), strings.Index(path, "}")
		v, ok := values[path[i+1:j]]
		if !ok {
			v = "1"
		}
		path = path[:i] + v + path[j+1:]
	}
	return "/api/v1" + path
}

func TestPersonCannotUseAdminAPI(t *testing.T) {
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	clients := map[string]*apitest.Client{
		"person session": e.As(jordan),
		"person token":   e.AsToken(jordan, "read:splits", "write:splits"),
		// Tokens always act as a person, so an admin token cannot exist. A
		// principal that claims one is still refused.
		"admin token": e.AsPrincipal(auth.Principal{Kind: auth.KindAdmin, Via: auth.ViaToken, Sub: avery.Sub, Name: avery.Name,
			Scopes: []string{"read:splits", "write:splits"}}),
	}
	n := 0
	for _, op := range operations(t) {
		if !slices.Contains(op.tags, "admin") {
			continue
		}
		n++
		path := fill(op.path, map[string]string{"personId": fmt.Sprint(int64(jordan))})
		for name, c := range clients {
			res := c.Do(op.method, path, map[string]any{"sub": "other|jordan"})
			if res.Status != 403 {
				t.Errorf("%s: %s %s = %d, want 403: %s", name, op.method, path, res.Status, res.Body)
			}
		}
	}
	if n != 6 {
		t.Errorf("%d admin operations, want 6", n)
	}
	if got := count(t, e.DB, `select count(*) from admin_log`); got != 0 {
		t.Errorf("%d admin log rows after refused calls", got)
	}
}

func TestAdminCannotReadFinances(t *testing.T) {
	e := apitest.New(t)
	jordan, casey := e.Person("Jordan"), e.Person("Casey")
	f := house(t, e, jordan, casey)
	values := map[string]string{
		"groupId":     fmt.Sprint(f.group),
		"billTypeId":  fmt.Sprint(f.billType),
		"billId":      fmt.Sprint(f.bill),
		"entryId":     fmt.Sprint(f.entry),
		"scheduledOn": "2026-11-01",
		"personId":    fmt.Sprint(int64(casey)),
		"month":       "2026-11",
	}
	checked := 0
	for _, op := range operations(t) {
		path := fill(op.path, values)
		switch {
		case slices.Contains(op.tags, "admin"):
			continue
		case slices.Contains(op.tags, "common"):
			// Common operations are open to administrators. Only /me is,
			// and it shows an administrator no person and no finances.
			if op.method != "GET" || op.path != "/me" {
				t.Errorf("unexpected common operation %s %s", op.method, op.path)
				continue
			}
			res := e.AsAdmin().Do(op.method, path, nil)
			var me map[string]any
			res.Decode(&me)
			if _, ok := me["person"]; res.Status != 200 || me["kind"] != "admin" || ok {
				t.Errorf("admin /me: %d %s", res.Status, res.Body)
			}
		default:
			res := e.AsAdmin().Do(op.method, path, map[string]any{"name": "Changed"})
			if res.Status != 403 {
				t.Errorf("%s %s = %d, want 403: %s", op.method, path, res.Status, res.Body)
			}
			if strings.Contains(string(res.Body), "Landlord") || strings.Contains(string(res.Body), "12345") {
				t.Errorf("%s %s leaked bill data: %s", op.method, path, res.Body)
			}
			checked++
		}
	}
	if checked < 20 {
		t.Errorf("checked %d operations, want every non-admin operation", checked)
	}
	// Nothing changed: the group name and bill are as Jordan left them.
	var name string
	if err := e.DB.QueryRow(context.Background(), `select name from split_groups where id = $1`, f.group).Scan(&name); err != nil || name != "House" {
		t.Errorf("group name %q, %v", name, err)
	}
}

func TestRelinkMovesData(t *testing.T) {
	e := apitest.New(t)
	jordan, casey := e.Person("Jordan"), e.Person("Casey")
	f := house(t, e, jordan, casey)
	addSession(t, e.DB, jordan)
	addSession(t, e.DB, casey)

	res := e.AsAdmin().Do("POST", fmt.Sprintf("/api/v1/admin/people/%d/relink", jordan), map[string]any{"sub": "  newidp|jordan  "})
	wantStatus(t, res, 204)

	var sub string
	if err := e.DB.QueryRow(context.Background(), `select sub from people where id = $1`, int64(jordan)).Scan(&sub); err != nil {
		t.Fatal(err)
	}
	if sub != "newidp|jordan" {
		t.Errorf("sub = %q, want newidp|jordan", sub)
	}
	// Jordan keeps the same person row, so membership and bills stay.
	if n := count(t, e.DB, `select count(*) from group_members where group_id = $1 and person_id = $2`, f.group, int64(jordan)); n != 1 {
		t.Errorf("Jordan's membership: %d rows", n)
	}
	if n := count(t, e.DB, `select count(*) from split_entries where id = $1 and payer_id = $2`, f.entry, int64(jordan)); n != 1 {
		t.Errorf("Jordan's bill: %d rows", n)
	}
	// Sign-in starts again under the new login; Casey is untouched.
	if n := count(t, e.DB, `select count(*) from sessions where person_id = $1`, int64(jordan)); n != 0 {
		t.Errorf("Jordan has %d sessions after relink", n)
	}
	if n := count(t, e.DB, `select count(*) from sessions where person_id = $1`, int64(casey)); n != 1 {
		t.Errorf("Casey has %d sessions after Jordan's relink", n)
	}
	// Jordan still reads the group under the new login.
	res = e.As(jordan).Do("GET", fmt.Sprintf("/api/v1/groups/%d", f.group), nil)
	wantStatus(t, res, 200)

	// The same sub again changes nothing and writes no log row.
	before := count(t, e.DB, `select count(*) from admin_log`)
	wantStatus(t, e.AsAdmin().Do("POST", fmt.Sprintf("/api/v1/admin/people/%d/relink", jordan), map[string]any{"sub": "newidp|jordan"}), 204)
	if after := count(t, e.DB, `select count(*) from admin_log`); after != before {
		t.Errorf("same-sub relink wrote %d log rows", after-before)
	}

	for _, bad := range []string{"", "   ", strings.Repeat("x", 256)} {
		p := wantProblem(t, e.AsAdmin().Do("POST", fmt.Sprintf("/api/v1/admin/people/%d/relink", jordan), map[string]any{"sub": bad}), 422)
		if p.Field != "sub" {
			t.Errorf("sub %q: field %q", bad, p.Field)
		}
	}
	wantStatus(t, e.AsAdmin().Do("POST", fmt.Sprintf("/api/v1/admin/people/%d/relink", jordan), map[string]any{"sub": strings.Repeat("x", 255)}), 204)
	wantProblem(t, e.AsAdmin().Do("POST", "/api/v1/admin/people/99999/relink", map[string]any{"sub": "newidp|nobody"}), 404)
}

// A person who signed in with the new provider before the relink has an
// empty row under the new sub. The relink deletes it; admin log rows that
// named it keep their place with no target.
func TestRelinkOntoEmptyPersonDeletesIt(t *testing.T) {
	e := apitest.New(t)
	jordan, casey := e.Person("Jordan"), e.Person("Casey")
	house(t, e, jordan, casey)
	var empty int64
	if err := e.DB.QueryRow(context.Background(),
		`insert into people (sub, display_name, groups) values ('newidp|jordan', 'Jordan', '{family}') returning id`).Scan(&empty); err != nil {
		t.Fatal(err)
	}
	addSession(t, e.DB, money.PersonID(empty))
	svc := admin.New(e.DB, auth.NewSessions(e.DB))
	ctx := context.Background()
	if err := svc.RemoveAccess(ctx, avery, money.PersonID(empty)); err != nil {
		t.Fatal(err)
	}

	if err := svc.Relink(ctx, avery, jordan, "newidp|jordan"); err != nil {
		t.Fatalf("relink onto empty person: %v", err)
	}
	if n := count(t, e.DB, `select count(*) from people where id = $1`, empty); n != 0 {
		t.Errorf("empty person still exists")
	}
	if n := count(t, e.DB, `select count(*) from people where id = $1 and sub = 'newidp|jordan'`, int64(jordan)); n != 1 {
		t.Errorf("Jordan not relinked")
	}
	if n := count(t, e.DB, `select count(*) from admin_log where action = 'person.access_removed' and target_person_id is null`); n != 1 {
		t.Errorf("earlier log row about the empty person: %d with a null target, want 1", n)
	}
	var removed int64
	if err := e.DB.QueryRow(ctx, `select (detail->>'removedPersonId')::bigint from admin_log where action = 'person.relinked'`).Scan(&removed); err != nil {
		t.Fatal(err)
	}
	if removed != empty {
		t.Errorf("removedPersonId = %d, want %d", removed, empty)
	}
}

func TestRelinkOntoUsedSubIs409(t *testing.T) {
	e := apitest.New(t)
	jordan, casey, riley := e.Person("Jordan"), e.Person("Casey"), e.Person("Riley")
	f := house(t, e, jordan, casey)
	// Riley is in no split group but is named in the group's history.
	if _, err := e.DB.Exec(context.Background(),
		`insert into history (group_id, actor_id, kind) values ($1, $2, 'bill.created')`, f.group, int64(riley)); err != nil {
		t.Fatal(err)
	}
	addSession(t, e.DB, jordan)

	for name, target := range map[string]money.PersonID{"group member": casey, "named in history": riley} {
		var sub string
		if err := e.DB.QueryRow(context.Background(), `select sub from people where id = $1`, int64(target)).Scan(&sub); err != nil {
			t.Fatal(err)
		}
		p := wantProblem(t, e.AsAdmin().Do("POST", fmt.Sprintf("/api/v1/admin/people/%d/relink", jordan), map[string]any{"sub": sub}), 409)
		if p.Detail != "That sign-in ID already belongs to a person with data." {
			t.Errorf("%s: detail %q", name, p.Detail)
		}
		if n := count(t, e.DB, `select count(*) from people where id = $1 and sub = $2`, int64(target), sub); n != 1 {
			t.Errorf("%s: the other person changed", name)
		}
	}
	if n := count(t, e.DB, `select count(*) from people where id = $1 and sub = 'test|Jordan'`, int64(jordan)); n != 1 {
		t.Errorf("Jordan relinked despite the conflict")
	}
	if n := count(t, e.DB, `select count(*) from sessions where person_id = $1`, int64(jordan)); n != 1 {
		t.Errorf("Jordan's session ended by a refused relink")
	}
	if n := count(t, e.DB, `select count(*) from admin_log`); n != 0 {
		t.Errorf("%d log rows for refused relinks", n)
	}
}

type personBody struct {
	ID            int64    `json:"id"`
	Name          string   `json:"name"`
	Sub           string   `json:"sub"`
	LastSignInAt  *string  `json:"lastSignInAt"`
	Groups        []string `json:"groups"`
	AccessRemoved bool     `json:"accessRemoved"`
}

func TestRemoveAccessEndsSessions(t *testing.T) {
	e := apitest.New(t)
	jordan, casey := e.Person("Jordan"), e.Person("Casey")
	f := house(t, e, jordan, casey)
	addSession(t, e.DB, jordan)
	addSession(t, e.DB, casey)
	remove := fmt.Sprintf("/api/v1/admin/people/%d/remove-access", casey)
	restore := fmt.Sprintf("/api/v1/admin/people/%d/restore-access", casey)

	wantStatus(t, e.AsAdmin().Do("POST", remove, nil), 204)
	if n := count(t, e.DB, `select count(*) from sessions where person_id = $1`, int64(casey)); n != 0 {
		t.Errorf("Casey has %d sessions after access removed", n)
	}
	if n := count(t, e.DB, `select count(*) from sessions where person_id = $1`, int64(jordan)); n != 1 {
		t.Errorf("Jordan lost a session")
	}
	// Casey's history stays: membership and bill portions.
	if n := count(t, e.DB, `select count(*) from group_members where group_id = $1 and person_id = $2`, f.group, int64(casey)); n != 1 {
		t.Errorf("Casey's membership removed")
	}
	if n := count(t, e.DB, `select count(*) from split_entry_portions where entry_id = $1 and person_id = $2`, f.entry, int64(casey)); n != 1 {
		t.Errorf("Casey's portion removed")
	}
	var people []personBody
	res := e.AsAdmin().Do("GET", "/api/v1/admin/people", nil)
	wantStatus(t, res, 200)
	res.Decode(&people)
	for _, p := range people {
		if p.ID == int64(casey) && !p.AccessRemoved {
			t.Errorf("Casey listed with access: %+v", p)
		}
	}

	// Idempotent: a second removal writes no second log row.
	wantStatus(t, e.AsAdmin().Do("POST", remove, nil), 204)
	if n := count(t, e.DB, `select count(*) from admin_log where action = 'person.access_removed'`); n != 1 {
		t.Errorf("%d access_removed rows, want 1", n)
	}
	wantStatus(t, e.AsAdmin().Do("POST", restore, nil), 204)
	wantStatus(t, e.AsAdmin().Do("POST", restore, nil), 204)
	if n := count(t, e.DB, `select count(*) from admin_log where action = 'person.access_restored'`); n != 1 {
		t.Errorf("%d access_restored rows, want 1", n)
	}
	if n := count(t, e.DB, `select count(*) from people where id = $1 and access_removed_at is null`, int64(casey)); n != 1 {
		t.Errorf("Casey's access not restored")
	}
	// Restoring Jordan, who never lost access, writes nothing.
	wantStatus(t, e.AsAdmin().Do("POST", fmt.Sprintf("/api/v1/admin/people/%d/restore-access", jordan), nil), 204)
	if n := count(t, e.DB, `select count(*) from admin_log`); n != 2 {
		t.Errorf("%d log rows, want 2", n)
	}
	wantProblem(t, e.AsAdmin().Do("POST", "/api/v1/admin/people/99999/remove-access", nil), 404)
	wantProblem(t, e.AsAdmin().Do("POST", "/api/v1/admin/people/99999/restore-access", nil), 404)
}

type logBody struct {
	Entries []struct {
		ID             int64          `json:"id"`
		At             string         `json:"at"`
		AdminSub       string         `json:"adminSub"`
		AdminName      string         `json:"adminName"`
		Action         string         `json:"action"`
		TargetPersonID *int64         `json:"targetPersonId"`
		Detail         map[string]any `json:"detail"`
	} `json:"entries"`
	NextBefore *int64 `json:"nextBefore"`
}

func TestAdminActionsLogged(t *testing.T) {
	e := apitest.New(t)
	jordan, casey := e.Person("Jordan"), e.Person("Casey")
	wantStatus(t, e.AsAdmin().Do("POST", fmt.Sprintf("/api/v1/admin/people/%d/relink", jordan), map[string]any{"sub": "newidp|jordan"}), 204)
	wantStatus(t, e.AsAdmin().Do("POST", fmt.Sprintf("/api/v1/admin/people/%d/remove-access", casey), nil), 204)
	wantStatus(t, e.AsAdmin().Do("POST", fmt.Sprintf("/api/v1/admin/people/%d/restore-access", casey), nil), 204)

	var all logBody
	res := e.AsAdmin().Do("GET", "/api/v1/admin/log", nil)
	wantStatus(t, res, 200)
	res.Decode(&all)
	if len(all.Entries) != 3 || all.NextBefore != nil {
		t.Fatalf("log: %s", res.Body)
	}
	wantActions := []string{"person.access_restored", "person.access_removed", "person.relinked"}
	wantTargets := []money.PersonID{casey, casey, jordan}
	for i, en := range all.Entries {
		if en.Action != wantActions[i] || en.AdminSub != avery.Sub || en.AdminName != avery.Name ||
			en.TargetPersonID == nil || *en.TargetPersonID != int64(wantTargets[i]) || en.At == "" {
			t.Errorf("entry %d: %+v", i, en)
		}
	}
	relinked := all.Entries[2].Detail
	if relinked["oldSub"] != "test|Jordan" || relinked["newSub"] != "newidp|jordan" {
		t.Errorf("relink detail: %v", relinked)
	}
	if _, ok := relinked["removedPersonId"]; ok {
		t.Errorf("relink detail names a removed person when none was: %v", relinked)
	}
	if all.Entries[0].Detail != nil || all.Entries[1].Detail != nil {
		t.Errorf("access entries have detail: %s", res.Body)
	}

	var p1, p2 logBody
	e.AsAdmin().Do("GET", "/api/v1/admin/log?limit=2", nil).Decode(&p1)
	if len(p1.Entries) != 2 || p1.NextBefore == nil || *p1.NextBefore != p1.Entries[1].ID {
		t.Fatalf("page 1: %+v", p1)
	}
	e.AsAdmin().Do("GET", fmt.Sprintf("/api/v1/admin/log?limit=2&before=%d", *p1.NextBefore), nil).Decode(&p2)
	if len(p2.Entries) != 1 || p2.NextBefore != nil || p2.Entries[0].ID != all.Entries[2].ID {
		t.Fatalf("page 2: %+v", p2)
	}
	for _, q := range []string{"limit=0", "limit=-1", "limit=101"} {
		if p := wantProblem(t, e.AsAdmin().Do("GET", "/api/v1/admin/log?"+q, nil), 422); p.Field != "limit" {
			t.Errorf("%s: problem %+v", q, p)
		}
	}
	if p := wantProblem(t, e.AsAdmin().Do("GET", "/api/v1/admin/log?before=-1", nil), 422); p.Field != "before" {
		t.Errorf("before=-1: problem %+v", p)
	}
	wantStatus(t, e.AsAdmin().Do("GET", "/api/v1/admin/log?limit=100", nil), 200)
}

func TestListPeopleShowsNoFinances(t *testing.T) {
	e := apitest.New(t)
	casey, jordan := e.Person("Casey"), e.Person("Jordan")
	house(t, e, jordan, casey)
	if _, err := e.DB.Exec(context.Background(), `update people set last_sign_in_at = now() where id = $1`, int64(jordan)); err != nil {
		t.Fatal(err)
	}
	res := e.AsAdmin().Do("GET", "/api/v1/admin/people", nil)
	wantStatus(t, res, 200)
	var raw []map[string]any
	res.Decode(&raw)
	if len(raw) != 2 {
		t.Fatalf("people: %s", res.Body)
	}
	wantKeys := []string{"accessRemoved", "groups", "id", "lastSignInAt", "name", "sub"}
	for _, p := range raw {
		if keys := slices.Sorted(maps.Keys(p)); !slices.Equal(keys, wantKeys) {
			t.Errorf("person keys %v, want %v", keys, wantKeys)
		}
	}
	var people []personBody
	res.Decode(&people)
	if people[0].ID != int64(casey) || people[1].ID != int64(jordan) {
		t.Errorf("order: %+v", people)
	}
	if people[0].LastSignInAt != nil || people[1].LastSignInAt == nil {
		t.Errorf("last sign-in: %+v", people)
	}
	if people[1].Sub != "test|Jordan" || !slices.Equal(people[1].Groups, []string{"family"}) || people[1].AccessRemoved {
		t.Errorf("Jordan: %+v", people[1])
	}
	if strings.Contains(string(res.Body), "House") || strings.Contains(string(res.Body), "Landlord") {
		t.Errorf("people list shows finances: %s", res.Body)
	}
}

func TestHealth(t *testing.T) {
	e := apitest.New(t)
	want, err := db.SchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	var h map[string]any
	res := e.AsAdmin().Do("GET", "/api/v1/admin/health", nil)
	wantStatus(t, res, 200)
	res.Decode(&h)
	if h["version"] != version.Version || h["databaseOk"] != true || h["schemaVersion"] != float64(want) {
		t.Errorf("health: %s", res.Body)
	}

	pool, err := pgxpool.New(context.Background(), testdb.NewURL(t))
	if err != nil {
		t.Fatal(err)
	}
	pool.Close()
	got := admin.New(pool, auth.NewSessions(pool)).Health(context.Background())
	if got.DatabaseOK || got.SchemaVersion != 0 || got.Version != version.Version {
		t.Errorf("health with a closed pool: %+v", got)
	}
}

// A sign-in can create a person with the new sub after Relink checked for
// one. The unique constraint then refuses the update, and Relink answers
// with a conflict, not a server error.
func TestRelinkRaceWithSignInIsConflict(t *testing.T) {
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	addSession(t, e.DB, jordan)
	svc := admin.New(e.DB, auth.NewSessions(e.DB))
	admin.SetBeforeRelinkUpdate(svc, func() {
		if _, err := e.DB.Exec(context.Background(),
			`insert into people (sub, display_name, groups) values ('newidp|jordan', 'Jordan', '{family}')`); err != nil {
			t.Errorf("insert racing person: %v", err)
		}
	})
	err := svc.Relink(context.Background(), avery, jordan, "newidp|jordan")
	var ce *admin.ConflictError
	if !errors.As(err, &ce) || ce.Reason != "That sign-in ID already belongs to another person." {
		t.Fatalf("relink during a racing sign-in: %v", err)
	}
	if n := count(t, e.DB, `select count(*) from people where id = $1 and sub = 'test|Jordan'`, int64(jordan)); n != 1 {
		t.Errorf("Jordan relinked despite the conflict")
	}
	if n := count(t, e.DB, `select count(*) from sessions where person_id = $1`, int64(jordan)); n != 1 {
		t.Errorf("Jordan's session ended by a refused relink")
	}
	if n := count(t, e.DB, `select count(*) from admin_log`); n != 0 {
		t.Errorf("%d log rows for a refused relink", n)
	}
}

// TestRelinkOntoPersonWithAccountDataIs409 covers account data: a person
// named only by account data still has data, so relinking onto them is a
// conflict, not a failed delete.
func TestRelinkOntoPersonWithAccountDataIs409(t *testing.T) {
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	ctx := context.Background()
	var acct, txn int64
	if err := e.DB.QueryRow(ctx, `insert into accounts (owner_id, bank_name, name, kind, manual)
		values ($1, 'Manual', 'Cash', 'checking', true) returning id`, int64(jordan)).Scan(&acct); err != nil {
		t.Fatal(err)
	}
	if err := e.DB.QueryRow(ctx, `insert into transactions (account_id, posted_on, amount_cents, description, source)
		values ($1, '2026-12-01', -500, 'GROCER', 'manual') returning id`, acct).Scan(&txn); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"account owner":        `insert into accounts (owner_id, bank_name, name, kind, manual) values ($1, 'Manual', 'Wallet', 'checking', true)`,
		"finance day":          `insert into finance_days (person_id, day) values ($1, 15)`,
		"connection":           `insert into simplefin_connections (person_id, access_url_enc, sync_minute) values ($1, '\x00', 0)`,
		"suggestion":           fmt.Sprintf(`insert into suggestions (transaction_id, person_id, target_kind, target_id, score) values (%d, $1, 'payment', %d, 1)`, txn, acct),
		"auto confirm":         fmt.Sprintf(`insert into auto_confirm (person_id, target_kind, target_id) values ($1, 'account', %d)`, acct),
		"account share":        fmt.Sprintf(`insert into account_shares (account_id, person_id, rights) values (%d, $1, 'view')`, acct),
		"account history":      fmt.Sprintf(`insert into account_history (account_id, actor_id, action) values (%d, $1, 'renamed')`, acct),
		"person history":       `insert into person_history (person_id, action) values ($1, 'financedays.set')`,
		"person history actor": fmt.Sprintf(`insert into person_history (person_id, actor_id, action) values (%d, $1, 'financedays.set')`, int64(jordan)),
	}
	svc := admin.New(e.DB, auth.NewSessions(e.DB))
	i := 0
	for name, insert := range cases {
		i++
		sub := fmt.Sprintf("test|other%d", i)
		var other int64
		if err := e.DB.QueryRow(ctx, `insert into people (sub, display_name, groups) values ($1, 'Riley', '{family}') returning id`, sub).Scan(&other); err != nil {
			t.Fatal(err)
		}
		if _, err := e.DB.Exec(ctx, insert, other); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		err := svc.Relink(ctx, avery, jordan, sub)
		var ce *admin.ConflictError
		if !errors.As(err, &ce) {
			t.Errorf("%s: relink err = %v, want a ConflictError", name, err)
		}
	}
}

// TestHasDataSQLNamesEveryRestrictingReference reads from the database's catalogue every
// column whose reference to people stops a delete, and checks that the query looks at
// exactly those, so a new one cannot slip past Relink.
func TestHasDataSQLNamesEveryRestrictingReference(t *testing.T) {
	e := apitest.New(t)
	rows, err := e.DB.Query(context.Background(), `
		select c.conrelid::regclass::text || '.' || a.attname
		from pg_constraint c join pg_attribute a on a.attrelid = c.conrelid and a.attnum = any(c.conkey)
		where c.contype = 'f' and c.confrelid = 'people'::regclass and c.confdeltype in ('r', 'a')
		order by 1`)
	if err != nil {
		t.Fatal(err)
	}
	want, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if len(want) == 0 {
		t.Fatal("found no restricting foreign keys on people")
	}
	var got []string
	for _, from := range regexp.MustCompile(`from (\w+) where ([^)]+)\)`).FindAllStringSubmatch(admin.HasDataSQL, -1) {
		for _, column := range regexp.MustCompile(`(\w+) = \$1`).FindAllStringSubmatch(from[2], -1) {
			got = append(got, from[1]+"."+column[1])
		}
	}
	slices.Sort(got)
	slices.Sort(want)
	for _, ref := range want {
		if !slices.Contains(got, ref) {
			t.Errorf("hasDataSQL does not look at %s", ref)
		}
	}
	for _, ref := range got {
		if !slices.Contains(want, ref) {
			t.Errorf("hasDataSQL looks at %s, which does not stop a delete", ref)
		}
	}
}
