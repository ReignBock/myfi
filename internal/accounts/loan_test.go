package accounts_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

func (f *dueFixture) loanSummary(who money.PersonID, acct int64, extra *money.Cents, savings *money.RateBP) accounts.LoanSummary {
	f.t.Helper()
	s, err := f.svc.LoanFor(f.ctx, who, acct, extra, savings)
	if err != nil {
		f.t.Fatal(err)
	}
	return s
}

// syncedTx stores a posted synced transaction on acct, positive into it.
func (f *dueFixture) syncedTx(acct int64, on string, cents money.Cents) {
	f.t.Helper()
	f.exec(`insert into transactions (account_id, simplefin_id, posted_on, amount_cents, description, source)
		values ($1, $4, $2, $3, 'Payment', 'synced')`, acct, day(on), int64(cents), fmt.Sprintf("tx-%s-%d", on, cents))
}

// past and future split a summary's payments.
func past(s accounts.LoanSummary) (out []accounts.LoanPayment) {
	for _, p := range s.Payments {
		if !p.Future {
			out = append(out, p)
		}
	}
	return out
}

func future(s accounts.LoanSummary) (out []accounts.LoanPayment) {
	for _, p := range s.Payments {
		if p.Future {
			out = append(out, p)
		}
	}
	return out
}

// TestLoanRealSplit: with the synced balance on both bounding due dates, a
// payment's split is real.
func TestLoanRealSplit(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-15")
	jordan := f.person("Jordan")
	loan := f.syncedAccount(jordan, accounts.KindLoan, "Mortgage")
	f.check(f.svc.SetDetails(f.ctx, jordan, loan, accounts.Details{DueDay: 1, RateBP: 625, PaymentCents: ptr[money.Cents](214000), TermMonths: ptr(360)}))
	f.check(f.svc.SetEscrow(f.ctx, jordan, loan, day("2026-01-01"), 60071))
	for on, b := range map[string]money.Cents{
		"2026-11-01": -23821265, "2026-11-20": -23821265,
		"2026-11-21": -23791240, "2026-12-01": -23791240, "2026-12-15": -23791240,
	} {
		f.balance(loan, on, b)
	}
	f.syncedTx(loan, "2026-11-20", 214000)
	f.syncedTx(loan, "2026-11-22", -1500) // a fee is not a payment

	s := f.loanSummary(jordan, loan, nil, nil)
	got := past(s)
	if len(got) != 1 {
		t.Fatalf("past payments = %+v, want one (Dec 1)", got)
	}
	p := got[0]
	want := money.PaymentSplit{Principal: 30025, Interest: 123904, Escrow: 60071}
	if !p.On.Equal(day("2026-12-01")) || p.Paid != 214000 || p.Split != want || p.Estimated || p.Extra != 0 {
		t.Fatalf("Dec 1 = %+v, want paid 214000 split %+v, real", p, want)
	}
	if s.Balance != -23791240 || s.Payment != 214000 || s.Escrow != 60071 || s.RateBP != 625 {
		t.Fatalf("summary = %+v", s)
	}
	if s.InterestPaid != 123904 || s.PaidCount != 1 || s.EstimatedCount != 0 || s.StartKnown {
		t.Fatalf("totals = paid %d count %d estimated %d start %v", s.InterestPaid, s.PaidCount, s.EstimatedCount, s.StartKnown)
	}
	if s.BalancePredicted {
		t.Fatal("a synced balance is not predicted")
	}

	// Without the Dec 1 balance the split is estimated from what was owed on
	// Nov 1: round_half_up(23821265 * 625 / 120000) = 124069.
	f.exec(`delete from account_balances where account_id = $1 and day = '2026-12-01'`, loan)
	if p := past(f.loanSummary(jordan, loan, nil, nil))[0]; !p.Estimated ||
		p.Split != (money.PaymentSplit{Principal: 214000 - 60071 - 124069, Interest: 124069, Escrow: 60071}) {
		t.Fatalf("Dec 1 without its balance = %+v", p)
	}
}

