package accounts

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/budget"
	"github.com/ReignBock/myfi/internal/match"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
)

// Pay matches: a deposit linked to the pay date it fits.
// A pay match links a deposit to one date of a pay source. It is stored as an
// expected match with pay true (match.go), so everything that treats a
// matched transaction as linked treats a matched deposit the same way.
//
// A pay date is open until a deposit is matched to it. A deposit fits an
// open date in the same account when it is at most expectedDays days away
// and within rangeBP of the pay's amount. myFi makes the match by itself for
// a posted synced deposit that can only be that one date, when no other
// deposit can be it. Anything less certain is a suggestion, or the person
// picks the deposit on the finance day.

const (
	// payLateDays is how long pay that has not arrived still counts as
	// expected.
	payLateDays = 7
	// payNearDays is how close a deposit is to a pay date to rule out dates
	// further away. Without it weekly pay would always fit two dates.
	payNearDays = 3
	// maxPayDeposits is how many deposits a late pay date offers.
	maxPayDeposits = 5
)

// ActionPayMatched, in an account's history, records a deposit matched to
// pay. ActionPayMissed, in a panel's, records a pay date that is not coming.
const (
	ActionPayMatched = "pay.matched"
	ActionPayMissed  = "pay.missed"
)

// linkPay is a pay match's kind in a linkRecord and a LinkSummary.
const linkPay = "pay"

const reasonPayAnswered = "This pay date already has an answer."

// payDate is one open date of a pay source. missed means a person said it is
// not coming: a deposit may still be matched to it, but never by itself.
type payDate struct {
	source PaySource
	on     time.Time
	missed bool
}

func (d payDate) is(o payDate) bool { return d.source.ID == o.source.ID && d.on.Equal(o.on) }

// payAnswers are the answered dates of one pay source.
type payAnswers struct{ matched, missed []time.Time }

func hasDay(days []time.Time, d time.Time) bool {
	return slices.ContainsFunc(days, d.Equal)
}

// openPayDates returns the open dates of a pay source from one day to
// another, both included. A match whose date the schedule no longer has
// closes the nearest open date at most expectedDays days from it, so moving
// a payday by a day does not make its pay late.
func openPayDates(p PaySource, a payAnswers, from, to time.Time) []payDate {
	closed := slices.Clone(a.matched)
	for _, m := range a.matched {
		if len(p.PayDates().Dates(m, m)) > 0 {
			continue
		}
		var best time.Time
		for _, d := range p.PayDates().Dates(m.AddDate(0, 0, -expectedDays), m.AddDate(0, 0, expectedDays)) {
			if !hasDay(closed, d) && (best.IsZero() || daysBetween(d, m) < daysBetween(best, m)) {
				best = d
			}
		}
		if !best.IsZero() {
			closed = append(closed, best)
		}
	}
	var out []payDate
	for _, d := range p.PayDates().Dates(from, to) {
		if !hasDay(closed, d) {
			out = append(out, payDate{source: p, on: d, missed: hasDay(a.missed, d)})
		}
	}
	return out
}

func payCandidate(d payDate) match.Candidate {
	low, high := match.Around(d.source.Amount, rangeBP)
	return match.Candidate{Kind: TargetPay, ID: d.source.ID, Name: d.source.Name, Expected: d.source.Amount, Low: low, High: high, On: d.on}
}

// payClaims returns the dates a deposit could be: those it fits, or only
// those at most payNearDays days away when there are any.
func payClaims(t Transaction, dates []payDate) []payDate {
	var fit, near []payDate
	for _, d := range dates {
		if t.Amount <= 0 || d.source.AccountID != t.AccountID || daysBetween(t.PostedOn, d.on) > expectedDays ||
			!match.InRange(txnOf(t), payCandidate(d)) {
			continue
		}
		fit = append(fit, d)
		if daysBetween(t.PostedOn, d.on) <= payNearDays {
			near = append(near, d)
		}
	}
	if len(near) > 0 {
		return near
	}
	return fit
}

// nearestPay returns the date nearest on, the earlier one on a tie, or nil
// when there is none.
func nearestPay(dates []payDate, on time.Time) *payDate {
	var best *payDate
	for i := range dates {
		d := &dates[i]
		if best == nil || daysBetween(d.on, on) < daysBetween(best.on, on) ||
			daysBetween(d.on, on) == daysBetween(best.on, on) && d.on.Before(best.on) {
			best = d
		}
	}
	return best
}

// deposit is posted money in with no link. rejected are the pay sources a
// person said it is not.
type deposit struct {
	Transaction
	rejected []int64
}

