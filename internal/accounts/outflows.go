package accounts

import (
	"cmp"
	"context"
	"time"

	"github.com/ReignBock/myfi/internal/financeday"
	"github.com/ReignBock/myfi/internal/money"
)

// toComeInput is what the payments to come of one card, loan or promotion follow from.
// shared are the due dates a group shares, and current is the current finance day.
type toComeInput struct {
	account    Account
	dues       []Due
	details    *Details
	plans      []PromoPlan
	escrow     []Escrow
	shared     sharedDues
	current    time.Time
	today, end time.Time
}

// readToCome reads the payments to come of a card, loan or promotion through end, by the
// finance days days.
func (s *Service) readToCome(ctx context.Context, q querier, a Account, days financeday.Days, today, end time.Time) (toComeInput, error) {
	in := toComeInput{account: a, today: today, end: end}
	in.current, _ = financeday.Current(today, days)
	var err error
	if in.details, err = readDetails(ctx, q, a.ID); err != nil {
		return in, err
	}
	if in.dues, err = dueItems(ctx, q, dueAccountOf(a, s.loc), days, today); err != nil {
		return in, err
	}
	if in.plans, err = readPlans(ctx, q, dueAccountOf(a, s.loc), days, today); err != nil {
		return in, err
	}
	if a.Kind != KindCard {
		if in.shared, err = readShared(ctx, q, a.ID); err != nil {
			return in, err
		}
	}
	if a.Kind == KindLoan {
		in.escrow, err = readEscrow(ctx, q, a.ID)
	}
	return in, err
}

// paymentsToCome are the payments of a card, loan or promotion from today through end: the
// open amounts due, then the later ones, without those a group shares. An overdue one keeps
// its date. Those a group shares still lower what the account owes.
func paymentsToCome(in toComeInput) []laterPayment {
	a, det := in.account, in.details
	owed, capped := owedOf(a.Balance), !a.BalanceOn.IsZero()
	// A card's promotions have payoffs of their own.
	for _, pl := range in.plans {
		if pl.PromotionID != nil {
			owed -= pl.Remaining
		}
	}
	var out []laterPayment
	last := in.today
	for _, d := range in.dues {
		last = d.DueOn
		if d.Covered || d.Handled {
			continue
		}
		left := d.Amount - d.Paid
		owed -= toLoan(left, escrowOn(in.escrow, d.DueOn))
		if d.shared {
			continue
		}
		p := laterPayment{on: d.DueOn, amount: left, promotionID: d.PromotionID, predicted: d.Predicted, listed: true}
		if d.Payoff {
			p.payoff = cmp.Or(d.PromotionName, d.AccountName)
		} else if d.FinanceDay.After(in.current) && det != nil && det.CardPayment == CardPaymentFinanceDay {
			p.on = d.FinanceDay
		}
		out = append(out, p)
	}
	if a.Kind == KindCard && det != nil && det.CardPayment != CardPaymentAmount {
		det = nil
	}
	left := &owed
	if !capped {
		left = nil
	}
	later := laterPayments(det, in.plans, in.escrow, left, last, in.end)
	on := make([]time.Time, 0, len(in.dues)+len(later))
	for _, d := range in.dues {
		on = append(on, d.DueOn)
	}
	for _, l := range later {
		on = append(on, l.on)
	}
	pair := in.shared.pair(on)[len(in.dues):]
	for i, l := range later {
		if pair[i] < 0 && !in.shared.covers(l.on) {
			out = append(out, l)
		}
	}
	return out
}

// laterPayment is a payment to come of a card, loan or promotion. payoff names what a
// payoff pays off, "" for a regular payment, and promotionID is that of a payoff inside a
// card. listed says that it is what is left of an amount due.
type laterPayment struct {
	on          time.Time
	amount      money.Cents
	payoff      string
	promotionID *int64
	predicted   bool
	listed      bool
}

// label is the payment's name in the look-ahead, of the account name.
func (l laterPayment) label(name string) string {
	if l.payoff != "" && !l.listed {
		return l.payoff + " payoff"
	}
	return name
}

// laterPayments returns the payoffs and regular payments after last through end,
// as paymentsToCome counts them. No details, or none with a payment, give payoffs
// alone. owed is what the account still owes after the amounts due through last,
// nil when nobody knows.
func laterPayments(det *Details, plans []PromoPlan, escrow []Escrow, owed *money.Cents, last, end time.Time) []laterPayment {
	var out []laterPayment
	// A payoff after the listed due dates comes off once, on its date.
	var payoffOn *time.Time
	for _, pl := range plans {
		if pl.PromotionID == nil {
			payoffOn = pl.PayoffOn
		}
		if pl.PayoffOn == nil || !pl.PayoffOn.After(last) || pl.PayoffOn.After(end) || pl.PayoffAmount <= 0 {
			continue
		}
		out = append(out, laterPayment{on: *pl.PayoffOn, amount: pl.PayoffAmount, payoff: pl.Name, promotionID: pl.PromotionID, predicted: pl.PayoffPredicted})
	}
	if det == nil || det.PaymentCents == nil {
		return out
	}
	for _, due := range det.dates().in(last, end) {
		// A promotion account pays nothing more on or after its payoff date.
		if payoffOn != nil && !due.Before(*payoffOn) {
			break
		}
		payment := det.at(due).PaymentCents
		if payment == nil {
			continue
		}
		pay := *payment
		if owed != nil {
			// A loan's payment pays escrow too: only the rest lowers what it
			// owes, and it stops once nothing is owed.
			if *owed <= 0 {
				break
			}
			in := escrowOn(escrow, due)
			pay = min(pay, *owed+in)
			left := *owed - toLoan(pay, in)
			owed = &left
		}
		if pay <= 0 {
			break
		}
		out = append(out, laterPayment{on: due, amount: pay})
	}
	return out
}
