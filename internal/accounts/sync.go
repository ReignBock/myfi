package accounts

// Sync reads each SimpleFIN connection: once a day at its sync minute, when
// its owner presses Sync now, and back through history one window per
// scheduler tick. Every request to the Bridge is a row in simplefin_requests,
// and every request first checks that ledger:
//
//   - at most 24 requests per connection in any 24 hours;
//   - Sync now at most every 15 minutes and 10 times in 24 hours;
//   - backfill at most 12 times in 24 hours.
//
// So daily (1) + Sync now (10) + backfill (12) fit under 24 with room to spare.
//
// One sync per connection runs at a time, across servers: each holds a
// PostgreSQL advisory lock on the connection ID. Each response is applied in
// one transaction that locks the connection row, then the connection's
// account rows in ID order, before it writes transactions or balances.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/simplefin"
)

const (
	// syncLockNamespace is the first key of a connection's advisory lock; the
	// connection ID is the second.
	syncLockNamespace int32 = 0x5346

	day           = 24 * time.Hour
	maxWindow     = 90 * day // the longest window one request may ask for
	overlap       = 5 * day  // each window starts this long before the last one ended
	ledgerLimit   = 24       // requests per connection in 24 hours
	manualLimit   = 10       // Sync now requests in 24 hours
	manualSpacing = 15 * time.Minute
	backfillLimit = 12        // backfill requests in 24 hours
	emptyToStop   = 2         // consecutive empty backfill windows that end backfill
	retryAfter    = time.Hour // wait before the one retry of a failed daily sync
)

// The sync kinds, as stored in simplefin_requests.kind.
const (
	syncDaily    = "daily"
	syncManual   = "manual"
	syncBackfill = "backfill"
)

// Error codes myFi adds to SimpleFIN's own.
const (
	codePayment = "http.402"
	codeRevoked = "http.403"
	codeKey     = "myfi.key"
	codeNetwork = "network"
	// codeNoMoreData is SimpleFIN's answer for a window before the bank's
	// history. It ends backfill and is never stored or shown.
	codeNoMoreData = "act.missingdata"
)

var plainMessages = map[string]string{
	codePayment: "SimpleFIN Bridge needs a payment. Renew your SimpleFIN Bridge subscription, then sync again.",
	codeRevoked: "SimpleFIN Bridge refused access. Connect again with a new setup token.",
	codeKey:     "The server's encryption key changed. Connect again with a new setup token.",
	codeNetwork: "myFi could not reach SimpleFIN Bridge or could not read its answer. It tries again at the next sync.",
}

var (
	errBusy       = errors.New("a sync of this connection is already running")
	errStopped    = errors.New("connection is disconnected or its owner has no access")
	errLedgerFull = errors.New("request ledger allows no request now")
)

// SyncResult is what one Sync now did. NextAllowed is when Sync now may next
// be used. Added and Updated count transactions.
type SyncResult struct {
	NextAllowed    time.Time
	Added, Updated int
}

// SyncLimitError means Sync now is not allowed yet. NextAllowed says when.
type SyncLimitError struct {
	NextAllowed time.Time
}

func (e *SyncLimitError) Error() string { return "Sync now is not available yet." }

// Attention is one item under Needs attention. Kind is "error" (an open
// SimpleFIN or myFi error, with Code and Message), "kind" (a synced account
// whose kind is not confirmed), "disconnected" (a disconnected connection
// that still has accounts), "promotion" (a 0% promotion's warning),
// "shortfall" (savings short of the 0% payoffs), or "rate" (a savings
// account's rate warning).
//
// A promotion warning has AccountID and AccountName of the account, PromotionID
// for a promotion inside a card (nil for a promotion account), and the
// promotion's name in Message. Amount is what to pay: the payoff amount, or the
// remaining balance once PayoffOn has passed or without one. AmountUnknown
// means the promotion has neither a balance nor a purchase amount, so Amount is
// 0 and not known. Predicted means Amount is an estimate. BackInterest is the
// estimate, nil without a purchase amount. Ended means EndOn has passed. At is
// the day the warning started. SavingsChecked is true when the coverage check
// ran and knows the payoff's amount; SavingsShort is then what the savings lack
// for it, 0 when they cover it.
//
// The shortfall warning names the first short payoff: AccountID, AccountName,
// PromotionID and Message (the promotion's name) as in a promotion warning,
// Amount its short, PayoffOn and At its date, and Predicted when its result is
// predicted. TotalShort adds the shorts of all ShortCount short payoffs;
// TotalShortPredicted is true when it rests on a predicted figure
// (Coverage.TotalShortPredicted). SavingsAccountID is the first savings account
// counted, which shows the coverage list.
//
// A rate warning has AccountID and AccountName of the savings account,
// TransactionID and InterestOn of the newest interest payment, the implied and
// typed APYs, and RateFrom, the day after the previous payment. At is
// InterestOn. CanEdit is true when the actor has edit rights on the account, so
// may update the rate.
//
// Level is LevelAlert or LevelWarning (setLevels). The kinds of review.go
// name what waits for an answer on another screen; only people with edit
// rights get them. Name is what it is about: a charge, pay, or a card's
// promotion. On is its date: when it was due, or when it posted. "due" is a
// past amount due with Amount left to pay and Payoff as in Due;
// "difference" a matched charge of Amount against Expected; "predictions"
// has Count balances to confirm; "details" is an account without details.
// "latePay" and "link" wait on the finance day Panel ("mine", or the
// members' IDs joined by "-"). "bill" is an overdue due date of BillID with
// Amount to pay, which ScheduledOn tells from the bill's others. A private one
// has the account it is paid from when the actor sees it. One that GroupID
// splits has EntryID, its split entry, once it is made.
type Attention struct {
	Kind          string
	Level         string
	ConnectionID  *int64
	AccountID     *int64
	AccountName   string
	Code, Message string
	At            time.Time

	PromotionID     *int64
	Amount, Overdue money.Cents
	AmountUnknown   bool
	Predicted       bool
	PayoffOn, EndOn *time.Time
	BackInterest    *money.Cents
	Ended           bool

	TransactionID        *int64
	InterestOn, RateFrom *time.Time
	ImpliedBP, TypedBP   money.RateBP
	CanEdit              bool

	TotalShort          money.Cents
	ShortCount          int
	TotalShortPredicted bool
	SavingsAccountID    *int64
	SavingsChecked      bool
	SavingsShort        money.Cents

	Name string
	On   *time.Time
	// OverdueSince is that of an amount due (Due.OverdueSince).
	OverdueSince *time.Time
	Expected     money.Cents
	// Currency is that of Amount, Expected and BackInterest, for the kinds about a
	// promotion, an amount due, a bill, pay or a transaction.
	Currency string
	Payoff   bool
	Count    int
	Panel    string

	BillID, GroupID, EntryID *int64
	ScheduledOn              *time.Time
}

