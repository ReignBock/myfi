package accounts_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

// paidFixture is a deposit fixture on January 16. The deposit of $200.00 is ticked, and Rainy
// day holds $1,500.00. It pays off the Desk, $1,000.00 on January 20, and the Lamp, $900.00
// on February 20.
type paidFixture struct {
	*depositFixture
	desk, lamp int64
}

func newPaidFixture(t *testing.T, desk func(f *depositFixture) int64) *paidFixture {
	t.Helper()
	f := &paidFixture{depositFixture: newDepositFixture(t)}
	f.balance(f.savings, "2027-01-15", 150000)
	f.tick(true)
	f.desk = desk(f.depositFixture)
	f.lamp = f.promotion(f.jordan, "Lamp", "2027-02-20", 91000) // $10.00 of it on January 20
	return f
}

// syncedDesk makes the Desk an account of a lender that says what it owes.
func syncedDesk(f *depositFixture) int64 {
	desk := f.syncedAccount(f.jordan, accounts.KindPromotion, "Desk")
	f.balance(desk, "2027-01-10", -100000)
	f.balance(desk, "2027-01-16", -100000)
	f.check(f.svc.SetDetails(f.ctx, f.jordan, desk, deskTerms()))
	return desk
}

func deskTerms() accounts.Details {
	return accounts.Details{DueDay: 20, PaymentCents: cents(1000), PromoEndOn: ptr(day("2027-01-30")),
		PostPromoRateBP: ptr(money.RateBP(2699)), PayoffDays: ptr(10)}
}

// pays takes money out of Rainy day as its bank reports it, and links it to an account.
func (f *paidFixture) pays(to int64, on string, amount money.Cents) {
	f.t.Helper()
	tx := f.tx(f.savings, on, -amount, "LENDER PAYMENT")
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, tx, to, nil))
	f.exec(`update account_balances set balance_cents = balance_cents - $2 where account_id = $1`, f.savings, int64(amount))
}

// want checks the results of the payoffs of Rainy day, each as its name, its amount, and what
// is left or short after it, and the suggestions.
func (f *paidFixture) want(when string, payoffs string, raise ...string) {
	f.t.Helper()
	var got []string
	for _, p := range f.cover(f.jordan, f.savings).Payoffs {
		got = append(got, fmt.Sprintf("%s %d %d", p.Name, p.Amount, p.Left-p.Short))
	}
	if strings.Join(got, ", ") != payoffs {
		f.t.Fatalf("%s: payoffs = %s, want %s", when, strings.Join(got, ", "), payoffs)
	}
	f.wantSuggested(when, f.jordan, raise...)
}

