package accounts

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/financeday"
	"github.com/ReignBock/myfi/internal/match"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

// Link suggestions and auto-confirm.
//
// After each sync, and after a manually added transaction, myFi looks for
// links for each posted transaction that is in no link. Pending and expected
// transactions never get suggestions. A suggestion goes only to a person
// with edit rights on the transaction's account, one row per person; a bill
// suggestion also needs membership of the bill's group, and the account's
// owner must be a member too, or the link would be refused.
//
// Candidates, all scored by package match:
//   - bill: an expected bill of a recurring bill, in an unsettled month, with
//     no actual amount and no link. Money out only.
//   - payment: a card, loan or promotion the person can edit, with an amount
//     due that is not covered or handled. Money out only, and only with the
//     exact amount due or a description signal.
//   - transfer: money in on another account the person can edit, the same
//     amount, at most 3 days apart, in no transfer pair or bill link. Money
//     out only. An account with a payment candidate at or above the
//     threshold gives no transfer candidate: accepting the payment pairs
//     the transfer too.
//   - expected: an expected transaction of the same account, the same sign,
//     at most 7 days away, the amount within 20% of it.
//   - pay: a pay source of the same account with an open pay date at most 7
//     days away, the amount within 20% of it. Money in only (paymatch.go).
//
// A transaction in a link or a match (match.go) gets no suggestions. A posted
// synced charge whose only candidate is one expected transaction matches it by
// itself, with no switch (match.go), and so does a deposit whose only candidate
// is one pay date (paymatch.go).
//
// A candidate is stored when it scores match.Threshold or more, the best 3
// per transaction and person. A rejected one is never stored again.
//
// Auto-confirm: each person has a switch per recurring bill and per card, loan
// or promotion, offered after three accepted suggestions in a row for it. With
// it on, a new transaction whose only candidate is that target, with the amount
// in range, links at once, marked automatic, as that person and with that
// person's rights. A payment links at once only with the exact amount due or a
// description linked to it before. Two or more candidates never link by
// themselves. Undoing an automatic link returns the transaction to the
// suggestions, and it never links automatically again.

// Suggestion target kinds.
const (
	TargetBill     = "bill"
	TargetPayment  = "payment"
	TargetTransfer = "transfer"
	TargetExpected = "expected"
	TargetPay      = "pay"
)

// Auto-confirm target kinds: a bill that repeats, or a card, loan or promotion
// account.
const (
	AutoBill    = "bill"
	AutoAccount = "account"
)

// ActionExpectedMatched records an expected transaction matched to the real
// one that paid it.
const ActionExpectedMatched = "expected.matched"

const (
	// autoStreak is how many suggestions in a row a person accepts before
	// myFi offers auto-confirm.
	autoStreak = 3
	// maxSuggestions is how many suggestions one transaction keeps per person.
	maxSuggestions = 3
	// suggestDays is how far back a sync looks: transactions posted before
	// then are history, such as a backfill, and get no suggestions.
	suggestDays = 45
	// pastDescriptions is how many earlier links a candidate's descriptions
	// come from.
	pastDescriptions = 20
	// expectedDays is the most days an expected transaction may be from the
	// real one that matches it.
	expectedDays = 7
	// rangeBP is the range around an expected bill or transaction: 20%.
	rangeBP money.BasisPoints = 2000
)

const (
	reasonNotYet = "Confirm three suggestions in a row first."
	reasonGone   = "This suggestion no longer applies."
)

// Suggestion is a suggested link for one of the actor's transactions.
// Amount keeps the bank's sign. TargetID is a bill's due date for a bill, an
// account for a payment, the money in for a transfer, the expected transaction
// for an expected one, and the pay source for pay. EntryID is the split entry
// of a bill's due date and GroupID its group, nil for other kinds.
// TargetName is the bill's payee, the account's shown name, or the expected
// transaction's description.
//
// The rest describe the target for the person deciding, amounts as positive
// sizes. TargetOn and TargetAmount are the target's date and amount, which
// the page compares the transaction with: the bill's date and total, the
// due date and amount due it would count toward, the money in's date and
// amount, or the expected transaction's date and amount. A payment whose
// account has no open amount due left has neither. For a bill the total is
// its actual amount when it has one, as the bill page shows it, else its
// expected amount. Paid is how much of a payment's amount due is paid
// already. GroupName and Share are a bill's group and the actor's share of
// its total; nil for other kinds.
type Suggestion struct {
	ID            int64
	TransactionID int64
	AccountID     int64
	AccountName   string
	PostedOn      time.Time
	Amount        money.Cents
	Description   string
	TargetKind    string
	TargetID      int64
	EntryID       *int64
	TargetName    string
	GroupID       *int64
	Score         int
	TargetOn      *time.Time
	TargetAmount  *money.Cents
	GroupName     *string
	Share         *money.Cents
	Paid          *money.Cents
}

// AutoConfirm is one person's auto-confirm switch for a target. Streak is how
// many of its suggestions they accepted in a row. Offered is true once the
// switch may be turned on: the streak reached three, or it is on.
type AutoConfirm struct {
	On      bool
	Streak  int
	Offered bool
}

type autoKey struct {
	kind string
	id   int64
}

// candidate is a scored link target with what linking it needs.
type candidate struct {
	match.Candidate
	score   int
	key     *autoKey // nil when the kind has no auto-confirm
	groupID int64    // a bill's group
	entryID int64    // a bill's split entry
}

// suggestCache keeps what one run reads once per person.
type suggestCache struct {
	payments map[money.PersonID][]payTarget
	past     map[autoKey][]string
}

func newSuggestCache() *suggestCache {
	return &suggestCache{payments: map[money.PersonID][]payTarget{}, past: map[autoKey][]string{}}
}

// autoLinkable reports whether a lone candidate may link by itself: it has an
// auto-confirm switch and t's amount is in its range. A payment also needs the
// exact amount due or a description linked to it before; a word shared with the
// account's name only suggests it.
func autoLinkable(t match.Txn, c candidate) bool {
	if c.key == nil || !match.InRange(t, c.Candidate) {
		return false
	}
	if c.Kind == TargetPayment {
		return t.Amount == c.Expected || match.PastDescriptionMatches(t, c.Candidate)
	}
	return true
}

// payTarget is a card, loan or promotion a person can edit, with its open
// amounts due.
type payTarget struct {
	id    int64
	name  string
	items []Due
	past  []string
}

