package accounts

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/financeday"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
)

// The Savings cover check says whether each savings account holds the 0% promotions that it
// pays off. It walks the payoffs of one account in the order of their dates
// (money.CoverPayoffs): the balance today and the Savings deposits still to come, less the
// other money out of the account (outflowsOf), less each payoff.
//
// The answer for a promotion is the same for everyone who sees its payoff account. So the
// walk goes by the finance days of the person who pays the promotion, and it has every
// promotion and every bill, also those the actor cannot see. What the actor cannot see is
// hidden only after the walk.

// CoveragePayoff is one 0% promotion payoff in the cover check. Key names
// it: a<account ID> for a promotion account, p<promotion ID> for a promotion
// inside a card. On is the payoff date, else the end date. Amount is what is
// left to pay, the payoff and the overdue payments, positive; with
// AmountUnknown it is 0 and the payoff takes nothing.
// Predicted is true when the amount is predicted. ResultPredicted is true when
// Covered or Short depends on a predicted balance or amount, or on
// an earlier amount not known. A promotion not in US dollars is left out. A
// covered payoff has Left, what the account holds after it; a short one has
// Short, what it lacks. PayoffAccountID is the account that pays it off, nil for one that
// needs a choice. Anonymous is true for a promotion that the actor cannot see: it
// has no Key, name or account of its own.
type CoveragePayoff struct {
	Key             string
	AccountID       int64
	AccountName     string
	PromotionID     *int64
	Name            string
	On              time.Time
	Amount          money.Cents
	AmountUnknown   bool
	Predicted       bool
	ResultPredicted bool
	Covered         bool
	Left            money.Cents
	Short           money.Cents
	Anonymous       bool
	PayoffAccountID *int64

	// maybePaid says that a recent payment may have paid a part of it already.
	maybePaid bool
	// raised is true for a short one that the raise of its account stands for. warned is true
	// for a short one whose promotion warning says so to the actor, or did until the actor
	// dismissed it.
	raised, warned bool
}

// Coverage is the cover check for one person. Accounts are the US dollar savings accounts
// that the actor sees and that are not hidden, in Accounts order. Pick lists the
// promotions that wait for a choice of payoff account by the actor (accountPayoffs.waits).
// They have no result.
//
// What cannot be worked out is an unknown amount: a payoff whose plan fails, and every
// payoff of an account whose money out does.
type Coverage struct {
	Accounts []CoverageAccount
	Pick     []CoveragePayoff

	// failed is true when a plan or an account could not be worked out, so a shortfall may
	// not show.
	failed bool
	// today and days, the finance days of the actor, are those of the check.
	today time.Time
	days  financeday.Days
}

// CoverageAccount is the cover check of one savings account. Deposit is its Savings
// deposit, nil when none counts, and DepositStopped is true when it has one that counts
// nothing for now. DepositUnknown is true when the deposit could not be read. Payoffs are in
// date order. Short adds what the ShortCount short ones lack, and ShortPredicted is true when
// any of those results is predicted.
type CoverageAccount struct {
	ID             int64
	Name           string
	Balance        money.Cents
	Predicted      bool
	Deposit        *money.Cents
	DepositStopped bool
	DepositUnknown bool
	Payoffs        []CoveragePayoff
	Short          money.Cents
	ShortCount     int
	ShortPredicted bool

	// canEdit says that the actor can edit the account. deposit is what is stored, also
	// when it counts nothing. raise is the larger deposit to suggest to the actor, nil for none.
	// tooSmall says that a larger deposit of the actor would help, also when it would be more
	// than a deposit can be, so that there is no raise. failed is true when a plan of a
	// promotion it pays off, its deposit, or its money out, could not be worked out.
	canEdit  bool
	deposit  *depositState
	raise    *depositRaise
	tooSmall bool
	failed   bool
	// maybePaid says that one of the payoffs may be paid already, so there is no raise for now.
	maybePaid bool
}

// payoffKey names a payoff: a<account ID> for a promotion account,
// p<promotion ID> for a promotion inside a card.
func payoffKey(accountID int64, promotionID *int64) string {
	if promotionID != nil {
		return fmt.Sprintf("p%d", *promotionID)
	}
	return fmt.Sprintf("a%d", accountID)
}

