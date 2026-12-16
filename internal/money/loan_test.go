package money_test

import (
	"errors"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/money"
)

func day(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func TestBackInterest(t *testing.T) {
	got, err := money.BackInterest(300000, 2699, day(2025, 1, 15), day(2028, 1, 15))
	if err != nil {
		t.Fatal(err)
	}
	if got != 242910 {
		t.Errorf("3 years at 26.99%% = %d, want 242910", got)
	}
	if got, err := money.BackInterest(300000, 0, day(2025, 1, 15), day(2028, 1, 15)); err != nil || got != 0 {
		t.Errorf("0%% = %d, %v, want 0", got, err)
	}
	if got, err := money.BackInterest(300000, 2699, day(2025, 1, 15), day(2025, 1, 15)); err != nil || got != 0 {
		t.Errorf("same day = %d, %v, want 0", got, err)
	}
	if _, err := money.BackInterest(300000, 2699, day(2025, 1, 15), day(2025, 1, 14)); err == nil {
		t.Error("to before from: want an error")
	}
	if _, err := money.BackInterest(-1, 2699, day(2025, 1, 15), day(2026, 1, 15)); err == nil {
		t.Error("negative purchase: want an error")
	}
	if _, err := money.BackInterest(1000, 10001, day(2025, 1, 15), day(2026, 1, 15)); err == nil {
		t.Error("rate over 10000: want an error")
	}
}

func TestBackInterestIgnoresDST(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("no tzdata")
	}
	from := time.Date(2026, 3, 1, 0, 0, 0, 0, ny)
	to := time.Date(2026, 4, 1, 0, 0, 0, 0, ny) // 31 days, 30*24+23 hours
	got, err := money.BackInterest(365000, 1000, from, to)
	if err != nil {
		t.Fatal(err)
	}
	// 365000 * 1000 * 31 / 3650000 = 3100
	if got != 3100 {
		t.Errorf("got %d, want 3100", got)
	}
}

func sumSplits(s []money.PaymentSplit) (principal, interest money.Cents) {
	for _, x := range s {
		principal += x.Principal
		interest += x.Interest
	}
	return
}

func TestSchedule(t *testing.T) {
	s, err := money.Schedule(100000, 1200, 10000, 1200)
	if err != nil {
		t.Fatal(err)
	}
	if s[0].Interest != 1000 || s[0].Principal != 9000 || s[0].Escrow != 0 {
		t.Errorf("month 1 = %+v, want interest 1000, principal 9000", s[0])
	}
	if len(s) != 11 {
		t.Fatalf("months = %d, want 11", len(s))
	}
	principal, _ := sumSplits(s)
	if principal != 100000 {
		t.Errorf("principals sum to %d, want 100000", principal)
	}
	// The last payment's principal is what was still owed.
	var before money.Cents = 100000
	for _, x := range s[:len(s)-1] {
		before -= x.Principal
	}
	if s[len(s)-1].Principal != before {
		t.Errorf("last principal = %d, want %d", s[len(s)-1].Principal, before)
	}

	z, err := money.Schedule(30000, 0, 10000, 1200)
	if err != nil {
		t.Fatal(err)
	}
	if len(z) != 3 {
		t.Fatalf("0%% months = %d, want 3", len(z))
	}
	if _, interest := sumSplits(z); interest != 0 {
		t.Errorf("0%% interest = %d, want 0", interest)
	}
	if e, err := money.Schedule(0, 1200, 10000, 1200); err != nil || len(e) != 0 {
		t.Errorf("owing nothing = %v, %v, want no months", e, err)
	}
}

func TestScheduleNeverPaid(t *testing.T) {
	// 24% on $10,000.00 is $200.00 a month; $150.00 does not cover it.
	if _, err := money.Schedule(1000000, 2400, 15000, 1200); !errors.Is(err, money.ErrNeverPaid) {
		t.Errorf("got %v, want ErrNeverPaid", err)
	}
	// Exactly the interest never lowers the balance either.
	if _, err := money.Schedule(1000000, 2400, 20000, 1200); !errors.Is(err, money.ErrNeverPaid) {
		t.Errorf("payment equal to interest: got %v, want ErrNeverPaid", err)
	}
	if _, err := money.Schedule(1000000, 2400, 20001, 1200); err != nil {
		t.Errorf("one cent over interest: %v", err)
	}
	if _, err := money.Schedule(1000, 1200, 100, -1); err == nil {
		t.Error("negative maxMonths: want an error")
	}
	if _, err := money.Schedule(-1, 1200, 100, 1200); err == nil {
		t.Error("negative owed: want an error")
	}
	if _, err := money.Schedule(1000, 1200, 100, 3); !errors.Is(err, money.ErrNeverPaid) {
		t.Errorf("more months than maxMonths: got %v, want ErrNeverPaid", err)
	}
}

func TestSavingsGrowth(t *testing.T) {
	got, err := money.SavingsGrowth([]money.Cents{10000, 10000}, 1200)
	if err != nil {
		t.Fatal(err)
	}
	// 10000 cents earn round_half_up(10000 * 9488792934 / 10^12) = 95
	// cents, a month at 12% APY.
	if got != 20095 {
		t.Errorf("got %d, want 20095", got)
	}
	got, err = money.SavingsGrowth([]money.Cents{10000}, 1200)
	if err != nil || got != 10000 {
		t.Errorf("one month = %d, %v, want 10000", got, err)
	}
	if got, err := money.SavingsGrowth(nil, 1200); err != nil || got != 0 {
		t.Errorf("empty = %d, %v, want 0", got, err)
	}
	if _, err := money.SavingsGrowth([]money.Cents{1}, 10001); !errors.Is(err, money.ErrInterest) {
		t.Errorf("got %v, want ErrInterest", err)
	}
}