// suggestAfterSync suggests links for the posted transactions of a
// connection's accounts from the last suggestDays days that are in no link.
// Open suggestions are scored again and rejected ones stay rejected, so a
// run may repeat.
func (s *Service) suggestAfterSync(ctx context.Context, connID int64) error {
	from := s.today().AddDate(0, 0, -suggestDays)
	rows, err := s.db.Query(ctx, `select t.id from transactions t join accounts a on a.id = t.account_id
		where a.connection_id = $1 and a.removed_at is null and t.source = 'synced' and not t.pending
		  and t.posted_on >= $2
		  and not exists (select 1 from bill_links l where l.transaction_id = t.id)
		  and not exists (select 1 from payment_links l where l.transaction_id = t.id)
		  and not exists (select 1 from transfer_pairs p where p.out_transaction_id = t.id or p.in_transaction_id = t.id)
		  and not exists (select 1 from expected_matches m where m.transaction_id = t.id)
		order by t.posted_on, t.id`, connID, from)
	if err != nil {
		return fmt.Errorf("list transactions to suggest for: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return fmt.Errorf("list transactions to suggest for: %w", err)
	}
	return s.suggestFor(ctx, ids)
}

// suggestAfterSyncQuietly runs suggestAfterSync and logs a failure: a sync
// never fails because of its suggestions.
func (s *Service) suggestAfterSyncQuietly(ctx context.Context, connID int64) {
	if err := s.suggestAfterSync(ctx, connID); err != nil && ctx.Err() == nil {
		s.log.LogAttrs(ctx, slog.LevelError, "link suggestions failed",
			slog.Int64("connection_id", connID), slog.Any("error", err))
	}
}

// suggestQuietly suggests links for one transaction and logs a failure.
func (s *Service) suggestQuietly(ctx context.Context, txID int64) {
	if err := s.suggestFor(ctx, []int64{txID}); err != nil && ctx.Err() == nil {
		s.log.LogAttrs(ctx, slog.LevelError, "link suggestions failed",
			slog.Int64("transaction_id", txID), slog.Any("error", err))
	}
}

// suggestFor suggests links for each transaction. A failure for one does not
// stop the others.
func (s *Service) suggestFor(ctx context.Context, ids []int64) error {
	cache := newSuggestCache()
	var errs []error
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.suggestOne(ctx, id, cache); err != nil {
			errs = append(errs, fmt.Errorf("transaction %d: %w", id, err))
		}
	}
	return errors.Join(errs...)
}

// plan is what one person gets for a transaction.
type plan struct {
	person money.PersonID
	cands  []candidate // at or above the threshold, best first
	prior  bool        // the person had suggestion rows for it before
}

// suggestOne reads, in one snapshot, the transaction's editors and their
// candidates, then for each editor in ID order either links automatically or
// stores suggestions. Reads and writes never nest, so it needs one pool
// connection at a time.
func (s *Service) suggestOne(ctx context.Context, txID int64, cache *suggestCache) error {
	var t Transaction
	var plans []plan
	var undone bool
	err := s.snapshot(ctx, func(tx pgx.Tx) error {
		plans = nil
		var err error
		t, err = scanTransaction(tx.QueryRow(ctx, `select `+transactionColumns+` from transactions where id = $1`, txID))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read transaction: %w", err)
		}
		if t.Pending || t.Source == SourceExpected {
			return nil
		}
		l, err := linksOf(ctx, tx, txID)
		if err != nil || l.any() {
			return err
		}
		var owner int64
		if err := tx.QueryRow(ctx, `select owner_id from accounts where id = $1`, t.AccountID).Scan(&owner); err != nil {
			return fmt.Errorf("read account: %w", err)
		}
		undoneBills, err := readUndone(ctx, tx, t.AccountID, txID, &undone)
		if err != nil {
			return err
		}
		editors, err := editorsOf(ctx, tx, t.AccountID)
		if err != nil {
			return err
		}
		for _, p := range editors {
			cands, err := s.candidates(ctx, tx, p, money.PersonID(owner), t, undoneBills, cache)
			if err != nil {
				return err
			}
			var prior bool
			if err := tx.QueryRow(ctx, `select exists (select 1 from suggestions where transaction_id = $1 and person_id = $2)`,
				txID, int64(p)).Scan(&prior); err != nil {
				return fmt.Errorf("read suggestions: %w", err)
			}
			plans = append(plans, plan{person: p, cands: cands, prior: prior})
		}
		return nil
	})
	if err != nil {
		return err
	}
	if len(plans) > 0 && !undone {
		linked, err := s.autoArrived(ctx, t)
		if linked {
			*cache = *newSuggestCache()
		}
		if err != nil || linked {
			return err
		}
	}
	if expID, ok := loneExpected(t, plans); ok && !undone {
		matched, err := s.autoMatch(ctx, t, expID)
		if err != nil || matched {
			return err
		}
	}
	if source, ok := lonePay(t, plans); ok && !undone {
		matched, err := s.autoPay(ctx, t, source)
		if err != nil || matched {
			return err
		}
	}
	txn := txnOf(t)
	for _, p := range plans {
		if !undone && !p.prior && len(p.cands) == 1 && autoLinkable(txn, p.cands[0]) {
			linked, err := s.autoLink(ctx, p.person, t, p.cands[0])
			if err != nil {
				return err
			}
			if linked {
				// The link removed every suggestion for the transaction. The
				// amounts due it covers and the past descriptions have
				// changed for everyone who sees the target.
				*cache = *newSuggestCache()
				return nil
			}
		}
		if err := s.storeSuggestions(ctx, p.person, txID, p.cands); err != nil {
			return err
		}
	}
	return nil
}

// readUndone reads the links a person removed from the transaction, whoever
// made them. Any one sets *undone: the transaction never links automatically
// again. It returns the bills among them, which stay candidates though they
// keep the actual amount their link gave them.
func readUndone(ctx context.Context, q querier, acct, txID int64, undone *bool) ([]int64, error) {
	rows, err := q.Query(ctx, `select before->>'kind', before->>'billId' from account_history
		where account_id = $1 and action = $2 and before->>'transactionId' = $3`,
		acct, ActionUnlink, strconv.FormatInt(txID, 10))
	if err != nil {
		return nil, fmt.Errorf("read undone links: %w", err)
	}
	type undoneRow struct{ kind, bill *string }
	got, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (undoneRow, error) {
		var u undoneRow
		err := r.Scan(&u.kind, &u.bill)
		return u, err
	})
	if err != nil {
		return nil, fmt.Errorf("read undone links: %w", err)
	}
	*undone = len(got) > 0
	var bills []int64
	for _, u := range got {
		if u.kind == nil || *u.kind != linkBill || u.bill == nil {
			continue
		}
		if id, err := strconv.ParseInt(*u.bill, 10, 64); err == nil {
			bills = append(bills, id)
		}
	}
	return bills, nil
}