// coveragePayoff returns the payoff of a plan as the check counts it. ok is false for a
// promotion not in US dollars, a card promotion paid off by its handled payoff item, a
// promotion account whose payoff item is marked handled, and a plan with a known amount
// that owes nothing or that payments still to come clear before its payoff date.
func coveragePayoff(vp visiblePlan) (payoff CoveragePayoff, ok bool) {
	p := vp.plan
	left, predicted := p.left()
	if vp.currency != usd || p.PayoffPaid || vp.payoffHandled || (!p.AmountUnknown && (p.Remaining == 0 || left == 0)) {
		return CoveragePayoff{}, false
	}
	payoff = CoveragePayoff{Key: payoffKey(p.AccountID, p.PromotionID), AccountID: p.AccountID, AccountName: vp.accountName, PromotionID: p.PromotionID,
		Name: p.Name, On: p.until(), AmountUnknown: p.AmountUnknown}
	if !p.AmountUnknown {
		payoff.Amount, payoff.Predicted = left, predicted
	}
	return payoff, true
}

// comparePayoffs orders payoffs: date, then account name (case ignored), then promotion
// name, then promotion ID.
func comparePayoffs(x, y CoveragePayoff) int {
	return cmp.Or(x.On.Compare(y.On),
		strings.Compare(strings.ToLower(x.AccountName), strings.ToLower(y.AccountName)),
		strings.Compare(x.Name, y.Name),
		cmp.Compare(promotionOrder(x.PromotionID), promotionOrder(y.PromotionID)))
}

// promotionOrder sorts a promotion account (no promotion ID) first.
func promotionOrder(id *int64) int64 {
	if id == nil {
		return 0
	}
	return *id
}

// dollarPromotions are the 0% promotions of one account in US dollars: a promotion
// account, or the promotions inside a card. seen says that the actor sees the account, and
// edits that the actor can change it.
// payoffs has each promotion as a payoff with an amount not known, and chosen the stored
// payoff account of each, by payoffKey.
type dollarPromotions struct {
	account int64
	owner   money.PersonID
	inCard  bool
	seen    bool
	edits   bool
	payoffs []CoveragePayoff
	chosen  map[string]*int64
}

// readDollarPromotions lists the 0% promotions in US dollars of every person, by account, or
// only those of the account only, when it is not nil.
func readDollarPromotions(ctx context.Context, q querier, actor money.PersonID, only *int64) ([]dollarPromotions, error) {
	var out []dollarPromotions
	if err := collect(ctx, q, `select a.id, a.owner_id, a.kind = 'card', `+seenAccount("@actor")+`, `+editsAccount("a", "@actor")+`, coalesce(a.display_name, a.name),
			p.promotion, coalesce(p.name, a.display_name, a.name), p.end_on - coalesce(p.payoff_days, 0), p.payoff_account_id
		from accounts a join (
			select account_id, null::bigint as promotion, null as name, promo_end_on as end_on, payoff_days, payoff_account_id
				from account_details where promo_end_on is not null
			union all
			select account_id, id, name, end_on, payoff_days, payoff_account_id from promotions
		) p on p.account_id = a.id and (p.promotion is null) = (a.kind = 'promotion')
		where a.kind in ('promotion', 'card') and a.currency = 'USD' and a.removed_at is null and (@only::bigint is null or a.id = @only)
		order by a.id, p.promotion`, pgx.NamedArgs{"actor": int64(actor), "only": only}, func(r pgx.Rows) error {
		var p dollarPromotions
		payoff := CoveragePayoff{AmountUnknown: true}
		var chosen *int64
		if err := r.Scan(&p.account, &p.owner, &p.inCard, &p.seen, &p.edits, &payoff.AccountName, &payoff.PromotionID, &payoff.Name, &payoff.On, &chosen); err != nil {
			return err
		}
		if n := len(out); n == 0 || out[n-1].account != p.account {
			p.chosen = map[string]*int64{}
			out = append(out, p)
		}
		last := &out[len(out)-1]
		payoff.AccountID, payoff.Key, payoff.On = p.account, payoffKey(p.account, payoff.PromotionID), months.DateOf(payoff.On)
		last.payoffs, last.chosen[payoff.Key] = append(last.payoffs, payoff), chosen
		return nil
	}); err != nil {
		return nil, fmt.Errorf("list promotions: %w", err)
	}
	return out, nil
}

// accountPayoffs are the promotions of one account with what decides their payoff accounts.
// The payoffs are those that the check counts, by the finance days of the payer. A promotion
// goes by its owner. While a group splits it, the payer of the split pays the payoff.
// choices are the accounts that the owner can choose from, and payers and actors those that
// the payer and the actor can. unsure are the payments that may have paid each payoff already
// (PromoPlan), and ahead the parts of each that payments typed for a later day pay, both by
// payoffKey. err is why these could not be worked out. Each payoff then has an amount not
// known.
type accountPayoffs struct {
	dollarPromotions
	shared                  sharedDues
	choices, payers, actors []PayoffAccount
	unsure                  map[string][]paymentLink
	ahead                   map[string][]countedPayment
	err                     error
}