// TestPaidPayoffCountsOnce: a payment that left the savings account comes off the payoff
// until the balance of the promotion has it, and never twice.
func TestPaidPayoffCountsOnce(t *testing.T) {
	t.Parallel()
	const before, paid = "Desk 100000 70000, Lamp 90000 20000", "Lamp 90000 20000"
	run := func(name string, desk func(f *depositFixture) int64, fn func(f *paidFixture)) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newPaidFixture(t, desk)
			f.want("before", before)
			fn(f)
		})
	}
	run("all of it", syncedDesk, func(f *paidFixture) {
		f.pays(f.desk, "2027-01-16", 100000)
		f.want("paid", paid)
		if w := f.warnings(f.jordan); len(w) != 0 {
			f.t.Fatalf("warnings = %+v, want none", w)
		}
		f.today("2027-01-18")
		f.balance(f.desk, "2027-01-17", -100000)
		f.want("not posted", paid)
		f.balance(f.desk, "2027-01-18", 0)
		f.want("posted", paid)
	})
	run("a part", syncedDesk, func(f *paidFixture) {
		const part = "Desk 70000 70000, Lamp 90000 20000"
		f.pays(f.desk, "2027-01-16", 30000)
		f.want("paid", part)
		f.today("2027-01-18")
		f.balance(f.desk, "2027-01-18", -70000)
		f.want("posted", part)
		// The rest, before the lender has that.
		f.pays(f.desk, "2027-01-18", 70000)
		f.want("the rest is paid", paid)
	})
	run("the payment of the month", func(f *depositFixture) int64 {
		// It owes $1,050.00, and $50.00 of it is due on January 20, before its payoff.
		desk := syncedDesk(f)
		f.exec(`update account_balances set balance_cents = -105000 where account_id = $1`, desk)
		f.exec(`update accounts set created_at = '2027-01-01' where id = $1`, desk)
		f.check(f.svc.SetDetails(f.ctx, f.jordan, desk, with(deskTerms(), func(d *accounts.Details) {
			d.PaymentCents, d.PromoEndOn = cents(5000), ptr(day("2027-02-10"))
		})))
		return desk
	}, func(f *paidFixture) {
		f.exec(`update account_balances set balance_cents = balance_cents + 5000 where account_id = $1`, f.savings)
		f.pays(f.desk, "2027-01-16", 5000)
		f.want("paid", before)
		f.today("2027-01-17")
		f.balance(f.desk, "2027-01-17", -100000)
		f.want("posted", before)
	})
	// The balance came down by less than the payment, so nobody can tell whether it has it.
	run("fell by a part of it", syncedDesk, func(f *paidFixture) {
		f.exec(`update account_balances set balance_cents = balance_cents - 10000 where account_id = $1`, f.savings)
		f.pays(f.desk, "2027-01-16", 30000)
		f.today("2027-01-17")
		f.balance(f.desk, "2027-01-17", -86000)
		f.want("$140.00 less", "Desk 86000 44000, Lamp 90000 -6000")
		// It came down by the payment on two days.
		f.today("2027-01-18")
		f.balance(f.desk, "2027-01-18", -70000)
		f.want("$300.00 less", "Desk 70000 60000, Lamp 90000 10000")
	})
	run("one of two is posted", syncedDesk, func(f *paidFixture) {
		f.pays(f.desk, "2027-01-16", 30000)
		f.pays(f.desk, "2027-01-16", 70000)
		f.today("2027-01-17")
		f.balance(f.desk, "2027-01-17", -30000)
		f.want("the larger one", paid)
	})
	// The Lamp's $10.00 of January 20 is overdue then.
	const late = "Desk 100000 -30000, Lamp 91000 -51000"
	// After five days nobody can tell whether the lender has the payment.
	run("never posted", syncedDesk, func(f *paidFixture) {
		f.pays(f.desk, "2027-01-16", 100000)
		f.today("2027-01-22")
		f.balance(f.desk, "2027-01-22", -100000)
		f.want("after six days", late)
		// The lender's record alone does not say that its balance has it.
		f.tx(f.desk, "2027-01-22", 100000, "PAYMENT RECEIVED")
		f.want("recorded", late)
	})
	run("no older balance", func(f *depositFixture) int64 {
		desk := syncedDesk(f)
		f.exec(`delete from account_balances where account_id = $1 and day < '2027-01-16'`, desk)
		return desk
	}, func(f *paidFixture) {
		f.pays(f.desk, "2027-01-16", 100000)
		f.want("paid", "Desk 100000 -30000, Lamp 90000 -50000")
	})

	// The first balance of the lender has the payment already, and no older one says so.
	run("the first balance has it", func(f *depositFixture) int64 {
		desk := syncedDesk(f)
		f.exec(`delete from account_balances where account_id = $1 and day < '2027-01-16'`, desk)
		f.exec(`update account_balances set day = '2027-01-15' where account_id = $1`, desk)
		return desk
	}, func(f *paidFixture) {
		f.exec(`update account_balances set balance_cents = -70000 where account_id = $1`, f.desk)
		f.exec(`update accounts set created_at = '2027-01-01' where id = $1`, f.desk)
		f.pays(f.desk, "2027-01-16", 30000)
		f.want("the bank posts it", "Desk 70000 70000, Lamp 90000 20000")
		f.today("2027-02-05")
		f.want("no sync since", "Desk 70000 70000, Lamp 91000 -1000")
		f.today("2027-01-20")
		f.balance(f.desk, "2027-01-20", -70000)
		f.want("the lender says the same", "Desk 70000 70000, Lamp 90000 20000")
	})
	// record is money in that the lender reports on the Desk.
	record := func(f *paidFixture, on string, amount money.Cents) {
		f.tx(f.desk, on, amount, "PAYMENT RECEIVED")
	}
	run("posted with a new charge", syncedDesk, func(f *paidFixture) {
		f.pays(f.desk, "2027-01-16", 30000)
		f.today("2027-01-17")
		f.balance(f.desk, "2027-01-17", -100000)
		record(f, "2027-01-17", 30000)
		f.want("the balance is the same", "Desk 100000 40000, Lamp 90000 -10000")
	})
	run("posted with a new charge and linked", syncedDesk, func(f *paidFixture) {
		f.pays(f.desk, "2027-01-16", 30000)
		f.today("2027-01-17")
		f.balance(f.desk, "2027-01-17", -100000)
		f.exec(`insert into transfer_pairs (out_transaction_id, in_transaction_id, linked_by, automatic)
			select l.transaction_id, $2, $3, false from payment_links l where l.target_account_id = $1`,
			f.desk, f.tx(f.desk, "2027-01-17", 30000, "PAYMENT RECEIVED"), int64(f.jordan))
		f.want("the balance is the same", "Desk 100000 40000, Lamp 90000 -10000")
	})
	run("the lender had it long before the bank", syncedDesk, func(f *paidFixture) {
		f.exec(`update account_balances set balance_cents = -70000 where account_id = $1`, f.desk)
		f.balance(f.desk, "2027-01-04", -100000)
		f.exec(`update account_balances set day = '2027-01-08' where account_id = $1 and day = '2027-01-10'`, f.desk)
		record(f, "2027-01-08", 30000)
		f.pays(f.desk, "2027-01-16", 30000)
		f.want("the bank posts it", "Desk 70000 70000, Lamp 90000 20000")
	})
	run("an equal payment before it", syncedDesk, func(f *paidFixture) {
		f.balance(f.desk, "2027-01-02", -130000)
		f.balance(f.desk, "2027-01-05", -100000)
		f.pays(f.desk, "2027-01-04", 30000)
		record(f, "2027-01-05", 30000)
		f.pays(f.desk, "2027-01-16", 30000)
		f.want("the second is missing", "Desk 70000 40000, Lamp 90000 -10000", raiseTo(25000, 20000, 2, f.wallet))
	})

	manualDesk := func(f *depositFixture) int64 {
		desk := f.manualOf(f.jordan, accounts.KindPromotion, "Desk", -100000, "2027-01-01")
		f.check(f.svc.SetDetails(f.ctx, f.jordan, desk, deskTerms()))
		return desk
	}
	run("manual", manualDesk, func(f *paidFixture) {
		f.pays(f.desk, "2027-01-16", 100000)
		f.want("paid", paid)
		// The lender still says $1,000.00, and a person enters that. Nobody can tell whether
		// that balance has the payment.
		f.confirms(f.desk, "2027-01-16", 100000)
		f.want("confirmed before it posts", "Desk 100000 -30000, Lamp 90000 -50000")
		f.today("2027-01-19")
		f.confirms(f.desk, "2027-01-19", 0)
		f.want("posted", paid)
	})
	run("manual, a part", manualDesk, func(f *paidFixture) {
		const part = "Desk 70000 70000, Lamp 90000 20000"
		f.pays(f.desk, "2027-01-16", 30000)
		f.want("paid", part)
		f.confirms(f.desk, "2027-01-16", 100000)
		f.want("confirmed before it posts", "Desk 100000 40000, Lamp 90000 -10000")
		f.today("2027-01-18")
		f.confirms(f.desk, "2027-01-18", 70000)
		f.want("posted", part)
	})
	run("manual, confirmed with a part of it", manualDesk, func(f *paidFixture) {
		f.pays(f.desk, "2027-01-16", 30000)
		f.today("2027-01-17")
		f.confirms(f.desk, "2027-01-17", 95000)
		f.want("confirmed", "Desk 95000 45000, Lamp 90000 -5000")
	})
	run("manual, confirmed before the bank posts it", func(f *depositFixture) int64 {
		desk := f.manualOf(f.jordan, accounts.KindPromotion, "Desk", -130000, "2027-01-01")
		f.check(f.svc.SetDetails(f.ctx, f.jordan, desk, deskTerms()))
		f.check(f.svc.Confirm(f.ctx, f.jordan, desk, nil, day("2027-01-14"), -100000))
		return desk
	}, func(f *paidFixture) {
		f.pays(f.desk, "2027-01-15", 30000)
		f.confirms(f.desk, "2027-01-16", 100000)
		f.want("confirmed", "Desk 100000 40000, Lamp 90000 -10000")
	})
	// The payment is in the balance from the day of the entry that stands for it.
	run("manual, typed for a later day", manualDesk, func(f *paidFixture) {
		f.must(f.svc.AddEntryBetween(f.ctx, f.jordan, f.desk, f.savings, accounts.EntryInput{PostedOn: day("2027-01-20"), Amount: 100000, Description: "Payoff"}))
		f.want("typed", before)
		f.today("2027-01-17")
		f.pays(f.desk, "2027-01-17", 100000)
		f.want("the bank reports it", paid)
		f.today("2027-01-20")
		f.want("its day", paid)
	})
	run("manual, typed for a later day and confirmed between", manualDesk, func(f *paidFixture) {
		f.must(f.svc.AddEntryBetween(f.ctx, f.jordan, f.desk, f.savings, accounts.EntryInput{PostedOn: day("2027-01-20"), Amount: 100000, Description: "Payoff"}))
		f.today("2027-01-18")
		f.pays(f.desk, "2027-01-17", 100000)
		f.confirms(f.desk, "2027-01-18", 100000)
		f.want("nobody can tell", "Desk 100000 -30000, Lamp 90000 -50000")
	})
	run("manual, confirmed late", manualDesk, func(f *paidFixture) {
		f.pays(f.desk, "2027-01-16", 100000)
		f.today("2027-01-22")
		f.confirms(f.desk, "2027-01-22", 100000)
		f.want("nobody can tell", late)
	})
}

