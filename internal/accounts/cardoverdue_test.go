package accounts_test

import (
	"slices"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

// lateCard is a card paid in full, due on the 10th, that owed each of the balances on the
// 1st of September to December, beside $3,000 in checking. Jordan's finance days are the
// 1st and 15th, and today is Dec 22.
func lateCard(t *testing.T, mode string, owed ...money.Cents) (*linkFixture, int64) {
	t.Helper()
	f := newLinkFixture(t)
	f.today("2026-12-22")
	f.days(f.jordan, 1, 15)
	f.balance(f.everyday, "2026-12-22", 300000)
	visa := f.card(f.jordan, "Visa", 10)
	f.check(f.svc.SetDetails(f.ctx, f.jordan, visa, accounts.Details{DueDay: 10, RateBP: 2000, MinPaymentCents: ptr[money.Cents](2500), CardPayment: mode}))
	f.exec(`update accounts set created_at = '2026-09-01T00:00:00Z' where id = $1`, visa)
	for i, on := range []string{"2026-09-01", "2026-10-01", "2026-11-01", "2026-12-01"} {
		f.balance(visa, on, -owed[i])
	}
	return f, visa
}

// cardRow is an amount due as the tests below compare it.
type cardRow struct {
	On, Since    string
	Amount, Paid money.Cents
	Status       string
}

func (f *linkFixture) cardRows(acct int64) []cardRow {
	f.t.Helper()
	dues, err := f.svc.DueFor(f.ctx, f.jordan, acct)
	f.check(err)
	out := []cardRow{}
	for _, d := range dues {
		r := cardRow{On: d.DueOn.Format("2006-01-02"), Amount: d.Amount, Paid: d.Paid}
		if d.OverdueSince != nil {
			r.Since = d.OverdueSince.Format("2006-01-02")
		}
		switch {
		case d.Handled:
			r.Status = "handled"
		case d.Covered:
			r.Status = "covered"
		case d.Overdue:
			r.Status = "overdue"
		}
		out = append(out, r)
	}
	return out
}

func (f *linkFixture) wantCard(acct int64, want ...cardRow) {
	f.t.Helper()
	if got := f.cardRows(acct); !slices.Equal(got, want) {
		f.t.Fatalf("amounts due = %+v\nwant %+v", got, want)
	}
}

func (f *linkFixture) payCard(acct int64, on string, amount money.Cents) {
	f.t.Helper()
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, f.tx(f.everyday, on, -amount, "VISA PAYMENT"), acct, nil))
}

func TestUnpaidCardMonthsRollIntoOne(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		mode string
		owed []money.Cents
		want money.Cents
	}{
		{"growing", accounts.CardPaymentDueDate, []money.Cents{100000, 200000, 250000, 300000}, 300000},
		{"no new charges", accounts.CardPaymentDueDate, []money.Cents{300000, 300000, 300000, 300000}, 300000},
		{"paid without a link", accounts.CardPaymentDueDate, []money.Cents{300000, 80000, 90000, 70000}, 70000},
		{"every finance day", accounts.CardPaymentFinanceDay, []money.Cents{100000, 200000, 250000, 300000}, 300000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, visa := lateCard(t, tc.mode, tc.owed...)
			f.wantCard(visa, cardRow{On: "2026-12-10", Since: "2026-09-10", Amount: tc.want, Status: "overdue"})
			p := f.mine()
			if len(p.ToPay) != 1 || p.ToPay[0].Amount != tc.want || p.LookAhead.Points[0].Balance != 300000-tc.want || p.After.Balance != 300000-tc.want {
				t.Fatalf("to pay %+v, today %+v, after %+v", payRows(p.ToPay), p.LookAhead.Points[0], p.After)
			}
			if last := p.LookAhead.Points[len(p.LookAhead.Points)-1]; last.Balance != 300000-tc.want {
				t.Fatalf("last point = %+v", last)
			}
			o, err := f.svc.Overview(f.ctx, f.jordan, accounts.ViewMine)
			f.check(err)
			if len(o.Due) != 1 || o.LeftAfter != 300000-tc.want {
				t.Fatalf("overview due %+v, left %d", o.Due, o.LeftAfter)
			}
		})
	}
}

