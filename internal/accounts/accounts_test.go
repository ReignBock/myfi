package accounts_test

import (
	"context"
	"errors"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/secret"
	"github.com/ReignBock/myfi/internal/simplefin"
	"github.com/ReignBock/myfi/internal/simplefintest"
	"github.com/ReignBock/myfi/internal/testdb"
)

// fixture is a service over a fresh database whose clock reads
// 2026-11-15 12:00 UTC.
type fixture struct {
	t    *testing.T
	ctx  context.Context
	db   *pgxpool.Pool
	box  *secret.Box
	bank *simplefintest.Server
	svc  *accounts.Service
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	box, err := secret.New([]byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, ctx: context.Background(), db: testdb.New(t), box: box, bank: simplefintest.NewServer(t)}
	f.svc = f.service(box)
	return f
}

func (f *fixture) service(box *secret.Box) *accounts.Service {
	now := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	return accounts.NewService(f.db, box, &simplefin.Client{}, time.UTC, func() time.Time { return now })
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

// manual makes a manual checking account owned by who.
func (f *fixture) manual(who money.PersonID, name string) accounts.Account {
	f.t.Helper()
	a, err := f.svc.CreateManual(f.ctx, who, accounts.ManualInput{
		Name: name, Kind: "checking", StartingBalance: 12345, StartingOn: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)})
	if err != nil {
		f.t.Fatal(err)
	}
	return a
}

// synced makes a synced account with one balance and one transaction.
func (f *fixture) synced(who money.PersonID, name string) (acct, tx int64) {
	f.t.Helper()
	conn := f.scalar(`insert into simplefin_connections (person_id, access_url_enc, sync_minute) values ($1, '\x00', 5) returning id`, int64(who))
	acct = f.scalar(`insert into accounts (owner_id, connection_id, simplefin_id, bank_name, name, kind)
		values ($1, $2, $3, 'Test Bank', $3, 'checking') returning id`, int64(who), conn, name)
	f.exec(`insert into account_balances (account_id, day, balance_cents, available_cents) values ($1, '2026-11-14', 5000, 4000)`, acct)
	tx = f.scalar(`insert into transactions (account_id, simplefin_id, posted_on, amount_cents, description, source)
		values ($1, 'tx1', '2026-11-13', -1250, 'Coffee', 'synced') returning id`, acct)
	return acct, tx
}

func isNotFound(err error) bool { return errors.Is(err, accounts.ErrNotFound) }

func conflictReason(err error) string {
	var c *accounts.ConflictError
	if errors.As(err, &c) {
		return c.Reason
	}
	return ""
}