// KindAttentionPromotion is the Attention kind of a promotion warning.
const KindAttentionPromotion = "promotion"

// WithLogger sets the logger for background work and returns s. Until then
// the service logs to slog.Default().
func (s *Service) WithLogger(l *slog.Logger) *Service {
	s.log = l
	return s
}

// SyncNow syncs the actor's own connection at once, over the same window as
// the daily sync. Someone else's connection gives ErrNotFound. Limits give a
// *SyncLimitError; a disconnected connection or a sync already running give a
// ConflictError. A problem SimpleFIN reports is not an error here: it shows
// under Needs attention.
func (s *Service) SyncNow(ctx context.Context, actor money.PersonID, connID int64) (SyncResult, error) {
	if err := requirePerson(ctx, s.db, actor); err != nil {
		return SyncResult{}, err
	}
	var owner int64
	var disconnected bool
	err := s.db.QueryRow(ctx, `select person_id, disconnected_at is not null from simplefin_connections where id = $1`, connID).
		Scan(&owner, &disconnected)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && owner != int64(actor) {
		return SyncResult{}, ErrNotFound
	}
	if err != nil {
		return SyncResult{}, fmt.Errorf("find connection %d: %w", connID, err)
	}
	if disconnected {
		return SyncResult{}, &ConflictError{Reason: "This connection is disconnected. Connect again to sync it."}
	}
	res, err := s.runSync(ctx, connID, syncManual)
	switch {
	case errors.Is(err, errBusy):
		return SyncResult{}, &ConflictError{Reason: "A sync is already running."}
	case errors.Is(err, errStopped):
		return SyncResult{}, &ConflictError{Reason: "This connection is disconnected. Connect again to sync it."}
	case err != nil:
		return SyncResult{}, err
	}
	return res, nil
}

