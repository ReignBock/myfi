package accounts

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/financeday"
	"github.com/ReignBock/myfi/internal/money"
)

// ActionConfirmed records a confirmed or adjusted balance.
const ActionConfirmed = "balance.confirmed"

// Prediction is a predicted balance on one due date: of a manual card, loan
// or promotion account when PromotionID is nil, else of a promotion inside a
// card. Balance, LastConfirmed and the confirmed balances keep the bank's
// sign: negative when owed. LastConfirmed is the confirmed balance the chain
// of predictions starts from, on LastConfirmedOn. A prediction is computed
// when read and never stored: only Confirm stores a balance.
type Prediction struct {
	AccountID       int64
	PromotionID     *int64
	OnDay           time.Time
	Balance         money.Cents
	LastConfirmed   money.Cents
	LastConfirmedOn time.Time
}

// predicts reports whether an account gets predictions of its own balance:
// a manual card, loan or promotion account with details.
func predicts(manual bool, kind string, det *Details) bool {
	return manual && det != nil && (kind == KindCard || kind == KindLoan || kind == KindPromotion)
}

// dueDatesIn returns the due dates after the day after, up to and including
// through, oldest first.
func dueDatesIn(dueDay int, after, through time.Time) []time.Time {
	var out []time.Time
	year, month := after.Year(), after.Month()
	for {
		d := financeday.OnDate(dueDay, year, month)
		if d.After(through) {
			return out
		}
		if d.After(after) {
			out = append(out, d)
		}
		year, month, _ = time.Date(year, month+1, 1, 0, 0, 0, 0, time.UTC).Date()
	}
}

// earlier returns the earlier of two days.
func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// move is one change to a manual account's balance: a manually added
// transaction, or a payment linked to the account. Amount keeps the bank's
// sign: positive is money into the account, so a payment to a card is
// positive and a charge negative.
type move struct {
	on     time.Time
	amount money.Cents
}

// readMoves returns a manual account's manually added transactions and the
// payments linked to it, dated after the day after up to and including through,
// oldest first. Expected transactions never count, and neither does a payment
// linked from one. A payment whose source is paired as a transfer with a
// manually added transaction on this account is that transaction, so only the
// manually added one counts, by its own date. Coverage of amounts due still uses
// the link. On a loan, each payment (a positive move) is less the escrow on its
// day, never below 0: only the rest lowers the balance. escrow is nil for other
// kinds. The payments of x are left out.
func readMoves(ctx context.Context, q querier, accountID int64, escrow []Escrow, after, through time.Time, x *apart) ([]move, error) {
	rows, err := q.Query(ctx, `select posted_on, amount_cents from transactions h
			where account_id = $1 and source = 'manual' and posted_on > $2 and posted_on <= $3
			  and h.id <> all(coalesce($5::bigint[], '{}'))
			  and not exists (select 1 from transfer_pairs p join payment_links l on l.transaction_id = p.out_transaction_id
				where p.in_transaction_id = h.id and l.id = any($4::bigint[]))
		union all
		select l.snap_posted_on, abs(l.snap_amount_cents) from payment_links l
			left join transactions t on t.id = l.transaction_id
			where l.target_account_id = $1 and (t.id is null or t.source <> 'expected')
			  and l.snap_posted_on > $2 and l.snap_posted_on <= $3
			  and l.id <> all(coalesce($4::bigint[], '{}'))
			  and not exists (select 1 from transfer_pairs p join transactions e on e.id = p.in_transaction_id
				where p.out_transaction_id = l.transaction_id and e.account_id = $1 and e.source = 'manual')
		order by 1`, accountID, after, through, x.links, x.entries)
	if err != nil {
		return nil, fmt.Errorf("read changes of account %d: %w", accountID, err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (move, error) {
		var m move
		var amount int64
		err := r.Scan(&m.on, &amount)
		m.amount = money.Cents(amount)
		if m.amount > 0 && escrow != nil {
			m.amount = toLoan(m.amount, escrowOn(escrow, m.on))
		}
		return m, err
	})
	if err != nil {
		return nil, fmt.Errorf("read changes of account %d: %w", accountID, err)
	}
	return out, nil
}

// latestConfirmed returns the account's latest confirmed balance outside any
// promotion on or before day. ok is false when there is none.
func latestConfirmed(ctx context.Context, q querier, accountID int64, day time.Time) (balance money.Cents, on time.Time, ok bool, err error) {
	var b int64
	err = q.QueryRow(ctx, `select balance_cents, on_day from confirmed_balances
		where account_id = $1 and promotion_id is null and on_day <= $2
		order by on_day desc, id desc limit 1`, accountID, day).Scan(&b, &on)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, time.Time{}, false, nil
	}
	if err != nil {
		return 0, time.Time{}, false, fmt.Errorf("read confirmed balance of account %d: %w", accountID, err)
	}
	return money.Cents(b), on, true, nil
}