// The next amount due has only what the overdue one does not.
func TestNextCardAmountLeavesTheOverdueOut(t *testing.T) {
	t.Parallel()
	f, visa := lateCard(t, accounts.CardPaymentDueDate, 100000, 200000, 250000, 300000)
	f.balance(visa, "2026-12-20", -320000)
	late := cardRow{On: "2026-12-10", Since: "2026-09-10", Amount: 300000, Status: "overdue"}
	f.wantCard(visa, late, cardRow{On: "2027-01-10", Amount: 20000})
	f.today("2027-01-03")
	f.wantCard(visa, late, cardRow{On: "2027-01-10", Amount: 20000})
	// Once it is late too, it is the one line.
	f.today("2027-01-11")
	f.wantCard(visa, cardRow{On: "2027-01-10", Since: "2026-09-10", Amount: 320000, Status: "overdue"})
}

// A payment counts for the oldest month first, and what it does not pay rolls on.
func TestPaymentsOfALateCard(t *testing.T) {
	t.Parallel()
	f, visa := lateCard(t, accounts.CardPaymentDueDate, 100000, 200000, 250000, 300000)
	f.payCard(visa, "2026-12-18", 300000)
	f.balance(visa, "2026-12-18", 0)
	f.wantCard(visa, cardRow{On: "2026-09-10", Amount: 100000, Paid: 100000, Status: "covered"},
		cardRow{On: "2026-10-10", Amount: 100000, Paid: 100000, Status: "covered"},
		cardRow{On: "2026-11-10", Amount: 50000, Paid: 50000, Status: "covered"},
		cardRow{On: "2026-12-10", Amount: 50000, Paid: 50000, Status: "covered"})

	// Part of it: what is left is one line, from the first month not paid in full.
	f, visa = lateCard(t, accounts.CardPaymentDueDate, 100000, 200000, 250000, 300000)
	f.payCard(visa, "2026-12-18", 100000)
	f.balance(visa, "2026-12-18", -200000)
	f.wantCard(visa, cardRow{On: "2026-09-10", Amount: 100000, Paid: 100000, Status: "covered"},
		cardRow{On: "2026-12-10", Since: "2026-10-10", Amount: 200000, Status: "overdue"})
}

// A part-paid month brings its payment into the one line, and a mark leaves it where it is.
func TestPartPaidMonthOfALateCard(t *testing.T) {
	t.Parallel()
	f, visa := lateCard(t, accounts.CardPaymentDueDate, 100000, 60000, 60000, 60000)
	f.payCard(visa, "2026-09-05", 40000)
	late := cardRow{On: "2026-12-10", Since: "2026-09-10", Amount: 100000, Paid: 40000, Status: "overdue"}
	f.wantCard(visa, late)
	f.check(f.svc.MarkHandled(f.ctx, f.jordan, visa, day("2026-12-10"), accounts.DueItem{}))
	f.balance(visa, "2026-12-20", 0)
	f.wantCard(visa, cardRow{On: "2026-09-10", Amount: 40000, Paid: 40000, Status: "covered"},
		cardRow{On: "2026-12-10", Since: "2026-09-10", Amount: 60000, Status: "handled"})
}

// Changing how the card is paid leaves what is overdue as it was.
func TestLateCardKeepsItsLineWhenThePaymentChanges(t *testing.T) {
	t.Parallel()
	f, visa := lateCard(t, accounts.CardPaymentDueDate, 300000, 300000, 300000, 300000)
	f.balance(visa, "2026-12-15", -120000) // paid without a link
	late := cardRow{On: "2026-12-10", Since: "2026-09-10", Amount: 120000, Status: "overdue"}
	f.wantCard(visa, late)
	f.exec(`update due_terms set entered_on = null where account_id = $1`, visa) // not today, so this is a change
	f.check(f.svc.SetDetails(f.ctx, f.jordan, visa, accounts.Details{DueDay: 10, RateBP: 2000, MinPaymentCents: ptr[money.Cents](2500), CardPayment: accounts.CardPaymentFinanceDay}))
	f.wantCard(visa, late)
}