// RunScheduler ticks now and then every tick until ctx ends. Each tick runs
// the daily sync of every connection that is due, and one backfill request
// for each connection that has history left to read. The first tick of each
// day, and of the run, also finishes the corrections that were left undone
// (FollowCorrections).
func (s *Service) RunScheduler(ctx context.Context, tick time.Duration) {
	t := time.NewTicker(tick)
	defer t.Stop()
	var followedOn time.Time
	for {
		if today := s.today(); !today.Equal(followedOn) {
			followedOn = today
			s.FollowCorrections(ctx)
		}
		s.tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// tick runs one scheduler step over every open connection whose owner still
// has access.
func (s *Service) tick(ctx context.Context) {
	rows, err := s.db.Query(ctx, `select c.id from simplefin_connections c join people p on p.id = c.person_id
		where c.disconnected_at is null and p.access_removed_at is null order by c.id`)
	if err != nil {
		if ctx.Err() == nil {
			s.log.LogAttrs(ctx, slog.LevelError, "list connections to sync", slog.Any("error", err))
		}
		return
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		if ctx.Err() == nil {
			s.log.LogAttrs(ctx, slog.LevelError, "list connections to sync", slog.Any("error", err))
		}
		return
	}
	for _, id := range ids {
		for _, kind := range []string{syncDaily, syncBackfill} {
			if ctx.Err() != nil {
				return
			}
			err := s.syncOnce(ctx, id, kind)
			switch {
			case err == nil, errors.Is(err, errStopped), errors.Is(err, errLedgerFull):
			case errors.Is(err, errBusy):
				s.log.LogAttrs(ctx, slog.LevelDebug, "bank sync skipped: already running",
					slog.Int64("connection_id", id), slog.String("kind", kind))
			case ctx.Err() == nil:
				s.log.LogAttrs(ctx, slog.LevelError, "bank sync failed",
					slog.Int64("connection_id", id), slog.String("kind", kind), slog.Any("error", err))
			}
		}
	}
}

// syncOnce runs one sync of a kind: daily (only when due), manual, or
// backfill (one request at most). It returns errBusy when another sync of
// the connection runs, errStopped when the connection must not sync, and
// errLedgerFull when the ledger refuses a daily or backfill request.
func (s *Service) syncOnce(ctx context.Context, connID int64, kind string) error {
	_, err := s.runSync(ctx, connID, kind)
	return err
}

// runSync runs one sync under the connection's lock. After a response was
// stored, and once the lock and its pool connection are released, the manually added
// sides of transfers, the payments of cards, loans and promotions, and those of private
// bills follow corrected amounts, and the splits of loan and promotion payments the new
// balances. Then it makes link suggestions. None of these fails the sync.
func (s *Service) runSync(ctx context.Context, connID int64, kind string) (SyncResult, error) {
	res, applied, err := s.runSyncLocked(ctx, connID, kind)
	if err == nil && applied {
		of := followed{connection: connID}
		s.followQuietly(ctx, "correcting transfers", of, s.followPairs)
		s.followQuietly(ctx, "correcting payments of accounts", of, s.followPayments)
		s.followSplitsQuietly(ctx, ofConnection, connID)
		s.followQuietly(ctx, "correcting payments", of, s.followAmounts)
		s.suggestAfterSyncQuietly(ctx, connID)
	}
	return res, err
}

// runSyncLocked is runSync's sync. applied reports whether a response was
// stored.
func (s *Service) runSyncLocked(ctx context.Context, connID int64, kind string) (res SyncResult, applied bool, err error) {
	db, unlock, err := s.lockConnection(ctx, connID)
	if err != nil {
		return SyncResult{}, false, err
	}
	defer unlock()
	c, err := loadConn(ctx, db, connID)
	if err != nil {
		return SyncResult{}, false, err
	}
	if c.disconnected || c.accessRemoved {
		return SyncResult{}, false, errStopped
	}
	now := s.now()
	switch kind {
	case syncDaily:
		due, err := s.dailyDue(ctx, db, c, now)
		if err != nil || !due {
			return SyncResult{}, false, err
		}
		res, applied, err = s.syncRecent(ctx, db, c, kind, now)
		if err != nil {
			return SyncResult{}, false, err
		}
	case syncManual:
		res, applied, err = s.syncRecent(ctx, db, c, kind, now)
		if err != nil {
			return SyncResult{}, false, err
		}
		reqs, err := s.recentRequests(ctx, db, connID, s.now())
		if err != nil {
			return SyncResult{}, false, err
		}
		res.NextAllowed = nextAllowed(reqs, syncManual, s.now())
	case syncBackfill:
		if applied, err = s.syncBackfill(ctx, db, c, now); err != nil {
			return SyncResult{}, false, err
		}
	default:
		return SyncResult{}, false, fmt.Errorf("unknown sync kind %q", kind)
	}
	return res, applied, nil
}

// lockConnection takes the connection's advisory lock on a pool connection
// it holds until the returned unlock runs. The whole sync runs its queries on
// that connection, so a sync never needs a second one from the pool. It
// returns errBusy when another session holds the lock.
func (s *Service) lockConnection(ctx context.Context, id int64) (db *pgxpool.Conn, unlock func(), err error) {
	if id <= 0 || id > math.MaxInt32 {
		return nil, nil, fmt.Errorf("connection id %d is outside the lock range", id)
	}
	conn, err := s.db.Acquire(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("lock connection %d: %w", id, err)
	}
	var ok bool
	if err := conn.QueryRow(ctx, `select pg_try_advisory_lock($1, $2::int)`, syncLockNamespace, id).Scan(&ok); err != nil {
		conn.Release()
		return nil, nil, fmt.Errorf("lock connection %d: %w", id, err)
	}
	if !ok {
		conn.Release()
		return nil, nil, errBusy
	}
	return conn, func() {
		uctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if _, err := conn.Exec(uctx, `select pg_advisory_unlock($1, $2::int)`, syncLockNamespace, id); err != nil {
			// Ending the session releases its locks.
			_ = conn.Conn().Close(uctx)
		}
		conn.Release()
	}, nil
}

// connState is a connection's sync state. It never holds the access URL in
// the clear.
type connState struct {
	id            int64
	sealed        []byte
	syncMinute    int
	syncedUntil   *time.Time
	backfilledTo  *time.Time // a date, as 00:00 UTC
	backfillDone  bool
	emptyWindows  int
	gapFrom       *time.Time
	gapUntil      *time.Time
	disconnected  bool
	accessRemoved bool
}

func loadConn(ctx context.Context, q querier, id int64) (connState, error) {
	c := connState{id: id}
	err := q.QueryRow(ctx, `select c.access_url_enc, c.sync_minute, c.synced_until, c.backfilled_until,
			c.backfill_done_at is not null, c.backfill_empty_windows, c.gap_from, c.gap_until,
			c.disconnected_at is not null, p.access_removed_at is not null
		from simplefin_connections c join people p on p.id = c.person_id where c.id = $1`, id).
		Scan(&c.sealed, &c.syncMinute, &c.syncedUntil, &c.backfilledTo, &c.backfillDone, &c.emptyWindows,
			&c.gapFrom, &c.gapUntil, &c.disconnected, &c.accessRemoved)
	if errors.Is(err, pgx.ErrNoRows) {
		return connState{}, errStopped
	}
	if err != nil {
		return connState{}, fmt.Errorf("read connection %d: %w", id, err)
	}
	return c, nil
}

// dailyDue reports whether the daily sync should run: now is at or after
// today's sync minute in the install time zone, and no daily request was made
// since then. When that day's only daily request failed, it runs once more,
// at least retryAfter later.
func (s *Service) dailyDue(ctx context.Context, db *pgxpool.Conn, c connState, now time.Time) (bool, error) {
	n := now.In(s.loc)
	slot := time.Date(n.Year(), n.Month(), n.Day(), c.syncMinute/60, c.syncMinute%60, 0, 0, s.loc)
	if now.Before(slot) {
		return false, nil
	}
	var count int
	var anyOK bool
	var last *time.Time
	if err := db.QueryRow(ctx, `select count(*), coalesce(bool_or(ok), false), max(at) from simplefin_requests
		where connection_id = $1 and kind = 'daily' and at >= $2`, c.id, slot).Scan(&count, &anyOK, &last); err != nil {
		return false, fmt.Errorf("check daily sync: %w", err)
	}
	switch {
	case count == 0:
		return true, nil
	case count == 1 && !anyOK:
		return !now.Before(last.Add(retryAfter)), nil
	}
	return false, nil
}

// request is one ledger row.
type request struct {
	at   time.Time
	kind string
}

// recentRequests returns the connection's ledger rows in the 24 hours before
// now, newest first.
func (s *Service) recentRequests(ctx context.Context, db querier, connID int64, now time.Time) ([]request, error) {
	rows, err := db.Query(ctx, `select at, kind from simplefin_requests
		where connection_id = $1 and at > $2 order by at desc`, connID, now.Add(-day))
	if err != nil {
		return nil, fmt.Errorf("read request ledger: %w", err)
	}
	reqs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (request, error) {
		var q request
		err := r.Scan(&q.at, &q.kind)
		return q, err
	})
	if err != nil {
		return nil, fmt.Errorf("read request ledger: %w", err)
	}
	return reqs, nil
}

// nextAllowed returns the earliest time, not before now, at which the ledger
// allows a request of kind. reqs are the rows of the 24 hours before now,
// newest first. A request is allowed while fewer than limit rows fall in the
// last 24 hours, so the limit-th newest row must first be 24 hours old.
func nextAllowed(reqs []request, kind string, now time.Time) time.Time {
	next := now
	later := func(t time.Time) {
		if t.After(next) {
			next = t
		}
	}
	nth := func(k string, limit int) {
		n := 0
		for _, r := range reqs {
			if k == "" || r.kind == k {
				n++
				if n == limit {
					later(r.at.Add(day))
					return
				}
			}
		}
	}
	nth("", ledgerLimit)
	switch kind {
	case syncManual:
		for _, r := range reqs {
			if r.kind == syncManual {
				later(r.at.Add(manualSpacing))
				break
			}
		}
		nth(syncManual, manualLimit)
	case syncBackfill:
		nth(syncBackfill, backfillLimit)
	}
	return next
}

// syncNowLeft returns how many Sync now requests the ledger still allows in
// the 24 hours reqs cover: the Sync now limit less those made, and never more
// than the connection's whole limit leaves.
func syncNowLeft(reqs []request) int {
	manual := 0
	for _, r := range reqs {
		if r.kind == syncManual {
			manual++
		}
	}
	return max(0, min(manualLimit-manual, ledgerLimit-len(reqs)))
}

// window is one request's span. end is exclusive. pending asks for pending
// transactions, which replace the stored ones.
type window struct {
	start, end time.Time
	pending    bool
}

// outcome is what applying one response found.
type outcome struct {
	added, updated int
	posted         int  // posted transactions in the response, in any account
	blocking       bool // errors that may hide transactions in the window
	allNoMoreData  bool // every account reports no more history
	codes          []string
	applied        bool // the response was stored
}

// syncRecent runs a daily or manual sync: from 5 days before the last clean
// window's end (or 90 days back for the first) to now. A longer window asks
// for its newest 90 days and leaves the rest as a gap for backfill.
func (s *Service) syncRecent(ctx context.Context, db *pgxpool.Conn, c connState, kind string, now time.Time) (SyncResult, bool, error) {
	from := now.Add(-maxWindow)
	if c.syncedUntil != nil {
		from = c.syncedUntil.Add(-overlap)
	}
	w := window{start: from, end: now, pending: true}
	gap := now.Sub(from) > maxWindow
	if gap {
		w.start = now.Add(-maxWindow)
	}
	o, err := s.request(ctx, db, c, kind, w, now, func(tx pgx.Tx, o outcome) error {
		if o.blocking {
			_, err := tx.Exec(ctx, `update simplefin_connections set last_synced_at = $2 where id = $1`, c.id, now)
			return err
		}
		var gapFrom, gapUntil *time.Time
		if gap {
			gapFrom, gapUntil = &from, &w.start
		}
		_, err := tx.Exec(ctx, `update simplefin_connections set last_synced_at = $2, synced_until = $3,
				backfilled_until = coalesce(backfilled_until, $4),
				gap_from = case when $5::timestamptz is null then gap_from else least(gap_from, $5) end,
				gap_until = coalesce($6, gap_until)
			where id = $1`, c.id, now, w.end, s.firstFullDay(w.start), gapFrom, gapUntil)
		return err
	})
	if err != nil {
		return SyncResult{}, false, err
	}
	return SyncResult{Added: o.added, Updated: o.updated}, o.applied, nil
}

// syncBackfill makes at most one request back through history: the next
// gap window when there is a gap, else the next 90 days before
// backfilled_until. It waits while the connection has open errors that may
// hide transactions, and until the first clean sync.
func (s *Service) syncBackfill(ctx context.Context, db *pgxpool.Conn, c connState, now time.Time) (bool, error) {
	if c.syncedUntil == nil {
		return false, nil
	}
	var blocked bool
	if err := db.QueryRow(ctx, `select exists (select 1 from connection_errors
		where connection_id = $1 and cleared_at is null)`, c.id).Scan(&blocked); err != nil {
		return false, fmt.Errorf("check open errors: %w", err)
	}
	if blocked {
		return false, nil
	}
	switch {
	case c.gapUntil != nil:
		// The window overlaps the newer one, which starts at gap_until, by a day.
		end := c.gapUntil.Add(day)
		w := window{start: end.Add(-maxWindow), end: end}
		if w.start.Before(*c.gapFrom) {
			w.start = *c.gapFrom
		}
		closed := !w.start.After(*c.gapFrom)
		o, err := s.request(ctx, db, c, syncBackfill, w, now, func(tx pgx.Tx, o outcome) error {
			if o.blocking {
				return nil
			}
			var err error
			if closed {
				_, err = tx.Exec(ctx, `update simplefin_connections set gap_from = null, gap_until = null where id = $1`, c.id)
			} else {
				_, err = tx.Exec(ctx, `update simplefin_connections set gap_until = $2 where id = $1`, c.id, w.start)
			}
			return err
		})
		return o.applied, err
	case !c.backfillDone && c.backfilledTo != nil:
		// backfilled_until is the first day fully covered. The window ends
		// at the end of that day, so it overlaps the newer window by at least
		// a day, and by exactly a day once windows start at midnight.
		b := *c.backfilledTo
		end := time.Date(b.Year(), b.Month(), b.Day()+1, 0, 0, 0, 0, s.loc)
		w := window{start: end.Add(-maxWindow), end: end}
		o, err := s.request(ctx, db, c, syncBackfill, w, now, func(tx pgx.Tx, o outcome) error {
			if o.blocking {
				return nil
			}
			empty := 0
			if o.posted == 0 {
				empty = c.emptyWindows + 1
			}
			var done *time.Time
			if empty >= emptyToStop || o.allNoMoreData {
				done = &now
			}
			_, err := tx.Exec(ctx, `update simplefin_connections
				set backfilled_until = $2, backfill_empty_windows = $3, backfill_done_at = $4 where id = $1`,
				c.id, s.firstFullDay(w.start), empty, done)
			return err
		})
		return o.applied, err
	}
	return false, nil
}

// request makes one accounts request when the ledger allows it, and applies
// the response. after runs in the same transaction as the response, to move
// the connection's sync state. A failure SimpleFIN or the network causes is
// recorded under Needs attention and is not returned.
func (s *Service) request(ctx context.Context, db *pgxpool.Conn, c connState, kind string, w window, now time.Time,
	after func(pgx.Tx, outcome) error) (outcome, error) {
	reqs, err := s.recentRequests(ctx, db, c.id, now)
	if err != nil {
		return outcome{}, err
	}
	if next := nextAllowed(reqs, kind, now); next.After(now) {
		if kind == syncManual {
			return outcome{}, &SyncLimitError{NextAllowed: next}
		}
		return outcome{}, errLedgerFull
	}
	accessURL, ok := s.accessURL(c)
	if !ok {
		return outcome{}, s.fail(ctx, db, c.id, kind, codeKey, now)
	}
	// The row goes in before the request, so a crash mid-request still counts.
	var reqID int64
	if err := db.QueryRow(ctx, `insert into simplefin_requests (connection_id, at, kind, ok)
		values ($1, $2, $3, false) returning id`, c.id, now, kind).Scan(&reqID); err != nil {
		return outcome{}, fmt.Errorf("record request: %w", err)
	}
	set, err := s.sf.Accounts(ctx, accessURL, simplefin.Query{Start: w.start, End: w.end, Pending: w.pending})
	if err != nil {
		if ctx.Err() != nil {
			return outcome{}, ctx.Err()
		}
		// The client keeps credentials out of its errors, but only the code is
		// kept here: the error text is never stored or logged.
		code := codeNetwork
		switch {
		case errors.Is(err, simplefin.ErrPaymentRequired):
			code = codePayment
		case errors.Is(err, simplefin.ErrAccessRevoked):
			code = codeRevoked
		}
		return outcome{}, s.fail(ctx, db, c.id, kind, code, now)
	}
	if _, err := db.Exec(ctx, `update simplefin_requests set ok = true where id = $1`, reqID); err != nil {
		return outcome{}, fmt.Errorf("record request: %w", err)
	}
	o, err := s.apply(ctx, db, c, w, set, now, after)
	if err != nil {
		return outcome{}, err
	}
	s.log.LogAttrs(ctx, slog.LevelInfo, "bank sync", slog.Int64("connection_id", c.id), slog.String("kind", kind),
		slog.Int("added", o.added), slog.Int("updated", o.updated), slog.Any("codes", o.codes))
	return o, nil
}

// accessURL opens the connection's sealed access URL.
func (s *Service) accessURL(c connState) (string, bool) {
	if s.box == nil {
		return "", false
	}
	plain, err := s.box.Open(c.sealed, ConnectionAAD(c.id))
	if err != nil {
		return "", false
	}
	return string(plain), true
}

// fail records a failed sync as an open connection error with a plain
// message. Open errors of other codes stay open.
func (s *Service) fail(ctx context.Context, db *pgxpool.Conn, connID int64, kind, code string, now time.Time) error {
	var fresh bool
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		_, isNew, err := upsertError(ctx, tx, connID, nil, code, plainMessages[code], now)
		fresh = isNew
		return err
	})
	if err != nil {
		return fmt.Errorf("record sync error: %w", err)
	}
	// A key error repeats every tick without a request; log it once.
	if code != codeKey || fresh {
		s.log.LogAttrs(ctx, slog.LevelWarn, "bank sync failed", slog.Int64("connection_id", connID),
			slog.String("kind", kind), slog.String("code", code))
	}
	return nil
}