// TestLoanImplausibleSplitIsEstimated: a synced balance that lags a payment
// by a day gives a split whose interest is far from a month's interest on
// the balance before. It is estimated, not shown as real.
func TestLoanImplausibleSplitIsEstimated(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		nov1   money.Cents // owed on Nov 1
		dec1   money.Cents // owed on Dec 1
		missed string
	}{
		// The Dec 1 balance does not have the Nov 20 payment yet: principal 0.
		{"after misses the payment", 23821265, 23821265, "after"},
		// The Nov 1 balance does not have October's payment yet: two months'
		// principal, interest 94169 against 124224.
		{"before misses the previous payment", 23851000, 23791240, "before"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDueFixture(t, "2026-12-15")
			jordan := f.person("Jordan")
			loan := f.syncedAccount(jordan, accounts.KindLoan, "Mortgage")
			f.check(f.svc.SetDetails(f.ctx, jordan, loan, accounts.Details{DueDay: 1, RateBP: 625, PaymentCents: ptr[money.Cents](214000), TermMonths: ptr(360)}))
			f.check(f.svc.SetEscrow(f.ctx, jordan, loan, day("2026-01-01"), 60071))
			f.balance(loan, "2026-11-01", -tc.nov1)
			f.balance(loan, "2026-12-01", -tc.dec1)
			f.syncedTx(loan, "2026-11-20", 214000)

			s := f.loanSummary(jordan, loan, nil, nil)
			got := past(s)
			if len(got) != 1 {
				t.Fatalf("past payments = %+v, want one (Dec 1)", got)
			}
			interest, err := money.MonthlyInterest(tc.nov1, 625)
			if err != nil {
				t.Fatal(err)
			}
			want := money.PaymentSplit{Principal: 214000 - 60071 - interest, Interest: interest, Escrow: 60071}
			if p := got[0]; !p.Estimated || p.Split != want {
				t.Fatalf("Dec 1 = %+v, want estimated %+v", p, want)
			}
			if s.EstimatedCount != 1 || s.InterestPaid != interest {
				t.Fatalf("totals = estimated %d paid %d", s.EstimatedCount, s.InterestPaid)
			}
		})
	}
}

// TestLoanEstimatedSplitWhenBalanceMissing: without a confirmed balance on a
// bounding due date, interest is a month's interest on what was owed at the
// start, and the split is an estimate.
func TestLoanEstimatedSplitWhenBalanceMissing(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-15")
	jordan := f.person("Jordan")
	loan := f.manualLoan(jordan) // owes 841200 on Nov 1, 6.00%, 33430 due on the 10th
	f.payment(loan, jordan, "2026-11-05", -33430)
	f.payment(loan, jordan, "2026-12-05", -43430) // 10000 extra

	first := f.loanSummary(jordan, loan, nil, nil)
	if !first.BalancePredicted {
		t.Fatal("a manual loan's balance after predicted due dates is predicted")
	}
	got := past(first)
	if len(got) != 2 {
		t.Fatalf("past payments = %+v, want Nov 10 and Dec 10", got)
	}
	// Nov 10: round_half_up(841200 * 600 / 120000) = 4206.
	if p := got[0]; !p.On.Equal(day("2026-11-10")) || p.Paid != 33430 || !p.Estimated ||
		p.Split != (money.PaymentSplit{Principal: 29224, Interest: 4206}) {
		t.Fatalf("Nov 10 = %+v", p)
	}
	// Dec 10 starts from the Nov 10 prediction: 841200 - 33430 = 807770,
	// plus 4039 interest, is 811809; round_half_up(811809 * 600 / 120000) = 4059.
	if p := got[1]; !p.On.Equal(day("2026-12-10")) || p.Paid != 43430 || !p.Estimated ||
		p.Split != (money.PaymentSplit{Principal: 39371, Interest: 4059}) || p.Extra != 10000 {
		t.Fatalf("Dec 10 = %+v", p)
	}

	// Confirmed balances on both bounding due dates make it real: interest is
	// 4040, a month's interest on 808000 at 6.00%.
	f.check(f.svc.Confirm(f.ctx, jordan, loan, nil, day("2026-11-10"), -808000))
	f.check(f.svc.Confirm(f.ctx, jordan, loan, nil, day("2026-12-10"), -768610))
	s := f.loanSummary(jordan, loan, nil, nil)
	got = past(s)
	if p := got[1]; p.Estimated || p.Split != (money.PaymentSplit{Principal: 39390, Interest: 4040}) || p.Extra != 10000 {
		t.Fatalf("Dec 10 with balances = %+v", p)
	}
	if s.BalancePredicted {
		t.Fatal("a balance confirmed on the last due date is not predicted")
	}
	if !got[0].Estimated || s.EstimatedCount != 1 || s.PaidCount != 2 || s.InterestPaid != 4206+4040 {
		t.Fatalf("totals = %+v", s)
	}
}

