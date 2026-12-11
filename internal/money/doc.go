// Package money does bill math in integer cents. It uses no floating point.
//
// Amounts are Cents. A person's part of a bill is a Portion in basis points,
// where 10000 is 100%. The portions of one bill add up to exactly 10000.
//
// Split divides a bill by this rule. Each person first gets the whole cents
// of amount times their portion, rounded down. The cents left over go one
// each to the people with the largest discarded fraction. When two fractions
// tie, the lower person ID gets the cent. The shares always add up to the
// amount, and the order of the input does not matter.
//
// Example, named odd_cent in the tests: 1001 cents split 50% and 50% between
// person 1 and person 2. Each gets 500 cents, with 1 cent left over. Both
// discarded fractions are equal, so person 1 gets the cent: 501 and 500.
package money
