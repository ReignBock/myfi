package accounts_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

func TestSetDetailsByKind(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-08")
	jordan := f.person("Jordan")
	card := f.syncedAccount(jordan, accounts.KindCard, "Card")
	loan := f.syncedAccount(jordan, accounts.KindLoan, "Loan")
	promo := f.syncedAccount(jordan, accounts.KindPromotion, "Store card")
	checking := f.syncedAccount(jordan, accounts.KindChecking, "Checking")

	goodCardFixed := accounts.Details{DueDay: 10, RateBP: 2499, MinPaymentCents: ptr[money.Cents](3500)}
	goodCardPercent := accounts.Details{DueDay: 31, RateBP: 2499, MinPaymentBP: ptr[money.BasisPoints](200), MinPaymentFloorCents: ptr[money.Cents](2500)}
	goodLoanTerm := accounts.Details{DueDay: 1, RateBP: 600, PaymentCents: ptr[money.Cents](33430), TermMonths: ptr(360)}
	goodLoanPayoff := accounts.Details{DueDay: 1, RateBP: 600, PaymentCents: ptr[money.Cents](33430), PayoffOn: ptr(day("2050-01-01"))}
	goodPromo := accounts.Details{DueDay: 20, PaymentCents: ptr[money.Cents](12500), PromoEndOn: ptr(day("2027-03-01")), PostPromoRateBP: ptr[money.RateBP](2999)}
	for name, c := range map[string]struct {
		acct int64
		in   accounts.Details
	}{
		"card fixed": {card, goodCardFixed}, "card percent": {card, goodCardPercent},
		"loan term": {loan, goodLoanTerm}, "loan payoff": {loan, goodLoanPayoff}, "promotion": {promo, goodPromo},
		"promotion with a rate": {promo, with(goodPromo, func(d *accounts.Details) { d.RateBP = 100 })},
	} {
		if err := f.svc.SetDetails(f.ctx, jordan, c.acct, c.in); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	got, err := f.svc.Details(f.ctx, jordan, promo)
	if err != nil || got == nil || got.DueDay != 20 || *got.PaymentCents != 12500 || !got.PromoEndOn.Equal(day("2027-03-01")) || *got.PostPromoRateBP != 2999 {
		t.Fatalf("read back = %+v, %v", got, err)
	}
	if got, err := f.svc.Details(f.ctx, jordan, checking); err != nil || got != nil {
		t.Fatalf("no details = %+v, %v", got, err)
	}

	bad := map[string]struct {
		acct int64
		in   accounts.Details
	}{
		"checking":            {checking, accounts.Details{DueDay: 1}},
		"due day 0":           {card, with(goodCardFixed, func(d *accounts.Details) { d.DueDay = 0 })},
		"due day 32":          {card, with(goodCardFixed, func(d *accounts.Details) { d.DueDay = 32 })},
		"rate too high":       {card, with(goodCardFixed, func(d *accounts.Details) { d.RateBP = 10001 })},
		"card no minimum":     {card, with(goodCardFixed, func(d *accounts.Details) { d.MinPaymentCents = nil })},
		"card both minimums":  {card, with(goodCardFixed, func(d *accounts.Details) { d.MinPaymentBP = ptr[money.BasisPoints](100) })},
		"card zero percent":   {card, with(goodCardPercent, func(d *accounts.Details) { d.MinPaymentBP = ptr[money.BasisPoints](0) })},
		"card floor on fixed": {card, with(goodCardFixed, func(d *accounts.Details) { d.MinPaymentFloorCents = ptr[money.Cents](100) })},
		"card payment":        {card, with(goodCardFixed, func(d *accounts.Details) { d.PaymentCents = ptr[money.Cents](100) })},
		"loan no payment":     {loan, with(goodLoanTerm, func(d *accounts.Details) { d.PaymentCents = nil })},
		"loan zero payment":   {loan, with(goodLoanTerm, func(d *accounts.Details) { d.PaymentCents = ptr[money.Cents](0) })},
		"loan no term":        {loan, with(goodLoanTerm, func(d *accounts.Details) { d.TermMonths = nil })},
		"loan term and date":  {loan, with(goodLoanTerm, func(d *accounts.Details) { d.PayoffOn = ptr(day("2050-01-01")) })},
		"loan zero term":      {loan, with(goodLoanTerm, func(d *accounts.Details) { d.TermMonths = ptr(0) })},
		"loan minimum":        {loan, with(goodLoanTerm, func(d *accounts.Details) { d.MinPaymentCents = ptr[money.Cents](100) })},
		"promotion no end":    {promo, with(goodPromo, func(d *accounts.Details) { d.PromoEndOn = nil })},
		"promotion no rate":   {promo, with(goodPromo, func(d *accounts.Details) { d.PostPromoRateBP = nil })},
		"promotion term":      {promo, with(goodPromo, func(d *accounts.Details) { d.TermMonths = ptr(12) })},
		"payment too big":     {loan, with(goodLoanTerm, func(d *accounts.Details) { d.PaymentCents = ptr(money.MaxBillCents + 1) })},
		"zero payoff date":    {loan, with(goodLoanPayoff, func(d *accounts.Details) { d.PayoffOn = ptr(time.Time{}) })},
		"post rate too high":  {promo, with(goodPromo, func(d *accounts.Details) { d.PostPromoRateBP = ptr[money.RateBP](10001) })},
	}
	for name, c := range bad {
		var v *accounts.ValidationError
		if err := f.svc.SetDetails(f.ctx, jordan, c.acct, c.in); !errors.As(err, &v) {
			t.Errorf("%s: err = %v, want ValidationError", name, err)
		}
	}
}

func with(d accounts.Details, change func(*accounts.Details)) accounts.Details {
	change(&d)
	return d
}

func TestSetDetailsRightsAndHistory(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-08")
	jordan, casey, riley := f.person("Jordan"), f.person("Casey"), f.person("Riley")
	card := f.syncedAccount(jordan, accounts.KindCard, "Card")
	in := accounts.Details{DueDay: 10, RateBP: 2499, MinPaymentCents: ptr[money.Cents](3500)}
	if err := f.svc.SetDetails(f.ctx, riley, card, in); !isNotFound(err) {
		t.Fatalf("not shared: %v", err)
	}
	f.check(f.svc.Share(f.ctx, jordan, card, casey, accounts.RightsView))
	if err := f.svc.SetDetails(f.ctx, casey, card, in); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("view rights: %v", err)
	}
	f.check(f.svc.Share(f.ctx, jordan, card, casey, accounts.RightsEdit))
	f.check(f.svc.SetDetails(f.ctx, casey, card, in))
	in.DueDay = 12
	f.check(f.svc.SetDetails(f.ctx, jordan, card, in))
	f.check(f.svc.SetDetails(f.ctx, jordan, card, in)) // unchanged: no history row
	if n := f.scalar(`select count(*) from account_history where account_id = $1 and action = 'details.set'`, card); n != 2 {
		t.Fatalf("history rows = %d, want 2", n)
	}
	if n := f.scalar(`select (before->>'dueDay')::int * 100 + (after->>'dueDay')::int from account_history
		where account_id = $1 and action = 'details.set' order by id desc limit 1`, card); n != 1012 {
		t.Fatalf("last history before/after due day = %d, want 10 then 12", n)
	}
}