// claims is payClaims without the pay sources the deposit was rejected for.
func (d deposit) claims(dates []payDate) []payDate {
	return slices.DeleteFunc(payClaims(d.Transaction, dates), func(p payDate) bool { return slices.Contains(d.rejected, p.source.ID) })
}

// expectedPayOf returns the pay dates still expected: open, not missed, at
// most payLateDays days late, and with no unanswered deposit that may be
// them already, since such a deposit is in the balance. Each deposit stands
// for one date.
func expectedPayOf(open []payDate, deposits []deposit, today time.Time) []payDate {
	var taken []payDate
	in := func(list []payDate) func(payDate) bool {
		return func(d payDate) bool { return slices.ContainsFunc(list, d.is) }
	}
	for _, dep := range deposits {
		// Every open date is a claim, so a deposit for an old date does not
		// stand for a newer one.
		if d := nearestPay(slices.DeleteFunc(dep.claims(open), in(taken)), dep.PostedOn); d != nil {
			taken = append(taken, *d)
		}
	}
	return slices.DeleteFunc(slices.Clone(open), func(d payDate) bool {
		return d.missed || d.on.Before(today.AddDate(0, 0, -payLateDays)) || in(taken)(d)
	})
}

// LatePay is pay whose date has passed with no deposit matched to it and no
// answer. Expected is true while it still counts as expected. Deposits are
// the unlinked deposits it may be, the nearest amount first.
type LatePay struct {
	Source   PaySource
	On       time.Time
	Expected bool
	Deposits []Transaction
}

func latePayOf(open, expected []payDate, deposits []deposit, today time.Time) []LatePay {
	out := []LatePay{}
	for _, d := range open {
		if d.missed || !d.on.Before(today) || d.on.Before(d.source.AskFrom) {
			continue
		}
		l := LatePay{Source: d.source, On: d.on, Expected: slices.ContainsFunc(expected, d.is), Deposits: []Transaction{}}
		for _, dep := range deposits {
			if dep.AccountID == d.source.AccountID && !dep.PostedOn.Before(d.on.AddDate(0, 0, -expectedDays)) {
				l.Deposits = append(l.Deposits, dep.Transaction)
			}
		}
		slices.SortStableFunc(l.Deposits, func(a, b Transaction) int {
			return int(abs(a.Amount-d.source.Amount) - abs(b.Amount-d.source.Amount))
		})
		l.Deposits = l.Deposits[:min(len(l.Deposits), maxPayDeposits)]
		out = append(out, l)
	}
	slices.SortStableFunc(out, func(a, b LatePay) int { return a.On.Compare(b.On) })
	return out
}

// payItems lists the given pay dated from one day to another, both included,
// in date order.
func payItems(dates []payDate, from, to time.Time) []budget.Item {
	out := []budget.Item{}
	for _, d := range dates {
		if !d.on.Before(from) && !d.on.After(to) {
			out = append(out, budget.Item{AccountID: d.source.AccountID, On: d.on, Amount: d.source.Amount, Label: d.source.Name,
				Expected: true, Kind: budget.ItemPay, RefID: d.source.ID})
		}
	}
	slices.SortStableFunc(out, func(a, b budget.Item) int { return a.On.Compare(b.On) })
	return out
}

// readPayAnswers reads the answered dates of the given pay sources.
func readPayAnswers(ctx context.Context, q querier, sources []PaySource) (map[int64]payAnswers, error) {
	ids := make([]int64, len(sources))
	for i, p := range sources {
		ids[i] = p.ID
	}
	rows, err := q.Query(ctx, `select pay_source_id, expected_on, false from expected_matches where pay_source_id = any($1)
		union all select pay_source_id, pay_on, true from pay_missed where pay_source_id = any($1)
		order by 1, 2`, ids)
	if err != nil {
		return nil, fmt.Errorf("read pay answers: %w", err)
	}
	out := map[int64]payAnswers{}
	var id int64
	var on time.Time
	var missed bool
	if _, err := pgx.ForEachRow(rows, []any{&id, &on, &missed}, func() error {
		a := out[id]
		if missed {
			a.missed = append(a.missed, on)
		} else {
			a.matched = append(a.matched, on)
		}
		out[id] = a
		return nil
	}); err != nil {
		return nil, fmt.Errorf("read pay answers: %w", err)
	}
	return out, nil
}

// openPayOf returns the open dates of the given pay sources.
func openPayOf(ctx context.Context, q querier, sources []PaySource, from, to time.Time) ([]payDate, error) {
	answers, err := readPayAnswers(ctx, q, sources)
	if err != nil {
		return nil, err
	}
	var out []payDate
	for _, p := range sources {
		out = append(out, openPayDates(p, answers[p.ID], from, to)...)
	}
	return out, nil
}

