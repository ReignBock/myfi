package money

import "slices"

// ValidatePortions reports ErrPortions unless p has at least one portion,
// each portion is 0 to Whole, no person appears twice, and the portions add
// up to Whole.
func ValidatePortions(p []Portion) error {
	if len(p) == 0 {
		return ErrPortions
	}
	seen := make(map[PersonID]struct{}, len(p))
	var sum int64
	for _, x := range p {
		if x.BP < 0 || x.BP > Whole {
			return ErrPortions
		}
		if _, dup := seen[x.Person]; dup {
			return ErrPortions
		}
		seen[x.Person] = struct{}{}
		sum += int64(x.BP)
	}
	if sum != int64(Whole) {
		return ErrPortions
	}
	return nil
}

// Split divides amount among the portions and returns the shares ordered by
// person ID. The shares always add up to amount. The input slice is not
// changed. See the package comment for the leftover-cent rule.
func Split(amount Cents, p []Portion) ([]Share, error) {
	if amount < 1 || amount > MaxBillCents {
		return nil, ErrAmount
	}
	if err := ValidatePortions(p); err != nil {
		return nil, err
	}

	// amount is at most about 1e11 and bp at most 1e4, so the product fits
	// in int64 with room to spare.
	type entry struct {
		person PersonID
		amount Cents
		rem    int64
	}
	entries := make([]entry, len(p))
	var given Cents
	for i, x := range p {
		num := int64(amount) * int64(x.BP)
		entries[i] = entry{
			person: x.Person,
			amount: Cents(num / int64(Whole)),
			rem:    num % int64(Whole),
		}
		given += entries[i].amount
	}
	slices.SortFunc(entries, func(a, b entry) int {
		switch {
		case a.person < b.person:
			return -1
		case a.person > b.person:
			return 1
		}
		return 0
	})

	// Each remainder is below Whole, so the leftover is less than len(p).
	leftover := int(amount - given)
	order := make([]int, len(entries))
	for i := range order {
		order[i] = i
	}
	// Entries are sorted by person, so a stable sort on remainder keeps ties
	// in lower-person-first order.
	slices.SortStableFunc(order, func(a, b int) int {
		switch {
		case entries[a].rem > entries[b].rem:
			return -1
		case entries[a].rem < entries[b].rem:
			return 1
		}
		return 0
	})
	for _, i := range order[:leftover] {
		entries[i].amount++
	}

	shares := make([]Share, len(entries))
	for i, e := range entries {
		shares[i] = Share{Person: e.person, Amount: e.amount}
	}
	return shares, nil
}