// upsertError keeps one open row per connection, account, and code (or
// message, when SimpleFIN gives no code). A repeat keeps the first time seen
// and writes nothing unless the message changed. It returns the row ID and
// whether it is new.
func upsertError(ctx context.Context, tx pgx.Tx, connID int64, accountID *int64, code, message string, now time.Time) (int64, bool, error) {
	var id int64
	var old string
	err := tx.QueryRow(ctx, `select id, message from connection_errors
		where connection_id = $1 and account_id is not distinct from $2 and code = $3
		  and (code <> '' or message = $4) and cleared_at is null
		order by id limit 1 for update`, connID, accountID, code, message).Scan(&id, &old)
	switch {
	case err == nil:
		if old != message {
			if _, err := tx.Exec(ctx, `update connection_errors set message = $2 where id = $1`, id, message); err != nil {
				return 0, false, fmt.Errorf("update connection error: %w", err)
			}
		}
		return id, false, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return 0, false, fmt.Errorf("find connection error: %w", err)
	}
	if err := tx.QueryRow(ctx, `insert into connection_errors (connection_id, account_id, code, message, at)
		values ($1, $2, $3, $4, $5) returning id`, connID, accountID, code, message, now).Scan(&id); err != nil {
		return 0, false, fmt.Errorf("insert connection error: %w", err)
	}
	return id, true, nil
}

