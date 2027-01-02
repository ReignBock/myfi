package accounts_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/secret"
	"github.com/ReignBock/myfi/internal/simplefin"
)

// clock is a fake clock the tests move manually.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

func (c *clock) add(d time.Duration) { c.set(c.now().Add(d)) }

// window is one recorded accounts request.
type window struct {
	start, end time.Time
	pending    bool
}

// recorder passes requests to the default transport and records each
// accounts request's window. With fail set it answers with an error that
// holds the whole request URL and the Authorization header.
type recorder struct {
	mu      sync.Mutex
	windows []window
	fail    bool
	// during runs during each accounts request, before the Bridge answers.
	during func()
}

func (r *recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	r.mu.Lock()
	fail, during := r.fail, r.during
	if strings.HasSuffix(req.URL.Path, "/accounts") {
		q := req.URL.Query()
		w := window{pending: q.Get("pending") == "1"}
		if v, err := strconv.ParseInt(q.Get("start-date"), 10, 64); err == nil {
			w.start = time.Unix(v, 0).UTC()
		}
		if v, err := strconv.ParseInt(q.Get("end-date"), 10, 64); err == nil {
			w.end = time.Unix(v, 0).UTC()
		}
		r.windows = append(r.windows, w)
	}
	r.mu.Unlock()
	if during != nil {
		during()
	}
	if fail {
		return nil, errors.New("dial failed for " + req.URL.String() + " with " + req.Header.Get("Authorization"))
	}
	return http.DefaultTransport.RoundTrip(req)
}

func (r *recorder) all() []window {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]window{}, r.windows...)
}

// lockedBuffer is a bytes.Buffer safe for the logger to write from any
// goroutine.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// syncFixture is a fixture whose service has a movable clock, a recording
// HTTP client, and a captured log.
type syncFixture struct {
	*fixture
	clk *clock
	rec *recorder
	log *lockedBuffer
	loc *time.Location

	hasBankConn bool
}

// start is the default clock: 2026-11-15 00:00 UTC.
var start = time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC)

func newSyncFixture(t *testing.T, loc *time.Location, at time.Time) *syncFixture {
	t.Helper()
	f := &syncFixture{fixture: newFixture(t), clk: &clock{t: at}, rec: &recorder{}, log: &lockedBuffer{}, loc: loc}
	f.svc = f.syncService(f.box)
	return f
}

func (f *syncFixture) syncService(box *secret.Box) *accounts.Service {
	return accounts.NewService(f.db, box, &simplefin.Client{HTTP: &http.Client{Transport: f.rec}}, f.loc, f.clk.now).
		WithLogger(slog.New(slog.NewJSONHandler(f.log, &slog.HandlerOptions{Level: slog.LevelDebug})))
}

// connect connects who to the fake Bridge and sets the sync minute to 600
// (10:00).
func (f *syncFixture) connect(who money.PersonID) accounts.Connection {
	f.t.Helper()
	c, err := f.svc.Connect(f.ctx, who, f.bank.SetupToken())
	if err != nil {
		f.t.Fatal(err)
	}
	f.exec(`update simplefin_connections set sync_minute = 600 where id = $1`, c.ID)
	return c
}

// bankAccount adds the bank's institution once and an account to it.
func (f *syncFixture) bankAccount(id, name string, balance money.Cents) {
	f.t.Helper()
	if !f.hasBankConn {
		f.bank.AddConnection(simplefin.Connection{ID: "c1", Name: "Test Bank", OrgID: "org1"})
		f.hasBankConn = true
	}
	f.bank.AddAccount(simplefin.Account{ID: id, ConnID: "c1", Name: name, Currency: "USD", Balance: balance, BalanceDate: f.clk.now()})
}

func (f *syncFixture) syncNow(who money.PersonID, conn int64) accounts.SyncResult {
	f.t.Helper()
	r, err := f.svc.SyncNow(f.ctx, who, conn)
	if err != nil {
		f.t.Fatalf("SyncNow: %v", err)
	}
	return r
}

func (f *syncFixture) requests(kind string) int64 {
	f.t.Helper()
	return f.scalar(`select count(*) from simplefin_requests where kind = $1`, kind)
}

func (f *syncFixture) attention(who money.PersonID, kind string) []accounts.Attention {
	f.t.Helper()
	all, err := f.svc.NeedsAttention(f.ctx, who)
	if err != nil {
		f.t.Fatal(err)
	}
	var out []accounts.Attention
	for _, a := range all.Items {
		if a.Kind == kind {
			out = append(out, a)
		}
	}
	return out
}

// maxIn24h is the most simplefin_requests rows of the kinds given in any
// rolling 24 hours.
func (f *syncFixture) maxIn24h(kinds ...string) int64 {
	f.t.Helper()
	return f.scalar(`select coalesce(max(n), 0) from (
		select (select count(*) from simplefin_requests r2
			where r2.connection_id = r.connection_id and r2.kind = any($1)
			  and r2.at > r.at - interval '24 hours' and r2.at <= r.at) n
		from simplefin_requests r where r.kind = any($1)) x`, kinds)
}

func daysAgo(now time.Time, d int) time.Time { return now.AddDate(0, 0, -d) }

func TestDailySyncAtSyncMinute(t *testing.T) {
	t.Parallel()
	chicago, err := time.LoadLocation("America/Chicago")
	if err != nil {
		t.Fatal(err)
	}
	f := newSyncFixture(t, chicago, time.Date(2026, 11, 15, 9, 58, 0, 0, chicago))
	jordan := f.person("Jordan")
	f.bankAccount("a1", "Everyday Checking", 100000)
	f.bank.AddTransaction("a1", simplefin.Transaction{ID: "t1", Posted: daysAgo(f.clk.now(), 2), Amount: -1250, Description: "Coffee"})
	conn := f.connect(jordan)

	f.svc.Tick(f.ctx)
	f.clk.set(time.Date(2026, 11, 15, 9, 59, 59, 0, chicago))
	f.svc.Tick(f.ctx)
	if n := f.requests("daily"); n != 0 {
		t.Fatalf("daily before the sync minute: %d", n)
	}
	f.clk.set(time.Date(2026, 11, 15, 10, 0, 0, 0, chicago))
	f.svc.Tick(f.ctx)
	if n := f.requests("daily"); n != 1 {
		t.Fatalf("daily at the sync minute: %d", n)
	}
	if n := f.scalar(`select count(*) from transactions`); n != 1 {
		t.Fatalf("transactions = %d", n)
	}
	if n := f.scalar(`select count(*) from simplefin_connections where id = $1 and last_synced_at is not null`, conn.ID); n != 1 {
		t.Fatal("last_synced_at not set")
	}
	for _, at := range []time.Time{
		time.Date(2026, 11, 15, 10, 1, 0, 0, chicago),
		time.Date(2026, 11, 15, 23, 59, 0, 0, chicago),
		time.Date(2026, 11, 16, 9, 59, 0, 0, chicago),
	} {
		f.clk.set(at)
		f.svc.Tick(f.ctx)
		if n := f.requests("daily"); n != 1 {
			t.Fatalf("daily at %v: %d, want 1", at, n)
		}
	}
	f.clk.set(time.Date(2026, 11, 16, 10, 0, 0, 0, chicago))
	f.svc.Tick(f.ctx)
	if n := f.requests("daily"); n != 2 {
		t.Fatalf("daily on the next day: %d, want 2", n)
	}
}