func txnOf(t Transaction) match.Txn {
	return match.Txn{Amount: abs(t.Amount), On: t.PostedOn, Description: t.Description}
}

func abs(c money.Cents) money.Cents {
	if c < 0 {
		return -c
	}
	return c
}

// editorsOf returns the people with edit rights on an account who still have
// access, in ID order: its owner, and those it is shared with for editing
// unless it is hidden. Each is checked again with rightsOn.
func editorsOf(ctx context.Context, q querier, acct int64) ([]money.PersonID, error) {
	rows, err := q.Query(ctx, `select p.id from accounts a join people p on p.id = a.owner_id
			where a.id = $1 and a.removed_at is null and p.access_removed_at is null
		union
		select p.id from accounts a join account_shares s on s.account_id = a.id join people p on p.id = s.person_id
			where a.id = $1 and a.removed_at is null and not a.hidden and s.rights = 'edit' and p.access_removed_at is null
		order by 1`, acct)
	if err != nil {
		return nil, fmt.Errorf("list editors: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, fmt.Errorf("list editors: %w", err)
	}
	var out []money.PersonID
	for _, id := range ids {
		ok, err := canEdit(ctx, q, money.PersonID(id), acct)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, money.PersonID(id))
		}
	}
	return out, nil
}

// canEdit reports whether the actor has edit rights on an account. No rights
// at all is false, not an error.
func canEdit(ctx context.Context, q querier, actor money.PersonID, acct int64) (bool, error) {
	have, err := rightsOn(ctx, q, actor, acct)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return have.atLeast(RightsEdit), nil
}

// candidates returns the person's candidates for t at or above the
// threshold, best first. owner is the owner of t's account.
func (s *Service) candidates(ctx context.Context, q querier, p, owner money.PersonID, t Transaction, undoneBills []int64, cache *suggestCache) ([]candidate, error) {
	txn := txnOf(t)
	// kept scores candidates and keeps those at or above the threshold.
	kept := func(cs []candidate) []candidate {
		var out []candidate
		for _, c := range cs {
			c.score = match.Score(txn, c.Candidate)
			if c.score >= match.Threshold {
				out = append(out, c)
			}
		}
		return out
	}
	var out []candidate
	if t.Amount < 0 {
		bills, err := billCandidates(ctx, q, p, owner, undoneBills, cache)
		if err != nil {
			return nil, err
		}
		all, err := s.paymentCandidates(ctx, q, p, t, cache)
		if err != nil {
			return nil, err
		}
		// Only a payment worth suggesting stands in for the transfer on its
		// account; a weaker one leaves the transfer to be suggested.
		pays := kept(all)
		paid := map[int64]bool{}
		for _, c := range pays {
			paid[c.ID] = true
		}
		transfers, err := transferCandidates(ctx, q, p, t, paid)
		if err != nil {
			return nil, err
		}
		out = slices.Concat(kept(bills), pays, kept(transfers))
	}
	exp, err := expectedCandidates(ctx, q, t)
	if err != nil {
		return nil, err
	}
	pays, err := payCandidates(ctx, q, t)
	if err != nil {
		return nil, err
	}
	out = slices.Concat(out, kept(exp), kept(pays))
	order := map[string]int{TargetBill: 0, TargetPayment: 1, TargetTransfer: 2, TargetExpected: 3, TargetPay: 4}
	slices.SortStableFunc(out, func(a, b candidate) int {
		if a.score != b.score {
			return b.score - a.score
		}
		if a.Kind != b.Kind {
			return order[a.Kind] - order[b.Kind]
		}
		return int(a.ID - b.ID)
	})
	return out, nil
}

// billCandidates returns the expected bills of recurring bills that p and
// owner share a group for, in unsettled months, with no actual amount and no
// link. A bill in undoneBills, whose link to the transaction was
// removed, may keep the actual amount that link gave it.
func billCandidates(ctx context.Context, q querier, p, owner money.PersonID, undoneBills []int64, cache *suggestCache) ([]candidate, error) {
	rows, err := q.Query(ctx, `select d.id, e.id, e.group_id, e.payee, e.bill_date, e.expected_cents, b.id
		from split_entries e join bill_dues d on d.id = e.bill_due_id join bills b on b.id = d.bill_id
		where e.deleted_at is null and b.repeat <> 'never' and e.expected_cents is not null
		  and (e.actual_cents is null or e.id = any($3))
		  and exists (select 1 from group_members m where m.group_id = e.group_id and m.person_id = $1)
		  and exists (select 1 from group_members m where m.group_id = e.group_id and m.person_id = $2)
		  and not exists (select 1 from bill_links l where `+linkOfEntry+`)
		  and not exists (select 1 from settled_months s where s.group_id = e.group_id and s.month = e.month)
		order by e.id`, int64(p), int64(owner), undoneBills)
	if err != nil {
		return nil, fmt.Errorf("list bill candidates: %w", err)
	}
	type billRow struct {
		due, entry, group, bill int64
		payee                   string
		on                      time.Time
		expected                int64
	}
	got, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (billRow, error) {
		var b billRow
		err := r.Scan(&b.due, &b.entry, &b.group, &b.payee, &b.on, &b.expected, &b.bill)
		return b, err
	})
	if err != nil {
		return nil, fmt.Errorf("list bill candidates: %w", err)
	}
	var out []candidate
	for _, b := range got {
		key := autoKey{AutoBill, b.bill}
		past, ok := cache.past[key]
		if !ok {
			past, err = collectStrings(ctx, q, `select l.snap_description from bill_links l join bill_dues d on d.id = l.bill_due_id
				where d.bill_id = $1 order by l.at desc, l.id desc limit $2`, b.bill, pastDescriptions)
			if err != nil {
				return nil, err
			}
			cache.past[key] = past
		}
		low, high := match.Around(money.Cents(b.expected), rangeBP)
		out = append(out, candidate{
			Candidate: match.Candidate{Kind: TargetBill, ID: b.due, Name: b.payee, Expected: money.Cents(b.expected),
				Low: low, High: high, On: b.on, PastDescriptions: past},
			key: &key, groupID: b.group, entryID: b.entry,
		})
	}
	return out, nil
}