// readAccountPayoffs reads the payoffs of an account's promotions.
func readAccountPayoffs(ctx context.Context, tx pgx.Tx, actor money.PersonID, p dollarPromotions, reads *planReads) (accountPayoffs, error) {
	out := accountPayoffs{dollarPromotions: p}
	var err error
	if out.choices, err = reads.payoffAccountsOf(ctx, tx, p.owner); err != nil || len(out.choices) == 0 {
		return out, err
	}
	// A savepoint each: a failure leaves the transaction usable for the next account.
	fails := func(read func(sp pgx.Tx) error) {
		if out.err = pgx.BeginFunc(ctx, tx, read); out.err != nil && ctx.Err() == nil {
			reads.s.log.LogAttrs(ctx, slog.LevelError, "payoffs of an account failed",
				slog.Int64("account_id", p.account), slog.Any("error", out.err))
		}
	}
	payer := p.owner
	if !p.inCard {
		fails(func(sp pgx.Tx) (err error) {
			out.shared, err = readShared(ctx, sp, p.account)
			return err
		})
		if out.shared.from != nil {
			payer = out.shared.payer
		}
	}
	if out.payers, err = reads.payoffAccountsOf(ctx, tx, payer); err != nil {
		return out, err
	}
	if out.actors, err = reads.payoffAccountsOf(ctx, tx, actor); err != nil {
		return out, err
	}
	days, err := reads.daysOf(ctx, tx, payer)
	if err != nil || out.err != nil {
		return out, err
	}
	read := reads.of(ctx, tx, p.account, days)
	if out.err = read.err; out.err == nil {
		fails(func(sp pgx.Tx) (err error) {
			out.ahead, err = readPaidAhead(ctx, sp, p, read, days, reads.today)
			return err
		})
	}
	if out.err != nil {
		return out, ctx.Err()
	}
	out.payoffs, out.unsure = nil, map[string][]paymentLink{}
	for _, plan := range read.visible(usd) {
		if payoff, ok := coveragePayoff(plan); ok {
			out.payoffs = append(out.payoffs, payoff)
			out.unsure[payoff.Key] = plan.plan.unsure
		}
	}
	return out, nil
}

// readPaidAhead returns the parts of the payoffs of an account's promotions, with their overdue
// payments, that payments typed for a later day pay, by payoffKey.
func readPaidAhead(ctx context.Context, tx pgx.Tx, p dollarPromotions, read planRead, days financeday.Days, today time.Time) (map[string][]countedPayment, error) {
	if !slices.ContainsFunc(read.links, func(l paymentLink) bool { return l.on.After(today) }) {
		return nil, nil
	}
	a, err := getAccount(ctx, tx, p.owner, p.account, today)
	if err != nil {
		return nil, err
	}
	end := today
	for _, plan := range read.plans {
		if plan.until().After(end) {
			end = plan.until()
		}
	}
	in, err := readToCome(ctx, tx, a, read.plannedAccount, days, today, end)
	if err != nil {
		return nil, err
	}
	out := map[string][]countedPayment{}
	for _, l := range paymentsToCome(in) {
		if l.payoff != "" || !p.inCard && l.on.Before(today) {
			key := payoffKey(p.account, l.promotionID)
			out[key] = append(out[key], l.ahead...)
		}
	}
	return out, nil
}

// fromOthers returns what accounts other than acct pay of a payoff through its date, as typed
// for a later day. Nobody can tell whether such a payment of a card is for a promotion inside
// it, so those pay nothing of that.
func (p accountPayoffs) fromOthers(payoff CoveragePayoff, acct int64) money.Cents {
	if p.inCard {
		return 0
	}
	return total(slices.DeleteFunc(slices.Clone(p.ahead[payoff.Key]), func(c countedPayment) bool { return c.from == acct || c.on.After(payoff.On) }))
}

// payerSees reports whether the person who pays a payoff on on sees the account.
func (p accountPayoffs) payerSees(a PayoffAccount, on time.Time) bool {
	return !p.shared.covers(on) || hasPayoffAccount(p.payers, a)
}

// accountOf returns the payoff account of the promotion named key with a payoff on on, or nil
// without one. When the payer does not see it, the payoff leaves the payer's own Paid from
// account, so it is nil too.
func (p accountPayoffs) accountOf(key string, on time.Time) *PayoffAccount {
	acct, _ := resolvePayoff(p.chosen[key], p.choices)
	if acct == nil || !p.payerSees(*acct, on) {
		return nil
	}
	return acct
}