// September paid after October's balance: October does not ask for it again.
func TestLateCardPaymentCountsOnce(t *testing.T) {
	t.Parallel()
	f, visa := lateCard(t, accounts.CardPaymentDueDate, 100000, 120000, 20000, 20000)
	f.payCard(visa, "2026-10-03", 100000)
	f.wantCard(visa, cardRow{On: "2026-09-10", Amount: 100000, Paid: 100000, Status: "covered"},
		cardRow{On: "2026-12-10", Since: "2026-10-10", Amount: 20000, Status: "overdue"})
}

// Paid another way on the one line closes every month in it, and Undo brings them back.
func TestMarkALateCard(t *testing.T) {
	t.Parallel()
	f, visa := lateCard(t, accounts.CardPaymentDueDate, 300000, 300000, 300000, 300000)
	f.check(f.svc.MarkHandled(f.ctx, f.jordan, visa, day("2026-12-10"), accounts.DueItem{}))
	f.balance(visa, "2026-12-20", 0)
	f.wantCard(visa, cardRow{On: "2026-12-10", Since: "2026-09-10", Amount: 300000, Status: "handled"})
	if p := f.mine(); len(p.ToPay) != 0 || p.LookAhead.Points[0].Balance != 300000 {
		t.Fatalf("to pay %+v, today %+v", payRows(p.ToPay), p.LookAhead.Points[0])
	}
	f.check(f.svc.UnmarkHandled(f.ctx, f.jordan, visa, day("2026-12-10"), accounts.DueItem{}))
	f.wantCard(visa, cardRow{On: "2026-12-10", Since: "2026-09-10", Amount: 300000, Status: "overdue"})
}

// A planned payment asks for no more than the card owes beside what is overdue.
func TestPlannedPaymentOfALateCard(t *testing.T) {
	t.Parallel()
	f, visa := lateCard(t, accounts.CardPaymentDueDate, 300000, 300000, 300000, 300000)
	f.balance(visa, "2026-12-20", -350000)
	f.exec(`insert into planned_payments (account_id, due_on, amount_cents) values ($1, '2027-01-10', 350000)`, visa)
	f.wantCard(visa, cardRow{On: "2026-12-10", Since: "2026-09-10", Amount: 300000, Status: "overdue"}, cardRow{On: "2027-01-10", Amount: 50000})
}

// A card paid a set amount keeps a line for each month: what it owes beyond them is no
// amount due.
func TestSetAmountCardKeepsItsMonths(t *testing.T) {
	t.Parallel()
	f, visa := lateCard(t, accounts.CardPaymentDueDate, 300000, 300000, 300000, 300000)
	f.exec(`update account_details set card_payment = 'amount', payment_cents = 20000 where account_id = $1`, visa)
	f.exec(`update due_terms set card_payment = 'amount', payment_cents = 20000 where account_id = $1`, visa)
	f.wantCard(visa, cardRow{On: "2026-09-10", Amount: 20000, Status: "overdue"}, cardRow{On: "2026-10-10", Amount: 20000, Status: "overdue"},
		cardRow{On: "2026-11-10", Amount: 20000, Status: "overdue"}, cardRow{On: "2026-12-10", Amount: 20000, Status: "overdue"},
		cardRow{On: "2027-01-10", Amount: 20000})
}

// The bill and the alerts have the one line too.
func TestLateCardIsOneBillDueDateAndOneAlert(t *testing.T) {
	t.Parallel()
	f, visa := lateCard(t, accounts.CardPaymentDueDate, 100000, 200000, 250000, 300000)
	items, err := f.svc.NeedsAttention(f.ctx, f.jordan)
	f.check(err)
	late := slices.DeleteFunc(items.Items, func(a accounts.Attention) bool { return a.Kind != accounts.KindAttentionDue })
	if len(late) != 1 || *late[0].AccountID != visa || late[0].Amount != 300000 || late[0].OverdueSince == nil || !late[0].OverdueSince.Equal(day("2026-09-10")) {
		t.Fatalf("alerts = %+v", late)
	}
	bill, billDues := f.readBill(f.jordan, f.billOf(visa))
	if bill.OverdueCount != 1 || bill.Overdue != 300000 || len(billDues) != 1 || billDues[0].Status != accounts.BillOverdue ||
		billDues[0].Left != 300000 || !billDues[0].AmountDue.OverdueSince.Equal(day("2026-09-10")) {
		t.Fatalf("bill %+v, due %+v", bill, billDues)
	}
}

