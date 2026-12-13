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
//
// Balances totals each person's payments and shares over a set of bills.
// Net is Paid minus Share. A negative Net means the person owes money. A
// positive Net means the person is owed money.
//
// FewestTransfers settles the nets with the fewest payments. It looks only at
// people with a non-zero Net, ordered by person ID, and accepts at most 8 of
// them. It lists every way to split those people into groups. People are
// taken in person-ID order. The groupings are listed in a fixed order: each
// person joins an earlier group, lowest group first, before starting a new
// one. The first grouping in that order with the most zero-sum groups wins.
// Inside a group, the largest debtor pays the largest creditor until the
// group is at zero. When two people tie, the lower person ID goes first. A
// group of k people needs k-1 payments, so n people in g groups need n-g
// payments, which is the true minimum.
//
// Example: nets of -100, 100, -50, 50 for persons 1 to 4 form two groups.
// Person 1 pays person 2 100 cents, and person 3 pays person 4 50 cents.
//
// MonthlyInterest and PredictBalance estimate a card or loan balance. They
// are estimates, because lenders differ. Monthly interest is the owed amount
// times the annual rate in basis points, divided by 120000, rounded half up
// to a cent. Interest applies to the balance owed after the period's
// payments, and that balance is never below zero. A 0% promotion accrues
// nothing before its end date: the caller passes accrues as false.
package money