// openDeposits reads the posted money in of the accounts, dated from one day
// to another, that is in no link.
func openDeposits(ctx context.Context, q querier, accts []int64, from, to time.Time) ([]deposit, error) {
	rows, err := q.Query(ctx, `select t.id from transactions t
		where t.account_id = any($1) and t.amount_cents > 0 and not t.pending and t.source <> 'expected'
		  and t.posted_on between $2 and $3
		  and not exists (select 1 from bill_links l where l.transaction_id = t.id)
		  and not exists (select 1 from payment_links l where l.transaction_id = t.id)
		  and not exists (select 1 from transfer_pairs p where p.out_transaction_id = t.id or p.in_transaction_id = t.id)
		  and not exists (select 1 from expected_matches m where m.transaction_id = t.id)`, accts, from, to)
	if err != nil {
		return nil, fmt.Errorf("list deposits: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, fmt.Errorf("list deposits: %w", err)
	}
	if rows, err = q.Query(ctx, `select `+transactionColumns+` from transactions where id = any($1) order by posted_on, id`, ids); err != nil {
		return nil, fmt.Errorf("read deposits: %w", err)
	}
	txs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Transaction, error) { return scanTransaction(r) })
	if err != nil {
		return nil, fmt.Errorf("read deposits: %w", err)
	}
	if rows, err = q.Query(ctx, `select transaction_id, target_id from suggestions
		where transaction_id = any($1) and target_kind = $2 and state = 'rejected'`, ids, TargetPay); err != nil {
		return nil, fmt.Errorf("read rejected pay: %w", err)
	}
	rejected := map[int64][]int64{}
	var txID, source int64
	if _, err := pgx.ForEachRow(rows, []any{&txID, &source}, func() error {
		rejected[txID] = append(rejected[txID], source)
		return nil
	}); err != nil {
		return nil, fmt.Errorf("read rejected pay: %w", err)
	}
	out := make([]deposit, len(txs))
	for i, t := range txs {
		out[i] = deposit{Transaction: t, rejected: rejected[t.ID]}
	}
	return out, nil
}

// payClaimsOf returns the open pay dates a deposit could be.
func payClaimsOf(ctx context.Context, q querier, t Transaction) ([]payDate, error) {
	if t.Amount <= 0 {
		return nil, nil
	}
	sources, err := paySourcesOf(ctx, q, []int64{t.AccountID})
	if err != nil {
		return nil, err
	}
	open, err := openPayOf(ctx, q, sources, t.PostedOn.AddDate(0, 0, -expectedDays), t.PostedOn.AddDate(0, 0, expectedDays))
	if err != nil {
		return nil, err
	}
	return payClaims(t, open), nil
}

// ofSource keeps the dates of one pay source.
func ofSource(dates []payDate, id int64) []payDate {
	return slices.DeleteFunc(slices.Clone(dates), func(d payDate) bool { return d.source.ID != id })
}

// payCandidates returns t's pay candidates, one per pay source: its nearest
// date.
func payCandidates(ctx context.Context, q querier, t Transaction) ([]candidate, error) {
	claims, err := payClaimsOf(ctx, q, t)
	if err != nil {
		return nil, err
	}
	var out []candidate
	seen := map[int64]bool{}
	for _, c := range claims {
		if !seen[c.source.ID] {
			seen[c.source.ID] = true
			out = append(out, candidate{Candidate: payCandidate(*nearestPay(ofSource(claims, c.source.ID), t.PostedOn))})
		}
	}
	return out, nil
}

// lonePay returns the pay source a transaction may be matched to by itself:
// t is a posted synced deposit and its only candidate, for every editor, is
// that pay. checkAutomaticPay checks the rest.
func lonePay(t Transaction, plans []plan) (int64, bool) {
	if t.Source != SourceSynced || t.Pending || t.Amount <= 0 {
		return 0, false
	}
	var id int64
	for _, p := range plans {
		for _, c := range p.cands {
			if c.Kind != TargetPay || (id != 0 && id != c.ID) {
				return 0, false
			}
			id = c.ID
		}
	}
	return id, id != 0
}

// autoPay matches t to its date of the pay source as myFi, and reports
// whether it did. As in autoMatch, a match the rules leave to the person is
// not an error.
func (s *Service) autoPay(ctx context.Context, t Transaction, source int64) (bool, error) {
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := lockAccount(ctx, tx, t.AccountID); err != nil {
			return err
		}
		on, err := checkAutomaticPay(ctx, tx, t, source)
		if err != nil {
			return err
		}
		return matchPay(ctx, tx, nil, t.ID, t.AccountID, source, on)
	})
	if errors.Is(err, errNotAutomatic) {
		return false, nil
	}
	if refused(err) {
		s.log.LogAttrs(ctx, slog.LevelInfo, "automatic pay match refused",
			slog.Int64("transaction_id", t.ID), slog.Int64("pay_source_id", source), slog.Any("error", err))
		return false, nil
	}
	return err == nil, err
}