// manualBalance is a manual account's balance on one day. Balance keeps the
// bank's sign. On is the day of the confirmed balance or the latest
// prediction it builds on. Known is false when there is no confirmed balance
// on or before the day. Steps are the predictions from the confirmed balance
// through the day, never past today. Predicted is true when there are any.
type manualBalance struct {
	balance   money.Cents
	on        time.Time
	known     bool
	predicted bool
	steps     []Prediction
	// confirmedOn is the day of the confirmed balance.
	confirmedOn time.Time
}

// manualBalanceOn returns a manual account's balance on day.
//
// It starts from the latest confirmed balance on or before day and adds each
// manually added transaction and linked payment after that balance's day, up to
// and including day. A manual card, loan or promotion account with details also
// gets a prediction at each due date after the confirmed day, up to day and
// never past today: in owed terms, PredictBalance of the amount owed at the
// previous step plus the charges and minus the payments since it. Cards and
// loans with a rate above 0 accrue interest; a promotion account accrues none.
// A card's interest leaves out what its promotions still owe on that due date.
// Changes after the last due date are added after it. A loan's payments lower
// it by the payment less escrow. Payments of a.apart count for nothing.
func manualBalanceOn(ctx context.Context, q querier, a dueAccount, det *Details, promos []promoInfo, day, today time.Time) (manualBalance, error) {
	accountID, kind := a.id, a.kind
	from, x := day, a.apart
	if x == nil {
		x = &apart{}
	} else if b := x.confirmedBefore; b != nil && !b.After(from) {
		from = b.AddDate(0, 0, -1)
	}
	conf, confOn, ok, err := latestConfirmed(ctx, q, accountID, from)
	if err != nil || !ok {
		return manualBalance{}, err
	}
	var escrow []Escrow
	if kind == KindLoan {
		if escrow, err = readEscrow(ctx, q, accountID); err != nil {
			return manualBalance{}, err
		}
	}
	moves, err := readMoves(ctx, q, accountID, escrow, confOn, day, x)
	if err != nil {
		return manualBalance{}, err
	}
	out := manualBalance{balance: conf, on: confOn, confirmedOn: confOn, known: true}
	if predicts(true, kind, det) {
		owed := -conf
		accrues := kind != KindPromotion && det.RateBP > 0
		for _, due := range dueDatesIn(det.DueDay, confOn, earlier(day, today)) {
			var charges, payments money.Cents
			for len(moves) > 0 && !moves[0].on.After(due) {
				if moves[0].amount < 0 {
					charges -= moves[0].amount
				} else {
					payments += moves[0].amount
				}
				moves = moves[1:]
			}
			if owed, err = predictStep(owed, charges, payments, det.RateBP, accrues, kind, promos, det.DueDay, due, today); err != nil {
				return manualBalance{}, fmt.Errorf("predict account %d: %w", accountID, err)
			}
			out.steps = append(out.steps, Prediction{AccountID: accountID, OnDay: due, Balance: -owed,
				LastConfirmed: conf, LastConfirmedOn: confOn})
		}
		if n := len(out.steps); n > 0 {
			out.balance, out.on, out.predicted = out.steps[n-1].Balance, out.steps[n-1].OnDay, true
		}
	}
	for _, m := range moves {
		out.balance += m.amount
	}
	return out, nil
}

