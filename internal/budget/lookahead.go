package budget

import (
	"time"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
)

// Item is one change the look-ahead applies to an account on a date: pay, an
// expected transaction, a payment due, a bill, a savings deposit, or the spending amount.
// Amount is signed: positive adds to the balance. The caller decides the items.
type Item struct {
	AccountID int64
	On        time.Time
	Amount    money.Cents
	Label     string
	// Expected marks a value that has not happened, and Predicted one worked
	// out from a predicted balance, for the caller to label. LookAhead only
	// passes them on to the points that include the item.
	Expected, Predicted bool
	// Inside marks one of the two halves of a move between accounts of the look-ahead. It
	// changes the line of its account, and not the combined one.
	Inside bool
	// Kind and RefID name what the item stands for, so the caller can link
	// it: one of the Item kinds below and that thing's ID, 0 when it has
	// none. LookAhead reads neither.
	Kind  string
	RefID int64
	// BillID is the bill an item is a due date of, 0 for none. A bill with RefID
	// 0 is named here. LookAhead does not read it.
	BillID int64
	// GroupID is the group whose split entry RefID is, 0 without one. LookAhead does
	// not read it.
	GroupID int64
}

// The kinds of Item.
const (
	ItemDue      = "due"      // an amount due or a loan payment; RefID is its account
	ItemBill     = "bill"     // a whole bill; RefID is the split entry, 0 for none and a private bill
	ItemShare    = "share"    // a share of a split bill; RefID is the split entry, 0 for none yet
	ItemExpected = "expected" // a transaction expected, or typed for a later day, whose ID is RefID
	ItemPay      = "pay"      // pay; RefID is the pay source
	ItemDeposit  = "deposit"  // one half of a savings deposit; RefID is its savings account
	ItemSpending = "spending" // the spending amount; RefID is 0
)

// Point is a balance at the end of a day. Cause is the Label of the largest
// subtraction that day, or empty when nothing was subtracted. Expected and
// Predicted mark a balance that includes an expected or a predicted item
// applied on that day or before it, so the caller can label it.
type Point struct {
	On                  time.Time
	Balance             money.Cents
	Cause               string
	Expected, Predicted bool
}

// Result is a look-ahead. Points has one combined point per day, in order.
// ByAccount has the same days for each account. Lowest and LowestByAccount are
// the lowest points. A caller that shows the line finance day by finance day
// picks those days from Points.
type Result struct {
	Points          []Point
	Lowest          Point
	ByAccount       map[int64][]Point
	LowestByAccount map[int64]Point
}

// LookAhead applies the items to the start balances day by day for days days
// from from. An item dated before from applies on the first day, as an overdue
// expected transaction does. An item after the last day is left out. An account
// with items but no start balance starts at 0. With days 0 or less the result
// has no points.
//
// The lowest point is the lowest balance; a tie takes the earliest day. Its
// cause is the largest subtraction that day; of two the same size, the first
// in items.
func LookAhead(start map[int64]money.Cents, items []Item, from time.Time, days int) Result {
	from = months.DateOf(from)
	res := Result{ByAccount: map[int64][]Point{}, LowestByAccount: map[int64]Point{}}
	if days <= 0 {
		return res
	}

	// byDay[i] holds the indexes of the items applied on day i.
	byDay := make([][]int, days)
	balance := map[int64]money.Cents{}
	for id, c := range start {
		balance[id] = c
	}
	for i, it := range items {
		n := max(daysBetween(from, months.DateOf(it.On)), 0)
		if n >= days {
			continue
		}
		byDay[n] = append(byDay[n], i)
		if _, ok := balance[it.AccountID]; !ok {
			balance[it.AccountID] = 0
		}
	}

	res.Points = make([]Point, days)
	for id := range balance {
		res.ByAccount[id] = make([]Point, days)
	}
	var total money.Cents
	for _, c := range balance {
		total += c
	}
	// The labels a balance carries from the items applied so far.
	type labels struct{ expected, predicted bool }
	var all labels
	acc := map[int64]labels{}
	for n := range days {
		on := from.AddDate(0, 0, n)
		cause, worst := "", money.Cents(0)
		accCause, accWorst := map[int64]string{}, map[int64]money.Cents{}
		for _, i := range byDay[n] {
			it := items[i]
			balance[it.AccountID] += it.Amount
			if it.Amount < accWorst[it.AccountID] {
				accCause[it.AccountID], accWorst[it.AccountID] = it.Label, it.Amount
			}
			l := acc[it.AccountID]
			l.expected, l.predicted = l.expected || it.Expected, l.predicted || it.Predicted
			acc[it.AccountID] = l
			if it.Inside {
				continue
			}
			total += it.Amount
			if it.Amount < worst {
				cause, worst = it.Label, it.Amount
			}
			all.expected, all.predicted = all.expected || it.Expected, all.predicted || it.Predicted
		}
		res.Points[n] = Point{On: on, Balance: total, Cause: cause, Expected: all.expected, Predicted: all.predicted}
		for id, c := range balance {
			l := acc[id]
			res.ByAccount[id][n] = Point{On: on, Balance: c, Cause: accCause[id], Expected: l.expected, Predicted: l.predicted}
		}
	}

	res.Lowest = lowest(res.Points)
	for id, pts := range res.ByAccount {
		res.LowestByAccount[id] = lowest(pts)
	}
	return res
}

// lowest returns the point with the lowest balance; a tie takes the earliest.
func lowest(pts []Point) Point {
	best := pts[0]
	for _, p := range pts[1:] {
		if p.Balance < best.Balance {
			best = p
		}
	}
	return best
}