// paymentCandidates returns, for each card, loan or promotion p can edit
// other than t's own account, its open amount due nearest t's date.
func (s *Service) paymentCandidates(ctx context.Context, q querier, p money.PersonID, t Transaction, cache *suggestCache) ([]candidate, error) {
	targets, ok := cache.payments[p]
	if !ok {
		var err error
		if targets, err = s.payTargets(ctx, q, p); err != nil {
			return nil, err
		}
		cache.payments[p] = targets
	}
	var out []candidate
	for _, pt := range targets {
		if pt.id == t.AccountID {
			continue
		}
		best := nearestDue(pt.items, t.PostedOn)
		if best == nil {
			continue
		}
		c := match.Candidate{Kind: TargetPayment, ID: pt.id, Name: pt.name, Expected: best.Amount,
			Low: 1, High: best.Amount, On: best.DueOn, PastDescriptions: pt.past}
		// The range is wide, so a payment needs the exact amount
		// due or a description signal. Range and date alone never suggest one.
		if txn := txnOf(t); txn.Amount != c.Expected && !match.DescriptionMatches(txn, c) {
			continue
		}
		out = append(out, candidate{Candidate: c, key: &autoKey{AutoAccount, pt.id}})
	}
	return out, nil
}

// payTargets reads the cards, loans and promotions p can edit, each with its
// amounts due, as p sees them, that are not covered or handled.
func (s *Service) payTargets(ctx context.Context, q querier, p money.PersonID) ([]payTarget, error) {
	rows, err := q.Query(ctx, `select a.id from accounts a
		left join account_shares s on s.account_id = a.id and s.person_id = $1
		where a.removed_at is null and a.kind = any($2) and (a.owner_id = $1 or (s.rights = 'edit' and not a.hidden))
		order by a.id`, int64(p), []string{KindCard, KindLoan, KindPromotion})
	if err != nil {
		return nil, fmt.Errorf("list payment candidates: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, fmt.Errorf("list payment candidates: %w", err)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	days, err := financeDaysOf(ctx, q, p)
	if err != nil {
		return nil, err
	}
	var out []payTarget
	for _, id := range ids {
		if ok, err := canEdit(ctx, q, p, id); err != nil || !ok {
			if err != nil {
				return nil, err
			}
			continue
		}
		a, err := s.readDueAccount(ctx, q, id)
		if err != nil {
			return nil, err
		}
		items, err := dueItems(ctx, q, a, days, s.today())
		if err != nil {
			return nil, err
		}
		pt := payTarget{id: id, name: a.name, items: openDue(items)}
		if len(pt.items) == 0 {
			continue
		}
		if pt.past, err = collectStrings(ctx, q, `select snap_description from payment_links
			where target_account_id = $1 order by at desc, id desc limit $2`, id, pastDescriptions); err != nil {
			return nil, err
		}
		out = append(out, pt)
	}
	return out, nil
}

// openDue returns the amounts due a payment may still count toward: not
// covered, not handled, and more than zero.
func openDue(items []Due) []Due {
	var out []Due
	for _, d := range items {
		if !d.Covered && !d.Handled && d.Amount > 0 {
			out = append(out, d)
		}
	}
	return out
}

// nearestDue returns the amount due nearest the date on, the earlier one on
// a tie, or nil when there is none.
func nearestDue(items []Due, on time.Time) *Due {
	var best *Due
	for i := range items {
		d := &items[i]
		if best == nil || daysBetween(d.DueOn, on) < daysBetween(best.DueOn, on) {
			best = d
		}
	}
	return best
}

// transferCandidates returns the money in, on other accounts p can edit,
// that could be t's other half. Accounts in skip give none.
func transferCandidates(ctx context.Context, q querier, p money.PersonID, t Transaction, skip map[int64]bool) ([]candidate, error) {
	rows, err := q.Query(ctx, `select t.id, t.account_id, t.posted_on, coalesce(a.display_name, a.name)
		from transactions t join accounts a on a.id = t.account_id
		where t.account_id <> $1 and t.amount_cents = $2 and not t.pending and t.source <> 'expected'
		  and abs(t.posted_on - $3::date) <= $4 and a.removed_at is null
		  and not exists (select 1 from transfer_pairs p where p.out_transaction_id = t.id or p.in_transaction_id = t.id)
		  and not exists (select 1 from bill_links l where l.transaction_id = t.id)
		  and not exists (select 1 from expected_matches m where m.transaction_id = t.id)
		order by t.id`, t.AccountID, -int64(t.Amount), t.PostedOn, transferDays)
	if err != nil {
		return nil, fmt.Errorf("list transfer candidates: %w", err)
	}
	type inRow struct {
		id, acct int64
		on       time.Time
		name     string
	}
	got, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (inRow, error) {
		var i inRow
		err := r.Scan(&i.id, &i.acct, &i.on, &i.name)
		return i, err
	})
	if err != nil {
		return nil, fmt.Errorf("list transfer candidates: %w", err)
	}
	var out []candidate
	for _, in := range got {
		if skip[in.acct] {
			continue
		}
		ok, err := canEdit(ctx, q, p, in.acct)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		m := -t.Amount
		out = append(out, candidate{Candidate: match.Candidate{Kind: TargetTransfer, ID: in.id, Name: in.name,
			Expected: m, Low: m, High: m, On: in.on}})
	}
	return out, nil
}

// expectedCandidates returns the expected transactions of t's account with
// t's sign whose range takes t's amount.
func expectedCandidates(ctx context.Context, q querier, t Transaction) ([]candidate, error) {
	rows, err := q.Query(ctx, `select `+transactionColumns+` from transactions
		where account_id = $1 and source = 'expected' and sign(amount_cents) = sign($2::bigint) order by id`,
		t.AccountID, int64(t.Amount))
	if err != nil {
		return nil, fmt.Errorf("list expected candidates: %w", err)
	}
	got, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Transaction, error) { return scanTransaction(r) })
	if err != nil {
		return nil, fmt.Errorf("list expected candidates: %w", err)
	}
	var out []candidate
	for _, e := range got {
		if fitsExpected(t, e) {
			out = append(out, candidate{Candidate: expectedCandidate(e)})
		}
	}
	return out, nil
}

func collectStrings(ctx context.Context, q querier, sql string, args ...any) ([]string, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("read past descriptions: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("read past descriptions: %w", err)
	}
	return out, nil
}

func daysBetween(a, b time.Time) int {
	d := int(dateOf(a).Sub(dateOf(b)).Hours() / 24)
	if d < 0 {
		return -d
	}
	return d
}