// maybePaid reports whether a recent payment may have paid a part of a payoff from acct
// already. One of a card is for a promotion inside it only when it left acct.
func (p accountPayoffs) maybePaid(key string, acct int64) bool {
	return slices.ContainsFunc(p.unsure[key], func(l paymentLink) bool { return !p.inCard || l.from == acct })
}

// waits reports whether one of the payoffs waits for the actor to choose its payoff account:
// the actor can edit the promotion and sees two or more of the accounts to choose from, and
// the payer sees one of them. What the owner has beyond those the actor sees stays with the
// owner.
func (p accountPayoffs) waits(payoff CoveragePayoff) bool {
	if _, pick := resolvePayoff(p.chosen[payoff.Key], p.choices); !pick || !p.edits {
		return false
	}
	seen := 0
	for _, a := range p.choices {
		if hasPayoffAccount(p.actors, a) {
			seen++
		}
	}
	return seen > 1 && slices.ContainsFunc(p.choices, func(a PayoffAccount) bool { return p.payerSees(a, payoff.On) })
}

func hasPayoffAccount(in []PayoffAccount, a PayoffAccount) bool {
	return slices.ContainsFunc(in, func(b PayoffAccount) bool { return b.ID == a.ID })
}

// resolvedPayoffs are the payoffs that the check counts, in order: those with a payoff
// account, and those in pick, which wait for a choice. inWalk has the first by their keys, and
// hidden the keys of those the actor cannot see. failed is as in Coverage, and failedOn has
// the payoff accounts of the plans that failed.
type resolvedPayoffs struct {
	payoffs, pick []CoveragePayoff
	inWalk        map[string]walkedPayoff
	hidden        map[string]bool
	failed        bool
	failedOn      map[int64]bool
}

// resolvePayoffs works out every payoff with the account it leaves, for everyone alike.
// Only pick depends on the actor. What another account pays of a payoff, as typed for a later
// day, comes off it here: that account loses it (outflowsOf). A payoff that leaves the payer's
// own Paid from account is in neither list.
func resolvePayoffs(ctx context.Context, tx pgx.Tx, actor money.PersonID, reads *planReads) (resolvedPayoffs, error) {
	out := resolvedPayoffs{inWalk: map[string]walkedPayoff{}, hidden: map[string]bool{}, failedOn: map[int64]bool{}}
	promotions, err := readDollarPromotions(ctx, tx, actor, nil)
	if err != nil {
		return out, err
	}
	for _, promotion := range promotions {
		p, err := readAccountPayoffs(ctx, tx, actor, promotion, reads)
		if err != nil {
			return out, err
		}
		out.failed = out.failed || p.err != nil
		for _, payoff := range p.payoffs {
			if p.waits(payoff) {
				out.pick = append(out.pick, payoff)
			}
			acct := p.accountOf(payoff.Key, payoff.On)
			if acct == nil {
				continue
			}
			if !payoff.AmountUnknown {
				if payoff.Amount -= p.fromOthers(payoff, acct.ID); payoff.Amount <= 0 {
					continue
				}
			}
			payoff.PayoffAccountID, payoff.maybePaid = &acct.ID, p.maybePaid(payoff.Key, acct.ID)
			out.inWalk[payoff.Key] = walkedPayoff{from: acct.ID, on: payoff.On, unknown: payoff.AmountUnknown}
			out.hidden[payoff.Key] = !p.seen
			if p.err != nil {
				out.failedOn[acct.ID] = true
			}
			out.payoffs = append(out.payoffs, payoff)
		}
	}
	slices.SortStableFunc(out.payoffs, comparePayoffs)
	slices.SortStableFunc(out.pick, comparePayoffs)
	return out, nil
}