// checkAutomaticPay returns the one pay date t can be, with the account
// locked, or errNotAutomatic: when t could be another date, was undone or
// rejected before, may be a transfer from another account of the owner, or
// another deposit could be the same date.
func checkAutomaticPay(ctx context.Context, tx pgx.Tx, t Transaction, source int64) (time.Time, error) {
	claims, err := payClaimsOf(ctx, tx, t)
	if err != nil {
		return time.Time{}, err
	}
	if len(claims) != 1 || claims[0].source.ID != source || claims[0].missed {
		return time.Time{}, errNotAutomatic
	}
	d := claims[0]
	var undone bool
	if _, err := readUndone(ctx, tx, t.AccountID, t.ID, &undone); err != nil {
		return time.Time{}, err
	}
	var no bool
	if err := tx.QueryRow(ctx, `select exists (select 1 from suggestions
			where transaction_id = $1 and target_kind = $2 and target_id = $3 and state = 'rejected')
		or exists (select 1 from transactions o join accounts a on a.id = o.account_id
			where o.account_id <> $4 and o.amount_cents = $5 and not o.pending and o.source <> 'expected' and a.removed_at is null
			  and a.owner_id = (select owner_id from accounts where id = $4) and abs(o.posted_on - $6::date) <= $7
			  and not exists (select 1 from bill_links l where l.transaction_id = o.id)
			  and not exists (select 1 from payment_links l where l.transaction_id = o.id)
			  and not exists (select 1 from transfer_pairs p where p.out_transaction_id = o.id or p.in_transaction_id = o.id)
			  and not exists (select 1 from expected_matches m where m.transaction_id = o.id))`,
		t.ID, TargetPay, source, t.AccountID, -int64(t.Amount), t.PostedOn, transferDays).Scan(&no); err != nil {
		return time.Time{}, fmt.Errorf("check automatic pay: %w", err)
	}
	if undone || no {
		return time.Time{}, errNotAutomatic
	}
	from, to := d.on.AddDate(0, 0, -expectedDays), d.on.AddDate(0, 0, expectedDays)
	others, err := openDeposits(ctx, tx, []int64{t.AccountID}, from, to)
	if err != nil {
		return time.Time{}, err
	}
	sources, err := paySourcesOf(ctx, tx, []int64{t.AccountID})
	if err != nil {
		return time.Time{}, err
	}
	open, err := openPayOf(ctx, tx, sources, from.AddDate(0, 0, -expectedDays), to.AddDate(0, 0, expectedDays))
	if err != nil {
		return time.Time{}, err
	}
	for _, o := range others {
		if o.ID != t.ID && slices.ContainsFunc(o.claims(open), d.is) {
			return time.Time{}, errNotAutomatic
		}
	}
	return d.on, nil
}

// matchPay matches txID, a deposit into acct, to a pay source's date on. A
// nil actor is myFi. The caller holds the account's lock and has checked
// edit rights. Its suggestions go, and the match is recorded.
func matchPay(ctx context.Context, tx pgx.Tx, actor *money.PersonID, txID, acct, source int64, on time.Time) error {
	t, err := linkable(ctx, tx, txID, acct, "transactionId")
	if err != nil {
		return err
	}
	if t.Amount <= 0 {
		return &ValidationError{Field: "transactionId", Message: "Only money into an account can be pay."}
	}
	l, err := linksOf(ctx, tx, txID)
	if err != nil {
		return err
	}
	if l.any() {
		return &ConflictError{Reason: reasonLinked}
	}
	p, err := scanPaySource(tx.QueryRow(ctx, `select `+payColumns+` from pay_sources where id = $1 and account_id = $2`, source, acct))
	if errors.Is(err, pgx.ErrNoRows) {
		return &ConflictError{Reason: reasonGone}
	}
	if err != nil {
		return fmt.Errorf("read pay source %d: %w", source, err)
	}
	open, err := openPayOf(ctx, tx, []PaySource{p}, on, on)
	if err != nil {
		return err
	}
	if len(open) == 0 {
		return &ConflictError{Reason: reasonPayAnswered}
	}
	var by *int64
	if actor != nil {
		a := int64(*actor)
		by = &a
	}
	if _, err := tx.Exec(ctx, `insert into expected_matches (transaction_id, account_id, description, expected_on, expected_cents,
			repeat, automatic, matched_by, pay, pay_source_id)
		values ($1, $2, $3, $4, $5, 'none', $6, $7, true, $8)`, txID, acct, p.Name, on, int64(p.Amount), actor == nil, by, p.ID); err != nil {
		return fmt.Errorf("store pay match: %w", err)
	}
	if _, err := tx.Exec(ctx, `delete from pay_missed where pay_source_id = $1 and pay_on = $2`, p.ID, on); err != nil {
		return fmt.Errorf("clear missed pay: %w", err)
	}
	if err := clearSuggestions(ctx, tx, txID); err != nil {
		return err
	}
	return record(ctx, tx, acct, actor, ActionPayMatched, payDateRecordOf(p, on), matchedRecord{TransactionID: txID})
}