// TestLoanBeforeMyFiFromOriginal: months before myFi has the account come
// from the schedule of the original amount, labeled estimates.
func TestLoanBeforeMyFiFromOriginal(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-15")
	jordan := f.person("Jordan")
	loan := f.manualOf(jordan, accounts.KindLoan, "Mortgage", -23791240, "2026-11-15")
	det := accounts.Details{DueDay: 1, RateBP: 625, PaymentCents: ptr[money.Cents](153929), TermMonths: ptr(360),
		OriginalCents: ptr[money.Cents](25000000), FirstPaymentOn: ptr(day("2023-01-01"))}
	f.check(f.svc.SetDetails(f.ctx, jordan, loan, det))
	f.payment(loan, jordan, "2026-11-28", -153929)

	s := f.loanSummary(jordan, loan, nil, nil)
	got := past(s)
	// Jan 2023 through Nov 2026 from the schedule, then Dec 2026.
	if len(got) != 48 || !s.StartKnown {
		t.Fatalf("past payments = %d, start known %v; want 48 and true", len(got), s.StartKnown)
	}
	sched, err := money.Schedule(25000000, 625, 153929, money.MaxLoanMonths)
	f.check(err)
	// Month 1: round_half_up(25000000 * 625 / 120000) = 130208.
	if p := got[0]; !p.On.Equal(day("2023-01-01")) || !p.Estimated || p.Paid != 153929 ||
		p.Split != (money.PaymentSplit{Principal: 23721, Interest: 130208}) {
		t.Fatalf("first = %+v", p)
	}
	if p := got[46]; !p.On.Equal(day("2026-11-01")) || !p.Estimated || p.Split != sched[46] {
		t.Fatalf("Nov 2026 = %+v, want %+v", p, sched[46])
	}
	if p := got[47]; !p.On.Equal(day("2026-12-01")) || p.Paid != 153929 || !p.Estimated {
		t.Fatalf("Dec 2026 = %+v", p)
	}
	if s.PaidCount != 48 || s.EstimatedCount != 48 {
		t.Fatalf("counts = %d and %d", s.PaidCount, s.EstimatedCount)
	}

	det.OriginalCents = nil
	f.check(f.svc.SetDetails(f.ctx, jordan, loan, det))
	s = f.loanSummary(jordan, loan, nil, nil)
	if got := past(s); len(got) != 1 || !got[0].On.Equal(day("2026-12-01")) || s.StartKnown {
		t.Fatalf("without the original: %+v, start known %v", got, s.StartKnown)
	}
}

// futureLoan makes a manual loan owing $1,000.00 at 12% on Dec 10, 2026, due
// on the 10th, paying $150.00 of which $50.00 is escrow.
func (f *dueFixture) futureLoan(who money.PersonID, firstPayment string) int64 {
	f.t.Helper()
	loan := f.manualOf(who, accounts.KindLoan, "Car loan", -100000, "2026-12-10")
	f.check(f.svc.SetDetails(f.ctx, who, loan, accounts.Details{DueDay: 10, RateBP: 1200, PaymentCents: ptr[money.Cents](15000),
		TermMonths: ptr(360), FirstPaymentOn: ptr(day(firstPayment))}))
	f.check(f.svc.SetEscrow(f.ctx, who, loan, day("2026-01-01"), 5000))
	return loan
}