// TestKindChangeDropsWhatTheNewKindRefuses: a kind change removes the details
// the new kind would refuse, and a card's promotions and planned payments when
// it stops being a card. One history row records what went.
func TestKindChangeDropsWhatTheNewKindRefuses(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-08")
	jordan := f.person("Jordan")
	f.days(jordan, 1)

	loan := f.loan(jordan, "Car", 10, 33430)
	f.balance(loan, "2026-12-01", -841200)
	f.must(f.svc.UpdateAccount(f.ctx, jordan, loan, accounts.AccountUpdate{Kind: ptr(accounts.KindCard)}))
	if got, err := f.svc.Details(f.ctx, jordan, loan); err != nil || got != nil {
		t.Fatalf("loan re-kinded as card: details = %+v, %v", got, err)
	}
	if items := f.dueFor(jordan, loan); len(items) != 0 {
		t.Fatalf("loan re-kinded as card: due = %+v", items)
	}
	var before struct {
		Kind    string `json:"kind"`
		Details *struct {
			PaymentCents money.Cents `json:"paymentCents"`
		} `json:"details"`
	}
	h, err := f.svc.History(f.ctx, jordan, loan)
	f.check(err)
	var kindRows int
	for _, e := range h {
		if e.Action == accounts.ActionKind {
			kindRows++
			f.check(json.Unmarshal(e.Before, &before))
		}
	}
	if kindRows != 1 || before.Kind != accounts.KindLoan || before.Details == nil || before.Details.PaymentCents != 33430 {
		t.Fatalf("kind history rows = %d, before = %+v", kindRows, before)
	}

	card := f.card(jordan, "Visa", 10)
	f.balance(card, "2026-12-01", -150000)
	f.must(f.svc.AddPromotion(f.ctx, jordan, card, accounts.PromotionInput{
		Name: "Sofa", PurchaseOn: day("2026-06-15"), EndOn: day("2027-06-15"),
		PaymentCents: 10000, PostPromoRateBP: 2699, Balance: 100000, PurchaseCents: 100000}))
	f.check(f.svc.SetPlannedPayment(f.ctx, jordan, card, day("2026-12-10"), ptr[money.Cents](25000)))
	f.must(f.svc.UpdateAccount(f.ctx, jordan, card, accounts.AccountUpdate{Kind: ptr(accounts.KindLoan)}))
	if p, err := f.svc.Promotions(f.ctx, jordan, card); err != nil || len(p) != 0 {
		t.Fatalf("card re-kinded as loan: promotions = %+v, %v", p, err)
	}
	for _, table := range []string{"promotions", "planned_payments", "account_details"} {
		if n := f.scalar(`select count(*) from `+table+` where account_id = $1`, card); n != 0 {
			t.Fatalf("card re-kinded as loan: %d rows in %s", n, table)
		}
	}
	if n := f.scalar(`select count(*) from confirmed_balances where account_id = $1 and promotion_id is not null`, card); n != 0 {
		t.Fatalf("card re-kinded as loan: %d promotion balances", n)
	}
	if n := f.scalar(`select count(*) from account_history where account_id = $1 and action = $2
		and jsonb_array_length(before->'promotions') = 1 and jsonb_array_length(before->'plannedPayments') = 1
		and before->'details' is not null and after->>'kind' = 'loan'`, card, accounts.ActionKind); n != 1 {
		t.Fatalf("card re-kinded as loan: %d kind rows naming what went", n)
	}

	// Confirming the same kind removes nothing.
	same := f.card(jordan, "Same", 10)
	f.must(f.svc.UpdateAccount(f.ctx, jordan, same, accounts.AccountUpdate{Kind: ptr(accounts.KindCard)}))
	if got, err := f.svc.Details(f.ctx, jordan, same); err != nil || got == nil {
		t.Fatalf("same kind: details = %+v, %v", got, err)
	}
}