// knownAccount is one of the connection's account rows.
type knownAccount struct {
	id       int64
	removed  bool
	currency string
}

// apply writes one response in one transaction. It locks the connection row,
// then every account row of the connection in ID order. When the connection
// was disconnected, or its owner lost access, while the request ran, it
// writes nothing and returns errStopped. Removed accounts are skipped: never
// made again, never updated.
func (s *Service) apply(ctx context.Context, db *pgxpool.Conn, c connState, w window, set simplefin.Set, now time.Time,
	after func(pgx.Tx, outcome) error) (outcome, error) {
	var o outcome
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		o = outcome{}
		var owner int64
		var disconnected, accessRemoved bool
		if err := tx.QueryRow(ctx, `select c.person_id, c.disconnected_at is not null, p.access_removed_at is not null
			from simplefin_connections c join people p on p.id = c.person_id
			where c.id = $1 for no key update of c for share of p`, c.id).Scan(&owner, &disconnected, &accessRemoved); err != nil {
			return fmt.Errorf("lock connection %d: %w", c.id, err)
		}
		if disconnected || accessRemoved {
			return errStopped
		}
		rows, err := tx.Query(ctx, `select id, simplefin_id, removed_at is not null, currency from accounts
			where connection_id = $1 order by id for update`, c.id)
		if err != nil {
			return fmt.Errorf("lock accounts: %w", err)
		}
		known := map[string]knownAccount{}
		for rows.Next() {
			var k knownAccount
			var sfID string
			if err := rows.Scan(&k.id, &sfID, &k.removed, &k.currency); err != nil {
				rows.Close()
				return fmt.Errorf("scan account: %w", err)
			}
			known[sfID] = k
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return fmt.Errorf("lock accounts: %w", err)
		}

		banks, sites := map[string]string{}, map[string]*string{}
		for _, b := range set.Connections {
			banks[b.ID] = b.Name
			sites[b.ID] = bankSite(b.OrgURL)
		}
		for _, a := range set.Accounts {
			for _, t := range a.Transactions {
				// Only a transaction inside the window shows there is history
				// there; a bank may send others.
				if !t.Pending && !t.Posted.Before(w.start) && t.Posted.Before(w.end) {
					o.posted++
				}
			}
			bank := banks[a.ConnID]
			if bank == "" {
				bank = a.ConnID
			}
			if bank == "" {
				bank = "SimpleFIN"
			}
			currency := a.Currency
			if currency == "" {
				currency = "USD"
			}
			if k, ok := known[a.ID]; ok {
				if k.removed {
					continue
				}
				if _, err := tx.Exec(ctx, `update accounts set name = $2, bank_name = $3, currency = $4,
						bank_site = coalesce($5, bank_site)
					where id = $1 and (name, bank_name, currency, bank_site) is distinct from ($2, $3, $4, coalesce($5, bank_site))`,
					k.id, a.Name, bank, currency, sites[a.ConnID]); err != nil {
					return fmt.Errorf("update account %d: %w", k.id, err)
				}
				continue
			}
			kind := guessKind(a.Name, a.Balance)
			var id int64
			if err := tx.QueryRow(ctx, `insert into accounts (owner_id, connection_id, simplefin_id, bank_name, name, kind, kind_confirmed, currency, bank_site)
				values ($1, $2, $3, $4, $5, $6, false, $7, $8) returning id`, owner, c.id, a.ID, bank, a.Name, kind, currency, sites[a.ConnID]).Scan(&id); err != nil {
				return fmt.Errorf("create synced account: %w", err)
			}
			if err := record(ctx, tx, id, nil, ActionCreated, nil, syncedRecord{a.Name, kind, bank}); err != nil {
				return err
			}
			known[a.ID] = knownAccount{id: id}
		}

		// Each account in the response has its pending rows replaced as a
		// whole. An account missing from the response keeps its own. Remember
		// which were there, so a pending row seen again does not count as
		// added.
		wasPending := map[string]bool{}
		if w.pending {
			present := []int64{}
			for _, a := range set.Accounts {
				if k := known[a.ID]; !k.removed {
					present = append(present, k.id)
				}
			}
			rows, err := tx.Query(ctx, `delete from transactions where account_id = any($1) and pending
				returning account_id, simplefin_id`, present)
			if err != nil {
				return fmt.Errorf("delete pending transactions: %w", err)
			}
			for rows.Next() {
				var acct int64
				var sfID string
				if err := rows.Scan(&acct, &sfID); err != nil {
					rows.Close()
					return fmt.Errorf("scan pending transaction: %w", err)
				}
				wasPending[pendingKey(acct, sfID)] = true
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return fmt.Errorf("delete pending transactions: %w", err)
			}
		}

		today := s.dayOf(now)
		held := heldAccounts(set)
		for _, a := range set.Accounts {
			k := known[a.ID]
			if k.removed {
				continue
			}
			// An account with an error may report a stale balance: keep its
			// last balance and last synced time.
			if !held(a) {
				if _, err := tx.Exec(ctx, `insert into account_balances (account_id, day, balance_cents, available_cents)
					values ($1, $2, $3, $4)
					on conflict (account_id, day) do update set balance_cents = excluded.balance_cents, available_cents = excluded.available_cents`,
					k.id, today, int64(a.Balance), centsPtr(a.Available)); err != nil {
					return fmt.Errorf("store balance: %w", err)
				}
				if _, err := tx.Exec(ctx, `update accounts set last_synced_at = $2 where id = $1`, k.id, now); err != nil {
					return fmt.Errorf("store last synced: %w", err)
				}
			}
			for _, t := range a.Transactions {
				if t.ID == "" {
					continue
				}
				if t.Pending {
					if !w.pending {
						continue
					}
					tag, err := tx.Exec(ctx, `insert into transactions (account_id, simplefin_id, posted_on, amount_cents, description, pending, source, created_at)
						values ($1, $2, $3, $4, $5, true, 'synced', $6) on conflict (account_id, simplefin_id) do nothing`,
						k.id, t.ID, today, int64(t.Amount), t.Description, now)
					if err != nil {
						return fmt.Errorf("store pending transaction: %w", err)
					}
					if tag.RowsAffected() == 1 && !wasPending[pendingKey(k.id, t.ID)] {
						o.added++
					}
					continue
				}
				var inserted bool
				// created_at is of the same day as the balance stored above: creditPayments
				// compares them.
				err := tx.QueryRow(ctx, `insert into transactions (account_id, simplefin_id, posted_on, amount_cents, description, pending, source, created_at)
					values ($1, $2, $3, $4, $5, false, 'synced', $6)
					on conflict (account_id, simplefin_id) do update
						set posted_on = excluded.posted_on, amount_cents = excluded.amount_cents,
							description = excluded.description, pending = false,
							created_at = case when transactions.pending then excluded.created_at else transactions.created_at end
						where (transactions.posted_on, transactions.amount_cents, transactions.description, transactions.pending)
							is distinct from (excluded.posted_on, excluded.amount_cents, excluded.description, false)
					returning xmax = 0`, k.id, t.ID, s.postedDay(t.Posted), int64(t.Amount), t.Description, now).Scan(&inserted)
				switch {
				case errors.Is(err, pgx.ErrNoRows): // unchanged
				case err != nil:
					return fmt.Errorf("store transaction: %w", err)
				case inserted:
					o.added++
				default:
					o.updated++
				}
			}
		}

		if err := s.applyErrors(ctx, tx, c.id, set, known, now, &o); err != nil {
			return err
		}
		if err := after(tx, o); err != nil {
			return fmt.Errorf("update sync state: %w", err)
		}
		return nil
	})
	o.applied = err == nil
	return o, err
}

