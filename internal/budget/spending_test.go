package budget

import (
	"testing"

	"github.com/ReignBock/myfi/internal/money"
)

const (
	checking = 1
	savings  = 2
	card     = 3
)

func TestSummarizeEmpty(t *testing.T) {
	if got := Summarize(nil, 0); got != (Summary{}) {
		t.Fatalf("Summarize(nil, 0) = %+v, want zero", got)
	}
}

// TestCardPurchaseAndPaymentCountOnce is Review Focus 1: Jordan buys $80 on
// the card, then pays the card $80 from checking. The purchase is spending
// once; the payment is not spending.
func TestCardPurchaseAndPaymentCountOnce(t *testing.T) {
	txs := []Tx{
		{ID: 1, AccountID: card, Amount: -8000},
		{ID: 2, AccountID: checking, Amount: -8000, Payment: true},
		{ID: 3, AccountID: card, Amount: 8000},
	}
	got := Summarize(txs, 0)
	want := Summary{In: 8000, Out: 16000, Spending: 8000, Bills: 0}
	if got != want {
		t.Fatalf("Summarize = %+v, want %+v", got, want)
	}
}

func TestTransferInsidePanelLeftOut(t *testing.T) {
	txs := []Tx{
		{ID: 1, AccountID: checking, Amount: 285000},
		{ID: 2, AccountID: checking, Amount: -50000, TransferInPanel: true, TransferOut: true},
		{ID: 3, AccountID: savings, Amount: 50000, TransferInPanel: true},
		{ID: 4, AccountID: checking, Amount: -4210},
	}
	got := Summarize(txs, 0)
	want := Summary{In: 285000, Out: 4210, Spending: 4210}
	if got != want {
		t.Fatalf("Summarize = %+v, want %+v", got, want)
	}
}

// A transfer to an account outside the panel is money out, but not spending.
func TestTransferOutOfPanelIsOutNotSpending(t *testing.T) {
	txs := []Tx{
		{ID: 1, AccountID: checking, Amount: -30000, TransferOut: true},
		{ID: 2, AccountID: checking, Amount: -1999},
	}
	got := Summarize(txs, 0)
	want := Summary{Out: 31999, Spending: 1999}
	if got != want {
		t.Fatalf("Summarize = %+v, want %+v", got, want)
	}
}

func TestBillLinkedIsBillNotSpending(t *testing.T) {
	txs := []Tx{
		{ID: 1, AccountID: checking, Amount: -200000, BillLinked: true},
		{ID: 2, AccountID: checking, Amount: -120000, BudgetBill: true},
		{ID: 3, AccountID: card, Amount: -6543},
	}
	shares := money.Cents(100000)
	got := Summarize(txs, shares)
	want := Summary{Out: 326543, Spending: 6543, Bills: 220000}
	if got != want {
		t.Fatalf("Summarize = %+v, want %+v", got, want)
	}
}

// A refund is money in. It does not lower spending.
func TestRefundIsInNotNegativeSpending(t *testing.T) {
	txs := []Tx{
		{ID: 1, AccountID: card, Amount: -5000},
		{ID: 2, AccountID: card, Amount: 1500},
	}
	got := Summarize(txs, 0)
	want := Summary{In: 1500, Out: 5000, Spending: 5000}
	if got != want {
		t.Fatalf("Summarize = %+v, want %+v", got, want)
	}
}

func TestSpendingLeft(t *testing.T) {
	for _, c := range []struct {
		name                string
		amount, spent, want money.Cents
	}{
		{"nothing spent", 40000, 0, 40000},
		{"part spent", 40000, 30000, 10000},
		{"all spent", 40000, 40000, 0},
		{"overspent", 40000, 50000, 0},
		{"no amount", 0, 100, 0},
	} {
		if got := SpendingLeft(c.amount, c.spent); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}