// TestLoanFutureAndEnd: future payments follow the schedule to 0; EndOn is
// the last one; a stated end a month or more away fills StatedEndOn.
func TestLoanFutureAndEnd(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-15")
	jordan := f.person("Jordan")
	// A 30-year term from Dec 10, 1998 ends Nov 10, 2028.
	loan := f.futureLoan(jordan, "1998-12-10")

	s := f.loanSummary(jordan, loan, nil, nil)
	sched, err := money.Schedule(100000, 1200, 10000, money.MaxLoanMonths)
	f.check(err)
	got := future(s)
	if len(past(s)) != 0 || len(got) != len(sched) || len(got) != 11 {
		t.Fatalf("payments = %+v, want 11 future", s.Payments)
	}
	var principal, interest money.Cents
	for i, p := range got {
		want := sched[i]
		want.Escrow = 5000
		on := day("2027-01-10").AddDate(0, i, 0)
		if !p.On.Equal(on) || !p.Estimated || p.Split != want || p.Paid != want.Principal+want.Interest+5000 {
			t.Fatalf("future %d = %+v, want %+v on %s", i, p, want, on)
		}
		principal += p.Split.Principal
		interest += p.Split.Interest
	}
	if principal != 100000 || s.InterestToCome != interest {
		t.Fatalf("principal %d, interest to come %d, want 100000 and %d", principal, s.InterestToCome, interest)
	}
	if !s.EndOn.Equal(day("2027-11-10")) || !s.EndOnEstimated || s.StatedEndOn == nil || !s.StatedEndOn.Equal(day("2028-11-10")) {
		t.Fatalf("end %s (estimated %v), stated %v", s.EndOn, s.EndOnEstimated, s.StatedEndOn)
	}
	if len(s.EscrowEntries) != 1 || s.EscrowEntries[0] != (accounts.Escrow{FromOn: day("2026-01-01"), Amount: 5000}) {
		t.Fatalf("escrow entries = %+v", s.EscrowEntries)
	}

	// A stated end within a month of EndOn is left out.
	f.check(f.svc.SetDetails(f.ctx, jordan, loan, accounts.Details{DueDay: 10, RateBP: 1200, PaymentCents: ptr[money.Cents](15000),
		TermMonths: ptr(360), FirstPaymentOn: ptr(day("1997-12-10"))}))
	if s := f.loanSummary(jordan, loan, nil, nil); s.StatedEndOn != nil {
		t.Fatalf("stated end = %v, want nil", s.StatedEndOn)
	}
	// A payoff date is a stated end too.
	f.check(f.svc.SetDetails(f.ctx, jordan, loan, accounts.Details{DueDay: 10, RateBP: 1200, PaymentCents: ptr[money.Cents](15000),
		PayoffOn: ptr(day("2027-06-10"))}))
	if s := f.loanSummary(jordan, loan, nil, nil); s.StatedEndOn == nil || !s.StatedEndOn.Equal(day("2027-06-10")) {
		t.Fatalf("stated end = %v, want 2027-06-10", s.StatedEndOn)
	}
}