func TestSyncOverlapIsIdempotent(t *testing.T) {
	t.Parallel()
	f := newSyncFixture(t, time.UTC, start)
	jordan := f.person("Jordan")
	f.bankAccount("a1", "Everyday Checking", 100000)
	f.bank.AddTransaction("a1", simplefin.Transaction{ID: "t1", Posted: daysAgo(start, 2), Amount: -1250, Description: "Coffee"})
	f.bank.AddTransaction("a1", simplefin.Transaction{ID: "t2", Posted: daysAgo(start, 10), Amount: 250000, Description: "Pay"})
	conn := f.connect(jordan)

	if r := f.syncNow(jordan, conn.ID); r.Added != 2 || r.Updated != 0 {
		t.Fatalf("first sync = %+v", r)
	}
	f.clk.add(20 * time.Minute)
	if r := f.syncNow(jordan, conn.ID); r.Added != 0 || r.Updated != 0 {
		t.Fatalf("second sync = %+v", r)
	}
	f.clk.add(24 * time.Hour)
	f.bank.AddTransaction("a1", simplefin.Transaction{ID: "t3", Posted: f.clk.now().Add(-time.Hour), Amount: -500, Description: "Lunch"})
	if r := f.syncNow(jordan, conn.ID); r.Added != 1 {
		t.Fatalf("third sync = %+v", r)
	}
	if n := f.scalar(`select count(*) from transactions`); n != 3 {
		t.Fatalf("transactions = %d, want 3", n)
	}
	// Each is stored at the time of the sync that brought it first, as its balance is.
	if n := f.scalar(`select count(*) from transactions t where exists (select 1 from account_balances b
		where b.account_id = t.account_id and b.day = (t.created_at at time zone 'UTC')::date)`); n != 3 {
		t.Fatalf("transactions stored on the day of a balance = %d, want 3", n)
	}
	ws := f.rec.all()
	if len(ws) != 3 {
		t.Fatalf("requests = %d", len(ws))
	}
	if got, want := ws[0].end.Sub(ws[0].start), 90*24*time.Hour; got != want {
		t.Fatalf("first window = %v, want %v", got, want)
	}
	for i := 1; i < len(ws); i++ {
		if want := ws[i-1].end.Add(-5 * 24 * time.Hour); !ws[i].start.Equal(want) {
			t.Fatalf("window %d starts %v, want %v (5 days before the last end)", i, ws[i].start, want)
		}
	}
}

func TestPendingReplacedByPosted(t *testing.T) {
	t.Parallel()
	f := newSyncFixture(t, time.UTC, start.Add(15*time.Hour))
	jordan := f.person("Jordan")
	f.bankAccount("a1", "Everyday Checking", 100000)
	f.bank.AddTransaction("a1", simplefin.Transaction{ID: "abc", Pending: true, Amount: -725, Description: "Grocer"})
	conn := f.connect(jordan)
	f.syncNow(jordan, conn.ID)

	var pending bool
	var on time.Time
	if err := f.db.QueryRow(f.ctx, `select pending, posted_on from transactions where simplefin_id = 'abc'`).Scan(&pending, &on); err != nil {
		t.Fatal(err)
	}
	if !pending || !on.Equal(time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("pending = %v, posted_on = %v", pending, on)
	}

	f.bank.RemoveTransaction("a1", "abc")
	f.bank.AddTransaction("a1", simplefin.Transaction{ID: "xyz", Posted: start.Add(14 * time.Hour), Amount: -725, Description: "GROCER 123"})
	f.clk.add(15 * time.Minute)
	f.syncNow(jordan, conn.ID)
	rows, err := f.db.Query(f.ctx, `select simplefin_id, pending from transactions`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id, &pending); err != nil {
			t.Fatal(err)
		}
		got = append(got, id+":"+strconv.FormatBool(pending))
	}
	if strings.Join(got, ",") != "xyz:false" {
		t.Fatalf("transactions = %v, want one posted xyz", got)
	}
}

func TestSyncNowLimits(t *testing.T) {
	t.Parallel()
	f := newSyncFixture(t, time.UTC, start)
	jordan, casey := f.person("Jordan"), f.person("Casey")
	f.bankAccount("a1", "Everyday Checking", 100000)
	conn := f.connect(jordan)

	if _, err := f.svc.SyncNow(f.ctx, casey, conn.ID); !isNotFound(err) {
		t.Fatalf("someone else's Sync now = %v", err)
	}
	if _, err := f.svc.SyncNow(f.ctx, 0, conn.ID); !isNotFound(err) {
		t.Fatalf("administrator Sync now = %v", err)
	}
	r := f.syncNow(jordan, conn.ID)
	if !r.NextAllowed.Equal(start.Add(15 * time.Minute)) {
		t.Fatalf("NextAllowed = %v", r.NextAllowed)
	}
	f.clk.add(14 * time.Minute)
	_, err := f.svc.SyncNow(f.ctx, jordan, conn.ID)
	var lim *accounts.SyncLimitError
	if !errors.As(err, &lim) || !lim.NextAllowed.Equal(start.Add(15*time.Minute)) {
		t.Fatalf("second within 15 minutes = %v", err)
	}
	if err.Error() != "Sync now is not available yet." {
		t.Fatalf("message = %q", err.Error())
	}
	for i := 2; i <= 10; i++ {
		f.clk.set(start.Add(time.Duration(i-1) * 15 * time.Minute))
		f.syncNow(jordan, conn.ID)
	}
	f.clk.set(start.Add(10 * 15 * time.Minute))
	_, err = f.svc.SyncNow(f.ctx, jordan, conn.ID)
	if !errors.As(err, &lim) || !lim.NextAllowed.Equal(start.Add(24*time.Hour)) {
		t.Fatalf("11th in a day = %v", err)
	}
	if n := f.requests("manual"); n != 10 || f.bank.Requests() != 10 {
		t.Fatalf("manual requests = %d, bank saw %d", n, f.bank.Requests())
	}
	f.clk.set(start.Add(24 * time.Hour))
	r = f.syncNow(jordan, conn.ID)
	if want := start.Add(24*time.Hour + 15*time.Minute); !r.NextAllowed.Equal(want) {
		t.Fatalf("NextAllowed after the day = %v, want %v", r.NextAllowed, want)
	}
}