// predictStep predicts the amount owed on a due date from the amount owed at
// the previous step. On a card holding promotions, interest is on the amount
// owed less what the promotions still owe on the due date.
func predictStep(owed, charges, payments money.Cents, rate money.RateBP, accrues bool, kind string, promos []promoInfo, dueDay int, due, today time.Time) (money.Cents, error) {
	if !accrues || kind != KindCard || len(promos) == 0 {
		return money.PredictBalance(owed, charges, payments, rate, accrues)
	}
	after, err := money.PredictBalance(owed, charges, payments, rate, false)
	if err != nil {
		return 0, err
	}
	var inPromos money.Cents
	for _, p := range promos {
		if p.purchase.After(due) {
			continue
		}
		if left, _, ok := p.remainingOn(dueDay, due, today); ok {
			inPromos += left
		}
	}
	interest, err := money.MonthlyInterest(max(0, after-inPromos), rate)
	if err != nil {
		return 0, err
	}
	return after + interest, nil
}

// promoInfo is a promotion inside a card, with its confirmed balances.
// purchase is its purchase date and purchaseCents its amount, 0 when not
// given. rate is the rate after the end date.
type promoInfo struct {
	id            int64
	accountID     int64
	name          string
	purchase, end time.Time
	payment       money.Cents
	purchaseCents money.Cents
	payoffDays    *int
	rate          money.RateBP
	balances      []promotionBalance // oldest first
}

// payoffOn is the promotion's payoff date, nil without payoff days.
func (p promoInfo) payoffOn() *time.Time { return payoffDate(p.end, p.payoffDays) }