// coverageIn runs the check for the actor inside tx.
func (s *Service) coverageIn(ctx context.Context, tx pgx.Tx, actor money.PersonID, reads *planReads) (Coverage, error) {
	out := Coverage{Accounts: []CoverageAccount{}, Pick: []CoveragePayoff{}, today: reads.today}
	accts, err := listAccounts(ctx, tx, actor, ViewOurs, false, reads.today)
	if err != nil {
		return Coverage{}, err
	}
	if out.days, err = reads.daysOf(ctx, tx, actor); err != nil {
		return Coverage{}, err
	}
	for _, a := range accts {
		if a.Kind == KindSavings && a.Currency == usd {
			out.Accounts = append(out.Accounts, CoverageAccount{ID: a.ID, Name: a.ShownName(), Balance: a.Balance, Predicted: a.Predicted,
				Payoffs: []CoveragePayoff{}, canEdit: a.Rights.atLeast(RightsEdit)})
		}
	}
	if len(out.Accounts) == 0 {
		return out, nil
	}
	resolved, err := resolvePayoffs(ctx, tx, actor, reads)
	if err != nil {
		return Coverage{}, err
	}
	out.Pick, out.failed = append(out.Pick, resolved.pick...), resolved.failed
	for i := range out.Accounts {
		c := &out.Accounts[i]
		c.failed = resolved.failedOn[c.ID]
		for _, p := range resolved.payoffs {
			if *p.PayoffAccountID == c.ID {
				c.Payoffs = append(c.Payoffs, p)
				c.maybePaid = c.maybePaid || p.maybePaid
			}
		}
	}
	if err := s.coverAll(ctx, tx, &out, actor, resolved.inWalk, reads); err != nil {
		return Coverage{}, err
	}
	for i := range out.Accounts {
		c := &out.Accounts[i]
		for k, p := range c.Payoffs {
			if resolved.hidden[p.Key] {
				c.Payoffs[k] = p.anonymous()
			} else if p.Short > 0 {
				c.Payoffs[k].warned = warnedOf(reads.of(ctx, tx, p.AccountID, out.days), p, out.today)
			}
		}
		if ctx.Err() != nil {
			return Coverage{}, ctx.Err()
		}
	}
	return out, nil
}

// coverAll runs cover for the accounts of out. The payoffs of one that fails have an amount
// not known. What those amounts had, such as an overdue payment, then counts on the accounts
// that pay it. So the other accounts are worked out again.
func (s *Service) coverAll(ctx context.Context, tx pgx.Tx, out *Coverage, actor money.PersonID, inWalk map[string]walkedPayoff, reads *planReads) error {
	before, failed := out.Accounts, make([]bool, len(out.Accounts))
	out.Accounts = make([]CoverageAccount, len(before))
	for again := true; again; {
		again = false
		for i := range before {
			if failed[i] {
				continue
			}
			c := before[i]
			c.Payoffs = append([]CoveragePayoff{}, c.Payoffs...)
			// A savepoint: a failure leaves the transaction usable for the next account.
			if err := pgx.BeginFunc(ctx, tx, func(tx pgx.Tx) error { return s.cover(ctx, tx, &c, actor, inWalk, reads) }); err != nil {
				if ctx.Err() != nil {
					return err
				}
				s.log.LogAttrs(ctx, slog.LevelError, "savings cover of an account failed",
					slog.Int64("account_id", c.ID), slog.Any("error", err))
				out.failed, c.failed, failed[i] = true, true, true
				for k := range c.Payoffs {
					p := &c.Payoffs[k]
					p.Amount, p.AmountUnknown, p.Predicted = 0, true, false
					payoff := inWalk[p.Key]
					payoff.unknown, again = true, true
					inWalk[p.Key] = payoff
				}
			}
			out.Accounts[i] = c
		}
	}
	return nil
}

// warnedOf reports whether the promotion of a payoff has a warning with a known amount for
// the reader of its plans, dismissed or not. Such a warning says what the payoff account
// lacks (noteSavings).
func warnedOf(read planRead, p CoveragePayoff, today time.Time) bool {
	if read.err != nil {
		return false
	}
	return slices.ContainsFunc(read.plans, func(plan PromoPlan) bool {
		if payoffKey(plan.AccountID, plan.PromotionID) != p.Key {
			return false
		}
		w, ok := plan.warning(p.AccountName, today)
		return ok && !w.AmountUnknown
	})
}

// anonymous returns the payoff as someone who cannot see its promotion reads it.
func (p CoveragePayoff) anonymous() CoveragePayoff {
	return CoveragePayoff{Anonymous: true, On: p.On, Amount: p.Amount, AmountUnknown: p.AmountUnknown, Predicted: p.Predicted,
		ResultPredicted: p.ResultPredicted, Covered: p.Covered, Left: p.Left, Short: p.Short, PayoffAccountID: p.PayoffAccountID}
}