// history adds a weekly transaction to account a1 from 1 to about 1092 days
// before now.
func (f *syncFixture) history(now time.Time) int {
	n := 0
	for d := 1; d <= 1092; d += 7 {
		f.bank.AddTransaction("a1", simplefin.Transaction{ID: "h" + strconv.Itoa(d), Posted: daysAgo(now, d), Amount: -1000, Description: "Weekly"})
		n++
	}
	return n
}

func TestRequestLedgerNeverExceeds24(t *testing.T) {
	t.Parallel()
	f := newSyncFixture(t, time.UTC, start)
	jordan := f.person("Jordan")
	f.bankAccount("a1", "Everyday Checking", 100000)
	want := f.history(start)
	conn := f.connect(jordan)

	manualOK := 0
	for m := 0; m <= 3*24*60; m += 5 {
		f.clk.set(start.Add(time.Duration(m) * time.Minute))
		f.svc.Tick(f.ctx)
		// Press Sync now every 10 minutes from 10:30 on the first day, far more
		// often than the limits allow.
		if m >= 630 && m%10 == 0 {
			_, err := f.svc.SyncNow(f.ctx, jordan, conn.ID)
			var lim *accounts.SyncLimitError
			switch {
			case err == nil:
				manualOK++
			case errors.As(err, &lim):
			default:
				t.Fatalf("Sync now at minute %d: %v", m, err)
			}
		}
		if got := f.maxIn24h("daily", "manual", "backfill"); got > 24 {
			t.Fatalf("minute %d: %d requests in 24 hours", m, got)
		}
	}
	if manualOK < 10 {
		t.Fatalf("Sync now succeeded %d times, want at least 10", manualOK)
	}
	if got := f.maxIn24h("backfill"); got > 12 {
		t.Fatalf("backfill requests in 24 hours = %d, want at most 12", got)
	}
	if got := f.maxIn24h("manual"); got > 10 {
		t.Fatalf("manual requests in 24 hours = %d, want at most 10", got)
	}
	if n := f.scalar(`select count(*) from simplefin_requests`); n != int64(f.bank.Requests()) {
		t.Fatalf("ledger rows = %d, bank saw %d", n, f.bank.Requests())
	}
	if n := f.scalar(`select count(*) from simplefin_connections where id = $1 and backfill_done_at is not null`, conn.ID); n != 1 {
		t.Fatal("backfill did not complete")
	}
	if n := f.scalar(`select count(*) from transactions`); n != int64(want) {
		t.Fatalf("transactions = %d, want %d", n, want)
	}
}

func TestBackfillNewestFirst(t *testing.T) {
	t.Parallel()
	// The first sync starts at noon, so its window does not start at midnight.
	noon := start.Add(12 * time.Hour)
	f := newSyncFixture(t, time.UTC, noon)
	jordan := f.person("Jordan")
	f.bankAccount("a1", "Everyday Checking", 100000)
	f.history(noon)
	conn := f.connect(jordan)
	f.exec(`update simplefin_connections set sync_minute = 1439 where id = $1`, conn.ID)
	f.syncNow(jordan, conn.ID)
	for m := 1; m <= 30; m++ {
		f.clk.set(noon.Add(time.Duration(m) * time.Minute))
		f.svc.Tick(f.ctx)
	}
	ws := f.rec.all()
	first := ws[0]
	var back []window
	for _, w := range ws[1:] {
		if w.pending {
			t.Fatalf("backfill asked for pending: %+v", w)
		}
		back = append(back, w)
	}
	if len(back) != 12 {
		t.Fatalf("backfill requests in the first 30 minutes = %d, want 12", len(back))
	}
	prev := first
	for i, w := range back {
		if w.end.Sub(w.start) != 90*24*time.Hour {
			t.Fatalf("window %d is not 90 days: %+v", i, w)
		}
		// Each window overlaps the one before by at least a day, and by
		// exactly a day once windows start at midnight.
		over := w.end.Sub(prev.start)
		if !w.start.Before(prev.start) || over < 24*time.Hour || i > 0 && over != 24*time.Hour {
			t.Fatalf("window %d %+v does not overlap %+v by one day (%v)", i, w, prev, over)
		}
		prev = w
	}
	var oldest time.Time
	if err := f.db.QueryRow(f.ctx, `select backfilled_until from simplefin_connections where id = $1`, conn.ID).Scan(&oldest); err != nil {
		t.Fatal(err)
	}
	if want := back[len(back)-1].start; !oldest.Equal(want) {
		t.Fatalf("backfilled_until = %v, want %v", oldest, want)
	}
}

func TestErrorsShownAndCleared(t *testing.T) {
	t.Parallel()
	f := newSyncFixture(t, time.UTC, start)
	jordan, casey := f.person("Jordan"), f.person("Casey")
	f.bankAccount("a1", "Everyday Checking", 100000)
	conn := f.connect(jordan)
	f.syncNow(jordan, conn.ID)
	var acct int64
	if err := f.db.QueryRow(f.ctx, `select id from accounts where simplefin_id = 'a1'`).Scan(&acct); err != nil {
		t.Fatal(err)
	}

	f.bank.AddError(simplefin.Error{Code: "con.auth", Message: "Sign in to Test Bank again.", ConnID: "c1"})
	f.bank.AddError(simplefin.Error{Code: "act.closed", Message: "This account looks closed.", ConnID: "c1", AccountID: "a1"})
	f.clk.add(15 * time.Minute)
	f.syncNow(jordan, conn.ID)
	f.clk.add(15 * time.Minute)
	f.syncNow(jordan, conn.ID)

	got := f.attention(jordan, "error")
	if len(got) != 2 {
		t.Fatalf("errors = %+v, want 2 (repeats are not duplicated)", got)
	}
	byCode := map[string]accounts.Attention{}
	for _, a := range got {
		byCode[a.Code] = a
	}
	auth, closed := byCode["con.auth"], byCode["act.closed"]
	if auth.Message != "Sign in to Test Bank again." || auth.ConnectionID == nil || *auth.ConnectionID != conn.ID || auth.AccountID != nil {
		t.Fatalf("con.auth = %+v", auth)
	}
	if closed.AccountID == nil || *closed.AccountID != acct || closed.AccountName != "Everyday Checking" {
		t.Fatalf("act.closed = %+v", closed)
	}
	if n := len(f.attention(casey, "error")); n != 0 {
		t.Fatalf("Casey sees %d of Jordan's errors", n)
	}

	f.bank.ClearErrors()
	f.clk.add(15 * time.Minute)
	f.syncNow(jordan, conn.ID)
	if got := f.attention(jordan, "error"); len(got) != 0 {
		t.Fatalf("errors after a clean sync = %+v", got)
	}
	if n := f.scalar(`select count(*) from connection_errors where cleared_at is null`); n != 0 {
		t.Fatalf("open errors = %d", n)
	}
}

