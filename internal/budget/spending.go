package budget

import (
	"time"

	"github.com/ReignBock/myfi/internal/money"
)

// Tx is one posted transaction of a panel's accounts in a period, with the
// links the caller found for it. Amount keeps the bank's sign.
type Tx struct {
	ID        int64
	AccountID int64
	On        time.Time
	Amount    money.Cents
	// Payment: linked as a card, loan or promotion payment (payment_links).
	Payment bool
	// BillLinked: linked to a split bill (bill_links).
	BillLinked bool
	// BudgetBill: matched to an expected transaction (transactions.budget_bill).
	BudgetBill bool
	// TransferInPanel: either side of a transfer pair whose two accounts are
	// both in the panel.
	TransferInPanel bool
	// TransferOut: the out side of any transfer pair.
	TransferOut bool
}

// Summary is step 2 of a finance day: the money in and out of a panel's
// accounts in a period. Out and Spending are positive magnitudes: $80 spent
// is 8000.
type Summary struct {
	// In is the sum of positive amounts.
	In money.Cents
	// Out is the size of the sum of negative amounts.
	Out money.Cents
	// Spending is the size of the sum of negative amounts that are not
	// payments, bill payments or transfers.
	Spending money.Cents
	// Bills is the panel members' shares of split bills plus the
	// transactions matched to expected transactions.
	Bills money.Cents
}

// Summarize counts the transactions by plan decision B8. shares is the panel
// members' total share of the split bills in the period, positive, which the
// caller works out (B10). Transfers inside the panel are left out of In and
// Out, and out of Spending too. A refund is money in; it does not lower
// Spending.
func Summarize(txs []Tx, shares money.Cents) Summary {
	s := Summary{Bills: shares}
	for _, t := range txs {
		if t.TransferInPanel {
			continue
		}
		if t.Amount > 0 {
			s.In += t.Amount
			continue
		}
		s.Out -= t.Amount
		if t.BudgetBill {
			s.Bills -= t.Amount
		}
		if !t.Payment && !t.BillLinked && !t.BudgetBill && !t.TransferOut {
			s.Spending -= t.Amount
		}
	}
	return s
}