// TestLoanComparison: an extra amount shortens the future payments, and with
// a savings rate the comparison matches money.Compare.
func TestLoanComparison(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-15")
	jordan := f.person("Jordan")
	loan := f.futureLoan(jordan, "2026-01-10")
	extra, savings := money.Cents(20000), money.RateBP(410)

	s := f.loanSummary(jordan, loan, &extra, &savings)
	want, err := money.Compare(100000, 1200, 10000, extra, savings)
	f.check(err)
	if s.Comparison == nil || *s.Comparison != want {
		t.Fatalf("comparison = %+v, want %+v", s.Comparison, want)
	}
	fast, err := money.Schedule(100000, 1200, 30000, money.MaxLoanMonths)
	f.check(err)
	got := future(s)
	if len(got) != want.FastMonths || len(got) != len(fast) || len(got) >= want.BaseMonths {
		t.Fatalf("future payments = %d, want %d", len(got), want.FastMonths)
	}
	for i, p := range got {
		w := fast[i]
		w.Escrow = 5000
		if p.Split != w {
			t.Fatalf("future %d = %+v, want %+v", i, p.Split, w)
		}
	}
	if !s.EndOn.Equal(got[len(got)-1].On) {
		t.Fatalf("end = %s", s.EndOn)
	}

	// The extra alone redraws the payments without a comparison.
	s = f.loanSummary(jordan, loan, &extra, nil)
	if s.Comparison != nil || len(future(s)) != want.FastMonths {
		t.Fatalf("extra alone: comparison %+v, %d future", s.Comparison, len(future(s)))
	}
	// The savings rate alone changes nothing.
	s = f.loanSummary(jordan, loan, nil, &savings)
	if s.Comparison != nil || len(future(s)) != want.BaseMonths {
		t.Fatalf("rate alone: comparison %+v, %d future", s.Comparison, len(future(s)))
	}
}

// TestLoanNeverPaid (Review Focus 5): $10,000.00 at 24% with $150.00 to the
// loan returns the past payments, NeverPaid, and no future ones.
func TestLoanNeverPaid(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-15")
	jordan := f.person("Jordan")
	loan := f.manualOf(jordan, accounts.KindLoan, "Personal loan", -1000000, "2026-11-01")
	f.check(f.svc.SetDetails(f.ctx, jordan, loan, accounts.Details{DueDay: 10, RateBP: 2400, PaymentCents: ptr[money.Cents](15000), TermMonths: ptr(60)}))
	f.payment(loan, jordan, "2026-11-05", -15000)
	extra, savings := money.Cents(1000), money.RateBP(410)

	s := f.loanSummary(jordan, loan, &extra, &savings)
	if !s.NeverPaid || len(future(s)) != 0 || s.Comparison != nil || !s.EndOn.IsZero() || s.InterestToCome != 0 {
		t.Fatalf("summary = %+v", s)
	}
	// The regular payment decides: an extra that would cover the interest
	// draws no schedule and no comparison.
	big := money.Cents(10000)
	if s := f.loanSummary(jordan, loan, &big, &savings); !s.NeverPaid || len(future(s)) != 0 || s.Comparison != nil {
		t.Fatalf("with a large extra = %+v", s)
	}
	got := past(s)
	if len(got) != 2 || got[0].Split != (money.PaymentSplit{Interest: 15000}) || got[0].Paid != 15000 {
		t.Fatalf("past payments = %+v", got)
	}
}

func TestLoanNeedsViewRights(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-15")
	jordan, casey, riley := f.person("Jordan"), f.person("Casey"), f.person("Riley")
	loan := f.futureLoan(jordan, "2026-01-10")
	f.check(f.svc.Share(f.ctx, jordan, loan, casey, accounts.RightsView))
	if s := f.loanSummary(casey, loan, nil, nil); s.AccountID != loan || len(s.Payments) != 11 {
		t.Fatalf("view rights summary = %+v", s)
	}
	if _, err := f.svc.LoanFor(f.ctx, riley, loan, nil, nil); !errors.Is(err, accounts.ErrNotFound) {
		t.Fatalf("no rights: %v", err)
	}
}

func TestLoanRejectsBadExtra(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-15")
	jordan := f.person("Jordan")
	loan := f.futureLoan(jordan, "2026-01-10")
	rate := money.RateBP(410)
	for _, c := range []money.Cents{0, -1, money.MaxBillCents + 1} {
		if _, err := f.svc.LoanFor(f.ctx, jordan, loan, &c, &rate); validationField(err) != "extraCents" {
			t.Fatalf("extra %d: %v", c, err)
		}
	}
	extra := money.Cents(100)
	for _, r := range []money.RateBP{-1, 10001} {
		if _, err := f.svc.LoanFor(f.ctx, jordan, loan, &extra, &r); validationField(err) != "savingsRateBp" {
			t.Fatalf("rate %d: %v", r, err)
		}
	}
}