// A payment dated on the day a balance is read is in that balance. The card's balances say
// when it credited one that the bank dates a few days earlier or later.
func TestCardPaymentOnTheBalanceDay(t *testing.T) {
	t.Parallel()
	paid := []cardRow{{On: "2026-12-10", Amount: 300000, Paid: 300000, Status: "covered"}, {On: "2027-01-10", Amount: 20000}}
	part := []cardRow{{On: "2026-12-10", Amount: 300000, Paid: 100000, Status: "overdue"}}
	for _, tc := range []struct {
		name            string
		days            []int
		paid, balanceOn string
		amount, owes    money.Cents
		want            []cardRow
	}{
		{"on the due date, no finance days", nil, "2026-12-10", "2026-12-10", 300000, 20000, paid},
		{"on the due date, a finance day", []int{10}, "2026-12-10", "2026-12-10", 300000, 20000, paid},
		{"dated a day after the credit", []int{10}, "2026-12-11", "2026-12-10", 300000, 20000, paid},
		{"credited a day after the date", nil, "2026-12-10", "2026-12-11", 300000, 0, paid[:1]},
		{"a part on the due date", nil, "2026-12-10", "2026-12-10", 100000, 200000, part},
		{"a part on the next finance day", []int{1, 15}, "2026-12-15", "2026-12-15", 100000, 200000, part},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, visa := lateCard(t, accounts.CardPaymentDueDate, 300000, 300000, 300000, 300000)
			f.days(f.jordan, tc.days...)
			f.exec(`update accounts set created_at = '2026-11-20T00:00:00Z' where id = $1`, visa)
			f.payCard(visa, tc.paid, tc.amount)
			f.balance(visa, tc.balanceOn, -tc.owes)
			f.wantCard(visa, tc.want...)
		})
	}
}

// What is paid after the marked months counts for the months after them.
func TestPaymentAfterAMarkedLateCard(t *testing.T) {
	t.Parallel()
	f, visa := lateCard(t, accounts.CardPaymentDueDate, 300000, 300000, 300000, 300000)
	f.check(f.svc.MarkHandled(f.ctx, f.jordan, visa, day("2026-12-10"), accounts.DueItem{}))
	f.balance(visa, "2026-12-20", 0)
	f.balance(visa, "2027-01-01", -50000)
	f.today("2027-01-12")
	f.payCard(visa, "2027-01-05", 50000)
	f.balance(visa, "2027-01-05", 0)
	f.wantCard(visa, cardRow{On: "2026-12-10", Since: "2026-09-10", Amount: 300000, Status: "handled"},
		cardRow{On: "2027-01-10", Amount: 50000, Paid: 50000, Status: "covered"})
}

// A promotion that ends before the due date is in its amount, and stays in it after.
func TestLateCardWithAnEndedPromotion(t *testing.T) {
	t.Parallel()
	f, visa := lateCard(t, accounts.CardPaymentDueDate, 400000, 400000, 400000, 400000)
	f.exec(`update accounts set created_at = '2026-11-20T00:00:00Z' where id = $1`, visa)
	f.today("2026-12-02")
	_, err := f.svc.AddPromotion(f.ctx, f.jordan, visa, accounts.PromotionInput{Name: "Sofa", PurchaseOn: day("2026-10-01"),
		EndOn: day("2026-12-05"), PaymentCents: 10000, PostPromoRateBP: 2000, Balance: 100000, PurchaseCents: 100000})
	f.check(err)
	f.wantCard(visa, cardRow{On: "2026-12-10", Amount: 400000})
	for _, today := range []string{"2026-12-11", "2026-12-22"} {
		f.today(today)
		f.wantCard(visa, cardRow{On: "2026-12-10", Amount: 400000, Status: "overdue"})
	}
}