// TestPayoffPaidBeforeItsFinanceDay: a payment from before the finance day of a payoff pays it
// when the balance of that day does not have the payment.
func TestPayoffPaidBeforeItsFinanceDay(t *testing.T) {
	t.Parallel()
	olderDesk := func(f *depositFixture) int64 {
		desk := syncedDesk(f)
		f.balance(desk, "2027-01-05", -100000)
		return desk
	}
	for _, other := range []bool{false, true} {
		t.Run(fmt.Sprintf("another Paid from %v", other), func(t *testing.T) {
			t.Parallel()
			f := newPaidFixture(t, olderDesk)
			from := f.savings
			if other {
				from = f.wallet
			}
			f.check(f.svc.SetDetails(f.ctx, f.jordan, f.desk, detailsFrom(from, deskTerms())))
			f.pays(f.desk, "2027-01-13", 100000)
			f.wantPaidOff("before it posts", "Lamp 90000 20000")
			f.today("2027-01-17")
			f.balance(f.desk, "2027-01-17", 0)
			f.wantPaidOff("posted", "Lamp 90000 20000")
			f.today("2027-01-20")
			f.wantPaidOff("its payoff date", "Lamp 90000 20000")
		})
	}
	// newDesk has no amount due before its payoff.
	newDesk := func(f *depositFixture) int64 {
		desk := olderDesk(f)
		f.exec(`update accounts set created_at = '2027-01-01' where id = $1`, desk)
		return desk
	}
	t.Run("a part", func(t *testing.T) {
		t.Parallel()
		f := newPaidFixture(t, newDesk)
		f.pays(f.desk, "2027-01-13", 30000)
		for _, posted := range []bool{false, true} {
			if posted {
				f.today("2027-01-17")
				f.balance(f.desk, "2027-01-17", -70000)
			}
			f.want("a part", "Desk 70000 70000, Lamp 90000 20000")
			if d := f.dueOn(f.dueFor(f.jordan, f.desk), "2027-01-20"); d.Amount-d.Paid != 70000 || d.Covered {
				t.Fatalf("posted %v: due = %+v, want 70000 left", posted, d)
			}
		}
	})
	t.Run("the balance has it", func(t *testing.T) {
		t.Parallel()
		f := newPaidFixture(t, func(f *depositFixture) int64 {
			desk := newDesk(f)
			f.exec(`update account_balances set balance_cents = -130000 where account_id = $1 and day <= '2027-01-10'`, desk)
			f.balance(desk, "2027-01-15", -100000)
			return desk
		})
		f.pays(f.desk, "2027-01-13", 30000)
		if d := f.dueOn(f.dueFor(f.jordan, f.desk), "2027-01-20"); d.Amount-d.Paid != 100000 {
			t.Fatalf("due = %+v, want 100000 left", d)
		}
	})
	t.Run("nobody can tell", func(t *testing.T) {
		t.Parallel()
		f := newPaidFixture(t, newDesk)
		f.pays(f.desk, "2027-01-13", 30000)
		f.today("2027-01-17")
		f.balance(f.desk, "2027-01-17", -86000)
		if d := f.dueOn(f.dueFor(f.jordan, f.desk), "2027-01-20"); d.Amount-d.Paid != 100000 {
			t.Fatalf("due = %+v, want 100000 left", d)
		}
	})
	for _, newer := range []bool{false, true} {
		t.Run(fmt.Sprintf("it pays what was due before, a balance after it %v", newer), func(t *testing.T) {
			t.Parallel()
			f := newPaidFixture(t, func(f *depositFixture) int64 {
				desk := newDesk(f)
				if newer {
					f.balance(desk, "2027-01-15", -100000)
				}
				f.check(f.svc.SetDetails(f.ctx, f.jordan, desk, with(deskTerms(), func(d *accounts.Details) {
					d.DueDay, d.PaymentCents = 5, cents(5000) // $50.00 on January 5
				})))
				return desk
			})
			f.pays(f.desk, "2027-01-13", 5000)
			dues := f.dueFor(f.jordan, f.desk)
			if d := f.dueOn(dues, "2027-01-05"); d.Paid != 5000 || !d.Covered {
				t.Fatalf("January 5 = %+v, want it paid", d)
			}
			if d := f.dueOn(dues, "2027-01-20"); d.Amount-d.Paid != 95000 {
				t.Fatalf("the payoff = %+v, want 95000 left", d)
			}
			f.want("one payment", "Desk 95000 70000, Lamp 90000 20000")
		})
	}
}

