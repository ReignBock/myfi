package accounts

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
)

// What is still to pay of a promotion account follows from its balance, which can be older
// than a payment. Such a payment comes off only when it is certain that the balance does not
// have it. In doubt what is left to pay stays whole: an amount too high corrects itself with
// the next balances, and one too low can cost back-interest.

// unsureDays is how many days a payment stays unsure. After that the balance stands.
const unsureDays = 30

// notInBalance returns what the payments through today paid that the balance of a promotion
// account does not have yet, and the recent ones of which nothing says whether it does. Those
// are not in missing. links are as creditPromotion leaves them.
func notInBalance(links []paymentLink, today time.Time) (missing money.Cents, unsure []paymentLink) {
	for _, l := range links {
		switch {
		case l.on.After(today):
		case l.unsure:
			if daysApart(today, l.on) <= unsureDays {
				unsure = append(unsure, l)
			}
		case l.credited.After(today):
			missing += l.amount
		}
	}
	return missing, unsure
}

// creditPromotion sets the day from which the balance of a promotion account has each
// payment, and whether that is unsure. Without a balance, what the account owes is worked out
// from the payments, each from its own day on.
func creditPromotion(ctx context.Context, q querier, a dueAccount, links []paymentLink, today time.Time) error {
	for i := range links {
		links[i].credited = links[i].on
	}
	if len(links) == 0 {
		return nil
	}
	if a.manual {
		return creditConfirmed(ctx, q, a.id, links)
	}
	balances, credits, err := readCredits(ctx, q, a, time.Time{})
	if err != nil {
		return err
	}
	balances = slices.DeleteFunc(balances, func(b cardDay) bool { return b.on.After(today) })
	if len(balances) > 0 {
		creditLender(links, balances, credits, today)
	}
	return nil
}

// creditLender sets the first balance of a lender that has each payment of a promotion
// account:
//
//   - The one that fell by at least the payment, at most creditedDays from it: the one that
//     fits its amount best, then the nearest.
//   - Else, when the balances fell by at least the payment together, the one that got there.
//   - Else none yet, when the balances are unchanged since before the payment, and the payment
//     is new or later than all of them.
//
// Any other payment is unsure. Each fall counts once. Money paired with something else takes
// its part of one before any payment does.
func creditLender(links []paymentLink, balances []cardDay, credits []cardCredit, today time.Time) {
	for _, c := range credits {
		if i := slices.IndexFunc(balances, func(b cardDay) bool { return !b.on.Before(c.on) }); c.other && i >= 0 {
			balances[i].drop -= c.amount
		}
	}
	var open []int
	for i := range links {
		links[i].credited = notYet
		if !links[i].on.After(today) {
			open = append(open, i)
		}
	}
	bestFits(slices.Clone(open), len(balances), func(i, j int) (money.Cents, int, bool) {
		over := balances[j].drop - links[i].amount
		return over, daysApart(balances[j].on, links[i].on), balances[j].drop > 0 && over >= 0
	}, func(i, j int) {
		links[i].credited = balances[j].on
		balances[j].drop -= links[i].amount
	})
	// near are the balances that can have a payment for the first time.
	near := func(l paymentLink) []cardDay {
		from := slices.IndexFunc(balances, func(b cardDay) bool { return !b.on.Before(l.on.AddDate(0, 0, -creditedDays)) })
		if from < 0 {
			return nil
		}
		until := slices.IndexFunc(balances, func(b cardDay) bool { return b.on.After(l.on.AddDate(0, 0, unsureDays)) })
		if until < 0 {
			until = len(balances)
		}
		return balances[from:until]
	}
	open = slices.DeleteFunc(open, func(i int) bool { return !links[i].credited.Equal(notYet) })
	open = slices.DeleteFunc(open, func(i int) bool {
		l := links[i]
		recent := daysApart(today, l.on) <= creditedDays || balances[len(balances)-1].on.Before(l.on)
		return recent && balances[0].on.Before(l.on) && !slices.ContainsFunc(near(l), func(b cardDay) bool { return b.drop != 0 })
	})
	for _, i := range open {
		l, fell := &links[i], money.Cents(0)
		for _, b := range near(*l) {
			fell += b.drop
		}
		if l.unsure = fell < l.amount; l.unsure {
			l.credited = l.on
			continue
		}
		left, days := l.amount, near(*l)
		for j := range days {
			part := min(left, max(0, days[j].drop))
			days[j].drop -= part
			if left -= part; left == 0 {
				l.credited = days[j].on
				break
			}
		}
	}
}

// creditConfirmed does it for the balances of a manual account, which a person types. A
// balance has the payments after the last one typed (readMoves), each from its day: that of
// the entry on the account when it is paired with one. So a payment that an entry has for a
// later day is not in the balance until then.
//
// A typed balance proves that it has a payment before it when the balances fell by at least
// that. It never proves that one is missing: the payment is unsure then, and so is one just
// before the first balance, which has no older one to compare with, and one that left its
// account by the day of a balance that is older than its entry.
func creditConfirmed(ctx context.Context, q querier, accountID int64, links []paymentLink) error {
	type confirmed struct {
		on   time.Time
		owed money.Cents
	}
	var balances []confirmed
	if err := collect(ctx, q, `select distinct on (on_day) on_day, balance_cents from confirmed_balances
		where account_id = $1 and promotion_id is null order by on_day, id desc`, accountID, func(r pgx.Rows) error {
		var on time.Time
		var balance money.Cents
		err := r.Scan(&on, &balance)
		balances = append(balances, confirmed{on, owedOf(balance)})
		return err
	}); err != nil {
		return fmt.Errorf("read the confirmed balances of account %d: %w", accountID, err)
	}
	if len(balances) == 0 {
		return nil
	}
	next, open, fell := 0, []int(nil), money.Cents(0) // open are the payments that no balance has for certain
	for n, b := range balances {
		if len(open) == 0 {
			fell = 0
		}
		for ; next < len(links) && !links[next].on.After(b.on); next++ {
			open = append(open, next)
		}
		if n == 0 {
			for _, i := range open {
				links[i].unsure = daysApart(b.on, links[i].on) <= creditedDays
			}
			open = nil
			continue
		}
		fell += balances[n-1].owed - b.owed
		open = slices.DeleteFunc(open, func(i int) bool {
			l := &links[i]
			if l.unsure = fell < l.amount; !l.unsure {
				fell -= l.amount
			}
			return !l.unsure
		})
	}
	return nil
}