// applyErrors records the response's errors and clears every other open error
// of the connection: a response arrived, so myFi's own errors are over, and
// SimpleFIN lists all its current ones. Errors about a removed account are
// dropped and hold nothing back. act.missingdata is not stored: it only feeds
// the backfill stop rule.
func (s *Service) applyErrors(ctx context.Context, tx pgx.Tx, connID int64, set simplefin.Set,
	known map[string]knownAccount, now time.Time, o *outcome) error {
	noMore := map[string]bool{}     // account IDs
	noMoreConn := map[string]bool{} // institution IDs
	open := []int64{}
	for _, e := range set.Errors {
		o.codes = append(o.codes, e.Code)
		if e.Code == codeNoMoreData {
			if e.AccountID != "" {
				noMore[e.AccountID] = true
			} else {
				noMoreConn[e.ConnID] = true
			}
			continue
		}
		var accountID *int64
		if e.AccountID != "" {
			if k, ok := known[e.AccountID]; ok {
				if k.removed {
					continue
				}
				id := k.id
				accountID = &id
			}
		}
		o.blocking = true
		msg := strings.TrimSpace(e.Message)
		if msg == "" {
			msg = "SimpleFIN Bridge reported a problem without a message."
		}
		id, _, err := upsertError(ctx, tx, connID, accountID, e.Code, msg, now)
		if err != nil {
			return err
		}
		open = append(open, id)
	}
	if _, err := tx.Exec(ctx, `update connection_errors set cleared_at = $3
		where connection_id = $1 and cleared_at is null and id <> all($2)`, connID, open, now); err != nil {
		return fmt.Errorf("clear connection errors: %w", err)
	}
	live := 0
	o.allNoMoreData = true
	for _, a := range set.Accounts {
		if known[a.ID].removed {
			continue
		}
		live++
		if !noMore[a.ID] && !noMoreConn[a.ConnID] {
			o.allNoMoreData = false
		}
	}
	if live == 0 {
		o.allNoMoreData = false
	}
	return nil
}