// TestSplitPayoffPaidBeforeItPosts: a payoff that a group shares takes nothing more from the
// savings account once it is paid, also before the lender has the payment.
func TestSplitPayoffPaidBeforeItPosts(t *testing.T) {
	t.Parallel()
	f := newPaidFixture(t, func(f *depositFixture) int64 {
		desk := syncedDesk(f)
		f.balance(desk, "2027-01-05", -100000)
		f.exec(`update accounts set created_at = '2027-01-01' where id = $1`, desk)
		f.check(f.svc.SetDetails(f.ctx, f.jordan, desk, detailsFrom(f.savings, deskTerms())))
		f.split(f.jordan, f.billOf(desk), f.halves("2027-01-01"))
		f.exec(`update bill_splits set paid_from_account_id = $1`, f.savings)
		return desk
	})
	f.want("before", "Desk 100000 70000, Lamp 90000 20000")
	f.pays(f.desk, "2027-01-13", 100000)
	f.want("paid", "Lamp 90000 20000")
	f.today("2027-01-17")
	f.balance(f.desk, "2027-01-17", 0)
	f.want("posted", "Lamp 90000 20000")
}

// wantPaidOff fails unless the Desk is paid off on every screen, and the payoffs of Rainy day
// are as want has them, without a raise.
func (f *paidFixture) wantPaidOff(when, payoffs string) {
	f.t.Helper()
	f.want(when, payoffs)
	if d := f.dueOn(f.dueFor(f.jordan, f.desk), "2027-01-20"); !d.Covered {
		f.t.Fatalf("%s: amount due = %+v, want it paid", when, d)
	}
	o := f.overview(f.jordan, accounts.ViewOurs)
	left := o.Cash
	for _, d := range o.Due {
		if d.AccountID != f.desk {
			left -= d.Amount - d.Paid
		} else if !d.Covered {
			f.t.Fatalf("%s: overview has %+v, want it paid", when, d)
		}
	}
	if o.LeftAfter != left {
		f.t.Fatalf("%s: balance after allocation = %d, want %d", when, o.LeftAfter, left)
	}
	for _, p := range f.financeDay(f.jordan, "").Panels {
		for _, it := range p.ToPay {
			if it.Due != nil && it.Due.AccountID == f.desk && !it.Covered {
				f.t.Fatalf("%s: step 3 has %+v, want it paid", when, it)
			}
		}
		for _, group := range p.LookAheadItems {
			for _, it := range group {
				if it.RefID == f.desk {
					f.t.Fatalf("%s: the look-ahead has %+v, want nothing for the Desk", when, it)
				}
			}
		}
	}
}

