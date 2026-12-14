package accounts_test

import (
	"errors"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

func TestSetDetailsByKind(t *testing.T) {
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