// TestLoanComparisonOverflow: savings that grow past what myFi can count
// refuse the savings rate. A 0% loan of $12,000.00 paid $10.00 a month runs
// 1200 months; 1 cent saved at 100% for that long overflows.
func TestLoanComparisonOverflow(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-15")
	jordan := f.person("Jordan")
	loan := f.manualOf(jordan, accounts.KindLoan, "Long loan", -1200000, "2026-12-15")
	f.check(f.svc.SetDetails(f.ctx, jordan, loan, accounts.Details{DueDay: 10, RateBP: 0, PaymentCents: ptr[money.Cents](1000), TermMonths: ptr(1200)}))
	extra, rate := money.Cents(1), money.MaxRateBP
	if _, err := f.svc.LoanFor(f.ctx, jordan, loan, &extra, &rate); validationField(err) != "savingsRateBp" {
		t.Fatalf("100%%: %v, want a ValidationError on savingsRateBp", err)
	}
	rate = 400
	if s := f.loanSummary(jordan, loan, &extra, &rate); s.Comparison == nil {
		t.Fatal("4%: no comparison")
	}
}

// TestLoanOnlyForLoansWithDetails: a card, or a loan without details, has no
// loan summary.
func TestLoanOnlyForLoansWithDetails(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-15")
	jordan := f.person("Jordan")
	var conflict *accounts.ConflictError
	if _, err := f.svc.LoanFor(f.ctx, jordan, f.card(jordan, "Card", 10), nil, nil); !errors.As(err, &conflict) {
		t.Fatalf("card: %v", err)
	}
	bare := f.syncedAccount(jordan, accounts.KindLoan, "Bare loan")
	if _, err := f.svc.LoanFor(f.ctx, jordan, bare, nil, nil); !errors.As(err, &conflict) {
		t.Fatalf("loan without details: %v", err)
	}
}

// TestLoanPaymentBeforeItsDueDate: a payment made after the last due date
// and before the next counts as the next due date's payment, and the
// schedule starts at the due date after it.
func TestLoanPaymentBeforeItsDueDate(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-15")
	jordan := f.person("Jordan")

	// A manual loan owing $1,000.00 on Dec 10 pays $150.00 on Dec 12, before
	// Jan 10: round_half_up(100000 * 1200 / 120000) = 1000 interest, 9000
	// principal, 5000 escrow, estimated.
	loan := f.futureLoan(jordan, "2026-01-10")
	f.payment(loan, jordan, "2026-12-12", -15000)
	s := f.loanSummary(jordan, loan, nil, nil)
	got := past(s)
	if len(got) != 1 || !got[0].On.Equal(day("2027-01-10")) || got[0].Paid != 15000 || !got[0].Estimated ||
		got[0].Split != (money.PaymentSplit{Principal: 9000, Interest: 1000, Escrow: 5000}) {
		t.Fatalf("past payments = %+v, want Jan 10 with the Dec 12 payment", got)
	}
	if s.PaidCount != 1 || s.InterestPaid != 1000 || s.Balance != -90000 {
		t.Fatalf("totals = %+v", s)
	}
	sched, err := money.Schedule(90000, 1200, 10000, money.MaxLoanMonths)
	f.check(err)
	fut := future(s)
	if len(fut) != len(sched) || !fut[0].On.Equal(day("2027-02-10")) || !s.EndOn.Equal(fut[len(fut)-1].On) {
		t.Fatalf("future = %d from %s, want %d from Feb 10", len(fut), fut[0].On, len(sched))
	}

	// A synced loan with today's balance after the payment splits it for
	// real: 23791240 - 23761000 = 30240 principal, 214000 - 60071 - 30240 =
	// 123689 interest.
	synced := f.syncedAccount(jordan, accounts.KindLoan, "Mortgage")
	f.check(f.svc.SetDetails(f.ctx, jordan, synced, accounts.Details{DueDay: 1, RateBP: 625, PaymentCents: ptr[money.Cents](214000), TermMonths: ptr(360)}))
	f.check(f.svc.SetEscrow(f.ctx, jordan, synced, day("2026-01-01"), 60071))
	f.balance(synced, "2026-12-01", -23791240)
	f.balance(synced, "2026-12-15", -23761000)
	f.syncedTx(synced, "2026-12-10", 214000)
	s = f.loanSummary(jordan, synced, nil, nil)
	got = past(s)
	if len(got) != 1 || !got[0].On.Equal(day("2027-01-01")) || got[0].Estimated ||
		got[0].Split != (money.PaymentSplit{Principal: 30240, Interest: 123689, Escrow: 60071}) {
		t.Fatalf("synced past payments = %+v", got)
	}
	if fut := future(s); len(fut) == 0 || !fut[0].On.Equal(day("2027-02-01")) {
		t.Fatalf("synced future starts %+v, want Feb 1", fut)
	}
}