// cover reads what goes into and out of a savings account, and fills in its deposit, the
// results of its payoffs, and the raise for the actor. The results come after all it reads, so
// a failure leaves none.
func (s *Service) cover(ctx context.Context, tx pgx.Tx, c *CoverageAccount, actor money.PersonID, inWalk map[string]walkedPayoff, reads *planReads) error {
	today := reads.today
	state, err := depositStateOf(ctx, tx, c.ID, today)
	if err != nil {
		c.DepositUnknown = true
		return err
	}
	c.deposit = state
	counts := state != nil && len(state.Days) > 0
	if counts {
		c.Deposit = &state.Amount
	}
	c.DepositStopped = state != nil && !counts
	if len(c.Payoffs) == 0 {
		return nil
	}
	last := c.Payoffs[len(c.Payoffs)-1].On
	if last.Before(today) {
		last = today
	}
	var deposit money.CoverDeposit
	if counts {
		deposit = money.CoverDeposit{Amount: state.Amount, Rest: state.toCome(), Days: daysThrough(state.Days, today, last)}
	}
	outflows, err := s.outflowsOf(ctx, tx, c.ID, inWalk, reads, last)
	if err != nil {
		return err
	}
	own, err := reads.daysOf(ctx, tx, actor)
	if err != nil {
		return err
	}
	outs, payoffs := c.walk(deposit, outflows, today)
	if days := c.suggestedOn(actor, own); len(days) > 0 {
		deposit.Days = daysThrough(days, today, last)
		c.raiseDeposit(deposit, outs, payoffs)
	}
	return nil
}

// daysThrough lists the finance days after today, through last.
func daysThrough(days financeday.Days, today, last time.Time) []time.Time {
	var out []time.Time
	if len(days) == 0 {
		return nil
	}
	for d := financeday.Next(today, days); !d.After(last); d = financeday.Next(d, days) {
		out = append(out, d)
	}
	return out
}

// walk fills in the result of each payoff, and the sums. It returns the money out and the
// payoffs as it counted them. A payoff before today counts today. A result is predicted when
// the balance is, or when any amount up to it is predicted or not known: the walk takes an
// unknown one to cost nothing.
func (c *CoverageAccount) walk(deposit money.CoverDeposit, outflows []outflow, today time.Time) ([]money.CoverOut, []money.CoverPayoff) {
	payoffs := make([]money.CoverPayoff, 0, len(c.Payoffs))
	for _, p := range c.Payoffs {
		if p.On.Before(today) {
			p.On = today
		}
		payoffs = append(payoffs, money.CoverPayoff{On: p.On, Amount: p.Amount, Unknown: p.AmountUnknown})
	}
	outs := make([]money.CoverOut, 0, len(outflows))
	for _, o := range outflows {
		outs = append(outs, o.CoverOut)
	}
	predicted := c.Predicted
	for i, r := range money.CoverPayoffs(c.Balance, deposit, outs, payoffs) {
		p := &c.Payoffs[i]
		predicted = predicted || p.Predicted || p.AmountUnknown ||
			slices.ContainsFunc(outflows, func(o outflow) bool { return o.predicted && !o.On.After(payoffs[i].On) })
		if p.AmountUnknown {
			continue
		}
		p.Covered, p.Left, p.Short, p.ResultPredicted = r.Covered, r.Left, r.Short, predicted
		if r.Short > 0 {
			c.Short += r.Short
			c.ShortCount++
			c.ShortPredicted = predicted
		}
	}
	return outs, payoffs
}

// shortfall is what the savings accounts of a check lack for the promotions that the actor
// sees, without those that something else tells the actor: a raise, or the promotion's own
// warning. Payoffs are the short ones of all accounts, in date order. told says that there
// are short ones left out.
type shortfall struct {
	payoffs   []CoveragePayoff
	total     money.Cents
	predicted bool
	told      bool
}

func shortfallOf(c Coverage) shortfall {
	var out shortfall
	for _, a := range c.Accounts {
		for _, p := range a.Payoffs {
			if p.Short == 0 || p.Anonymous {
				continue
			}
			if p.raised || p.warned {
				out.told = true
				continue
			}
			out.payoffs = append(out.payoffs, p)
			out.total += p.Short
			out.predicted = out.predicted || p.ResultPredicted
		}
	}
	slices.SortStableFunc(out.payoffs, comparePayoffs)
	return out
}

// none reports that no promotion that the actor sees is short, those left out among them.
func (s shortfall) none() bool {
	return len(s.payoffs) == 0 && !s.told
}

// shortfallDismissal is a shortfall that a person dismissed: what each payoff was short then,
// by its key, and when.
type shortfallDismissal struct {
	short map[string]money.Cents
	at    time.Time
}

// hides reports whether the dismissal holds for the shortfall of today: every payoff was short
// then, and the total is at most what these same payoffs were short then. What the others were
// short does not count, so it hides no growth of these.
func (d shortfallDismissal) hides(today shortfall) bool {
	var then money.Cents
	for _, p := range today.payoffs {
		short, was := d.short[p.Key]
		if !was {
			return false
		}
		then += short
	}
	return today.total <= then
}