func TestConnectStoresOnlyCiphertext(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan := f.person("Jordan")
	conn, err := f.svc.Connect(f.ctx, jordan, f.bank.SetupToken())
	if err != nil {
		t.Fatal(err)
	}
	if conn.PersonID != jordan || conn.SyncMinute < 0 || conn.SyncMinute > 1439 || conn.DisconnectedAt != nil {
		t.Fatalf("connection = %+v", conn)
	}
	var stored []byte
	if err := f.db.QueryRow(f.ctx, `select access_url_enc from simplefin_connections where id = $1`, conn.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	access := f.bank.AccessURL()
	if len(stored) == 0 || strings.Contains(string(stored), access) || strings.Contains(string(stored), "bridge-pass") {
		t.Fatalf("stored value is not ciphertext: %q", stored)
	}
	plain, err := f.box.Open(stored, "simplefin:"+itoa(conn.ID))
	if err != nil || string(plain) != access {
		t.Fatalf("open = %q, %v", plain, err)
	}
	if _, err := f.box.Open(stored, "simplefin:0"); err == nil {
		t.Fatal("ciphertext opens under another AAD")
	}
	if n := f.scalar(`select count(*) from simplefin_requests`); n != 0 {
		t.Fatalf("Connect ran a sync: %d requests", n)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestConnectWithoutKey(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan := f.person("Jordan")
	svc := f.service(nil)
	token := f.bank.SetupToken()
	_, err := svc.Connect(f.ctx, jordan, token)
	if got := conflictReason(err); got != "Bank sync is not set up on this server." {
		t.Fatalf("err = %v", err)
	}
	// The token was not spent: the keyed service can still claim it.
	if _, err := f.svc.Connect(f.ctx, jordan, token); err != nil {
		t.Fatalf("token was spent: %v", err)
	}
}

func TestConnectBadTokens(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan := f.person("Jordan")
	_, err := f.svc.Connect(f.ctx, jordan, "not a token")
	var v *accounts.ValidationError
	if !errors.As(err, &v) || v.Field != "setupToken" {
		t.Fatalf("bad token err = %v", err)
	}
	token := f.bank.SetupToken()
	if _, err := f.svc.Connect(f.ctx, jordan, token); err != nil {
		t.Fatal(err)
	}
	casey := f.person("Casey")
	_, err = f.svc.Connect(f.ctx, casey, token)
	if !errors.As(err, &v) || v.Field != "setupToken" || strings.Contains(err.Error(), token) {
		t.Fatalf("used token err = %v", err)
	}
	if n := f.scalar(`select count(*) from simplefin_connections where person_id = $1`, int64(casey)); n != 0 {
		t.Fatal("failed claim left a connection")
	}
}

func TestReconnectKeepsAccounts(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan := f.person("Jordan")
	first, err := f.svc.Connect(f.ctx, jordan, f.bank.SetupToken())
	if err != nil {
		t.Fatal(err)
	}
	f.exec(`insert into accounts (owner_id, connection_id, simplefin_id, bank_name, name, kind)
		values ($1, $2, 'a1', 'Test Bank', 'Main', 'checking')`, int64(jordan), first.ID)
	second, err := f.svc.Connect(f.ctx, jordan, f.bank.SetupToken())
	if err != nil {
		t.Fatal(err)
	}
	if second.ID != first.ID {
		t.Fatalf("second connection %d, want %d", second.ID, first.ID)
	}
	if n := f.scalar(`select count(*) from simplefin_connections`); n != 1 {
		t.Fatalf("connections = %d", n)
	}
	list, err := f.svc.ListAccounts(f.ctx, jordan, accounts.ViewMine)
	if err != nil || len(list) != 1 {
		t.Fatalf("accounts = %v, %v", list, err)
	}
	var stored []byte
	if err := f.db.QueryRow(f.ctx, `select access_url_enc from simplefin_connections where id = $1`, first.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if _, err := f.box.Open(stored, "simplefin:"+itoa(first.ID)); err != nil {
		t.Fatal(err)
	}
}

func TestDisconnect(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan, casey := f.person("Jordan"), f.person("Casey")
	conn, err := f.svc.Connect(f.ctx, jordan, f.bank.SetupToken())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Disconnect(f.ctx, casey, conn.ID); !isNotFound(err) {
		t.Fatalf("other person: %v", err)
	}
	if err := f.svc.Disconnect(f.ctx, jordan, conn.ID); err != nil {
		t.Fatal(err)
	}
	if n := f.scalar(`select length(access_url_enc) from simplefin_connections where id = $1`, conn.ID); n != 0 {
		t.Fatalf("credentials kept: %d bytes", n)
	}
	if n := f.scalar(`select count(*) from simplefin_connections where id = $1 and disconnected_at is not null`, conn.ID); n != 1 {
		t.Fatal("disconnected_at not set")
	}
	if err := f.svc.Disconnect(f.ctx, jordan, conn.ID); !isNotFound(err) {
		t.Fatalf("second disconnect: %v", err)
	}
	if _, err := f.svc.Connect(f.ctx, jordan, f.bank.SetupToken()); err != nil {
		t.Fatalf("connect again: %v", err)
	}
}

func TestPrivateByDefault(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan, casey := f.person("Jordan"), f.person("Casey")
	a := f.manual(jordan, "Checking")
	if _, err := f.svc.GetAccount(f.ctx, casey, a.ID); !isNotFound(err) {
		t.Fatalf("GetAccount = %v", err)
	}
	for _, v := range []accounts.View{accounts.ViewOurs, accounts.ViewMine} {
		list, err := f.svc.ListAccounts(f.ctx, casey, v)
		if err != nil || list == nil || len(list) != 0 {
			t.Fatalf("%s list = %v, %v", v, list, err)
		}
	}
	if _, err := f.svc.History(f.ctx, casey, a.ID); !isNotFound(err) {
		t.Fatalf("History = %v", err)
	}
	if _, err := f.svc.UpdateAccount(f.ctx, casey, a.ID, accounts.AccountUpdate{Hidden: ptr(true)}); !isNotFound(err) {
		t.Fatalf("UpdateAccount = %v", err)
	}
	if err := f.svc.Share(f.ctx, casey, a.ID, casey, "view"); !isNotFound(err) {
		t.Fatalf("Share = %v", err)
	}
	if err := f.svc.RemoveAccount(f.ctx, casey, a.ID); !isNotFound(err) {
		t.Fatalf("RemoveAccount = %v", err)
	}
	acct, tx := f.synced(jordan, "S1")
	if _, err := f.svc.Comment(f.ctx, casey, tx, "hi"); !isNotFound(err) {
		t.Fatalf("Comment = %v", err)
	}
	if _, err := f.svc.Comments(f.ctx, casey, tx); !isNotFound(err) {
		t.Fatalf("Comments = %v", err)
	}
	if _, err := f.svc.GetAccount(f.ctx, casey, acct); !isNotFound(err) {
		t.Fatalf("GetAccount synced = %v", err)
	}
}

func ptr[T any](v T) *T { return &v }

func TestOursAndMine(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan, casey, riley := f.person("Jordan"), f.person("Casey"), f.person("Riley")
	mine := f.manual(jordan, "Jordan Checking")
	shared := f.manual(casey, "Casey Joint")
	f.manual(casey, "Casey Private")
	f.manual(riley, "Riley Private")
	if err := f.svc.Share(f.ctx, casey, shared.ID, jordan, "view"); err != nil {
		t.Fatal(err)
	}
	ours, err := f.svc.ListAccounts(f.ctx, jordan, accounts.ViewOurs)
	if err != nil || len(ours) != 2 {
		t.Fatalf("ours = %v, %v", ours, err)
	}
	if ours[0].ID != mine.ID || ours[0].Rights != accounts.RightsOwner || ours[1].ID != shared.ID || ours[1].Rights != accounts.RightsView {
		t.Fatalf("ours order or rights: %+v", ours)
	}
	if ours[1].OwnerName != "Casey" {
		t.Fatalf("owner name = %q", ours[1].OwnerName)
	}
	m, err := f.svc.ListAccounts(f.ctx, jordan, accounts.ViewMine)
	if err != nil || len(m) != 1 || m[0].ID != mine.ID {
		t.Fatalf("mine = %v, %v", m, err)
	}
	if _, err := f.svc.ListAccounts(f.ctx, jordan, "other"); err == nil {
		t.Fatal("unknown view accepted")
	}
}

func TestListOrder(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan, casey := f.person("Jordan"), f.person("Casey")
	mk := func(who money.PersonID, name, kind string) {
		a, err := f.svc.CreateManual(f.ctx, who, accounts.ManualInput{Name: name, Kind: kind, StartingOn: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)})
		if err != nil {
			t.Fatal(err)
		}
		if who == casey {
			if err := f.svc.Share(f.ctx, casey, a.ID, jordan, "view"); err != nil {
				t.Fatal(err)
			}
		}
	}
	mk(casey, "A Casey checking", "checking")
	mk(jordan, "Z Card", "card")
	mk(jordan, "B Savings", "savings")
	mk(jordan, "A Savings", "savings")
	mk(jordan, "Loan", "loan")
	list, err := f.svc.ListAccounts(f.ctx, jordan, accounts.ViewOurs)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, a := range list {
		names = append(names, a.Name)
	}
	want := []string{"A Savings", "B Savings", "Z Card", "Loan", "A Casey checking"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("order = %v, want %v", names, want)
	}
}

func TestViewCannotEdit(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan, casey := f.person("Jordan"), f.person("Casey")
	a := f.manual(jordan, "Checking")
	if err := f.svc.Share(f.ctx, jordan, a.ID, casey, "view"); err != nil {
		t.Fatal(err)
	}
	_, err := f.svc.UpdateAccount(f.ctx, casey, a.ID, accounts.AccountUpdate{DisplayName: ptr("Mine now")})
	if !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("view rename = %v", err)
	}
	got, err := f.svc.GetAccount(f.ctx, casey, a.ID)
	if err != nil || got.Rights != accounts.RightsView || got.DisplayName != nil {
		t.Fatalf("account = %+v, %v", got, err)
	}
	// Edit rights rename.
	if err := f.svc.Share(f.ctx, jordan, a.ID, casey, "edit"); err != nil {
		t.Fatal(err)
	}
	got, err = f.svc.UpdateAccount(f.ctx, casey, a.ID, accounts.AccountUpdate{DisplayName: ptr("Joint")})
	if err != nil || got.DisplayName == nil || *got.DisplayName != "Joint" || got.Name != "Checking" {
		t.Fatalf("edit rename = %+v, %v", got, err)
	}
}

func TestEditCannotShare(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan, casey, riley := f.person("Jordan"), f.person("Casey"), f.person("Riley")
	a := f.manual(jordan, "Checking")
	if err := f.svc.Share(f.ctx, jordan, a.ID, casey, "edit"); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Share(f.ctx, casey, a.ID, riley, "view"); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("edit share = %v", err)
	}
	for name, in := range map[string]accounts.AccountUpdate{
		"kind": {Kind: ptr("savings")}, "hidden": {Hidden: ptr(true)}} {
		if _, err := f.svc.UpdateAccount(f.ctx, casey, a.ID, in); !errors.Is(err, accounts.ErrForbidden) {
			t.Fatalf("edit %s = %v", name, err)
		}
	}
	if err := f.svc.RemoveAccount(f.ctx, casey, a.ID); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("edit remove = %v", err)
	}
	if _, err := f.svc.GetAccount(f.ctx, riley, a.ID); !isNotFound(err) {
		t.Fatal("riley sees it")
	}
}