// confirms sets what a manual promotion owes at the end of a day.
func (f *paidFixture) confirms(promotion int64, on string, owed money.Cents) {
	f.t.Helper()
	f.check(f.svc.Confirm(f.ctx, f.jordan, promotion, nil, day(on), -owed))
}

// TestPaidPromotionInsideACard: nobody can tell whether a payment of a card is for a promotion
// inside it, so the payoff stays. One that can be leaves no raise until a person confirms the
// balance of the promotion.
func TestPaidPromotionInsideACard(t *testing.T) {
	t.Parallel()
	var desk int64
	f := newPaidFixture(t, func(f *depositFixture) int64 {
		card := f.card(f.jordan, "Store card", 20)
		f.balance(card, "2027-01-10", -130000)
		p, err := f.svc.AddPromotion(f.ctx, f.jordan, card, accounts.PromotionInput{Name: "Desk", PurchaseOn: day("2026-06-15"),
			EndOn: day("2027-01-30"), PaymentCents: 1000, PostPromoRateBP: 2699, Balance: 100000, PurchaseCents: 120000, PayoffDays: ptr(10)})
		f.check(err)
		desk = p.ID
		return card
	})
	f.want("before", "Desk 100000 70000, Lamp 90000 20000")
	const short = "Desk 100000 -30000, Lamp 90000 -50000"
	f.pays(f.desk, "2027-01-16", 100000)
	f.want("paid", short)
	f.today("2027-01-17")
	f.check(f.svc.Confirm(f.ctx, f.jordan, f.desk, &desk, day("2027-01-17"), 0))
	f.want("confirmed", "Lamp 90000 20000")

	// What the card itself asks for is not for the promotion.
	f.today("2027-01-18")
	f.check(f.svc.Confirm(f.ctx, f.jordan, f.desk, &desk, day("2027-01-18"), -200000))
	f.want("more is owed", "Desk 200000 -130000, Lamp 90000 -50000", raiseTo(45000, 20000, 1, f.wallet))
	checking := f.syncedAccount(f.jordan, accounts.KindChecking, "Checking")
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, f.tx(checking, "2027-01-18", -200000, "CARD PAYMENT"), f.desk, nil))
	f.want("paid from checking", "Desk 200000 -130000, Lamp 90000 -50000", raiseTo(45000, 20000, 1, f.wallet))

	// A raise that waits for the balance keeps its dismissal.
	f.check(f.svc.DismissDepositSuggestion(f.ctx, f.jordan, f.savings, accounts.KindAttentionDepositRaise))
	tx := f.tx(f.savings, "2027-01-18", -200000, "CARD PAYMENT")
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, tx, f.desk, nil))
	f.want("paid from savings", "Desk 200000 -130000, Lamp 90000 -50000")
	f.exec(`delete from payment_links where transaction_id = $1`, tx)
	f.want("still dismissed", "Desk 200000 -130000, Lamp 90000 -50000")
}

