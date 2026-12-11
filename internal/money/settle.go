package money

import (
	"errors"
	"slices"
)

// MaxTransferPeople is the most people with a non-zero balance that
// FewestTransfers accepts.
const MaxTransferPeople = 8

// ErrUnbalanced means the nets do not add up to zero.
var ErrUnbalanced = errors.New("balances must add up to zero")

// ErrTooManyPeople means more than MaxTransferPeople people have a non-zero net.
var ErrTooManyPeople = errors.New("too many people with a non-zero balance")

// BillSplit is one bill: who paid, how much, and how it is divided.
type BillSplit struct {
	Payer    PersonID
	Amount   Cents
	Portions []Portion
}

// Balance is what one person paid and owes. Net is Paid minus Share. A
// negative Net means the person owes money. A positive Net means the person
// is owed money.
type Balance struct {
	Person           PersonID
	Paid, Share, Net Cents
}

// Transfer is a payment of Amount from a debtor to a creditor.
type Transfer struct {
	From, To PersonID
	Amount   Cents
}

// Balances totals what each person paid and owes. It returns one Balance for
// every member and every person in a bill, ordered by person ID. It returns
// the error from Split, unchanged, when a bill is invalid.
func Balances(members []PersonID, bills []BillSplit) ([]Balance, error) {
	byPerson := map[PersonID]*Balance{}
	get := func(p PersonID) *Balance {
		b, ok := byPerson[p]
		if !ok {
			b = &Balance{Person: p}
			byPerson[p] = b
		}
		return b
	}
	for _, m := range members {
		get(m)
	}
	for _, bill := range bills {
		shares, err := Split(bill.Amount, bill.Portions)
		if err != nil {
			return nil, err
		}
		get(bill.Payer).Paid += bill.Amount
		for _, s := range shares {
			get(s.Person).Share += s.Amount
		}
	}
	out := make([]Balance, 0, len(byPerson))
	for _, b := range byPerson {
		b.Net = b.Paid - b.Share
		out = append(out, *b)
	}
	slices.SortFunc(out, func(a, b Balance) int {
		switch {
		case a.Person < b.Person:
			return -1
		case a.Person > b.Person:
			return 1
		}
		return 0
	})
	return out, nil
}

// FewestTransfers returns the fewest transfers that settle every Net. See the
// package comment for the method. It returns ErrUnbalanced when the nets do
// not add up to zero and ErrTooManyPeople when more than MaxTransferPeople
// nets are non-zero. People with a zero Net never appear. When nothing is
// owed, it returns a nil slice.
func FewestTransfers(b []Balance) ([]Transfer, error) {
	var sum Cents
	var people []Balance
	for _, x := range b {
		sum += x.Net
		if x.Net != 0 {
			people = append(people, x)
		}
	}
	if sum != 0 {
		return nil, ErrUnbalanced
	}
	if len(people) > MaxTransferPeople {
		return nil, ErrTooManyPeople
	}
	slices.SortFunc(people, func(a, b Balance) int {
		switch {
		case a.Person < b.Person:
			return -1
		case a.Person > b.Person:
			return 1
		}
		return 0
	})

	blocks := bestPartition(people)
	var out []Transfer
	for _, blk := range blocks {
		out = append(out, settleBlock(blk)...)
	}
	return out, nil
}

// bestPartition walks the set partitions of people in restricted-growth-string
// order. It returns the first one with the most blocks that each sum to zero.
func bestPartition(people []Balance) [][]Balance {
	n := len(people)
	if n == 0 {
		return nil
	}
	rgs := make([]int, n)
	var best []int
	bestBlocks := 0

	var rec func(i, blocks int)
	rec = func(i, blocks int) {
		if i == n {
			if blocks <= bestBlocks {
				return
			}
			sums := make([]Cents, blocks)
			for j, l := range rgs {
				sums[l] += people[j].Net
			}
			for _, s := range sums {
				if s != 0 {
					return
				}
			}
			bestBlocks = blocks
			best = slices.Clone(rgs)
			return
		}
		for l := 0; l <= blocks; l++ {
			rgs[i] = l
			if l == blocks {
				rec(i+1, blocks+1)
			} else {
				rec(i+1, blocks)
			}
		}
	}
	rgs[0] = 0
	rec(1, 1)

	out := make([][]Balance, bestBlocks)
	for j, l := range best {
		out[l] = append(out[l], people[j])
	}
	return out
}

// settleBlock pays off one zero-sum block. The largest debtor pays the
// largest creditor until every net is zero. Ties go to the lower person ID.
// The block is ordered by person ID, so the first of equal nets wins.
func settleBlock(blk []Balance) []Transfer {
	nets := make([]Cents, len(blk))
	for i, x := range blk {
		nets[i] = x.Net
	}
	var out []Transfer
	for {
		d, c := -1, -1
		for i, v := range nets {
			if v < 0 && (d < 0 || v < nets[d]) {
				d = i
			}
			if v > 0 && (c < 0 || v > nets[c]) {
				c = i
			}
		}
		if d < 0 || c < 0 {
			return out
		}
		amt := min(-nets[d], nets[c])
		out = append(out, Transfer{From: blk[d].Person, To: blk[c].Person, Amount: amt})
		nets[d] += amt
		nets[c] -= amt
	}
}