// A payoff that is not paid is in the card's balance from then on, and counts once.
func TestUnpaidPayoffInsideALateCardCountsOnce(t *testing.T) {
	t.Parallel()
	f, visa := lateCard(t, accounts.CardPaymentDueDate, 120000, 120000, 120000, 120000)
	_, err := f.svc.AddPromotion(f.ctx, f.jordan, visa, accounts.PromotionInput{Name: "Sofa", PurchaseOn: day("2026-08-01"),
		EndOn: day("2027-01-19"), PaymentCents: 2000, PostPromoRateBP: 2000, Balance: 120000, PurchaseCents: 120000, PayoffDays: ptr(30)})
	f.check(err)
	f.today("2027-01-12")
	dues, err := f.svc.DueFor(f.ctx, f.jordan, visa)
	f.check(err)
	var sum money.Cents
	payoff := false
	for _, d := range dues {
		if !d.Covered && !d.Handled {
			sum += d.Amount - d.Paid
			payoff = payoff || d.Payoff
		}
	}
	if sum != 120000 || !payoff {
		t.Fatalf("left to pay %d, payoff listed %v, want 120000 of %+v", sum, payoff, f.cardRows(visa))
	}
}

// A new rate starts with the next due date: it does not change what a manual card owed.
func TestNewRateLeavesALateManualCard(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-22")
	f.days(f.jordan, 1, 15)
	card := f.manualOf(f.jordan, accounts.KindCard, "Store card", -300000, "2026-09-01")
	terms := accounts.Details{DueDay: 10, RateBP: 2000, MinPaymentCents: ptr[money.Cents](2500), CardPayment: accounts.CardPaymentDueDate}
	f.check(f.svc.SetDetails(f.ctx, f.jordan, card, terms))
	f.exec(`update due_terms set entered_on = null where account_id = $1`, card)
	before := f.cardRows(card)
	if len(before) == 0 || before[0].Amount <= 300000 || before[0].Since != "2026-09-10" {
		t.Fatalf("amounts due = %+v, want one with interest", before)
	}
	terms.RateBP = 0
	f.check(f.svc.SetDetails(f.ctx, f.jordan, card, terms))
	if after := f.cardRows(card); after[0] != before[0] {
		t.Fatalf("after the new rate %+v, want %+v", after[0], before[0])
	}
}

// A card paid in full just after the finance day owes nothing, whatever its balance did before.
func TestLateCardPaidAfterTheFinanceDay(t *testing.T) {
	t.Parallel()
	for name, owed := range map[string]money.Cents{"a refund": 290000, "December paid without a link": 250000, "and few new charges": 20000} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, visa := lateCard(t, accounts.CardPaymentDueDate, 300000, 300000, 300000, 300000)
			f.exec(`update accounts set created_at = '2026-11-20T00:00:00Z' where id = $1`, visa)
			f.balance(visa, "2027-01-01", -owed)
			f.balance(visa, "2027-01-04", 0)
			for _, today := range []string{"2027-01-06", "2027-01-12", "2027-01-16"} {
				f.today(today)
				if today == "2027-01-06" {
					f.payCard(visa, "2027-01-03", owed)
				}
				for _, d := range f.cardRows(visa) {
					if d.Status != "covered" {
						t.Errorf("on %s: %+v is not covered", today, d)
					}
				}
			}
		})
	}
}

// Set amounts in the one line of a card that is paid in full now follow its balance too.
func TestSetAmountsInALateCard(t *testing.T) {
	t.Parallel()
	f, visa := lateCard(t, accounts.CardPaymentDueDate, 300000, 300000, 300000, 300000)
	for _, table := range []string{"account_details", "due_terms"} {
		f.exec(`update `+table+` set card_payment = 'amount', payment_cents = 20000 where account_id = $1`, visa)
	}
	f.exec(`update due_terms set entered_on = null where account_id = $1`, visa)
	f.check(f.svc.SetDetails(f.ctx, f.jordan, visa, accounts.Details{DueDay: 10, RateBP: 2000, MinPaymentCents: ptr[money.Cents](2500), CardPayment: accounts.CardPaymentDueDate}))
	f.today("2027-01-11")
	f.wantCard(visa, cardRow{On: "2027-01-10", Since: "2026-09-10", Amount: 300000, Status: "overdue"})
	f.balance(visa, "2027-01-12", 0) // paid without a link
	f.today("2027-01-16")
	f.wantCard(visa)
}