// autoLink links t to c as p, marked automatic, when p's switch for c is on.
// It reports whether it linked. A link the rules refuse, such as a bill
// whose month was just settled, is not an error: the caller stores the
// suggestion instead.
func (s *Service) autoLink(ctx context.Context, p money.PersonID, t Transaction, c candidate) (bool, error) {
	var on bool
	err := s.db.QueryRow(ctx, `select "on" from auto_confirm where person_id = $1 and target_kind = $2 and target_id = $3`,
		int64(p), c.key.kind, c.key.id).Scan(&on)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !on {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read auto-confirm: %w", err)
	}
	err = fromSplits(pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		switch c.Kind {
		case TargetBill:
			return s.linkToBill(ctx, tx, p, t.ID, t.AccountID, c.groupID, c.entryID, true)
		case TargetPayment:
			return linkPaymentTx(ctx, tx, p, t.ID, t.AccountID, c.ID, true)
		}
		return fmt.Errorf("no automatic link for %s", c.Kind)
	}))
	if refused(err) {
		s.log.LogAttrs(ctx, slog.LevelInfo, "automatic link refused",
			slog.Int64("transaction_id", t.ID), slog.String("target_kind", c.Kind), slog.Any("error", err))
		return false, nil
	}
	return err == nil, err
}

// refused reports whether err is a link the rules or rights refused, not a
// failure.
func refused(err error) bool {
	var v *ValidationError
	var c *ConflictError
	return errors.Is(err, ErrNotFound) || errors.Is(err, ErrForbidden) || errors.Is(err, errNoSplits) ||
		errors.As(err, &v) || errors.As(err, &c)
}

// storeSuggestions stores a person's suggestions for a transaction: each
// candidate is added, or its open row scored again; a rejected row stays
// rejected. Open rows for targets outside the best maxSuggestions go, even
// with no candidates left.
func (s *Service) storeSuggestions(ctx context.Context, p money.PersonID, txID int64, cands []candidate) error {
	top := cands[:min(len(cands), maxSuggestions)]
	kinds := make([]string, len(top))
	ids := make([]int64, len(top))
	for i, c := range top {
		kinds[i], ids[i] = c.Kind, c.ID
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// Open rows whose target is no longer among the best
		// candidates go first, so they never crowd out the current ones.
		if _, err := tx.Exec(ctx, `delete from suggestions s where s.transaction_id = $1 and s.person_id = $2 and s.state = 'open'
			and not exists (select 1 from unnest($3::text[], $4::bigint[]) k(kind, id) where k.kind = s.target_kind and k.id = s.target_id)`,
			txID, int64(p), kinds, ids); err != nil {
			return fmt.Errorf("remove stale suggestions: %w", err)
		}
		for _, c := range top {
			if _, err := tx.Exec(ctx, `insert into suggestions (transaction_id, person_id, target_kind, target_id, score)
				values ($1, $2, $3, $4, $5)
				on conflict (transaction_id, person_id, target_kind, target_id) do update set score = excluded.score
					where suggestions.state = 'open'`, txID, int64(p), c.Kind, c.ID, c.score); err != nil {
				return fmt.Errorf("store suggestion: %w", err)
			}
		}
		return nil
	})
}