// SavingsCoverage checks, for each savings account the actor sees, whether it holds the 0%
// promotions it pays off. When nothing failed, it clears the actor's dismissals of a
// shortfall and of a raise that are no longer there (clearStale).
func (s *Service) SavingsCoverage(ctx context.Context, actor money.PersonID) (Coverage, error) {
	if err := requirePerson(ctx, s.db, actor); err != nil {
		return Coverage{}, err
	}
	var out Coverage
	var stale staleDismissals
	err := s.snapshot(ctx, func(tx pgx.Tx) (err error) {
		if out, err = s.coverageIn(ctx, tx, actor, s.newPlanReads()); err != nil {
			return err
		}
		if !out.failed && shortfallOf(out).none() {
			d, err := readShortfallDismissal(ctx, tx, actor)
			if err != nil {
				return err
			}
			stale.shortfall = d.madeAt()
		}
		dismissed, err := readDepositDismissals(ctx, tx, actor)
		stale.deposits = out.staleDismissals(dismissed, nil)
		return err
	})
	if err != nil {
		return Coverage{}, err
	}
	if err := s.clearStale(ctx, actor, stale); err != nil {
		return Coverage{}, err
	}
	return out, nil
}

// madeAt is when the dismissal was made, nil without one.
func (d *shortfallDismissal) madeAt() *time.Time {
	if d == nil {
		return nil
	}
	return &d.at
}

// readShortfallDismissal reads the actor's shortfall dismissal, nil without one.
func readShortfallDismissal(ctx context.Context, tx pgx.Tx, actor money.PersonID) (*shortfallDismissal, error) {
	var keys []string
	var short []money.Cents
	d := shortfallDismissal{short: map[string]money.Cents{}}
	err := tx.QueryRow(ctx, `select payoff_keys, payoff_short_cents, at from shortfall_dismissals where person_id = $1`, int64(actor)).
		Scan(&keys, &short, &d.at)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("read dismissed shortfall: %w", err)
	}
	for i, key := range keys {
		d.short[key] = short[i]
	}
	return &d, nil
}

// staleDismissals are the dismissals of a person that a read found without what they hide.
// shortfall is when that of the shortfall was made, nil for none.
type staleDismissals struct {
	shortfall *time.Time
	deposits  []depositDismissal
}

// clearStale deletes the stale dismissals of the actor, so what comes back later shows
// again, even a smaller shortfall on the same payoff. Reads run read-only, so these are
// small writes after the read. A dismissal made or changed since then is kept. A failure is
// logged, not returned, so it never hides the warnings; only an ended context is an error.
func (s *Service) clearStale(ctx context.Context, actor money.PersonID, stale staleDismissals) error {
	remove := func(sql string, args ...any) error {
		if _, err := s.db.Exec(ctx, sql, args...); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			s.log.LogAttrs(ctx, slog.LevelError, "clear a dismissal failed",
				slog.Int64("person_id", int64(actor)), slog.Any("error", err))
		}
		return nil
	}
	if stale.shortfall != nil {
		if err := remove(`delete from shortfall_dismissals where person_id = $1 and at = $2`, int64(actor), *stale.shortfall); err != nil {
			return err
		}
	}
	for _, d := range stale.deposits {
		if err := remove(`delete from deposit_dismissals where person_id = $1 and account_id = $2 and kind = $3 and at = $4`,
			int64(actor), d.accountID, storedKind[d.kind], d.at); err != nil {
			return err
		}
	}
	return nil
}

// KindAttentionShortfall is the Attention kind of the shortfall warning.
const KindAttentionShortfall = "shortfall"

// noShortfallMessage is the reason there is no shortfall warning to dismiss. A payoff that the
// actor cannot see, or that something else tells the actor, may be short.
const noShortfallMessage = "No shortfall warning shows."

// topWarnings lists the warnings at the top of Needs attention, from one read
// of the actor's plans: the promotion warnings, each noting whether its payoff
// account covers it, then the shortfall warning, then the suggestions to change a savings
// deposit, then the rate warnings. stale is for clearStale.
func (s *Service) topWarnings(ctx context.Context, tx pgx.Tx, actor money.PersonID) (out []Attention, stale staleDismissals, err error) {
	reads := s.newPlanReads()
	today := reads.today
	days, err := reads.daysOf(ctx, tx, actor)
	if err != nil {
		return nil, stale, err
	}
	plans, err := visiblePlans(ctx, tx, actor, days, reads)
	if err != nil {
		return nil, stale, err
	}
	if out, err = promotionWarningsOf(ctx, tx, actor, plans, today); err != nil {
		return nil, stale, err
	}
	c, err := s.coverageIn(ctx, tx, actor, reads)
	if err != nil {
		return nil, stale, err
	}
	noteSavings(out, c)
	short, ok, at, err := shortfallWarning(ctx, tx, actor, c)
	if err != nil {
		return nil, stale, err
	}
	stale.shortfall = at
	if ok {
		out = append(out, short)
	}
	suggestions, gone, err := s.depositSuggestions(ctx, tx, actor, c)
	if err != nil {
		return nil, stale, err
	}
	stale.deposits = gone
	out = append(out, suggestions...)
	rates, err := rateWarnings(ctx, tx, actor, today)
	if err != nil {
		return nil, stale, err
	}
	return append(out, rates...), stale, nil
}

