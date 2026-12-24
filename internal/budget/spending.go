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

// Counts says which totals of a Summary a transaction is in.
type Counts struct {
	In, Out, Spending, Bill bool
}

// Classify says where a transaction counts by plan decision B8, as
// Summarize counts it. A transfer inside the panel counts nowhere. Money in
// counts in In only. Money out counts in Out; in Bills when matched to an
// expected transaction; and in Spending unless it is a payment, a bill
// payment, matched, or the out side of a transfer.
func Classify(t Tx) Counts {
	switch {
	case t.TransferInPanel:
		return Counts{}
	case t.Amount > 0:
		return Counts{In: true}
	}
	return Counts{Out: true, Bill: t.BudgetBill, Spending: !t.Payment && !t.BillLinked && !t.BudgetBill && !t.TransferOut}
}

// Summarize counts the transactions by plan decision B8, as Classify places
// them. shares is the panel members' total share of the split bills in the
// period, positive, which the caller works out (B10). A refund is money in;
// it does not lower Spending.
func Summarize(txs []Tx, shares money.Cents) Summary {
	s := Summary{Bills: shares}
	for _, t := range txs {
		c := Classify(t)
		if c.In {
			s.In += t.Amount
		}
		if c.Out {
			s.Out -= t.Amount
		}
		if c.Bill {
			s.Bills -= t.Amount
		}
		if c.Spending {
			s.Spending -= t.Amount
		}
	}
	return s
}

// SpendingLeft is what is left of the spending amount after spent, never
// below 0. spent is a Summary's Spending.
func SpendingLeft(amount, spent money.Cents) money.Cents {
	return max(amount-max(spent, 0), 0)
}