// A payment that the months before a payoff no longer need counts for the payoff.
func TestPartPaidPayoffInsideALateCard(t *testing.T) {
	t.Parallel()
	f, visa := lateCard(t, accounts.CardPaymentDueDate, 120000, 120000, 120000, 120000)
	_, err := f.svc.AddPromotion(f.ctx, f.jordan, visa, accounts.PromotionInput{Name: "Sofa", PurchaseOn: day("2026-08-01"),
		EndOn: day("2027-01-19"), PaymentCents: 2000, PostPromoRateBP: 2000, Balance: 120000, PurchaseCents: 120000, PayoffDays: ptr(30)})
	f.check(err)
	f.payCard(visa, "2027-01-03", 50000)
	f.balance(visa, "2027-01-03", -70000)
	f.today("2027-01-12")
	var left money.Cents
	for _, d := range f.cardRows(visa) {
		left += d.Amount - d.Paid
	}
	if left != 70000 {
		t.Fatalf("left to pay %d, want 70000 of %+v", left, f.cardRows(visa))
	}
}

// What is left of a part-paid card on and after the finance day, when the bank, the card and
// its balances do not say the same day.
func TestPartPaidLateCardOwesItsBalance(t *testing.T) {
	t.Parallel()
	type entry struct {
		on     string
		amount money.Cents
	}
	for _, tc := range []struct {
		name                  string
		paid, credited, owing []entry
		want                  money.Cents
	}{
		{"two payments, charges beside the first", []entry{{"2026-12-30", 100000}, {"2027-01-02", 100000}}, nil,
			[]entry{{"2026-12-29", 300000}, {"2026-12-30", 230000}, {"2027-01-02", 130000}}, 130000},
		{"a small payment under its day's charges", []entry{{"2026-12-30", 20000}, {"2027-01-02", 200000}}, nil,
			[]entry{{"2026-12-29", 300000}, {"2026-12-30", 305000}, {"2027-01-02", 105000}}, 105000},
		{"two payments in one drop", []entry{{"2026-12-30", 100000}, {"2026-12-30", 100000}}, nil,
			[]entry{{"2026-12-29", 300000}, {"2026-12-31", 100000}}, 100000},
		// The $600 of charges since Jan 1 are February's.
		{"credited later, under that day's charges", []entry{{"2026-12-31", 100000}}, []entry{{"2027-01-02", 100000}},
			[]entry{{"2026-12-29", 300000}, {"2027-01-02", 260000}}, 200000},
		{"days without a balance", []entry{{"2026-12-31", 100000}}, nil,
			[]entry{{"2026-12-28", 300000}, {"2027-01-07", 200000}}, 200000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, visa := lateCard(t, accounts.CardPaymentDueDate, 300000, 300000, 300000, 300000)
			f.exec(`update accounts set created_at = '2026-11-20T00:00:00Z' where id = $1`, visa)
			for _, b := range tc.owing {
				f.balance(visa, b.on, -b.amount)
			}
			for _, c := range tc.credited {
				f.tx(visa, c.on, c.amount, "PAYMENT RECEIVED")
			}
			f.today("2027-01-08")
			for _, p := range tc.paid {
				f.payCard(visa, p.on, p.amount)
			}
			for _, today := range []string{"2027-01-08", "2027-01-12"} {
				f.today(today)
				var left money.Cents
				for _, d := range f.cardRows(visa) {
					if d.On <= "2027-01-10" {
						left += d.Amount - d.Paid
					}
				}
				if left != tc.want {
					t.Errorf("on %s: left %d, want %d of %+v", today, left, tc.want, f.cardRows(visa))
				}
			}
		})
	}
}