// payDateRecord is a pay date as history stores it. Pay is in US dollars, whatever its
// account is in since.
type payDateRecord struct {
	Name     string      `json:"name"`
	On       string      `json:"payOn"`
	Amount   money.Cents `json:"amountCents"`
	Currency string      `json:"currency"`
}

func payDateRecordOf(p PaySource, on time.Time) payDateRecord {
	return payDateRecord{Name: p.Name, On: on.Format("2006-01-02"), Amount: p.Amount, Currency: usd}
}

// PayAnswer says what happened to one date of a pay source: the deposit it
// arrived as, or, with no TransactionID, that it is not coming.
type PayAnswer struct {
	On            time.Time
	TransactionID *int64
}

// AnswerPay records what happened to a pay date. It needs edit rights on the
// pay's account. The deposit is unlinked posted money into the same account,
// dated at most expectedDays days before the pay date; its amount may be
// anything, since the person picked it. Only a date that has passed can be
// not coming. A deposit can still be matched to that date later. A date that
// is matched, or already not coming, is a ConflictError, and a date the
// schedule does not have a ValidationError on "on".
func (s *Service) AnswerPay(ctx context.Context, actor money.PersonID, id int64, in PayAnswer) error {
	on := months.DateOf(in.On)
	return s.writePay(ctx, actor, id, func(tx pgx.Tx, p PaySource) error {
		if len(p.PayDates().Dates(on, on)) == 0 {
			return &ValidationError{Field: "on", Message: "This pay has no such date."}
		}
		if in.TransactionID != nil {
			t, err := linkable(ctx, tx, *in.TransactionID, p.AccountID, "transactionId")
			if errors.Is(err, ErrNotFound) {
				return &ValidationError{Field: "transactionId", Message: "Choose a deposit into the account the pay arrives in."}
			}
			if err != nil {
				return err
			}
			if t.PostedOn.Before(on.AddDate(0, 0, -expectedDays)) {
				return &ValidationError{Field: "transactionId", Message: "This deposit is more than 7 days before the pay date."}
			}
			return matchPay(ctx, tx, &actor, t.ID, p.AccountID, p.ID, on)
		}
		if !on.Before(s.today()) {
			return &ValidationError{Field: "on", Message: "This pay date has not passed yet."}
		}
		open, err := openPayOf(ctx, tx, []PaySource{p}, on, on)
		if err != nil {
			return err
		}
		if len(open) == 0 || open[0].missed {
			return &ConflictError{Reason: reasonPayAnswered}
		}
		if _, err := tx.Exec(ctx, `insert into pay_missed (pay_source_id, pay_on, person_id) values ($1, $2, $3)`, p.ID, on, int64(actor)); err != nil {
			return fmt.Errorf("store missed pay: %w", err)
		}
		set, err := membersOfAccount(ctx, tx, p.AccountID)
		if err != nil {
			return err
		}
		return recordBudget(ctx, tx, set, actor, ActionPayMissed, nil, payDateRecordOf(p, on))
	})
}

// matchAfterPay looks for matches after an account's pay was added or
// changed: its unlinked deposits from the last suggestDays days get their
// suggestions again, which matches those that fit. A failure is logged,
// never returned.
func (s *Service) matchAfterPay(ctx context.Context, acct int64) {
	deposits, err := openDeposits(ctx, s.db, []int64{acct}, s.today().AddDate(0, 0, -suggestDays), s.today())
	if err == nil {
		ids := make([]int64, len(deposits))
		for i, d := range deposits {
			ids[i] = d.ID
		}
		err = s.suggestFor(ctx, ids)
	}
	if err != nil && ctx.Err() == nil {
		s.log.LogAttrs(ctx, slog.LevelError, "link suggestions failed", slog.Int64("account_id", acct), slog.Any("error", err))
	}
}