// TestCardDueNeverUsesPaymentCents: a stray payment amount on a card's details
// never becomes its amount due.
func TestCardDueNeverUsesPaymentCents(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-08")
	jordan := f.person("Jordan")
	f.days(jordan, 1)
	card := f.syncedAccount(jordan, accounts.KindCard, "Card")
	f.exec(`insert into account_details (account_id, due_day, rate_bp, min_payment_cents, payment_cents) values ($1, 10, 2499, 3500, 33430)`, card)
	if items := f.dueFor(jordan, card); len(items) != 0 {
		t.Fatalf("card without a balance: due = %+v", items)
	}
}

// TestSetDetailsLoanType: a loan takes one of five types, or none; no other
// kind takes one. The type reads back with the details and the account, and
// a change is recorded in history.
func TestSetDetailsLoanType(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-08")
	jordan := f.person("Jordan")
	loan := f.syncedAccount(jordan, accounts.KindLoan, "Loan")
	card := f.syncedAccount(jordan, accounts.KindCard, "Card")
	base := accounts.Details{DueDay: 1, RateBP: 600, PaymentCents: ptr[money.Cents](33430), TermMonths: ptr(360)}

	for _, kind := range []string{"mortgage", "auto", "student", "personal", "other"} {
		f.check(f.svc.SetDetails(f.ctx, jordan, loan, with(base, func(d *accounts.Details) { d.LoanType = ptr(kind) })))
		got, err := f.svc.Details(f.ctx, jordan, loan)
		if err != nil || got == nil || got.LoanType == nil || *got.LoanType != kind {
			t.Fatalf("%s: read back = %+v, %v", kind, got, err)
		}
		a, err := f.svc.GetAccount(f.ctx, jordan, loan)
		if err != nil || a.LoanType == nil || *a.LoanType != kind {
			t.Fatalf("%s: account = %+v, %v", kind, a.LoanType, err)
		}
	}
	f.check(f.svc.SetDetails(f.ctx, jordan, loan, base))
	if got, _ := f.svc.Details(f.ctx, jordan, loan); got.LoanType != nil {
		t.Fatalf("no type = %q, want nil", *got.LoanType)
	}
	if a, _ := f.svc.GetAccount(f.ctx, jordan, card); a.LoanType != nil {
		t.Fatalf("a card's type = %q, want nil", *a.LoanType)
	}
	if n := f.scalar(`select count(*) from account_history where account_id = $1 and action = 'details.set'
		and after->>'loanType' = 'auto' and before->>'loanType' = 'mortgage'`, loan); n != 1 {
		t.Fatalf("history rows from mortgage to auto = %d, want 1", n)
	}

	for name, c := range map[string]struct {
		acct int64
		in   accounts.Details
		msg  string
	}{
		"unknown type": {loan, with(base, func(d *accounts.Details) { d.LoanType = ptr("boat") }), "Choose the loan's type."},
		"card": {card, accounts.Details{DueDay: 10, RateBP: 2499, MinPaymentCents: ptr[money.Cents](3500), LoanType: ptr("auto")},
			"Only a loan has a type."},
	} {
		var v *accounts.ValidationError
		if err := f.svc.SetDetails(f.ctx, jordan, c.acct, c.in); !errors.As(err, &v) || v.Field != "loanType" || v.Message != c.msg {
			t.Errorf("%s: err = %v, want loanType %q", name, err, c.msg)
		}
	}
}