// TestPayoffTypedAheadCountsOnce: a payment typed for a later day is the same money as what it
// pays, and what exceeds that still leaves the savings account.
func TestPayoffTypedAheadCountsOnce(t *testing.T) {
	t.Parallel()
	const before = "Desk 100000 120000, Lamp 90000 70000"
	run := func(name string, manual bool, fn func(f *paidFixture, pay func(to int64, on string, amount money.Cents))) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := &paidFixture{depositFixture: newDepositFixture(t)}
			f.today("2027-01-10")
			if manual {
				f.check(f.svc.RemoveAccount(f.ctx, f.jordan, f.savings))
				f.savings = f.manualOf(f.jordan, accounts.KindSavings, "Rainy day", 200000, "2027-01-10")
				f.check(f.svc.SetSavingsDeposit(f.ctx, f.jordan, f.savings, 20000, f.wallet))
				f.entry(f.savings, "2027-01-02", 20000, "The deposit of this period")
			} else {
				f.arrives("2027-01-02", 20000)
				f.balance(f.savings, "2027-01-10", 200000)
			}
			f.desk = f.promotion(f.jordan, "Desk", "2027-01-20", 100000)
			f.lamp = f.promotion(f.jordan, "Lamp", "2027-02-20", 91000) // $10.00 of it on January 20
			f.want("before", before)
			fn(f, func(to int64, on string, amount money.Cents) {
				f.t.Helper()
				acct, other := to, f.savings
				if manual {
					acct, other, amount = f.savings, to, -amount
				}
				f.must(f.svc.AddEntryBetween(f.ctx, f.jordan, acct, other, accounts.EntryInput{PostedOn: day(on), Amount: amount, Description: "Payment"}))
			})
		})
	}
	for _, manual := range []bool{false, true} {
		side := "the bank reports savings"
		if manual {
			side = "typed in savings"
		}
		run(side+", all of it", manual, func(f *paidFixture, pay func(int64, string, money.Cents)) {
			pay(f.desk, "2027-01-20", 100000)
			f.want("typed", before)
		})
		run(side+", a part, before the finance day", manual, func(f *paidFixture, pay func(int64, string, money.Cents)) {
			pay(f.desk, "2027-01-12", 30000)
			f.want("typed", before)
		})
		run(side+", more than is owed", manual, func(f *paidFixture, pay func(int64, string, money.Cents)) {
			pay(f.desk, "2027-01-20", 130000)
			f.want("typed", "Desk 100000 90000, Lamp 90000 40000")
		})
		run(side+", a later payoff", manual, func(f *paidFixture, pay func(int64, string, money.Cents)) {
			pay(f.lamp, "2027-02-20", 91000) // it pays the $10.00 of January 20 too
			f.want("typed", "Desk 100000 120000, Lamp 90000 69000")
		})
	}
	run("from another account", false, func(f *paidFixture, _ func(int64, string, money.Cents)) {
		f.must(f.svc.AddEntryBetween(f.ctx, f.jordan, f.wallet, f.desk, accounts.EntryInput{PostedOn: day("2027-01-20"), Amount: -30000, Description: "Payment"}))
		f.want("a part", "Desk 70000 150000, Lamp 90000 100000")
		f.must(f.svc.AddEntryBetween(f.ctx, f.jordan, f.wallet, f.desk, accounts.EntryInput{PostedOn: day("2027-01-20"), Amount: -70000, Description: "Payment"}))
		f.want("all of it", "Lamp 90000 170000")
	})
	for _, from := range []string{"2027-01-10", "2027-01-16"} { // the payoff is an amount due on the second
		run("from another account, after the payoff date, on "+from, false, func(f *paidFixture, _ func(int64, string, money.Cents)) {
			f.exec(`update account_balances set balance_cents = 20000 where account_id = $1`, f.savings)
			f.today(from)
			if from > "2027-01-15" {
				f.tick(true)
			}
			const short = "Desk 100000 -60000, Lamp 90000 -50000"
			f.want("before", short, f.suggested(f.jordan)...)
			want := []string{"2027-01-15 deposit 20000", "2027-01-20 due -100000"}
			if from > "2027-01-15" {
				want = want[1:]
			}
			for _, on := range []string{"2027-01-25", "2027-02-25"} {
				f.must(f.svc.AddEntryBetween(f.ctx, f.jordan, f.wallet, f.desk, accounts.EntryInput{PostedOn: day(on), Amount: -100000, Description: "Payment"}))
				f.want("typed for "+on, short, f.suggested(f.jordan)...)
				wantMoves(f.t, "typed for "+on, f.panelDay(f.financeDay(f.jordan, ""), f.jordan, f.casey), f.savings, "2027-01-20", want...)
			}
		})
	}
	run("from another account, to a card with a promotion", false, func(f *paidFixture, _ func(int64, string, money.Cents)) {
		card := f.manualOf(f.jordan, accounts.KindCard, "Store card", -232000, "2027-01-10")
		f.check(f.svc.SetDetails(f.ctx, f.jordan, card, accounts.Details{DueDay: 28, RateBP: 2499, MinPaymentCents: cents(3500),
			PaymentCents: cents(6000), CardPayment: accounts.CardPaymentAmount}))
		_, err := f.svc.AddPromotion(f.ctx, f.jordan, card, accounts.PromotionInput{Name: "Rug", PurchaseOn: day("2026-06-15"),
			EndOn: day("2027-03-20"), PaymentCents: 1000, PostPromoRateBP: 2699, Balance: 32000, PurchaseCents: 60000, PayoffDays: ptr(10)})
		f.check(err)
		const withRug = before + ", Rug 30000 60000"
		f.want("the rug", withRug)
		f.must(f.svc.AddEntryBetween(f.ctx, f.jordan, f.wallet, card, accounts.EntryInput{PostedOn: day("2027-03-05"), Amount: -50000, Description: "Payment"}))
		f.want("the card is paid", withRug)
		f.today("2027-03-02") // the payoff is an amount due
		if got := f.payoffAmount(f.jordan, "Rug"); got != 30000 {
			f.t.Fatalf("the rug's payoff = %d, want 30000", got)
		}
		wantMoves(f.t, "the rug", f.panelDay(f.financeDay(f.jordan, ""), f.jordan, f.casey), f.savings, "2027-03-14",
			"2027-01-20 due -100000", "2027-02-20 due -90000", "2027-03-02 deposit 20000", "2027-03-10 due -30000")
	})
	run("a promotion inside a card", false, func(f *paidFixture, pay func(int64, string, money.Cents)) {
		card := f.manualOf(f.jordan, accounts.KindCard, "Store card", -32000, "2027-01-10")
		f.check(f.svc.SetDetails(f.ctx, f.jordan, card, accounts.Details{DueDay: 28, RateBP: 2499, MinPaymentCents: cents(3500)}))
		_, err := f.svc.AddPromotion(f.ctx, f.jordan, card, accounts.PromotionInput{Name: "Rug", PurchaseOn: day("2026-06-15"),
			EndOn: day("2027-03-20"), PaymentCents: 1000, PostPromoRateBP: 2699, Balance: 32000, PurchaseCents: 60000, PayoffDays: ptr(10)})
		f.check(err)
		const withRug = before + ", Rug 30000 60000"
		f.want("the rug", withRug)
		pay(card, "2027-03-10", 31000) // it pays the card's $10.00 of January 28 too
		f.want("the rug is typed", before+", Rug 30000 59000")
	})
	run("a card and a loan", false, func(f *paidFixture, pay func(int64, string, money.Cents)) {
		card := f.manualOf(f.jordan, accounts.KindCard, "Card", -500000, "2027-01-10")
		f.check(f.svc.SetDetails(f.ctx, f.jordan, card, detailsFrom(f.savings, accounts.Details{DueDay: 20, RateBP: 2499, MinPaymentCents: cents(3500),
			PaymentCents: cents(6000), CardPayment: accounts.CardPaymentAmount})))
		loan := f.manualOf(f.jordan, accounts.KindLoan, "Loan", -500000, "2027-01-10")
		f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, detailsFrom(f.savings, accounts.Details{DueDay: 20, RateBP: 600, PaymentCents: cents(7000), TermMonths: ptr(360)})))
		const both = "Desk 100000 107000, Lamp 90000 44000"
		f.want("both leave savings", both)
		pay(card, "2027-01-20", 6000)
		f.want("the card is typed", both)
		pay(loan, "2027-01-20", 3000)
		f.want("a part of the loan is typed", both)
		pay(loan, "2027-01-20", 4000)
		f.want("the rest of the loan is typed", both)
		pay(card, "2027-02-20", 6000)
		pay(loan, "2027-02-20", 9000)
		f.want("later ones are typed, the loan with $20.00 more", "Desk 100000 107000, Lamp 90000 42000")
	})
}