func TestShareRules(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan, casey, riley := f.person("Jordan"), f.person("Casey"), f.person("Riley")
	a := f.manual(jordan, "Checking")
	var v *accounts.ValidationError
	if err := f.svc.Share(f.ctx, jordan, a.ID, jordan, "view"); !errors.As(err, &v) || v.Field != "person" {
		t.Fatalf("share with self = %v", err)
	}
	if err := f.svc.Share(f.ctx, jordan, a.ID, 9999, "view"); !errors.As(err, &v) || v.Field != "person" {
		t.Fatalf("share with nobody = %v", err)
	}
	if err := f.svc.Share(f.ctx, jordan, a.ID, casey, "owner"); !errors.As(err, &v) || v.Field != "rights" {
		t.Fatalf("bad rights = %v", err)
	}
	f.exec(`update people set access_removed_at = now() where id = $1`, int64(riley))
	if err := f.svc.Share(f.ctx, jordan, a.ID, riley, "view"); !errors.As(err, &v) || v.Field != "person" {
		t.Fatalf("share with removed = %v", err)
	}
	if err := f.svc.Share(f.ctx, jordan, a.ID, casey, "view"); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Share(f.ctx, jordan, a.ID, casey, "edit"); err != nil {
		t.Fatal(err)
	}
	if n := f.scalar(`select count(*) from account_shares where account_id = $1`, a.ID); n != 1 {
		t.Fatalf("shares = %d", n)
	}
	if err := f.svc.Share(f.ctx, jordan, a.ID, casey, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.GetAccount(f.ctx, casey, a.ID); !isNotFound(err) {
		t.Fatalf("after unshare = %v", err)
	}
}

func TestHiddenAccount(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan, casey := f.person("Jordan"), f.person("Casey")
	a := f.manual(jordan, "Checking")
	if err := f.svc.Share(f.ctx, jordan, a.ID, casey, "edit"); err != nil {
		t.Fatal(err)
	}
	got, err := f.svc.UpdateAccount(f.ctx, jordan, a.ID, accounts.AccountUpdate{Hidden: ptr(true)})
	if err != nil || !got.Hidden {
		t.Fatalf("hide = %+v, %v", got, err)
	}
	mine, err := f.svc.ListAccounts(f.ctx, jordan, accounts.ViewMine)
	f.check(err)
	if len(mine) != 1 || !mine[0].Hidden {
		t.Fatalf("owner list = %+v", mine)
	}
	ours, err := f.svc.ListAccounts(f.ctx, casey, accounts.ViewOurs)
	f.check(err)
	if len(ours) != 0 {
		t.Fatalf("shared list shows hidden: %+v", ours)
	}
	if _, err := f.svc.GetAccount(f.ctx, casey, a.ID); !isNotFound(err) {
		t.Fatalf("GetAccount hidden = %v", err)
	}
	if _, err := f.svc.History(f.ctx, casey, a.ID); !isNotFound(err) {
		t.Fatalf("History hidden = %v", err)
	}
	_, tx := f.synced(jordan, "S1")
	f.exec(`update accounts set hidden = true where id = (select account_id from transactions where id = $1)`, tx)
	f.exec(`insert into account_shares select account_id, $2, 'view' from transactions where id = $1`, tx, int64(casey))
	if _, err := f.svc.Comment(f.ctx, casey, tx, "x"); !isNotFound(err) {
		t.Fatalf("Comment hidden = %v", err)
	}
}

func TestCommentWithViewRights(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan, casey, riley := f.person("Jordan"), f.person("Casey"), f.person("Riley")
	acct, tx := f.synced(jordan, "S1")
	if err := f.svc.Share(f.ctx, jordan, acct, casey, "view"); err != nil {
		t.Fatal(err)
	}
	c, err := f.svc.Comment(f.ctx, casey, tx, "  Was this the cafe?  ")
	if err != nil {
		t.Fatal(err)
	}
	if c.Body != "Was this the cafe?" || c.PersonID != casey || c.PersonName != "Casey" || c.TransactionID != tx || c.At.IsZero() {
		t.Fatalf("comment = %+v", c)
	}
	var v *accounts.ValidationError
	for _, body := range []string{"", "   ", strings.Repeat("a", 501)} {
		if _, err := f.svc.Comment(f.ctx, casey, tx, body); !errors.As(err, &v) || v.Field != "body" {
			t.Fatalf("body %d chars = %v", len(body), err)
		}
	}
	if _, err := f.svc.Comment(f.ctx, casey, tx, strings.Repeat("a", 500)); err != nil {
		t.Fatal(err)
	}
	list, err := f.svc.Comments(f.ctx, jordan, tx)
	if err != nil || len(list) != 2 || list[0].Body != "Was this the cafe?" {
		t.Fatalf("comments = %+v, %v", list, err)
	}
	if _, err := f.svc.Comment(f.ctx, riley, tx, "hi"); !isNotFound(err) {
		t.Fatalf("riley comment = %v", err)
	}
	if _, err := f.svc.Comment(f.ctx, casey, 99999, "hi"); !isNotFound(err) {
		t.Fatalf("missing tx = %v", err)
	}
}

func TestSyncedFieldsReadOnly(t *testing.T) {
	t.Parallel()
	banned := []string{"amount", "date", "posted", "description", "balance", "available"}
	for _, in := range []any{accounts.AccountUpdate{}} {
		rt := reflect.TypeOf(in)
		for i := range rt.NumField() {
			name := strings.ToLower(rt.Field(i).Name)
			for _, b := range banned {
				if strings.Contains(name, b) {
					t.Errorf("%s has field %s", rt.Name(), rt.Field(i).Name)
				}
			}
		}
	}
	f := newFixture(t)
	jordan := f.person("Jordan")
	acct, tx := f.synced(jordan, "S1")
	if _, err := f.svc.UpdateAccount(f.ctx, jordan, acct, accounts.AccountUpdate{DisplayName: ptr("Everyday"), Kind: ptr("savings"), Hidden: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	if n := f.scalar(`select count(*) from transactions where id = $1 and amount_cents = -1250 and description = 'Coffee' and posted_on = '2026-11-13'`, tx); n != 1 {
		t.Fatal("transaction changed")
	}
	if n := f.scalar(`select balance_cents from account_balances where account_id = $1`, acct); n != 5000 {
		t.Fatal("balance changed")
	}
	got, err := f.svc.GetAccount(f.ctx, jordan, acct)
	if err != nil || got.Balance != 5000 || *got.Available != 4000 || got.BalanceOn.Format("2006-01-02") != "2026-11-14" || got.Manual {
		t.Fatalf("account = %+v, %v", got, err)
	}
}

func TestManualAccount(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan := f.person("Jordan")
	a := f.manual(jordan, "  Cash  ")
	if a.Name != "Cash" || !a.Manual || a.Balance != 12345 || a.BalanceOn.Format("2006-01-02") != "2026-11-01" ||
		a.Currency != "USD" || a.Rights != accounts.RightsOwner || a.ConnectionID != nil || a.Predicted {
		t.Fatalf("manual = %+v", a)
	}
	var v *accounts.ValidationError
	for name, in := range map[string]accounts.ManualInput{
		"name":       {Name: " ", Kind: "checking", StartingOn: time.Now()},
		"name2":      {Name: strings.Repeat("a", 61), Kind: "checking", StartingOn: time.Now()},
		"kind":       {Name: "x", Kind: "crypto", StartingOn: time.Now()},
		"startingOn": {Name: "x", Kind: "checking"},
	} {
		if _, err := f.svc.CreateManual(f.ctx, jordan, in); !errors.As(err, &v) || v.Field != strings.TrimSuffix(name, "2") {
			t.Fatalf("%s: %v", name, err)
		}
	}
	card, err := f.svc.CreateManual(f.ctx, jordan, accounts.ManualInput{Name: "Card", Kind: "card", StartingBalance: -50000, StartingOn: time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)})
	if err != nil || card.Balance != -50000 {
		t.Fatalf("card = %+v, %v", card, err)
	}
}

// A manual account's starting balance is the balance it was added with:
// a balance confirmed later, even one dated before it, does not replace it.
// A synced account has none.
func TestManualAccountStartingBalance(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan := f.person("Jordan")
	a := f.manual(jordan, "Cash")
	f.check(f.svc.Confirm(f.ctx, jordan, a.ID, nil, day("2026-11-10"), 999))
	f.check(f.svc.Confirm(f.ctx, jordan, a.ID, nil, day("2026-10-20"), 555))
	got, err := f.svc.GetAccount(f.ctx, jordan, a.ID)
	f.check(err)
	if got.StartingBalance != 12345 || got.StartingOn.Format("2006-01-02") != "2026-11-01" {
		t.Fatalf("starting = %d on %v", got.StartingBalance, got.StartingOn)
	}
	acct, _ := f.synced(jordan, "S1")
	got, err = f.svc.GetAccount(f.ctx, jordan, acct)
	f.check(err)
	if !got.StartingOn.IsZero() || got.StartingBalance != 0 {
		t.Fatalf("synced starting = %d on %v", got.StartingBalance, got.StartingOn)
	}
}

func TestUpdateKindConfirms(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan := f.person("Jordan")
	acct, _ := f.synced(jordan, "S1")
	got, err := f.svc.GetAccount(f.ctx, jordan, acct)
	f.check(err)
	if got.KindConfirmed {
		t.Fatal("confirmed before edit")
	}
	got, err = f.svc.UpdateAccount(f.ctx, jordan, acct, accounts.AccountUpdate{Kind: ptr("checking")})
	if err != nil || !got.KindConfirmed {
		t.Fatalf("confirm = %+v, %v", got, err)
	}
	var v *accounts.ValidationError
	if _, err := f.svc.UpdateAccount(f.ctx, jordan, acct, accounts.AccountUpdate{Kind: ptr("bogus")}); !errors.As(err, &v) || v.Field != "kind" {
		t.Fatalf("bogus kind = %v", err)
	}
	if _, err := f.svc.UpdateAccount(f.ctx, jordan, acct, accounts.AccountUpdate{DisplayName: ptr(strings.Repeat("a", 61))}); !errors.As(err, &v) || v.Field != "displayName" {
		t.Fatalf("long name = %v", err)
	}
	got, err = f.svc.UpdateAccount(f.ctx, jordan, acct, accounts.AccountUpdate{DisplayName: ptr("Daily")})
	if err != nil || got.DisplayName == nil {
		t.Fatal(err)
	}
	got, err = f.svc.UpdateAccount(f.ctx, jordan, acct, accounts.AccountUpdate{DisplayName: ptr("")})
	if err != nil || got.DisplayName != nil {
		t.Fatalf("clear = %+v, %v", got, err)
	}
}

func TestAccountHistoryRecordsEdits(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan, casey, riley := f.person("Jordan"), f.person("Casey"), f.person("Riley")
	a := f.manual(jordan, "Checking")
	f.check(f.svc.Share(f.ctx, jordan, a.ID, casey, "edit"))
	f.must(f.svc.UpdateAccount(f.ctx, casey, a.ID, accounts.AccountUpdate{DisplayName: ptr("Joint")}))
	f.must(f.svc.UpdateAccount(f.ctx, jordan, a.ID, accounts.AccountUpdate{Kind: ptr("savings")}))
	f.must(f.svc.UpdateAccount(f.ctx, jordan, a.ID, accounts.AccountUpdate{Hidden: ptr(true)}))
	// A no-op writes nothing.
	f.must(f.svc.UpdateAccount(f.ctx, jordan, a.ID, accounts.AccountUpdate{Hidden: ptr(true)}))
	f.check(f.svc.Share(f.ctx, jordan, a.ID, casey, ""))
	f.must(f.svc.UpdateAccount(f.ctx, jordan, a.ID, accounts.AccountUpdate{Hidden: ptr(false)}))
	f.check(f.svc.Share(f.ctx, jordan, a.ID, riley, "view"))

	h, err := f.svc.History(f.ctx, riley, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	var actions []string
	for _, e := range h {
		actions = append(actions, e.Action)
	}
	want := []string{"account.created", "share.set", "account.renamed", "account.kind", "account.hidden", "share.removed", "account.hidden", "share.set"}
	if !reflect.DeepEqual(actions, want) {
		t.Fatalf("actions = %v, want %v", actions, want)
	}
	if h[2].ActorName != "Casey" || h[2].ActorID == nil || *h[2].ActorID != casey || string(h[2].After) == "" || h[2].At.IsZero() {
		t.Fatalf("rename entry = %+v", h[2])
	}
	if _, err := f.svc.History(f.ctx, f.person("Avery"), a.ID); !isNotFound(err) {
		t.Fatal("stranger reads history")
	}
}

func TestRemoveAccount(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan, casey := f.person("Jordan"), f.person("Casey")
	acct, tx := f.synced(jordan, "S1")
	f.check(f.svc.Share(f.ctx, jordan, acct, casey, "view"))
	f.must(f.svc.Comment(f.ctx, casey, tx, "hello"))
	f.must(f.svc.UpdateAccount(f.ctx, jordan, acct, accounts.AccountUpdate{DisplayName: ptr("Everyday")}))
	group := f.scalar(`insert into split_groups (name) values ('Home') returning id`)
	billType := f.scalar(`insert into bill_types (group_id, name) values ($1, 'Food') returning id`, group)
	bill := f.scalar(`insert into split_entries (group_id, bill_type_id, payee, payer_id, bill_date, month, actual_cents)
		values ($1, $2, 'Cafe', $3, '2026-11-13', '2026-11-01', 1250) returning id`, group, billType, int64(jordan))
	link := f.scalar(`insert into bill_links (entry_id, transaction_id, linked_by, snap_posted_on, snap_amount_cents, snap_description, snap_account_name)
		values ($1, $2, $3, '2026-11-13', -1250, 'Coffee', 'S1') returning id`, bill, tx, int64(jordan))
	f.exec(`insert into payment_links (transaction_id, target_account_id, linked_by, snap_posted_on, snap_amount_cents, snap_description, snap_account_name, counted_cents, counted_currency)
		values (null, $1, $2, '2026-11-13', 100, 'p', 'x', 100, 'USD')`, acct, int64(jordan))

	if err := f.svc.RemoveAccount(f.ctx, jordan, acct); err != nil {
		t.Fatal(err)
	}
	if n := f.scalar(`select count(*) from transactions where account_id = $1`, acct); n != 0 {
		t.Fatal("transactions kept")
	}
	if n := f.scalar(`select count(*) from account_balances where account_id = $1`, acct); n != 0 {
		t.Fatal("balances kept")
	}
	if n := f.scalar(`select count(*) from account_shares where account_id = $1`, acct); n != 0 {
		t.Fatal("shares kept")
	}
	if n := f.scalar(`select count(*) from account_history where account_id = $1`, acct); n != 0 {
		t.Fatal("history kept")
	}
	if n := f.scalar(`select count(*) from payment_links where target_account_id = $1`, acct); n != 0 {
		t.Fatal("payment links to it kept")
	}
	if n := f.scalar(`select count(*) from transaction_comments`); n != 0 {
		t.Fatal("comments kept")
	}
	if n := f.scalar(`select count(*) from bill_links where id = $1 and transaction_id is null and snap_account_name = 'Everyday' and snap_description = 'Coffee'`, link); n != 1 {
		t.Fatal("bill link lost its snapshot or name")
	}
	if n := f.scalar(`select count(*) from accounts where id = $1 and removed_at is not null`, acct); n != 1 {
		t.Fatal("no tombstone")
	}
	for _, who := range []money.PersonID{jordan, casey} {
		if _, err := f.svc.GetAccount(f.ctx, who, acct); !isNotFound(err) {
			t.Fatalf("GetAccount after remove = %v", err)
		}
		for _, v := range []accounts.View{accounts.ViewOurs, accounts.ViewMine} {
			l, err := f.svc.ListAccounts(f.ctx, who, v)
			f.check(err)
			if l == nil || len(l) != 0 {
				t.Fatalf("list after remove = %+v", l)
			}
		}
	}
	if err := f.svc.RemoveAccount(f.ctx, jordan, acct); !isNotFound(err) {
		t.Fatalf("second remove = %v", err)
	}
	if _, err := f.svc.UpdateAccount(f.ctx, jordan, acct, accounts.AccountUpdate{Hidden: ptr(true)}); !isNotFound(err) {
		t.Fatalf("update removed = %v", err)
	}
}

// TestRemoveAccountNamesEveryReference: removing an account takes away the rows of every
// table that names it. The account's own row stays, so no foreign key does that.
func TestRemoveAccountNamesEveryReference(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	rows, err := f.db.Query(f.ctx, `select c.conrelid::regclass::text || '.' || a.attname
		from pg_constraint c join pg_attribute a on a.attrelid = c.conrelid and a.attnum = any(c.conkey)
		where c.contype = 'f' and c.confrelid = 'accounts'::regclass order by 1`)
	f.check(err)
	refs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	f.check(err)
	named := map[string]bool{
		"bills.account_id": true, "bills.paid_from_account_id": true, // changed with the bill they are of
		"expected_matches.account_id": true,                                           // each goes with its transaction
		"savings_deposits.account_id": true, "savings_deposits.from_account_id": true, // endDeposits removes and records them
	}
	statement := regexp.MustCompile(`^(?:delete from|update) (\w+) .*?where (\w+) = \$1`)
	for _, sql := range accounts.RemoveSQL() {
		if m := statement.FindStringSubmatch(sql); m != nil {
			named[m[1]+"."+m[2]] = true
		}
	}
	if len(refs) < 20 {
		t.Fatalf("found %d references to accounts", len(refs))
	}
	for _, ref := range refs {
		if !named[ref] {
			t.Errorf("RemoveAccount leaves the rows of %s", ref)
		}
	}
}

func TestAdminSeesNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan := f.person("Jordan")
	a := f.manual(jordan, "Checking")
	acct, tx := f.synced(jordan, "S1")
	conn := f.scalar(`select connection_id from accounts where id = $1`, acct)
	const admin money.PersonID = 0
	check := func(name string, err error) {
		t.Helper()
		if !isNotFound(err) {
			t.Errorf("%s = %v", name, err)
		}
	}
	_, err := f.svc.Connect(f.ctx, admin, f.bank.SetupToken())
	check("Connect", err)
	check("Disconnect", f.svc.Disconnect(f.ctx, admin, conn))
	_, err = f.svc.ListAccounts(f.ctx, admin, accounts.ViewOurs)
	check("ListAccounts", err)
	_, err = f.svc.GetAccount(f.ctx, admin, a.ID)
	check("GetAccount", err)
	_, err = f.svc.CreateManual(f.ctx, admin, accounts.ManualInput{Name: "x", Kind: "checking", StartingOn: time.Now()})
	check("CreateManual", err)
	_, err = f.svc.UpdateAccount(f.ctx, admin, a.ID, accounts.AccountUpdate{Hidden: ptr(true)})
	check("UpdateAccount", err)
	check("RemoveAccount", f.svc.RemoveAccount(f.ctx, admin, a.ID))
	check("Share", f.svc.Share(f.ctx, admin, a.ID, jordan, "view"))
	_, err = f.svc.Comment(f.ctx, admin, tx, "x")
	check("Comment", err)
	_, err = f.svc.Comments(f.ctx, admin, tx)
	check("Comments", err)
	_, err = f.svc.History(f.ctx, admin, a.ID)
	check("History", err)
	if n := f.scalar(`select count(*) from accounts where removed_at is not null`); n != 0 {
		t.Fatal("admin removed an account")
	}
}

func (f *fixture) check(err error) {
	f.t.Helper()
	if err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) must(_ any, err error) {
	f.t.Helper()
	f.check(err)
}

func TestConnectReopensDisconnected(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan := f.person("Jordan")
	first, err := f.svc.Connect(f.ctx, jordan, f.bank.SetupToken())
	f.check(err)
	f.exec(`insert into accounts (owner_id, connection_id, simplefin_id, bank_name, name, kind)
		values ($1, $2, 'a1', 'Test Bank', 'Main', 'checking')`, int64(jordan), first.ID)
	f.check(f.svc.Disconnect(f.ctx, jordan, first.ID))
	second, err := f.svc.Connect(f.ctx, jordan, f.bank.SetupToken())
	f.check(err)
	if second.ID != first.ID || second.DisconnectedAt != nil {
		t.Fatalf("second = %+v, first id %d", second, first.ID)
	}
	if n := f.scalar(`select count(*) from simplefin_connections`); n != 1 {
		t.Fatalf("connections = %d", n)
	}
	if n := f.scalar(`select count(*) from accounts where connection_id = $1`, first.ID); n != 1 {
		t.Fatal("account detached")
	}
	var stored []byte
	f.check(f.db.QueryRow(f.ctx, `select access_url_enc from simplefin_connections where id = $1`, first.ID).Scan(&stored))
	plain, err := f.box.Open(stored, "simplefin:"+itoa(first.ID))
	if err != nil || string(plain) != f.bank.AccessURL() {
		t.Fatalf("open = %q, %v", plain, err)
	}
}

func TestBlankDisplayNameRejected(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan := f.person("Jordan")
	a := f.manual(jordan, "Checking")
	var v *accounts.ValidationError
	if _, err := f.svc.UpdateAccount(f.ctx, jordan, a.ID, accounts.AccountUpdate{DisplayName: ptr("   ")}); !errors.As(err, &v) || v.Field != "displayName" {
		t.Fatalf("blank = %v", err)
	}
}

func TestListAccountsEmptyIsNotNil(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan := f.person("Jordan")
	l, err := f.svc.ListAccounts(f.ctx, jordan, accounts.ViewOurs)
	if err != nil || l == nil || len(l) != 0 {
		t.Fatalf("list = %#v, %v", l, err)
	}
}

func TestSyncedAccountEarlierBalance(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-08")
	jordan := f.person("Jordan")
	card := f.syncedAccount(jordan, accounts.KindCard, "Card")
	f.balance(card, "2026-12-07", -50000)
	if a := f.account(jordan, card); !a.EarlierOn.IsZero() {
		t.Fatalf("no transactions: %+v", a)
	}
	f.syncedTxDesc(card, "2026-11-20", -30000, "Laptop")
	f.syncedTxDesc(card, "2026-12-01", 5000, "Payment")
	f.exec(`insert into transactions (account_id, simplefin_id, posted_on, amount_cents, description, source, pending)
		values ($1, 'pending-1', '2026-12-07', -999, 'Pending', 'synced', true)`, card)
	a := f.account(jordan, card)
	if a.EarlierBalance != -25000 || !a.EarlierOn.Equal(day("2026-11-20")) {
		t.Fatalf("earlier = %d on %v", a.EarlierBalance, a.EarlierOn)
	}
	f.syncedTxDesc(card, "2026-10-01", -25000, "Old charge")
	if a := f.account(jordan, card); !a.EarlierOn.IsZero() {
		t.Fatalf("the transactions make the whole balance: %+v", a)
	}
}

func TestLoginLinkRightsAndHistory(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan, casey := f.person("Jordan"), f.person("Casey")
	a := f.manual(jordan, "Checking")
	link := accounts.AccountUpdate{LoginLink: ptr("bank.example/login")}
	f.check(f.svc.Share(f.ctx, jordan, a.ID, casey, "view"))
	if _, err := f.svc.UpdateAccount(f.ctx, casey, a.ID, link); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("view rights = %v", err)
	}
	f.check(f.svc.Share(f.ctx, jordan, a.ID, casey, "edit"))
	got, err := f.svc.UpdateAccount(f.ctx, casey, a.ID, link)
	if err != nil || got.LoginLink == nil || *got.LoginLink != "https://bank.example/login" {
		t.Fatalf("set = %+v, %v", got, err)
	}
	// The same link again writes nothing.
	f.must(f.svc.UpdateAccount(f.ctx, casey, a.ID, link))
	if n := f.scalar(`select count(*) from account_history where account_id = $1 and action = 'account.loginlink'`, a.ID); n != 1 {
		t.Fatalf("history rows = %d", n)
	}
	f.check(f.svc.RemoveAccount(f.ctx, jordan, a.ID))
	if n := f.scalar(`select count(*) from accounts where id = $1 and login_link is not null`, a.ID); n != 0 {
		t.Fatal("login page kept after remove")
	}
}