// heldAccounts reports which accounts of a response an error holds back: an
// error naming the account, or an error naming no account for its bank (or
// for every bank when it names none). act.missingdata holds nothing back.
func heldAccounts(set simplefin.Set) func(simplefin.Account) bool {
	accts, banks, all := map[string]bool{}, map[string]bool{}, false
	for _, e := range set.Errors {
		switch {
		case e.Code == codeNoMoreData:
		case e.AccountID != "":
			accts[e.AccountID] = true
		case e.ConnID != "":
			banks[e.ConnID] = true
		default:
			all = true
		}
	}
	return func(a simplefin.Account) bool { return all || accts[a.ID] || banks[a.ConnID] }
}

// postedDay returns a posted transaction's date, as 00:00 UTC. A bank that
// knows only the date sends 00:00:00 UTC, so that time is the date itself.
// Any other time is a moment, and its date is the install time zone's.
func (s *Service) postedDay(t time.Time) time.Time {
	u := t.UTC()
	if u.Hour() == 0 && u.Minute() == 0 && u.Second() == 0 && u.Nanosecond() == 0 {
		return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
	}
	return s.dayOf(t)
}

func pendingKey(accountID int64, sfID string) string { return fmt.Sprint(accountID, "/", sfID) }

func centsPtr(c *money.Cents) *int64 {
	if c == nil {
		return nil
	}
	v := int64(*c)
	return &v
}