// A balance is stored on the day of its sync, which can be later than the card's own date of
// the payment it has by then.
func TestCardPaymentSyncedTheNextDay(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                 string
		days                 []int
		paid, before, synced string
		amount, charges      money.Cents
		stored               bool // the card's transaction came with the later balance, not the earlier
		want                 money.Cents
	}{
		{"no finance days", nil, "2026-12-10", "2026-12-10", "2026-12-11", 300000, 0, true, 0},
		{"a finance day on the due date", []int{10}, "2026-12-10", "2026-12-10", "2026-12-11", 300000, 0, true, 0},
		{"a part before the finance day", []int{1, 15}, "2026-12-31", "2027-01-01", "2027-01-02", 100000, 0, true, 200000},
		{"under the charges of that sync", []int{1, 15}, "2026-12-31", "2027-01-01", "2027-01-02", 100000, 70000, true, 200000},
		{"a balance behind its transactions", nil, "2026-12-10", "2026-12-10", "2026-12-11", 300000, 0, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, visa := lateCard(t, accounts.CardPaymentDueDate, 300000, 300000, 300000, 300000)
			f.days(f.jordan, tc.days...)
			f.exec(`update accounts set created_at = '2026-11-20T00:00:00Z' where id = $1`, visa)
			f.balance(visa, tc.before, -300000)
			f.balance(visa, tc.synced, -(300000 - tc.amount + tc.charges))
			credit := f.tx(visa, tc.paid, tc.amount, "PAYMENT RECEIVED")
			if tc.stored {
				f.exec(`update transactions set created_at = $2::date + interval '18 hours' where id = $1`, credit, tc.synced)
			}
			f.today("2027-01-08")
			f.payCard(visa, tc.paid, tc.amount)
			var left money.Cents
			for _, d := range f.cardRows(visa) {
				if d.On <= "2027-01-10" {
					left += d.Amount - d.Paid
				}
			}
			if left != tc.want {
				t.Errorf("left %d, want %d of %+v", left, tc.want, f.cardRows(visa))
			}
		})
	}
}

// A payment of the last days that the card shows no sign of is not in its balance yet.
func TestCardPaymentNotCreditedYet(t *testing.T) {
	t.Parallel()
	f, visa := lateCard(t, accounts.CardPaymentDueDate, 300000, 300000, 300000, 300000)
	f.days(f.jordan)
	f.exec(`update accounts set created_at = '2026-11-20T00:00:00Z' where id = $1`, visa)
	f.balance(visa, "2026-12-10", -300000)
	f.balance(visa, "2026-12-11", -300000)
	f.today("2026-12-11")
	f.payCard(visa, "2026-12-10", 300000)
	f.wantCard(visa, cardRow{On: "2026-12-10", Amount: 300000, Paid: 300000, Status: "covered"})
}

// Money into the card that is paired as something else is not the payment.
func TestAnotherTransferIntoTheCardIsNotThePayment(t *testing.T) {
	t.Parallel()
	f, visa := lateCard(t, accounts.CardPaymentDueDate, 300000, 300000, 300000, 300000)
	f.exec(`update accounts set created_at = '2026-11-20T00:00:00Z' where id = $1`, visa)
	f.balance(visa, "2026-12-30", -300000)
	f.balance(visa, "2026-12-31", -200000)
	f.balance(visa, "2027-01-02", -100000)
	out, in := f.tx(f.everyday, "2026-12-31", -100000, "TRANSFER"), f.tx(visa, "2026-12-31", 100000, "TRANSFER")
	f.exec(`insert into transfer_pairs (out_transaction_id, in_transaction_id, linked_by) values ($1, $2, $3)`, out, in, f.jordan)
	f.today("2027-01-08")
	f.payCard(visa, "2026-12-31", 100000)
	var left money.Cents
	for _, d := range f.cardRows(visa) {
		if d.On <= "2027-01-10" {
			left += d.Amount - d.Paid
		}
	}
	if left != 100000 {
		t.Errorf("left %d, want 100000 of %+v", left, f.cardRows(visa))
	}
}

// A pending transaction of the card is not in its balance: the bank takes it in when it posts.
func TestPendingCardPaymentIsNotInTheBalance(t *testing.T) {
	t.Parallel()
	f, visa := lateCard(t, accounts.CardPaymentDueDate, 300000, 300000, 300000, 300000)
	f.days(f.jordan)
	f.exec(`update accounts set created_at = '2026-11-20T00:00:00Z' where id = $1`, visa)
	f.balance(visa, "2026-12-10", -300000)
	f.exec(`update transactions set pending = true where id = $1`, f.tx(visa, "2026-12-10", 300000, "PAYMENT RECEIVED"))
	f.today("2026-12-11")
	f.payCard(visa, "2026-12-10", 300000)
	f.wantCard(visa, cardRow{On: "2026-12-10", Amount: 300000, Paid: 300000, Status: "covered"})
}
