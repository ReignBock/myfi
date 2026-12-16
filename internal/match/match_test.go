package match_test

import (
	"slices"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/match"
	"github.com/ReignBock/myfi/internal/money"
)

func day(s string) time.Time {
	d, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return d
}

// mortgage is a recurring bill candidate: $1,500 due on 2026-11-01, range
// plus or minus 20%.
func mortgage() match.Candidate {
	low, high := match.Around(150000, 2000)
	return match.Candidate{Kind: "bill", ID: 1, Name: "Mortgage", Expected: 150000, Low: low, High: high,
		On: day("2026-11-01"), PastDescriptions: []string{"HOME LOAN SERVICER PMT"}}
}

func TestScoreTable(t *testing.T) {
	c := mortgage()
	tests := []struct {
		name    string
		txn     match.Txn
		want    int
		inRange bool
	}{
		{"exact amount, same day, past description", match.Txn{Amount: 150000, On: day("2026-11-01"), Description: "HOME LOAN SERVICER PMT"}, 100, true},
		{"past description ignores case and spaces", match.Txn{Amount: 150000, On: day("2026-11-01"), Description: " home loan servicer pmt "}, 100, true},
		{"exact amount, same day, name word", match.Txn{Amount: 150000, On: day("2026-11-01"), Description: "MORTGAGE PAYMENT"}, 100, true},
		{"exact amount, 7 days, name word", match.Txn{Amount: 150000, On: day("2026-11-08"), Description: "Mortgage"}, 90, true},
		{"in range, 3 days, no words", match.Txn{Amount: 160000, On: day("2026-10-29"), Description: "ACH DEBIT"}, 60, true},
		{"in range, 8 days, no words", match.Txn{Amount: 160000, On: day("2026-11-09"), Description: "ACH DEBIT"}, 40, true},
		{"range low edge", match.Txn{Amount: 120000, On: day("2026-12-25"), Description: "x"}, 40, true},
		{"range high edge", match.Txn{Amount: 180000, On: day("2026-12-25"), Description: "x"}, 40, true},
		{"just below range", match.Txn{Amount: 119999, On: day("2026-12-25"), Description: "x"}, 0, false},
		{"just above range", match.Txn{Amount: 180001, On: day("2026-12-25"), Description: "x"}, 0, false},
		{"amount outside range, everything else best", match.Txn{Amount: 999, On: day("2026-11-01"), Description: "HOME LOAN SERVICER PMT"}, 60, false},
		{"amount outside range, name word", match.Txn{Amount: 999, On: day("2026-11-01"), Description: "MORTGAGE"}, 50, false},
		{"two-letter words never match", match.Txn{Amount: 999, On: day("2026-11-01"), Description: "mo rt"}, 30, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := match.Score(tt.txn, c); got != tt.want {
				t.Fatalf("Score = %d, want %d", got, tt.want)
			}
			if got := match.InRange(tt.txn, c); got != tt.inRange {
				t.Fatalf("InRange = %v, want %v", got, tt.inRange)
			}
		})
	}
	// An amount outside the range never reaches more than the threshold,
	// and so is never linked automatically (auto-linking needs InRange too).
	if got := match.Score(match.Txn{Amount: 1, On: day("2026-11-01"), Description: "HOME LOAN SERVICER PMT Mortgage"}, c); got > match.Threshold {
		t.Fatalf("out of range scores %d, above the threshold", got)
	}
}

func TestScoreTimeOfDayIgnored(t *testing.T) {
	c := mortgage()
	txn := match.Txn{Amount: 150000, On: day("2026-11-01").Add(23 * time.Hour), Description: "ACH"}
	if got := match.Score(txn, c); got != 80 {
		t.Fatalf("Score = %d, want 80 (same day)", got)
	}
}

func TestScoreNoDate(t *testing.T) {
	c := mortgage()
	c.On = time.Time{}
	if got := match.Score(match.Txn{Amount: 150000, On: day("2026-11-01"), Description: "ACH"}, c); got != 50 {
		t.Fatalf("Score = %d, want 50", got)
	}
}

func TestAround(t *testing.T) {
	tests := []struct {
		expected  money.Cents
		bp        money.BasisPoints
		low, high money.Cents
	}{
		{150000, 2000, 120000, 180000},
		{1001, 2000, 800, 1202}, // 800.8 rounds down, 1201.2 rounds up
		{1, 2000, 0, 2},
		{money.MaxBillCents, 2000, 79_999_999_999, 119_999_999_999},
	}
	for _, tt := range tests {
		low, high := match.Around(tt.expected, tt.bp)
		if low != tt.low || high != tt.high {
			t.Fatalf("Around(%d, %d) = %d, %d, want %d, %d", tt.expected, tt.bp, low, high, tt.low, tt.high)
		}
	}
}

func TestWords(t *testing.T) {
	got := match.Words("CHASE*Card-Payment 1234 to Ah Électricité")
	want := []string{"chase", "card", "payment", "électricité"}
	if !slices.Equal(got, want) {
		t.Fatalf("Words = %q, want %q", got, want)
	}
}

func TestSameWords(t *testing.T) {
	tests := []struct {
		a, b string
		want bool
	}{
		{"INTEREST PAID 11/30", "Interest paid 12/31", true},
		{"INTEREST PAID", "INTEREST ADJUSTMENT", false},
		{"Interest", "Interest paid", false},
		{"0001234", "0001234", false},
	}
	for _, tt := range tests {
		if got := match.SameWords(tt.a, tt.b); got != tt.want {
			t.Errorf("SameWords(%q, %q) = %v, want %v", tt.a, tt.b, got, tt.want)
		}
	}
}

func TestDescriptionMatches(t *testing.T) {
	c := mortgage()
	tests := []struct {
		desc string
		want bool
	}{
		{"MORTGAGE PMT", true},
		{"home loan servicer pmt", true},
		{"HOME LOAN", false},
		{"ACH DEBIT", false},
	}
	for _, tt := range tests {
		if got := match.DescriptionMatches(match.Txn{Description: tt.desc}, c); got != tt.want {
			t.Fatalf("DescriptionMatches(%q) = %v, want %v", tt.desc, got, tt.want)
		}
	}
}

func TestPastDescriptionMatches(t *testing.T) {
	c := mortgage()
	tests := []struct {
		desc string
		want bool
	}{
		{"home loan servicer pmt", true},
		{"  HOME LOAN SERVICER PMT ", true},
		{"MORTGAGE PMT", false}, // a name word only
		{"HOME LOAN", false},
	}
	for _, tt := range tests {
		if got := match.PastDescriptionMatches(match.Txn{Description: tt.desc}, c); got != tt.want {
			t.Fatalf("PastDescriptionMatches(%q) = %v, want %v", tt.desc, got, tt.want)
		}
	}
}