func TestErrorsHoldTheWindow(t *testing.T) {
	t.Parallel()
	f := newSyncFixture(t, time.UTC, start)
	jordan := f.person("Jordan")
	f.bankAccount("a1", "Everyday Checking", 100000)
	conn := f.connect(jordan)
	f.syncNow(jordan, conn.ID)
	// A window with errors may miss transactions, so it is asked again, and
	// backfill waits until the errors clear.
	f.bank.AddError(simplefin.Error{Code: "con.auth", Message: "Sign in to Test Bank again.", ConnID: "c1"})
	f.clk.add(15 * time.Minute)
	f.syncNow(jordan, conn.ID)
	if n := f.scalar(`select count(*) from simplefin_connections where id = $1 and synced_until = $2`, conn.ID, start); n != 1 {
		t.Fatal("synced_until moved past a window with errors")
	}
	f.clk.add(time.Minute)
	f.svc.Tick(f.ctx)
	if n := f.requests("backfill"); n != 0 {
		t.Fatalf("backfill ran with open errors: %d", n)
	}
	f.bank.ClearErrors()
	f.clk.add(15 * time.Minute)
	f.syncNow(jordan, conn.ID)
	ws := f.rec.all()
	if want := start.Add(-5 * 24 * time.Hour); !ws[1].start.Equal(want) || !ws[2].start.Equal(want) {
		t.Fatalf("windows = %+v, want both to start at %v", ws[1:], want)
	}
	f.clk.add(time.Minute)
	f.svc.Tick(f.ctx)
	if n := f.requests("backfill"); n != 1 {
		t.Fatalf("backfill after the errors cleared = %d", n)
	}
}

func TestPaymentRequiredAndRevoked(t *testing.T) {
	t.Parallel()
	f := newSyncFixture(t, time.UTC, start)
	jordan := f.person("Jordan")
	f.bankAccount("a1", "Everyday Checking", 100000)
	conn := f.connect(jordan)

	f.bank.Status(http.StatusPaymentRequired)
	f.syncNow(jordan, conn.ID)
	f.bank.Status(http.StatusForbidden)
	f.clk.add(15 * time.Minute)
	f.syncNow(jordan, conn.ID)
	got := map[string]string{}
	for _, a := range f.attention(jordan, "error") {
		got[a.Code] = a.Message
	}
	want := map[string]string{
		"http.402": "SimpleFIN Bridge needs a payment. Renew your SimpleFIN Bridge subscription, then sync again.",
		"http.403": "SimpleFIN Bridge refused access. Connect again with a new setup token.",
	}
	for code, msg := range want {
		if got[code] != msg {
			t.Errorf("%s = %q, want %q", code, got[code], msg)
		}
	}
	if n := f.scalar(`select count(*) from simplefin_requests where not ok`); n != 2 {
		t.Fatalf("failed requests in the ledger = %d, want 2", n)
	}
	f.bank.Status(0)
	f.clk.add(15 * time.Minute)
	f.syncNow(jordan, conn.ID)
	if got := f.attention(jordan, "error"); len(got) != 0 {
		t.Fatalf("errors after a clean sync = %+v", got)
	}
}

func TestKeyChangedNeedsReconnect(t *testing.T) {
	t.Parallel()
	f := newSyncFixture(t, time.UTC, start)
	jordan := f.person("Jordan")
	f.bankAccount("a1", "Everyday Checking", 100000)
	conn := f.connect(jordan)
	other, err := secret.New([]byte(strings.Repeat("o", 32)))
	if err != nil {
		t.Fatal(err)
	}
	for _, box := range []*secret.Box{other, nil} {
		f.svc = f.syncService(box)
		f.syncNow(jordan, conn.ID)
		got := f.attention(jordan, "error")
		if len(got) != 1 || got[0].Code != "myfi.key" ||
			got[0].Message != "The server's encryption key changed. Connect again with a new setup token." {
			t.Fatalf("errors = %+v", got)
		}
	}
	if f.bank.Requests() != 0 {
		t.Fatalf("bank saw %d requests", f.bank.Requests())
	}
}