// Suggestions lists the actor's open suggestions, newest transaction first,
// then best first. It leaves out any the actor could no longer accept: the
// transaction is linked or its account no longer editable by the actor, or
// the target is gone, linked, or out of the actor's reach.
func (s *Service) Suggestions(ctx context.Context, actor money.PersonID) ([]Suggestion, error) {
	if err := requirePerson(ctx, s.db, actor); err != nil {
		return nil, err
	}
	out := []Suggestion{}
	err := s.snapshot(ctx, func(tx pgx.Tx) error {
		dues := &dueCache{items: map[int64][]Due{}}
		rows, err := tx.Query(ctx, `select s.id, s.transaction_id, t.account_id, coalesce(a.display_name, a.name),
				t.posted_on, t.amount_cents, t.description, s.target_kind, s.target_id, s.score
			from suggestions s join transactions t on t.id = s.transaction_id join accounts a on a.id = t.account_id
			where s.person_id = $1 and s.state = 'open' and not t.pending and t.source <> 'expected'
			  and not exists (select 1 from bill_links l where l.transaction_id = t.id)
			  and not exists (select 1 from payment_links l where l.transaction_id = t.id)
			  and not exists (select 1 from transfer_pairs p where p.out_transaction_id = t.id or p.in_transaction_id = t.id)
			  and not exists (select 1 from expected_matches m where m.transaction_id = t.id)
			order by t.posted_on desc, t.id desc, s.score desc, s.id`, int64(actor))
		if err != nil {
			return fmt.Errorf("list suggestions: %w", err)
		}
		got, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Suggestion, error) {
			var g Suggestion
			var amount int64
			err := r.Scan(&g.ID, &g.TransactionID, &g.AccountID, &g.AccountName, &g.PostedOn, &amount, &g.Description,
				&g.TargetKind, &g.TargetID, &g.Score)
			g.Amount = money.Cents(amount)
			return g, err
		})
		if err != nil {
			return fmt.Errorf("list suggestions: %w", err)
		}
		for _, g := range got {
			ok, err := canEdit(ctx, tx, actor, g.AccountID)
			if err != nil {
				return err
			}
			if !ok {
				continue
			}
			ok, err = s.describeTarget(ctx, tx, actor, &g, dues)
			if err != nil {
				return err
			}
			if ok {
				out = append(out, g)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// describeTarget fills in what g links to: its name, date and amount, and
// for a bill its group and the actor's share. It reports false when the
// actor could no longer link to the target.
func (s *Service) describeTarget(ctx context.Context, q querier, actor money.PersonID, g *Suggestion, dues *dueCache) (bool, error) {
	var err error
	var on time.Time
	var amount int64
	switch g.TargetKind {
	case TargetBill:
		var entry, group int64
		var groupName string
		err = q.QueryRow(ctx, `select e.id, e.payee, e.group_id, sg.name, e.bill_date, coalesce(e.actual_cents, e.expected_cents, 0)
			from split_entries e join split_groups sg on sg.id = e.group_id
			where e.bill_due_id = $1 and e.deleted_at is null
			  and exists (select 1 from group_members m where m.group_id = e.group_id and m.person_id = $2)
			  and not exists (select 1 from bill_links l where `+linkOfEntry+`)
			  and not exists (select 1 from settled_months s where s.group_id = e.group_id and s.month = e.month)`,
			g.TargetID, int64(actor)).Scan(&entry, &g.TargetName, &group, &groupName, &on, &amount)
		if err == nil {
			g.EntryID, g.GroupID, g.GroupName = &entry, &group, &groupName
			g.Share, err = shareOf(ctx, q, actor, entry, money.Cents(amount))
		}
	case TargetPayment:
		var ok bool
		if ok, err = canEdit(ctx, q, actor, g.TargetID); err != nil || !ok {
			return false, err
		}
		var kind string
		err = q.QueryRow(ctx, `select coalesce(display_name, name), kind from accounts where id = $1`, g.TargetID).Scan(&g.TargetName, &kind)
		if err == nil && !paymentKind(kind) {
			return false, nil
		}
		if err == nil {
			err = s.describeDue(ctx, q, actor, g, dues)
		}
	case TargetTransfer:
		var acct int64
		err = q.QueryRow(ctx, `select t.account_id, coalesce(a.display_name, a.name), t.posted_on, t.amount_cents
			from transactions t join accounts a on a.id = t.account_id
			where t.id = $1 and not t.pending and t.source <> 'expected'
			  and not exists (select 1 from transfer_pairs p where p.out_transaction_id = t.id or p.in_transaction_id = t.id)
			  and not exists (select 1 from bill_links l where l.transaction_id = t.id)
			  and not exists (select 1 from expected_matches m where m.transaction_id = t.id)`, g.TargetID).
			Scan(&acct, &g.TargetName, &on, &amount)
		if err == nil {
			var ok bool
			if ok, err = canEdit(ctx, q, actor, acct); err != nil || !ok {
				return false, err
			}
		}
	case TargetExpected:
		err = q.QueryRow(ctx, `select description, posted_on, amount_cents from transactions
			where id = $1 and account_id = $2 and source = 'expected'`,
			g.TargetID, g.AccountID).Scan(&g.TargetName, &on, &amount)
	case TargetPay:
		claims, err := payClaimsOf(ctx, q, Transaction{ID: g.TransactionID, AccountID: g.AccountID, PostedOn: g.PostedOn,
			Amount: g.Amount, Description: g.Description})
		if err != nil {
			return false, err
		}
		d := nearestPay(ofSource(claims, g.TargetID), g.PostedOn)
		if d == nil {
			return false, nil
		}
		g.TargetName, on, amount = d.source.Name, d.on, int64(d.source.Amount)
	default:
		return false, nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read suggestion target: %w", err)
	}
	if g.TargetKind != TargetPayment {
		size := abs(money.Cents(amount))
		g.TargetOn, g.TargetAmount = &on, &size
	}
	return true, nil
}

// shareOf returns the actor's share of a bill's total, split by the bill's
// portions, or nil when the total or the portions cannot be split.
func shareOf(ctx context.Context, q querier, actor money.PersonID, billID int64, total money.Cents) (*money.Cents, error) {
	rows, err := q.Query(ctx, `select person_id, bp from split_entry_portions where entry_id = $1 order by person_id`, billID)
	if err != nil {
		return nil, fmt.Errorf("read bill portions: %w", err)
	}
	portions, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (money.Portion, error) {
		var person int64
		var bp int32
		err := r.Scan(&person, &bp)
		return money.Portion{Person: money.PersonID(person), BP: money.BasisPoints(bp)}, err
	})
	if err != nil {
		return nil, fmt.Errorf("read bill portions: %w", err)
	}
	shares, err := money.Split(total, portions)
	if err != nil {
		// A bill that cannot be split shows no share.
		return nil, nil //nolint:nilerr // the share is optional
	}
	var mine money.Cents
	for _, sh := range shares {
		if sh.Person == actor {
			mine = sh.Amount
		}
	}
	return &mine, nil
}

// dueCache keeps, for one Suggestions call, the actor's finance days and the
// amounts due of each account, so each is read once however many
// suggestions name it.
type dueCache struct {
	days     financeday.Days
	haveDays bool
	items    map[int64][]Due
}

// describeDue fills in a payment suggestion's due date, amount due and what
// is paid of it: the open amount due nearest the transaction's date, as the
// actor sees it, the one the match compared with. With none left open it
// leaves all three nil.
func (s *Service) describeDue(ctx context.Context, q querier, actor money.PersonID, g *Suggestion, dues *dueCache) error {
	items, ok := dues.items[g.TargetID]
	if !ok {
		if !dues.haveDays {
			days, err := financeDaysOf(ctx, q, actor)
			if err != nil {
				return err
			}
			dues.days, dues.haveDays = days, true
		}
		a, err := s.readDueAccount(ctx, q, g.TargetID)
		if err != nil {
			return err
		}
		all, err := dueItems(ctx, q, a, dues.days, s.today())
		if err != nil {
			return err
		}
		items = openDue(all)
		dues.items[g.TargetID] = items
	}
	if d := nearestDue(items, g.PostedOn); d != nil {
		on, amount, paid := d.DueOn, d.Amount, d.Paid
		g.TargetOn, g.TargetAmount, g.Paid = &on, &amount, &paid
	}
	return nil
}

// Accept makes the link a suggestion proposes, through the same rules as
// LinkToBill, LinkPayment and LinkTransfer; for an expected transaction it
// makes a match, not automatic. Only the person it was made for can accept it,
// with edit rights on the account: anyone else gets ErrNotFound. The
// transaction's suggestions all go, for everyone. For a recurring bill or a
// card, loan or promotion the person's streak goes up by one. A transaction
// linked meanwhile gives a ConflictError, and the suggestion goes.
func (s *Service) Accept(ctx context.Context, actor money.PersonID, suggestionID int64) error {
	if actor <= 0 {
		return ErrNotFound
	}
	var txID, target int64
	var kind string
	err := s.db.QueryRow(ctx, `select transaction_id, target_kind, target_id from suggestions
		where id = $1 and person_id = $2 and state = 'open'`, suggestionID, int64(actor)).Scan(&txID, &kind, &target)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("read suggestion: %w", err)
	}
	acct, err := accountOfTransaction(ctx, s.db, txID)
	if err != nil {
		return err
	}
	if ok, err := canEdit(ctx, s.db, actor, acct); err != nil || !ok {
		if err != nil {
			return err
		}
		return ErrNotFound
	}
	err = fromSplits(pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		l, err := linksOf(ctx, tx, txID)
		if err != nil {
			return err
		}
		if l.any() {
			return &ConflictError{Reason: reasonLinked}
		}
		var key *autoKey
		switch kind {
		case TargetBill:
			var group, entry, bill int64
			err := tx.QueryRow(ctx, `select e.group_id, e.id, d.bill_id from split_entries e join bill_dues d on d.id = e.bill_due_id
				where d.id = $1`, target).Scan(&group, &entry, &bill)
			if errors.Is(err, pgx.ErrNoRows) {
				return &ConflictError{Reason: reasonGone}
			}
			if err != nil {
				return fmt.Errorf("read bill: %w", err)
			}
			if err := s.linkToBill(ctx, tx, actor, txID, acct, group, entry, false); err != nil {
				return err
			}
			key = &autoKey{AutoBill, bill}
		case TargetPayment:
			if err := linkPaymentTx(ctx, tx, actor, txID, acct, target, false); err != nil {
				return err
			}
			key = &autoKey{AutoAccount, target}
		case TargetTransfer:
			in, err := accountOfTransaction(ctx, tx, target)
			if errors.Is(err, ErrNotFound) {
				return &ConflictError{Reason: reasonGone}
			}
			if err != nil {
				return err
			}
			if err := linkTransferTx(ctx, tx, actor, txID, acct, target, in); err != nil {
				return err
			}
		case TargetExpected:
			if err := matchExpected(ctx, tx, &actor, txID, acct, target, false); err != nil {
				return err
			}
		case TargetPay:
			if err := lockForEdit(ctx, tx, actor, acct); err != nil {
				return err
			}
			t, err := linkable(ctx, tx, txID, acct, "transactionId")
			if err != nil {
				return err
			}
			claims, err := payClaimsOf(ctx, tx, t)
			if err != nil {
				return err
			}
			d := nearestPay(ofSource(claims, target), t.PostedOn)
			if d == nil {
				return &ConflictError{Reason: reasonGone}
			}
			if err := matchPay(ctx, tx, &actor, txID, acct, target, d.on); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unknown suggestion kind %q", kind)
		}
		if err := clearSuggestions(ctx, tx, txID); err != nil {
			return err
		}
		if key == nil {
			return nil
		}
		if _, err := tx.Exec(ctx, `insert into auto_confirm (person_id, target_kind, target_id, streak) values ($1, $2, $3, 1)
			on conflict (person_id, target_kind, target_id) do update set streak = auto_confirm.streak + 1`,
			int64(actor), key.kind, key.id); err != nil {
			return fmt.Errorf("count the streak: %w", err)
		}
		return nil
	}))
	var c *ConflictError
	if errors.As(err, &c) && (c.Reason == reasonLinked || c.Reason == reasonGone) {
		if _, derr := s.db.Exec(ctx, `delete from suggestions where id = $1`, suggestionID); derr != nil {
			return errors.Join(err, fmt.Errorf("remove suggestion: %w", derr))
		}
	}
	return err
}