// noteSavings marks each promotion warning whose payoff the check counts with a
// known amount: SavingsChecked, the payoff account, and SavingsShort what it lacks.
// Without a payoff account, or with an amount not known, a warning stays unmarked.
func noteSavings(warnings []Attention, c Coverage) {
	for i, w := range warnings {
		key := payoffKey(*w.AccountID, w.PromotionID)
		for _, a := range c.Accounts {
			for _, p := range a.Payoffs {
				if p.Key == key && !p.AmountUnknown && !w.AmountUnknown {
					warnings[i].SavingsChecked, warnings[i].SavingsShort = true, p.Short
					warnings[i].SavingsAccountID, warnings[i].SavingsAccountName = &a.ID, a.Name
				}
			}
		}
	}
}

// shortfallWarning returns the shortfall warning, ok false when no payoff is
// left for it or the actor's dismissal hides it. With nothing short at all, stale is
// when that dismissal was made, for clearStale, nil without one. It is nil too when part
// of the check failed: what failed may be short.
func shortfallWarning(ctx context.Context, tx pgx.Tx, actor money.PersonID, c Coverage) (a Attention, ok bool, stale *time.Time, err error) {
	short := shortfallOf(c)
	dismissed, err := readShortfallDismissal(ctx, tx, actor)
	switch {
	case err != nil:
		return Attention{}, false, nil, err
	case short.none() && !c.failed:
		return Attention{}, false, dismissed.madeAt(), nil
	case len(short.payoffs) == 0:
		return Attention{}, false, nil, nil
	case dismissed != nil && dismissed.hides(short):
		return Attention{}, false, nil, nil
	}
	p := short.payoffs[0]
	from := c.Accounts[slices.IndexFunc(c.Accounts, func(a CoverageAccount) bool { return a.ID == *p.PayoffAccountID })]
	id, on := p.AccountID, p.On
	return Attention{Kind: KindAttentionShortfall, AccountID: &id, AccountName: p.AccountName, PromotionID: p.PromotionID,
		Message: p.Name, Amount: p.Short, PayoffOn: &on, At: on, Predicted: p.ResultPredicted,
		TotalShort: short.total, ShortCount: len(short.payoffs), TotalShortPredicted: short.predicted,
		SavingsAccountID: &from.ID, SavingsAccountName: from.Name}, true, nil, nil
}

// DismissShortfallWarning hides the shortfall warning from the actor only, at
// what each payoff is short today. It shows again when the payoffs that are still short lack
// more in all, or another one falls short (shortfallDismissal.hides), and after the actor
// reads Needs attention or the cover check while nothing is short (clearStale).
// Without a shortfall warning it is a ConflictError.
func (s *Service) DismissShortfallWarning(ctx context.Context, actor money.PersonID) error {
	if err := requirePerson(ctx, s.db, actor); err != nil {
		return err
	}
	var short shortfall
	if err := s.snapshot(ctx, func(tx pgx.Tx) error {
		c, err := s.coverageIn(ctx, tx, actor, s.newPlanReads())
		short = shortfallOf(c)
		return err
	}); err != nil {
		return err
	}
	if len(short.payoffs) == 0 {
		return &ConflictError{Reason: noShortfallMessage}
	}
	var keys []string
	var amounts []money.Cents
	for _, p := range short.payoffs {
		keys, amounts = append(keys, p.Key), append(amounts, p.Short)
	}
	if _, err := s.db.Exec(ctx, `insert into shortfall_dismissals (person_id, payoff_keys, payoff_short_cents) values ($1, $2, $3)
		on conflict (person_id) do update set payoff_keys = excluded.payoff_keys, payoff_short_cents = excluded.payoff_short_cents, at = now()`,
		int64(actor), keys, amounts); err != nil {
		return fmt.Errorf("dismiss shortfall warning: %w", err)
	}
	return nil
}