func TestNewAccountNeedsKindConfirm(t *testing.T) {
	t.Parallel()
	f := newSyncFixture(t, time.UTC, start)
	jordan := f.person("Jordan")
	kinds := map[string]string{
		"Everyday Checking":  "checking",
		"Rewards VISA":       "card",
		"Mastercard Plus":    "card",
		"AMEX Gold":          "card",
		"Discover It":        "card",
		"Credit Line":        "card",
		"Auto Loan":          "loan",
		"Home Mortgage":      "loan",
		"Student Loan":       "loan",
		"High Yield Savings": "savings",
		"Line of Trust":      "card", // negative balance
		"Plain":              "checking",
		// Whole words only, and savings before the card words.
		"Credit Union Share Savings": "savings",
		"Autopay Checking":           "checking",
	}
	i := 0
	for name := range kinds {
		bal := money.Cents(5000)
		if name == "Line of Trust" {
			bal = -5000
		}
		i++
		f.bankAccount("a"+strconv.Itoa(i), name, bal)
	}
	conn := f.connect(jordan)
	f.syncNow(jordan, conn.ID)

	list, err := f.svc.ListAccounts(f.ctx, jordan, accounts.ViewMine)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != len(kinds) {
		t.Fatalf("accounts = %d", len(list))
	}
	var plain accounts.Account
	for _, a := range list {
		if a.Kind != kinds[a.Name] || a.KindConfirmed || a.BankName != "Test Bank" || a.Currency != "USD" || a.Manual {
			t.Errorf("%s: %+v, want kind %s unconfirmed", a.Name, a, kinds[a.Name])
		}
		if a.Name == "Plain" {
			plain = a
		}
	}
	kindItems := f.attention(jordan, "kind")
	if n := len(kindItems); n != len(kinds) {
		t.Fatalf("kind items = %d, want %d", n, len(kinds))
	}
	if m := kindItems[0].Message; m != "Check this account's kind. myFi guessed it." {
		t.Fatalf("kind message = %q", m)
	}
	savings := "savings"
	if _, err := f.svc.UpdateAccount(f.ctx, jordan, plain.ID, accounts.AccountUpdate{Kind: &savings}); err != nil {
		t.Fatal(err)
	}
	f.clk.add(15 * time.Minute)
	f.syncNow(jordan, conn.ID)
	for _, a := range f.attention(jordan, "kind") {
		if a.AccountID != nil && *a.AccountID == plain.ID {
			t.Fatal("a confirmed kind still needs attention")
		}
	}
	got, err := f.svc.GetAccount(f.ctx, jordan, plain.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != "savings" || !got.KindConfirmed {
		t.Fatalf("a sync changed the confirmed kind: %+v", got)
	}
}

func TestDisconnectedStopsSyncing(t *testing.T) {
	t.Parallel()
	f := newSyncFixture(t, time.UTC, start)
	jordan := f.person("Jordan")
	f.bankAccount("a1", "Everyday Checking", 100000)
	conn := f.connect(jordan)
	f.syncNow(jordan, conn.ID)
	if err := f.svc.Disconnect(f.ctx, jordan, conn.ID); err != nil {
		t.Fatal(err)
	}
	before := f.bank.Requests()
	for m := 0; m <= 2*24*60; m += 30 {
		f.clk.set(start.Add(time.Duration(m) * time.Minute))
		f.svc.Tick(f.ctx)
	}
	if f.bank.Requests() != before {
		t.Fatalf("a disconnected connection synced: %d requests", f.bank.Requests()-before)
	}
	if _, err := f.svc.SyncNow(f.ctx, jordan, conn.ID); conflictReason(err) == "" {
		t.Fatalf("Sync now on a disconnected connection = %v", err)
	}
	got := f.attention(jordan, "disconnected")
	if len(got) != 1 || got[0].ConnectionID == nil || *got[0].ConnectionID != conn.ID || got[0].Message == "" {
		t.Fatalf("disconnected items = %+v", got)
	}
	list, err := f.svc.ListAccounts(f.ctx, jordan, accounts.ViewMine)
	if err != nil || len(list) != 1 {
		t.Fatalf("accounts after disconnect = %v, %v", list, err)
	}
}

func TestAccessRemovedStopsSyncing(t *testing.T) {
	t.Parallel()
	f := newSyncFixture(t, time.UTC, start)
	jordan, casey := f.person("Jordan"), f.person("Casey")
	f.bankAccount("a1", "Everyday Checking", 100000)
	conn := f.connect(jordan)
	f.syncNow(jordan, conn.ID)
	var acct int64
	if err := f.db.QueryRow(f.ctx, `select id from accounts where simplefin_id = 'a1'`).Scan(&acct); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Share(f.ctx, jordan, acct, casey, "view"); err != nil {
		t.Fatal(err)
	}
	f.exec(`update people set access_removed_at = now() where id = $1`, int64(jordan))
	before := f.bank.Requests()
	for m := 0; m <= 2*24*60; m += 30 {
		f.clk.set(start.Add(time.Duration(m) * time.Minute))
		f.svc.Tick(f.ctx)
	}
	if f.bank.Requests() != before {
		t.Fatalf("a removed person's connection synced: %d requests", f.bank.Requests()-before)
	}
	if _, err := f.svc.SyncNow(f.ctx, jordan, conn.ID); conflictReason(err) == "" || f.bank.Requests() != before {
		t.Fatalf("Sync now after access was removed = %v", err)
	}
	if _, err := f.svc.GetAccount(f.ctx, casey, acct); err != nil {
		t.Fatalf("Casey lost the shared account: %v", err)
	}
}

func TestSyncNowWhileRunning(t *testing.T) {
	t.Parallel()
	f := newSyncFixture(t, time.UTC, start)
	jordan := f.person("Jordan")
	f.bankAccount("a1", "Everyday Checking", 100000)
	conn := f.connect(jordan)
	held, err := f.db.Acquire(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	if _, err := held.Exec(f.ctx, `select pg_advisory_lock($1, $2::int)`, accounts.SyncLockNamespace, conn.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.SyncNow(f.ctx, jordan, conn.ID); conflictReason(err) != "A sync is already running." {
		t.Fatalf("Sync now while another sync runs = %v", err)
	}
	f.clk.set(start.Add(10 * time.Hour))
	f.svc.Tick(f.ctx)
	if f.bank.Requests() != 0 {
		t.Fatalf("a locked connection synced: %d", f.bank.Requests())
	}
	if _, err := held.Exec(f.ctx, `select pg_advisory_unlock($1, $2::int)`, accounts.SyncLockNamespace, conn.ID); err != nil {
		t.Fatal(err)
	}
	f.syncNow(jordan, conn.ID)
}

func TestRemovedAccountNotRecreated(t *testing.T) {
	t.Parallel()
	f := newSyncFixture(t, time.UTC, start)
	jordan := f.person("Jordan")
	f.bankAccount("a1", "Everyday Checking", 100000)
	f.bank.AddTransaction("a1", simplefin.Transaction{ID: "t1", Posted: daysAgo(start, 2), Amount: -1250, Description: "Coffee"})
	f.bank.AddTransaction("a1", simplefin.Transaction{ID: "p1", Pending: true, Amount: -300, Description: "Snack"})
	f.bank.AddError(simplefin.Error{Code: "act.closed", Message: "Closed.", ConnID: "c1", AccountID: "a1"})
	conn := f.connect(jordan)
	f.syncNow(jordan, conn.ID)
	var acct int64
	if err := f.db.QueryRow(f.ctx, `select id from accounts where simplefin_id = 'a1'`).Scan(&acct); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.RemoveAccount(f.ctx, jordan, acct); err != nil {
		t.Fatal(err)
	}
	f.clk.add(15 * time.Minute)
	f.syncNow(jordan, conn.ID)
	if n := f.scalar(`select count(*) from accounts`); n != 1 {
		t.Fatalf("accounts = %d, want the tombstone only", n)
	}
	for _, q := range []string{
		`select count(*) from transactions`,
		`select count(*) from account_balances`,
		`select count(*) from connection_errors where account_id is not null`,
	} {
		if n := f.scalar(q); n != 0 {
			t.Fatalf("%s = %d after the account was removed", q, n)
		}
	}
	if got, _ := f.svc.NeedsAttention(f.ctx, jordan); len(got.Items) != 0 {
		t.Fatalf("attention = %+v", got)
	}
	// The removed account's error does not hold the window or backfill.
	if n := f.scalar(`select count(*) from simplefin_connections where id = $1 and synced_until = $2`, conn.ID, f.clk.now()); n != 1 {
		t.Fatal("an error about a removed account held synced_until")
	}
	f.clk.add(time.Minute)
	f.svc.Tick(f.ctx)
	if n := f.requests("backfill"); n != 1 {
		t.Fatalf("backfill requests = %d, want 1", n)
	}
}

func TestBalancePerDay(t *testing.T) {
	t.Parallel()
	f := newSyncFixture(t, time.UTC, start.Add(8*time.Hour))
	jordan := f.person("Jordan")
	f.bankAccount("a1", "Everyday Checking", 100000)
	conn := f.connect(jordan)
	f.syncNow(jordan, conn.ID)
	f.bank.SetBalance("a1", 90000)
	f.clk.add(time.Hour)
	f.syncNow(jordan, conn.ID)
	f.bank.SetBalance("a1", 80000)
	f.clk.add(24 * time.Hour)
	f.syncNow(jordan, conn.ID)
	rows, err := f.db.Query(f.ctx, `select day, balance_cents from account_balances order by day`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var day time.Time
		var bal int64
		if err := rows.Scan(&day, &bal); err != nil {
			t.Fatal(err)
		}
		got = append(got, day.Format("2006-01-02")+"="+strconv.FormatInt(bal, 10))
	}
	if want := "2026-11-15=90000,2026-11-16=80000"; strings.Join(got, ",") != want {
		t.Fatalf("balances = %v, want %s", got, want)
	}
}

func TestLongWindowFillsGapNewestFirst(t *testing.T) {
	t.Parallel()
	f := newSyncFixture(t, time.UTC, start)
	jordan := f.person("Jordan")
	f.bankAccount("a1", "Everyday Checking", 100000)
	for _, d := range []int{3, 100, 200, 280} {
		f.bank.AddTransaction("a1", simplefin.Transaction{ID: "g" + strconv.Itoa(d), Posted: daysAgo(start, d), Amount: -100, Description: "Old"})
	}
	conn := f.connect(jordan)
	// The connection last synced 250 days ago, and backfill had finished.
	f.exec(`update simplefin_connections set synced_until = $2, last_synced_at = $2, backfilled_until = '2020-01-01', backfill_done_at = $2
		where id = $1`, conn.ID, daysAgo(start, 250))
	f.syncNow(jordan, conn.ID)
	ws := f.rec.all()
	if len(ws) != 1 || ws[0].end.Sub(ws[0].start) != 90*24*time.Hour || !ws[0].end.Equal(start) {
		t.Fatalf("Sync now windows = %+v, want the newest 90 days", ws)
	}
	for m := 1; m <= 5; m++ {
		f.clk.set(start.Add(time.Duration(m) * time.Minute))
		f.svc.Tick(f.ctx)
	}
	ws = f.rec.all()
	if len(ws) != 3 {
		t.Fatalf("requests = %d, want 1 + 2 gap windows", len(ws))
	}
	gapStart := daysAgo(start, 255)
	// Each gap window overlaps the newer one by a day.
	if !ws[1].end.Equal(ws[0].start.Add(24*time.Hour)) || !ws[2].end.Equal(ws[1].start.Add(24*time.Hour)) || !ws[2].start.Equal(gapStart) {
		t.Fatalf("gap windows = %+v, want newest first down to %v", ws[1:], gapStart)
	}
	if n := f.scalar(`select count(*) from transactions`); n != 3 {
		t.Fatalf("transactions = %d, want 3 (the one 280 days ago is before the gap)", n)
	}
	if n := f.scalar(`select count(*) from simplefin_connections where id = $1 and gap_from is null and gap_until is null`, conn.ID); n != 1 {
		t.Fatal("gap not closed")
	}
}

func TestLogsNeverContainAccessURL(t *testing.T) {
	t.Parallel()
	f := newSyncFixture(t, time.UTC, start)
	jordan := f.person("Jordan")
	f.bankAccount("a1", "Everyday Checking", 100000)
	token := f.bank.SetupToken()
	conn, err := f.svc.Connect(f.ctx, jordan, token)
	if err != nil {
		t.Fatal(err)
	}
	f.exec(`update simplefin_connections set sync_minute = 600 where id = $1`, conn.ID)

	f.bank.AddError(simplefin.Error{Code: "con.auth", Message: "Sign in again.", ConnID: "c1"})
	f.syncNow(jordan, conn.ID)
	f.bank.Status(http.StatusForbidden)
	f.clk.set(start.Add(10 * time.Hour))
	f.svc.Tick(f.ctx)
	f.bank.Status(0)
	f.rec.mu.Lock()
	f.rec.fail = true
	f.rec.mu.Unlock()
	f.clk.add(time.Hour)
	f.syncNow(jordan, conn.ID)

	logs := f.log.String()
	if !strings.Contains(logs, "con.auth") || !strings.Contains(logs, "network") {
		t.Fatalf("logs do not show the sync outcomes:\n%s", logs)
	}
	auth := base64.StdEncoding.EncodeToString([]byte("bridge-user:bridge-pass"))
	var messages []string
	for _, a := range f.attention(jordan, "error") {
		messages = append(messages, a.Message)
	}
	for _, where := range []string{logs, strings.Join(messages, "\n")} {
		for _, secretText := range []string{f.bank.AccessURL(), "bridge-user", "bridge-pass", auth, token, "/simplefin"} {
			if strings.Contains(where, secretText) {
				t.Fatalf("%q leaked:\n%s", secretText, where)
			}
		}
	}
}

func TestSyncsUseOneConnectionEach(t *testing.T) {
	t.Parallel()
	f := newSyncFixture(t, time.UTC, start)
	f.bankAccount("a1", "Everyday Checking", 100000)
	var who []money.PersonID
	var conns []int64
	for _, name := range []string{"Jordan", "Casey", "Riley"} {
		p := f.person(name)
		who = append(who, p)
		conns = append(conns, f.connect(p).ID)
	}
	cfg := f.db.Config().Copy()
	cfg.MaxConns = 2
	small, err := pgxpool.NewWithConfig(f.ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer small.Close()
	svc := accounts.NewService(small, f.box, &simplefin.Client{HTTP: &http.Client{Transport: f.rec}}, time.UTC, f.clk.now)

	// Each request waits until two syncs are in flight (or two seconds pass),
	// so two syncs hold their connections at once.
	var mu sync.Mutex
	inFlight := 0
	f.rec.during = func() {
		mu.Lock()
		inFlight++
		mu.Unlock()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			mu.Lock()
			n := inFlight
			mu.Unlock()
			if n >= 2 {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	ctx, cancel := context.WithTimeout(f.ctx, 20*time.Second)
	defer cancel()
	errs := make(chan error, len(conns))
	for i := range conns {
		go func() {
			_, err := svc.SyncNow(ctx, who[i], conns[i])
			errs <- err
		}()
	}
	for range conns {
		if err := <-errs; err != nil {
			t.Fatalf("Sync now with a 2-connection pool: %v", err)
		}
	}
	if n := f.scalar(`select count(*) from accounts`); n != 3 {
		t.Fatalf("accounts = %d, want one per connection", n)
	}
}

func TestApplyStopsWhenStoppedMidSync(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		stop func(f *syncFixture, who money.PersonID, conn int64)
	}{
		{"disconnected", func(f *syncFixture, who money.PersonID, conn int64) {
			if err := f.svc.Disconnect(f.ctx, who, conn); err != nil {
				f.t.Error(err)
			}
		}},
		{"access removed", func(f *syncFixture, who money.PersonID, _ int64) {
			if _, err := f.db.Exec(f.ctx, `update people set access_removed_at = now() where id = $1`, int64(who)); err != nil {
				f.t.Error(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSyncFixture(t, time.UTC, start)
			jordan := f.person("Jordan")
			f.bankAccount("a1", "Everyday Checking", 100000)
			f.bank.AddTransaction("a1", simplefin.Transaction{ID: "t1", Posted: daysAgo(start, 2), Amount: -1250, Description: "Coffee"})
			conn := f.connect(jordan)
			f.rec.during = func() { tc.stop(f, jordan, conn.ID) }
			if _, err := f.svc.SyncNow(f.ctx, jordan, conn.ID); conflictReason(err) == "" {
				t.Fatalf("Sync now = %v, want a conflict", err)
			}
			for _, q := range []string{
				`select count(*) from accounts`,
				`select count(*) from transactions`,
				`select count(*) from account_balances`,
				`select count(*) from simplefin_connections where synced_until is not null or last_synced_at is not null`,
			} {
				if n := f.scalar(q); n != 0 {
					t.Fatalf("%s = %d: a stopped sync wrote", q, n)
				}
			}
		})
	}
}

func TestPendingKeptForAccountsMissingFromResponse(t *testing.T) {
	t.Parallel()
	f := newSyncFixture(t, time.UTC, start)
	jordan := f.person("Jordan")
	f.bankAccount("a1", "Everyday Checking", 100000)
	f.bankAccount("a2", "Rainy Day Savings", 50000)
	f.bank.AddTransaction("a1", simplefin.Transaction{ID: "p1", Pending: true, Amount: -300, Description: "Snack"})
	f.bank.AddTransaction("a2", simplefin.Transaction{ID: "p2", Pending: true, Amount: 1000, Description: "Transfer"})
	conn := f.connect(jordan)
	f.syncNow(jordan, conn.ID)
	f.bank.RemoveAccount("a2")
	f.clk.add(15 * time.Minute)
	f.syncNow(jordan, conn.ID)
	if n := f.scalar(`select count(*) from transactions where pending and simplefin_id in ('p1', 'p2')`); n != 2 {
		t.Fatalf("pending rows = %d, want 2 (an account missing from the response keeps its own)", n)
	}
}

func TestNoMoreDataNotShown(t *testing.T) {
	t.Parallel()
	f := newSyncFixture(t, time.UTC, start)
	jordan := f.person("Jordan")
	f.bankAccount("a1", "Everyday Checking", 100000)
	f.bank.AddError(simplefin.Error{Code: "act.missingdata", Message: "No more data.", ConnID: "c1", AccountID: "a1"})
	conn := f.connect(jordan)
	f.syncNow(jordan, conn.ID)
	f.clk.add(time.Minute)
	f.svc.Tick(f.ctx)
	if got := f.attention(jordan, "error"); len(got) != 0 {
		t.Fatalf("errors = %+v, want none for act.missingdata", got)
	}
	if n := f.scalar(`select count(*) from connection_errors`); n != 0 {
		t.Fatalf("connection_errors = %d", n)
	}
	if n := f.scalar(`select count(*) from simplefin_connections where id = $1 and backfill_done_at is not null`, conn.ID); n != 1 {
		t.Fatal("act.missingdata on every account did not end backfill")
	}
}

func TestOpenErrorNotRewritten(t *testing.T) {
	t.Parallel()
	f := newSyncFixture(t, time.UTC, start)
	jordan := f.person("Jordan")
	f.bankAccount("a1", "Everyday Checking", 100000)
	conn := f.connect(jordan)
	xmins := func() string {
		var s string
		if err := f.db.QueryRow(f.ctx, `select coalesce(string_agg(xmin::text, ',' order by id), '') from connection_errors`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}

	f.bank.AddError(simplefin.Error{Code: "con.auth", Message: "Sign in again.", ConnID: "c1"})
	f.syncNow(jordan, conn.ID)
	before := xmins()
	f.clk.add(15 * time.Minute)
	f.syncNow(jordan, conn.ID)
	if after := xmins(); after != before {
		t.Fatalf("a repeated SimpleFIN error was rewritten: %s, then %s", before, after)
	}

	f.bank.ClearErrors()
	other, err := secret.New([]byte(strings.Repeat("o", 32)))
	if err != nil {
		t.Fatal(err)
	}
	f.svc = f.syncService(other)
	f.clk.set(start.Add(10 * time.Hour))
	f.svc.Tick(f.ctx)
	before = xmins()
	for m := 1; m <= 3; m++ {
		f.clk.add(time.Minute)
		f.svc.Tick(f.ctx)
	}
	if after := xmins(); after != before {
		t.Fatalf("a repeated key error was rewritten every tick: %s, then %s", before, after)
	}
}

func TestLastSyncedPerAccount(t *testing.T) {
	t.Parallel()
	f := newSyncFixture(t, time.UTC, start.Add(8*time.Hour))
	jordan := f.person("Jordan")
	f.bankAccount("a1", "Everyday Checking", 100000)
	f.bankAccount("a2", "Rainy Day Savings", 50000)
	conn := f.connect(jordan)
	first := f.clk.now()
	f.syncNow(jordan, conn.ID)
	ids := map[string]int64{}
	for _, sf := range []string{"a1", "a2"} {
		ids[sf] = f.scalar(`select id from accounts where simplefin_id = $1`, sf)
	}

	f.bank.AddError(simplefin.Error{Code: "con.auth", Message: "Sign in again.", ConnID: "c1", AccountID: "a1"})
	f.bank.SetBalance("a1", 1)
	f.bank.SetBalance("a2", 2)
	f.clk.add(24 * time.Hour)
	f.syncNow(jordan, conn.ID)

	last := func(sf string) time.Time {
		a, err := f.svc.GetAccount(f.ctx, jordan, ids[sf])
		if err != nil || a.LastSyncedAt == nil {
			t.Fatalf("%s: %+v, %v", sf, a, err)
		}
		return *a.LastSyncedAt
	}
	if got := last("a1"); !got.Equal(first) {
		t.Fatalf("a1 with an error: LastSyncedAt = %v, want %v", got, first)
	}
	if got := last("a2"); !got.Equal(f.clk.now()) {
		t.Fatalf("a2: LastSyncedAt = %v, want %v", got, f.clk.now())
	}
	if n := f.scalar(`select count(*) from account_balances where account_id = $1`, ids["a1"]); n != 1 {
		t.Fatalf("a1 balance rows = %d, want 1 (none for the day with an error)", n)
	}
	if n := f.scalar(`select count(*) from account_balances where account_id = $1 and balance_cents = 2`, ids["a2"]); n != 1 {
		t.Fatalf("a2 balance rows for the new day = %d, want 1", n)
	}
}

func TestFailedDailyRetriesOnce(t *testing.T) {
	t.Parallel()
	f := newSyncFixture(t, time.UTC, start)
	jordan := f.person("Jordan")
	f.bankAccount("a1", "Everyday Checking", 100000)
	f.connect(jordan)
	f.bank.Status(http.StatusInternalServerError)
	for _, step := range []struct {
		at   time.Duration
		want int64
	}{
		{10 * time.Hour, 1},
		{10*time.Hour + 59*time.Minute, 1},
		{11 * time.Hour, 2},
		{12 * time.Hour, 2},
		{20 * time.Hour, 2},
	} {
		f.clk.set(start.Add(step.at))
		f.svc.Tick(f.ctx)
		if n := f.requests("daily"); n != step.want {
			t.Fatalf("at %v: daily requests = %d, want %d", step.at, n, step.want)
		}
	}
}

func TestBackfillCountsOnlyInWindow(t *testing.T) {
	t.Parallel()
	f := newSyncFixture(t, time.UTC, start)
	jordan := f.person("Jordan")
	f.bankAccount("a1", "Everyday Checking", 100000)
	f.bank.AddTransaction("a1", simplefin.Transaction{ID: "t1", Posted: daysAgo(start, 2), Amount: -1250, Description: "Coffee"})
	f.bank.IgnoreDates()
	conn := f.connect(jordan)
	f.syncNow(jordan, conn.ID)
	for m := 1; m <= 3; m++ {
		f.clk.set(start.Add(time.Duration(m) * time.Minute))
		f.svc.Tick(f.ctx)
	}
	if n := f.requests("backfill"); n != 2 {
		t.Fatalf("backfill requests = %d, want 2 (a transaction outside the window is not history)", n)
	}
	if n := f.scalar(`select count(*) from simplefin_connections where id = $1 and backfill_done_at is not null`, conn.ID); n != 1 {
		t.Fatal("backfill did not end")
	}
}

func TestPostedDates(t *testing.T) {
	t.Parallel()
	chicago, err := time.LoadLocation("America/Chicago")
	if err != nil {
		t.Fatal(err)
	}
	f := newSyncFixture(t, chicago, start)
	jordan := f.person("Jordan")
	f.bankAccount("a1", "Everyday Checking", 100000)
	want := map[string]string{}
	for id, tc := range map[string]struct {
		posted time.Time
		day    string
	}{
		"midnight": {time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC), "2026-11-10"}, // a date
		"evening":  {time.Date(2026, 11, 10, 3, 0, 0, 0, time.UTC), "2026-11-09"}, // 21:00 in Chicago
		"midday":   {time.Date(2026, 11, 10, 18, 0, 0, 0, time.UTC), "2026-11-10"},
	} {
		f.bank.AddTransaction("a1", simplefin.Transaction{ID: id, Posted: tc.posted, Amount: -100, Description: id})
		want[id] = tc.day
	}
	conn := f.connect(jordan)
	f.syncNow(jordan, conn.ID)
	for id, day := range want {
		var on time.Time
		if err := f.db.QueryRow(f.ctx, `select posted_on from transactions where simplefin_id = $1`, id).Scan(&on); err != nil {
			t.Fatal(err)
		}
		if on.Format("2006-01-02") != day {
			t.Errorf("%s: posted_on = %s, want %s", id, on.Format("2006-01-02"), day)
		}
	}
}

func TestAccessRemovalSerializesWithApply(t *testing.T) {
	t.Parallel()
	f := newSyncFixture(t, time.UTC, start)
	jordan := f.person("Jordan")
	f.bankAccount("a1", "Everyday Checking", 100000)
	conn := f.connect(jordan)
	ctx, cancel := context.WithTimeout(f.ctx, 20*time.Second)
	defer cancel()

	// While the request runs, an administrator starts removing Jordan's
	// access and has not committed yet. It commits once a sync waits on a
	// lock, or after five seconds.
	done := make(chan error, 1)
	f.rec.during = func() {
		f.rec.during = nil
		tx, err := f.db.Begin(ctx)
		if err != nil {
			done <- err
			return
		}
		if _, err := tx.Exec(ctx, `update people set access_removed_at = now() where id = $1`, int64(jordan)); err != nil {
			done <- err
			return
		}
		go func() {
			deadline := time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) {
				var waiting bool
				if err := f.db.QueryRow(ctx, `select exists (select 1 from pg_stat_activity
					where datname = current_database() and wait_event_type = 'Lock')`).Scan(&waiting); err != nil {
					done <- err
					return
				}
				if waiting {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			done <- tx.Commit(ctx)
		}()
	}
	_, err := f.svc.SyncNow(ctx, jordan, conn.ID)
	if cerr := <-done; cerr != nil {
		t.Fatal(cerr)
	}
	if conflictReason(err) == "" {
		t.Fatalf("Sync now = %v, want a conflict: access was removed before the sync wrote", err)
	}
	if n := f.scalar(`select count(*) from accounts`); n != 0 {
		t.Fatalf("accounts = %d: the sync wrote after access was removed", n)
	}
}

// TestSyncKeepsBankSite: a sync fills the bank's website on an account made
// before SimpleFIN sent one, and a saved login page stays.
func TestSyncKeepsBankSite(t *testing.T) {
	t.Parallel()
	f := newSyncFixture(t, time.UTC, time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC))
	jordan := f.person("Jordan")
	f.bank.AddConnection(simplefin.Connection{ID: "c1", Name: "Test Bank", OrgID: "org1", OrgURL: "http://bank.example"})
	f.hasBankConn = true
	f.bankAccount("a1", "Checking", 5000)
	conn := f.connect(jordan)
	f.syncNow(jordan, conn.ID)
	f.exec(`update accounts set bank_site = null, login_link = 'https://bank.example/login'`)
	f.clk.add(15 * time.Minute)
	f.syncNow(jordan, conn.ID)
	list, err := f.svc.ListAccounts(f.ctx, jordan, accounts.ViewMine)
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if a := list[0]; a.BankSite == nil || *a.BankSite != "https://bank.example" || a.LoginLink == nil {
		t.Fatalf("account = %+v", a)
	}
}