// readPromoInfos reads the promotions inside an account with their confirmed
// balances.
func readPromoInfos(ctx context.Context, q querier, accountID int64) ([]promoInfo, error) {
	var out []promoInfo
	byID := map[int64]int{}
	err := collect(ctx, q, `select p.id, p.name, p.purchase_on, p.end_on, p.payment_cents, coalesce(p.purchase_cents, 0),
			p.payoff_days, p.post_promo_rate_bp, b.on_day, b.balance_cents
		from promotions p left join confirmed_balances b on b.promotion_id = p.id
		where p.account_id = $1 order by p.purchase_on, p.id, b.on_day, b.id`, accountID, func(r pgx.Rows) error {
		var id, payment, purchaseCents int64
		var name string
		var purchase, end time.Time
		var payoffDays *int
		var rate int32
		var on *time.Time
		var balance *int64
		if err := r.Scan(&id, &name, &purchase, &end, &payment, &purchaseCents, &payoffDays, &rate, &on, &balance); err != nil {
			return err
		}
		i, ok := byID[id]
		if !ok {
			i = len(out)
			byID[id] = i
			out = append(out, promoInfo{id: id, accountID: accountID, name: name, purchase: purchase, end: end,
				payment: money.Cents(payment), purchaseCents: money.Cents(purchaseCents), payoffDays: payoffDays,
				rate: money.RateBP(rate)})
		}
		if on != nil {
			out[i].balances = append(out[i].balances, promotionBalance{*on, money.Cents(*balance)})
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read promotions: %w", err)
	}
	return out, nil
}

// remainingOn returns what a promotion still owes on day, positive. It starts
// from its latest confirmed balance on or before day, or its first one when
// it was added later. From a balance on or before day it takes off the
// payment at each due date after that balance, up to day and never past
// today, never below 0: no interest, before or after the end date, in this
// phase. predicted is true when a payment was taken off. ok is false when the
// promotion has no balance.
func (p promoInfo) remainingOn(dueDay int, day, today time.Time) (owed money.Cents, predicted, ok bool) {
	if len(p.balances) == 0 {
		return 0, false, false
	}
	b := p.balances[0]
	for _, c := range p.balances {
		if !c.on.After(day) {
			b = c
		}
	}
	owed = owedOf(b.balance)
	if b.on.After(day) {
		return owed, false, true
	}
	for range dueDatesIn(dueDay, b.on, earlier(day, today)) {
		if owed == 0 {
			break
		}
		owed = max(0, owed-p.payment)
		predicted = true
	}
	return owed, predicted, true
}

// predictions lists a promotion's predictions: from its latest confirmed
// balance, one at each due date after it up to today, until it reaches 0.
func (p promoInfo) predictions(dueDay int, today time.Time) []Prediction {
	if len(p.balances) == 0 {
		return nil
	}
	b := p.balances[len(p.balances)-1]
	owed := owedOf(b.balance)
	var out []Prediction
	for _, due := range dueDatesIn(dueDay, b.on, today) {
		if owed == 0 {
			break
		}
		owed = max(0, owed-p.payment)
		id := p.id
		out = append(out, Prediction{AccountID: p.accountID, PromotionID: &id, OnDay: due, Balance: -owed,
			LastConfirmed: b.balance, LastConfirmedOn: b.on})
	}
	return out
}

// Predictions lists an account's predictions in date order, the account's
// own before its promotions'. A manual card, loan or promotion account with
// details has one at each due date after its last confirmed balance, up to
// today. Each promotion inside a card with details, synced or manual, has
// its own. Anyone who can see the account can read them.
func (s *Service) Predictions(ctx context.Context, actor money.PersonID, accountID int64) ([]Prediction, error) {
	var out []Prediction
	err := s.readAccount(ctx, actor, accountID, RightsView, func(tx pgx.Tx, _ Rights) (err error) {
		out, err = predictionsOf(ctx, tx, accountID, s.today())
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// predictionsOf lists an account's predictions as Predictions does.
func predictionsOf(ctx context.Context, q querier, accountID int64, today time.Time) ([]Prediction, error) {
	out := []Prediction{}
	var kind string
	var manual bool
	if err := q.QueryRow(ctx, `select kind, manual from accounts where id = $1`, accountID).Scan(&kind, &manual); err != nil {
		return nil, fmt.Errorf("read account %d: %w", accountID, err)
	}
	det, err := readDetails(ctx, q, accountID)
	if err != nil || det == nil {
		return out, err
	}
	var promos []promoInfo
	if kind == KindCard {
		if promos, err = readPromoInfos(ctx, q, accountID); err != nil {
			return nil, err
		}
	}
	if predicts(manual, kind, det) {
		mb, err := manualBalanceOn(ctx, q, dueAccount{id: accountID, kind: kind}, det, promos, today, today)
		if err != nil {
			return nil, err
		}
		out = append(out, mb.steps...)
	}
	for _, p := range promos {
		out = append(out, p.predictions(det.DueDay, today)...)
	}
	slices.SortStableFunc(out, func(a, b Prediction) int {
		if c := a.OnDay.Compare(b.OnDay); c != 0 {
			return c
		}
		if (a.PromotionID == nil) != (b.PromotionID == nil) {
			if a.PromotionID == nil {
				return -1
			}
			return 1
		}
		if a.PromotionID == nil {
			return 0
		}
		return cmp.Compare(*a.PromotionID, *b.PromotionID)
	})
	return out, nil
}

type confirmRecord struct {
	PromotionID *int64      `json:"promotionId,omitempty"`
	OnDay       string      `json:"onDay"`
	Balance     money.Cents `json:"balanceCents"`
}

// Confirm stores a confirmed balance on a day, so later predictions start
// from it. Confirming a prediction passes its value; adjusting one passes the
// person's value. It needs edit rights. balance keeps the bank's sign:
// negative when owed. Without promotionID it is the account's balance, and
// only a manual account takes one: a synced balance comes from the bank.
// With promotionID it is the remaining balance of that promotion, which must
// be inside this account, and is 0 or owed. onDay must not be in the future.
func (s *Service) Confirm(ctx context.Context, actor money.PersonID, accountID int64, promotionID *int64, onDay time.Time, balance money.Cents) error {
	return s.writeAccount(ctx, actor, accountID, RightsEdit, func(tx pgx.Tx, _ Rights) error {
		var manual bool
		if err := tx.QueryRow(ctx, `select manual from accounts where id = $1`, accountID).Scan(&manual); err != nil {
			return fmt.Errorf("read account %d: %w", accountID, err)
		}
		if promotionID == nil && !manual {
			return &ValidationError{Field: "accountId", Message: "Synced balances come from the bank."}
		}
		if promotionID != nil {
			var ok bool
			if err := tx.QueryRow(ctx, `select exists (select 1 from promotions where id = $1 and account_id = $2)`,
				*promotionID, accountID).Scan(&ok); err != nil {
				return fmt.Errorf("find promotion: %w", err)
			}
			if !ok {
				return ErrNotFound
			}
		}
		if onDay.IsZero() {
			return &ValidationError{Field: "onDay", Message: "Enter the date of the balance."}
		}
		on := dateOf(onDay)
		if on.After(s.today()) {
			return &ValidationError{Field: "onDay", Message: "The date cannot be in the future."}
		}
		if balance < -money.MaxBillCents || balance > money.MaxBillCents {
			return &ValidationError{Field: "balanceCents", Message: "Enter an amount up to $999,999,999.99."}
		}
		if promotionID != nil && balance > 0 {
			return &ValidationError{Field: "balanceCents", Message: "Enter what the promotion still owes."}
		}
		var before *confirmRecord
		var prev int64
		var prevOn time.Time
		err := tx.QueryRow(ctx, `select balance_cents, on_day from confirmed_balances
			where account_id = $1 and promotion_id is not distinct from $2
			order by on_day desc, id desc limit 1`, accountID, promotionID).Scan(&prev, &prevOn)
		switch {
		case err == nil:
			before = &confirmRecord{promotionID, prevOn.Format("2006-01-02"), money.Cents(prev)}
		case !errors.Is(err, pgx.ErrNoRows):
			return fmt.Errorf("read confirmed balance: %w", err)
		}
		if _, err := tx.Exec(ctx, `insert into confirmed_balances (account_id, promotion_id, on_day, balance_cents, confirmed_by)
			values ($1, $2, $3, $4, $5)`, accountID, promotionID, on, int64(balance), int64(actor)); err != nil {
			return fmt.Errorf("store confirmed balance: %w", err)
		}
		return record(ctx, tx, accountID, &actor, ActionConfirmed, before, confirmRecord{promotionID, on.Format("2006-01-02"), balance})
	})
}

// fillEarlier sets a synced account's EarlierBalance and EarlierOn: the
// bank's balance less its posted transactions, as of the earliest one. The
// bank may send only recent history, so the list need not start from zero.
func fillEarlier(ctx context.Context, q querier, a *Account) error {
	if a.BalanceOn.IsZero() {
		return nil
	}
	var sum int64
	var first *time.Time
	if err := q.QueryRow(ctx, `select coalesce(sum(amount_cents), 0), min(posted_on) from transactions
		where account_id = $1 and source = 'synced' and not pending`, a.ID).Scan(&sum, &first); err != nil {
		return fmt.Errorf("read transaction total of account %d: %w", a.ID, err)
	}
	if first == nil || money.Cents(sum) == a.Balance {
		return nil
	}
	a.EarlierBalance, a.EarlierOn = a.Balance-money.Cents(sum), *first
	return nil
}

// fillManual sets a manual account's Balance, BalanceOn and Predicted from
// its confirmed balance, manually added transactions, linked payments and
// predictions, as of today, and its starting balance. A synced account gets
// only its earlier balance (fillEarlier).
func fillManual(ctx context.Context, q querier, a *Account, today time.Time) error {
	if !a.Manual {
		return fillEarlier(ctx, q, a)
	}
	var start int64
	err := q.QueryRow(ctx, `select balance_cents, on_day from confirmed_balances
		where account_id = $1 and promotion_id is null
		order by id limit 1`, a.ID).Scan(&start, &a.StartingOn)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("read starting balance of account %d: %w", a.ID, err)
	}
	a.StartingBalance = money.Cents(start)
	det, err := readDetails(ctx, q, a.ID)
	if err != nil {
		return err
	}
	var promos []promoInfo
	if a.Kind == KindCard {
		if promos, err = readPromoInfos(ctx, q, a.ID); err != nil {
			return err
		}
	}
	mb, err := manualBalanceOn(ctx, q, dueAccount{id: a.ID, kind: a.Kind}, det, promos, today, today)
	if err != nil || !mb.known {
		return err
	}
	a.Balance, a.BalanceOn, a.Predicted = mb.balance, mb.on, mb.predicted
	return nil
}

// confirmedFrom reports whether the promotion has a balance confirmed on or
// after day.
func (p promoInfo) confirmedFrom(day time.Time) bool {
	return slices.ContainsFunc(p.balances, func(b promotionBalance) bool { return !b.on.Before(day) })
}