// TestLoanPaidOffEndsAtLastPayment: a paid-off loan ends on its last due
// date with money paid, not on a later empty one.
func TestLoanPaidOffEndsAtLastPayment(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-15")
	jordan := f.person("Jordan")
	loan := f.manualOf(jordan, accounts.KindLoan, "Car loan", -20000, "2026-11-01")
	f.check(f.svc.SetDetails(f.ctx, jordan, loan, accounts.Details{DueDay: 10, RateBP: 600, PaymentCents: ptr[money.Cents](33430), TermMonths: ptr(60)}))
	f.payment(loan, jordan, "2026-11-05", -20000)
	s := f.loanSummary(jordan, loan, nil, nil)
	if len(future(s)) != 0 || len(past(s)) != 2 || !s.EndOn.Equal(day("2026-11-10")) || s.EndOnEstimated || s.Balance != 0 {
		t.Fatalf("summary = %+v, want the end on Nov 10", s)
	}
}

// TestLoanSavingsChoices: the savings accounts the actor sees, not hidden, with
// a current rate, largest balance first.
func TestLoanSavingsChoices(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-16")
	jordan, riley := f.person("Jordan"), f.person("Riley")
	loan := f.futureLoan(jordan, "2026-01-10")
	f.check(f.svc.Share(f.ctx, jordan, loan, riley, accounts.RightsView))

	high := f.manualOf(jordan, accounts.KindSavings, "High-Yield Savings", 1845012, "2026-01-01")
	f.check(f.svc.SetSavingsRate(f.ctx, jordan, high, day("2026-09-01"), 410))
	emergency := f.manualOf(jordan, accounts.KindSavings, "Emergency Fund", 2500000, "2026-01-01")
	f.check(f.svc.SetSavingsRate(f.ctx, jordan, emergency, day("2026-01-01"), 435))
	f.manualOf(jordan, accounts.KindSavings, "Old Savings", 90000, "2026-01-01")
	secret := f.manualOf(jordan, accounts.KindSavings, "Secret Savings", 9900000, "2026-01-01")
	f.check(f.svc.SetSavingsRate(f.ctx, jordan, secret, day("2026-01-01"), 500))
	_, err := f.svc.UpdateAccount(f.ctx, jordan, secret, accounts.AccountUpdate{Hidden: ptr(true)})
	f.check(err)

	s := f.loanSummary(jordan, loan, nil, nil)
	want := []accounts.SavingsChoice{
		{AccountID: emergency, Name: "Emergency Fund", Balance: 2500000, RateBP: 435},
		{AccountID: high, Name: "High-Yield Savings", Balance: 1845012, RateBP: 410},
	}
	if len(s.SavingsChoices) != len(want) {
		t.Fatalf("choices = %+v, want %+v", s.SavingsChoices, want)
	}
	for i, c := range want {
		if s.SavingsChoices[i] != c {
			t.Fatalf("choice %d = %+v, want %+v", i, s.SavingsChoices[i], c)
		}
	}
	r := f.loanSummary(riley, loan, nil, nil)
	if r.SavingsChoices == nil || len(r.SavingsChoices) != 0 {
		t.Fatalf("Riley's choices = %#v, want empty and not nil", r.SavingsChoices)
	}
}