func TestCompare(t *testing.T) {
	const owed, toLoan, extra = money.Cents(100000), money.Cents(10000), money.Cents(5000)
	const rate, savings = money.RateBP(1200), money.RateBP(1200)
	c, err := money.Compare(owed, rate, toLoan, extra, savings)
	if err != nil {
		t.Fatal(err)
	}
	base, err := money.Schedule(owed, rate, toLoan, 1200)
	if err != nil {
		t.Fatal(err)
	}
	fast, err := money.Schedule(owed, rate, toLoan+extra, 1200)
	if err != nil {
		t.Fatal(err)
	}
	if c.BaseMonths != 11 || c.FastMonths != 7 {
		t.Errorf("months = %d and %d, want 11 and 7", c.BaseMonths, c.FastMonths)
	}
	if c.BaseMonths != len(base) || c.FastMonths != len(fast) {
		t.Errorf("months differ from the schedules: %d/%d vs %d/%d", c.BaseMonths, c.FastMonths, len(base), len(fast))
	}
	_, baseInterest := sumSplits(base)
	_, fastInterest := sumSplits(fast)
	if c.InterestSaved != baseInterest-fastInterest {
		t.Errorf("InterestSaved = %d, want %d", c.InterestSaved, baseInterest-fastInterest)
	}

	// Each schedule's last payment, from its totals: what was owed plus all
	// the interest, less the full payments before it.
	baseLast := owed + baseInterest - toLoan*money.Cents(c.BaseMonths-1)
	fastLast := owed + fastInterest - (toLoan+extra)*money.Cents(c.FastMonths-1)
	if baseLast >= toLoan {
		t.Fatalf("base last payment %d is not short of %d; the case needs a short one", baseLast, toLoan)
	}

	// Both sides spend toLoan plus extra every month to BaseMonths. The save
	// side deposits extra, plus, in the base schedule's last month, what that
	// short payment leaves of toLoan.
	saveDeposits := make([]money.Cents, c.BaseMonths)
	for i := range saveDeposits {
		saveDeposits[i] = extra
	}
	saveDeposits[c.BaseMonths-1] = toLoan + extra - baseLast
	wantSave, err := money.SavingsGrowth(saveDeposits, savings)
	if err != nil {
		t.Fatal(err)
	}
	if c.SaveSide != wantSave {
		t.Errorf("SaveSide = %d, want %d", c.SaveSide, wantSave)
	}

	fastDeposits := make([]money.Cents, c.BaseMonths)
	fastDeposits[c.FastMonths-1] = toLoan + extra - fastLast
	for i := c.FastMonths; i < c.BaseMonths; i++ {
		fastDeposits[i] = toLoan + extra
	}
	wantFast, err := money.SavingsGrowth(fastDeposits, savings)
	if err != nil {
		t.Fatal(err)
	}
	if c.FastSide != wantFast {
		t.Errorf("FastSide = %d, want %d", c.FastSide, wantFast)
	}

	// With no savings interest, each side holds what it did not pay the
	// lender, so the difference is the interest saved.
	z, err := money.Compare(owed, rate, toLoan, extra, 0)
	if err != nil {
		t.Fatal(err)
	}
	if z.FastSide-z.SaveSide != z.InterestSaved {
		t.Errorf("at 0%%, FastSide-SaveSide = %d, want InterestSaved %d", z.FastSide-z.SaveSide, z.InterestSaved)
	}

	if _, err := money.Compare(owed, rate, toLoan, -1, savings); !errors.Is(err, money.ErrCompare) {
		t.Errorf("negative extra: got %v, want ErrCompare", err)
	}
}

func TestCompareNeverPaid(t *testing.T) {
	if _, err := money.Compare(1000000, 2400, 15000, 1000, 400); !errors.Is(err, money.ErrNeverPaid) {
		t.Errorf("got %v, want ErrNeverPaid", err)
	}
}

// TestSavingsGrowthOverflow: a balance too large for int64 cents is
// ErrOverflow, not a wrapped number.
func TestSavingsGrowthOverflow(t *testing.T) {
	deposits := make([]money.Cents, money.MaxLoanMonths)
	for i := range deposits {
		deposits[i] = money.MaxBillCents
	}
	if _, err := money.SavingsGrowth(deposits, money.MaxRateBP); !errors.Is(err, money.ErrOverflow) {
		t.Errorf("100%% for 100 years: got %v, want ErrOverflow", err)
	}
	if got, err := money.SavingsGrowth(deposits[:12], money.MaxRateBP); err != nil || got <= 0 {
		t.Errorf("one year = %d, %v, want a positive balance", got, err)
	}
}

// TestCompareOverflow: a 0% loan paid over 1200 months with 1 cent saved at
// 100% APY grows past int64 cents (about 2^100), so Compare is ErrOverflow.
func TestCompareOverflow(t *testing.T) {
	if _, err := money.Compare(1200000, 0, 1000, 1, money.MaxRateBP); !errors.Is(err, money.ErrOverflow) {
		t.Errorf("got %v, want ErrOverflow", err)
	}
	if _, err := money.Compare(1200000, 0, 1000, 1, 400); err != nil {
		t.Errorf("4%%: %v", err)
	}
}