// dayOf returns t's date in the install time zone, as 00:00 UTC.
func (s *Service) dayOf(t time.Time) time.Time {
	l := t.In(s.loc)
	return time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, time.UTC)
}

// firstFullDay returns the first install-time-zone day that a window
// starting at t covers whole, as 00:00 UTC: t's own day when t is midnight,
// else the next day.
func (s *Service) firstFullDay(t time.Time) time.Time {
	d := s.dayOf(t)
	l := t.In(s.loc)
	if l.Equal(time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, s.loc)) {
		return d
	}
	return d.AddDate(0, 0, 1)
}

type syncedRecord struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	Bank string `json:"bankName"`
}

// guessKind guesses a new synced account's kind from the whole words of its
// name, then from its balance. Savings words come first, so "Credit Union Share
// Savings" is savings.
func guessKind(name string, balance money.Cents) string {
	words := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return !unicode.IsLetter(r) }) {
		words[w] = true
	}
	has := func(list ...string) bool {
		for _, w := range list {
			if words[w] {
				return true
			}
		}
		return false
	}
	switch {
	case has("saving", "savings"):
		return KindSavings
	case has("card", "credit", "visa", "mastercard", "amex", "discover"):
		return KindCard
	case has("loan", "mortgage", "auto"):
		return KindLoan
	case balance < 0:
		return KindCard
	}
	return KindChecking
}

// Needs attention messages for items that are not errors.
const (
	kindMessage         = "Check this account's kind. myFi guessed it."
	disconnectedMessage = "This connection is disconnected. Its accounts no longer sync. Connect again to sync them."
)

// NeedsAttention lists what the actor should look at. First come the
// warnings (topWarnings): those of the 0% promotions on every account the
// actor can see, soonest payoff date (else end date) first, then the
// shortfall warning, then the rate warnings of the savings accounts they
// can see, newest interest payment first. Then, newest first: open errors
// of their open connections, their synced accounts whose kind is not
// confirmed, and their disconnected connections that still have accounts.
// Only the actor's own connections and accounts appear there. Removed
// accounts never do. With nothing short it clears the actor's shortfall
// dismissal (clearStaleDismissal). Last comes what waits for an answer on
// an account or the finance day (answers, dayAnswers).
func (s *Service) NeedsAttention(ctx context.Context, actor money.PersonID) ([]Attention, error) {
	if err := requirePerson(ctx, s.db, actor); err != nil {
		return nil, err
	}
	var warnings, waiting []Attention
	var stale *time.Time
	if err := s.snapshot(ctx, func(tx pgx.Tx) (err error) {
		if warnings, stale, err = s.topWarnings(ctx, tx, actor); err != nil {
			return err
		}
		waiting, err = s.answers(ctx, tx, actor, warnings)
		return err
	}); err != nil {
		return nil, err
	}
	if err := s.clearStaleDismissal(ctx, actor, stale); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(ctx, `select kind, connection_id, account_id, account_name, code, message, at from (
			select 'error' kind, e.connection_id, e.account_id, coalesce(a.display_name, a.name, '') account_name,
				e.code, e.message, e.at, e.id
			from connection_errors e
			join simplefin_connections c on c.id = e.connection_id
			left join accounts a on a.id = e.account_id
			where c.person_id = $1 and c.disconnected_at is null and e.cleared_at is null
			  and (a.id is null or a.removed_at is null)
			union all
			select 'kind', a.connection_id, a.id, coalesce(a.display_name, a.name), '', $2, a.created_at, a.id
			from accounts a
			where a.owner_id = $1 and a.connection_id is not null and not a.kind_confirmed and a.removed_at is null
			union all
			select 'disconnected', c.id, null, '', '', $3, c.disconnected_at, c.id
			from simplefin_connections c
			where c.person_id = $1 and c.disconnected_at is not null
			  and exists (select 1 from accounts a where a.connection_id = c.id and a.removed_at is null)
		) x order by at desc, kind, id desc`, int64(actor), kindMessage, disconnectedMessage)
	if err != nil {
		return nil, fmt.Errorf("list needs attention: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Attention, error) {
		var a Attention
		err := r.Scan(&a.Kind, &a.ConnectionID, &a.AccountID, &a.AccountName, &a.Code, &a.Message, &a.At)
		return a, err
	})
	if err != nil {
		return nil, fmt.Errorf("list needs attention: %w", err)
	}
	day, err := s.dayAnswers(ctx, actor)
	if err != nil {
		return nil, err
	}
	all := append([]Attention{}, slices.Concat(warnings, out, waiting, day)...)
	setLevels(all, s.today())
	return all, nil
}