// matchedRecord is what an expected transaction's match records.
type matchedRecord struct {
	TransactionID int64   `json:"transactionId"`
	NextOn        *string `json:"nextOn,omitempty"`
}

// commentedRecord is what a comment or a rejected suggestion records: the
// transaction, never the comment text.
type commentedRecord struct {
	TransactionID int64  `json:"transactionId"`
	Description   string `json:"description"`
}

// autoConfirmRecord is what an auto-confirm change records. The recurring
// bill's payee shows in the group's history; an account's own history leaves
// the field out.
type autoConfirmRecord struct {
	On              bool   `json:"on"`
	RecurringBillID int64  `json:"recurringBillId,omitempty"`
	Payee           string `json:"payee,omitempty"`
}

// lockAccount locks an account for a change myFi makes by itself.
func lockAccount(ctx context.Context, tx pgx.Tx, acct int64) error {
	var locked int64
	err := tx.QueryRow(ctx, `select id from accounts where id = $1 and removed_at is null for update`, acct).Scan(&locked)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("lock account %d: %w", acct, err)
	}
	return nil
}

// matchExpected matches txID, a real transaction of acct, to expID, an expected
// transaction of the same account. The match keeps what the expected
// transaction was; then a one-off one goes and a repeating one moves to its
// next date. The real transaction becomes a budget bill, so budgeting counts it
// as a bill, not as spending. Its suggestions go, and the match is recorded. A
// nil actor is myFi, with automatic true: no rights are checked, and
// checkAutomatic must pass. When expID is the other side of a manually added
// transaction and the amounts agree, txID is linked to that one instead
// (arrived).
func matchExpected(ctx context.Context, tx pgx.Tx, actor *money.PersonID, txID, acct, expID int64, automatic bool) error {
	if actor != nil {
		if err := lockForEdit(ctx, tx, *actor, acct); err != nil {
			return err
		}
	} else if err := lockAccount(ctx, tx, acct); err != nil {
		return err
	}
	t, err := linkable(ctx, tx, txID, acct, "transactionId")
	if err != nil {
		return err
	}
	l, err := linksOf(ctx, tx, txID)
	if err != nil {
		return err
	}
	if l.any() {
		return &ConflictError{Reason: reasonLinked}
	}
	e, err := scanTransaction(tx.QueryRow(ctx, `select `+transactionColumns+` from transactions
		where id = $1 and account_id = $2 and source = 'expected'`, expID, acct))
	if errors.Is(err, pgx.ErrNoRows) {
		return &ConflictError{Reason: reasonGone}
	}
	if err != nil {
		return fmt.Errorf("read expected transaction: %w", err)
	}
	if (e.Amount < 0) != (t.Amount < 0) {
		return &ValidationError{Field: "targetId", Message: "Money in matches money in, and money out matches money out."}
	}
	half, err := halfOf(ctx, tx, expID)
	if err != nil {
		return err
	}
	if half != nil && actor != nil && t.Amount == -half.Amount {
		return arrived(ctx, tx, *actor, t, e, *half, automatic)
	}
	if automatic {
		// Another amount than the manually added side is for a person to answer.
		if half != nil {
			return errNotAutomatic
		}
		if err := checkAutomatic(ctx, tx, t, e); err != nil {
			return err
		}
	}
	// A one-off expected transaction is deleted below, so only a repeating
	// one is named.
	var expectedID, matchedBy *int64
	if e.Repeat != RepeatNone {
		expectedID = &e.ID
	}
	if actor != nil {
		a := int64(*actor)
		matchedBy = &a
	}
	if _, err := tx.Exec(ctx, `insert into expected_matches (transaction_id, account_id, expected_id, description, expected_on,
			expected_cents, repeat, repeat_anchor, automatic, matched_by)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`, txID, acct, expectedID, e.Description, e.PostedOn,
		int64(e.Amount), e.Repeat, e.RepeatAnchor, automatic, matchedBy); err != nil {
		return fmt.Errorf("store match: %w", err)
	}
	next, err := closeExpected(ctx, tx, e)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update transactions set budget_bill = true where id = $1`, txID); err != nil {
		return fmt.Errorf("mark the budget bill: %w", err)
	}
	if err := clearSuggestions(ctx, tx, txID); err != nil {
		return err
	}
	return record(ctx, tx, acct, actor, ActionExpectedMatched, e.record(), matchedRecord{TransactionID: txID, NextOn: dateString(next)})
}

// Reject turns a suggestion down. It never comes back, and the person's
// streak for its recurring bill or account starts again from 0; the switch
// stays as it was. Only the person it was made for, with edit rights on the
// account, can reject it: anyone else gets ErrNotFound.
func (s *Service) Reject(ctx context.Context, actor money.PersonID, suggestionID int64) error {
	if actor <= 0 {
		return ErrNotFound
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var txID, target int64
		var kind string
		err := tx.QueryRow(ctx, `select transaction_id, target_kind, target_id from suggestions
			where id = $1 and person_id = $2 and state = 'open' for update`, suggestionID, int64(actor)).Scan(&txID, &kind, &target)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read suggestion: %w", err)
		}
		acct, err := accountOfTransaction(ctx, tx, txID)
		if err != nil {
			return err
		}
		if ok, err := canEdit(ctx, tx, actor, acct); err != nil || !ok {
			if err != nil {
				return err
			}
			return ErrNotFound
		}
		if _, err := tx.Exec(ctx, `update suggestions set state = 'rejected' where id = $1`, suggestionID); err != nil {
			return fmt.Errorf("reject suggestion: %w", err)
		}
		var desc string
		if err := tx.QueryRow(ctx, `select description from transactions where id = $1`, txID).Scan(&desc); err != nil {
			return fmt.Errorf("read transaction: %w", err)
		}
		if err := record(ctx, tx, acct, &actor, ActionSuggestionRejected, nil, commentedRecord{TransactionID: txID, Description: desc}); err != nil {
			return err
		}
		var key *autoKey
		switch kind {
		case TargetBill:
			var bill int64
			err := tx.QueryRow(ctx, `select bill_id from bill_dues where id = $1`, target).Scan(&bill)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("read bill: %w", err)
			}
			if err == nil {
				key = &autoKey{AutoBill, bill}
			}
		case TargetPayment:
			key = &autoKey{AutoAccount, target}
		}
		if key == nil {
			return nil
		}
		if _, err := tx.Exec(ctx, `insert into auto_confirm (person_id, target_kind, target_id, streak) values ($1, $2, $3, 0)
			on conflict (person_id, target_kind, target_id) do update set streak = 0`, int64(actor), key.kind, key.id); err != nil {
			return fmt.Errorf("reset the streak: %w", err)
		}
		return nil
	})
}

// SetAutoConfirm turns the actor's auto-confirm switch for a recurring bill
// (kind "bill") or a card, loan or promotion (kind "account") on or
// off. Turning it on needs a streak of three: a ConflictError before then.
// Turning it off is always allowed and keeps the streak. A recurring bill
// needs membership of its group; an account needs edit rights on it.
func (s *Service) SetAutoConfirm(ctx context.Context, actor money.PersonID, targetKind string, targetID int64, on bool) error {
	if err := checkAutoTarget(ctx, s.db, actor, targetKind, targetID); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var streak int
		var was bool
		err := tx.QueryRow(ctx, `select streak, "on" from auto_confirm where person_id = $1 and target_kind = $2 and target_id = $3 for update`,
			int64(actor), targetKind, targetID).Scan(&streak, &was)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("read auto-confirm: %w", err)
		}
		if on && streak < autoStreak {
			return &ConflictError{Reason: reasonNotYet}
		}
		if _, err := tx.Exec(ctx, `insert into auto_confirm (person_id, target_kind, target_id, "on") values ($1, $2, $3, $4)
			on conflict (person_id, target_kind, target_id) do update set "on" = excluded."on"`,
			int64(actor), targetKind, targetID, on); err != nil {
			return fmt.Errorf("set auto-confirm: %w", err)
		}
		if was == on {
			return nil
		}
		before, after := autoConfirmRecord{On: was}, autoConfirmRecord{On: on}
		if targetKind == AutoAccount {
			return record(ctx, tx, targetID, &actor, ActionAutoConfirmSet, before, after)
		}
		var group int64
		var payee string
		if err := tx.QueryRow(ctx, `select sp.group_id, b.name from bills b join bill_splits sp on sp.bill_id = b.id and sp.ended_on is null
			where b.id = $1`, targetID).Scan(&group, &payee); err != nil {
			return fmt.Errorf("read recurring bill: %w", err)
		}
		before.RecurringBillID, before.Payee = targetID, payee
		after.RecurringBillID, after.Payee = targetID, payee
		return recordGroup(ctx, tx, group, actor, splits.KindAutoConfirmSet, before, after)
	})
}

// AutoConfirmOf returns the actor's auto-confirm switch for a target, with
// the rights SetAutoConfirm needs.
func (s *Service) AutoConfirmOf(ctx context.Context, actor money.PersonID, targetKind string, targetID int64) (AutoConfirm, error) {
	if err := checkAutoTarget(ctx, s.db, actor, targetKind, targetID); err != nil {
		return AutoConfirm{}, err
	}
	var a AutoConfirm
	err := s.db.QueryRow(ctx, `select "on", streak from auto_confirm where person_id = $1 and target_kind = $2 and target_id = $3`,
		int64(actor), targetKind, targetID).Scan(&a.On, &a.Streak)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return AutoConfirm{}, fmt.Errorf("read auto-confirm: %w", err)
	}
	a.Offered = a.On || a.Streak >= autoStreak
	return a, nil
}

// checkAutoTarget checks that the actor may have a switch for the target: a
// member of a recurring bill's group, or an editor of a card, loan or
// promotion. A target the actor cannot see is ErrNotFound; an account they
// can only view is ErrForbidden.
func checkAutoTarget(ctx context.Context, q querier, actor money.PersonID, kind string, id int64) error {
	if err := requirePerson(ctx, q, actor); err != nil {
		return err
	}
	switch kind {
	case AutoBill:
		var member bool
		err := q.QueryRow(ctx, `select exists (select 1 from group_members m
			where m.group_id = sp.group_id and m.person_id = $2)
			from bills b join bill_splits sp on sp.bill_id = b.id and sp.ended_on is null
			where b.id = $1 and b.repeat <> 'never'`, id, int64(actor)).Scan(&member)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && !member {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read recurring bill: %w", err)
		}
		return nil
	case AutoAccount:
		have, err := rightsOn(ctx, q, actor, id)
		if err != nil {
			return err
		}
		if err := need(have, RightsEdit); err != nil {
			return err
		}
		var k string
		if err := q.QueryRow(ctx, `select kind from accounts where id = $1`, id).Scan(&k); err != nil {
			return fmt.Errorf("read account: %w", err)
		}
		if !paymentKind(k) {
			return &ValidationError{Field: "targetId", Message: "Auto-confirm is for a card, loan, or promotion."}
		}
		return nil
	}
	return &ValidationError{Field: "targetKind", Message: "Auto-confirm is for a recurring bill or an account."}
}