// TestLoanTypeChangeKeepsEscrow: escrow shows only on a mortgage, but a type
// change keeps the escrow amounts and how they split each payment.
func TestLoanTypeChangeKeepsEscrow(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-15")
	jordan := f.person("Jordan")
	loan := f.syncedAccount(jordan, accounts.KindLoan, "Home")
	d := accounts.Details{DueDay: 1, RateBP: 625, PaymentCents: ptr[money.Cents](214000), TermMonths: ptr(360), LoanType: ptr("mortgage")}
	f.check(f.svc.SetDetails(f.ctx, jordan, loan, d))
	f.check(f.svc.SetEscrow(f.ctx, jordan, loan, day("2026-01-01"), 60071))
	f.balance(loan, "2026-11-01", -23821265)
	f.balance(loan, "2026-12-01", -23791240)
	f.syncedTx(loan, "2026-11-20", 214000)
	before := f.loanSummary(jordan, loan, nil, nil)

	d.LoanType = ptr("auto")
	f.check(f.svc.SetDetails(f.ctx, jordan, loan, d))
	after := f.loanSummary(jordan, loan, nil, nil)
	if len(f.escrow(jordan, loan)) != 1 || after.Escrow != 60071 || after.Escrow != before.Escrow {
		t.Fatalf("escrow after the change = %d (%d rows), want 60071", after.Escrow, len(f.escrow(jordan, loan)))
	}
	if len(past(after)) != 1 || past(after)[0].Split != past(before)[0].Split {
		t.Fatalf("Dec 1 split = %+v, want %+v", past(after), past(before))
	}
}
