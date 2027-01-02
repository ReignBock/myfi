package budget

import (
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/financeday"
	"github.com/ReignBock/myfi/internal/money"
)

func checkPoint(t *testing.T, what string, got Point, on time.Time, balance money.Cents, cause string) {
	t.Helper()
	if !got.On.Equal(on) || got.Balance != balance || got.Cause != cause {
		t.Fatalf("%s = %v %d %q, want %v %d %q", what,
			got.On.Format(time.DateOnly), got.Balance, got.Cause, on.Format(time.DateOnly), balance, cause)
	}
}

// TestLookAheadLowestPointAndCause builds the items the way the finance day
// does: start $1,000 in checking, pay $500 on the 1st and 15th, car insurance
// $1,200 every August 2, and a $700 spending amount on the first day of each
// period (finance day on the 1st).
func TestLookAheadLowestPointAndCause(t *testing.T) {
	from := date(2027, time.July, 1)
	const days = 365
	last := from.AddDate(0, 0, days-1)
	d := financeday.Days{1}

	var items []Item
	pay := Schedule{Kind: Semimonthly, Day1: 1, Day2: 15, Start: date(2027, time.January, 1)}
	for _, on := range pay.Dates(from, last) {
		items = append(items, Item{AccountID: checking, On: on, Amount: 50000, Label: "pay", Expected: true})
	}
	for _, on := range Repeat(date(2027, time.August, 2), Yearly, from, last) {
		items = append(items, Item{AccountID: checking, On: on, Amount: -120000, Label: "car insurance", Expected: true})
	}
	p, _ := PeriodOf(from, d)
	for ; !p.Start.After(last); p, _ = PeriodOf(p.End.AddDate(0, 0, 1), d) {
		items = append(items, Item{AccountID: checking, On: p.Start, Amount: -70000, Label: "spending amount"})
	}

	got := LookAhead(map[int64]money.Cents{checking: 100000}, items, from, days)

	if len(got.Points) != days {
		t.Fatalf("len(Points) = %d, want %d", len(got.Points), days)
	}
	checkPoint(t, "first point", got.Points[0], from, 80000, "spending amount")
	checkPoint(t, "July 15", got.Points[14], date(2027, time.July, 15), 130000, "")
	checkPoint(t, "August 1", got.Points[31], date(2027, time.August, 1), 110000, "spending amount")
	checkPoint(t, "last point", got.Points[days-1], date(2028, time.June, 29), 340000, "")
	checkPoint(t, "Lowest", got.Lowest, date(2027, time.August, 2), -10000, "car insurance")
	checkPoint(t, "checking lowest", got.LowestByAccount[checking], date(2027, time.August, 2), -10000, "car insurance")
	if n := len(got.ByAccount[checking]); n != days {
		t.Fatalf("len(ByAccount[checking]) = %d, want %d", n, days)
	}
}

func TestLookAheadTiesTakeEarliest(t *testing.T) {
	from := date(2027, time.March, 1)
	items := []Item{
		{AccountID: checking, On: date(2027, time.March, 3), Amount: -3000, Label: "phone"},
		{AccountID: checking, On: date(2027, time.March, 3), Amount: -2000, Label: "water"},
		{AccountID: checking, On: date(2027, time.March, 4), Amount: 5000, Label: "refund"},
		{AccountID: checking, On: date(2027, time.March, 6), Amount: -5000, Label: "gym"},
	}
	got := LookAhead(map[int64]money.Cents{checking: 10000}, items, from, 10)
	checkPoint(t, "Lowest", got.Lowest, date(2027, time.March, 3), 5000, "phone")
	checkPoint(t, "March 6", got.Points[5], date(2027, time.March, 6), 5000, "gym")
}

// On a day with two subtractions of the same size, the first listed is the
// cause.
func TestLookAheadCauseTieTakesFirstListed(t *testing.T) {
	from := date(2027, time.March, 1)
	items := []Item{
		{AccountID: checking, On: from, Amount: -3000, Label: "phone"},
		{AccountID: checking, On: from, Amount: -3000, Label: "internet"},
	}
	got := LookAhead(map[int64]money.Cents{checking: 10000}, items, from, 3)
	checkPoint(t, "Lowest", got.Lowest, from, 4000, "phone")
}

func TestLookAheadWithoutSubtractions(t *testing.T) {
	from := date(2027, time.March, 1)
	items := []Item{{AccountID: checking, On: date(2027, time.March, 2), Amount: 5000, Label: "pay"}}
	got := LookAhead(map[int64]money.Cents{checking: 10000}, items, from, 3)
	checkPoint(t, "Lowest", got.Lowest, from, 10000, "")
}

// Each account gets its own line and lowest point. The combined line can look
// fine while one account runs short.
func TestLookAheadByAccount(t *testing.T) {
	from := date(2027, time.March, 1)
	start := map[int64]money.Cents{checking: 50000, savings: 200000}
	items := []Item{
		{AccountID: checking, On: date(2027, time.March, 2), Amount: -80000, Label: "rent"},
		{AccountID: savings, On: date(2027, time.March, 2), Amount: -10000, Label: "dentist"},
		{AccountID: checking, On: date(2027, time.March, 3), Amount: 60000, Label: "pay"},
		{AccountID: savings, On: date(2027, time.March, 4), Amount: -150000, Label: "car repair"},
	}
	got := LookAhead(start, items, from, 5)

	checkPoint(t, "Lowest", got.Lowest, date(2027, time.March, 4), 70000, "car repair")
	checkPoint(t, "checking lowest", got.LowestByAccount[checking], date(2027, time.March, 2), -30000, "rent")
	checkPoint(t, "savings lowest", got.LowestByAccount[savings], date(2027, time.March, 4), 40000, "car repair")
	checkPoint(t, "combined March 2", got.Points[1], date(2027, time.March, 2), 160000, "rent")
	checkPoint(t, "savings March 2", got.ByAccount[savings][1], date(2027, time.March, 2), 190000, "dentist")
}

// An item dated before the first day, such as an overdue expected
// transaction, applies on the first day. An item after the last day is left
// out.
func TestLookAheadOverdueOnFirstDayAndLaterLeftOut(t *testing.T) {
	from := date(2027, time.March, 1)
	items := []Item{
		{AccountID: checking, On: date(2027, time.February, 20), Amount: -2500, Label: "plumber", Expected: true},
		{AccountID: checking, On: date(2027, time.March, 4), Amount: -9900, Label: "after the end"},
	}
	got := LookAhead(map[int64]money.Cents{checking: 10000}, items, from, 3)
	checkPoint(t, "first point", got.Points[0], from, 7500, "plumber")
	checkPoint(t, "last point", got.Points[2], date(2027, time.March, 3), 7500, "")
}

// An account with items but no start balance starts at zero.
func TestLookAheadAccountWithoutStart(t *testing.T) {
	from := date(2027, time.March, 1)
	items := []Item{{AccountID: savings, On: from, Amount: -1000, Label: "fee"}}
	got := LookAhead(map[int64]money.Cents{checking: 10000}, items, from, 2)
	checkPoint(t, "savings lowest", got.LowestByAccount[savings], from, -1000, "fee")
	checkPoint(t, "checking lowest", got.LowestByAccount[checking], from, 10000, "")
	checkPoint(t, "Lowest", got.Lowest, from, 9000, "fee")
}

// A balance that includes an expected or predicted item carries the same
// label from that day on, on the combined line and on the item's account
// line only (Global Constraint: every expected or predicted value is
// labeled). The lowest point keeps the labels of its day.
func TestLookAheadLabelsExpectedAndPredicted(t *testing.T) {
	from := date(2027, time.March, 1)
	start := map[int64]money.Cents{checking: 50000, savings: 20000}
	items := []Item{
		{AccountID: checking, On: date(2027, time.March, 2), Amount: 10000, Label: "pay", Expected: true},
		{AccountID: savings, On: date(2027, time.March, 3), Amount: -30000, Label: "card", Predicted: true},
	}
	got := LookAhead(start, items, from, 4)

	type flags struct{ expected, predicted bool }
	of := func(p Point) flags { return flags{p.Expected, p.Predicted} }
	want := []flags{{}, {true, false}, {true, true}, {true, true}}
	for i, p := range got.Points {
		if of(p) != want[i] {
			t.Fatalf("combined point %d = %+v, want %+v", i, p, want[i])
		}
	}
	wantChecking := []flags{{}, {true, false}, {true, false}, {true, false}}
	wantSavings := []flags{{}, {}, {false, true}, {false, true}}
	for i := range 4 {
		if of(got.ByAccount[checking][i]) != wantChecking[i] || of(got.ByAccount[savings][i]) != wantSavings[i] {
			t.Fatalf("day %d: checking %+v, savings %+v", i, got.ByAccount[checking][i], got.ByAccount[savings][i])
		}
	}
	if of(got.Lowest) != (flags{true, true}) || of(got.LowestByAccount[savings]) != (flags{false, true}) {
		t.Fatalf("lowest = %+v, savings lowest = %+v", got.Lowest, got.LowestByAccount[savings])
	}
}

// TestLookAheadMoveInside: a move between two accounts of the look-ahead changes their
// lines, and neither the combined line nor its cause and labels.
func TestLookAheadMoveInside(t *testing.T) {
	from := date(2027, time.March, 1)
	items := []Item{
		{AccountID: checking, On: from, Amount: -3000, Label: "deposit", Expected: true, Inside: true},
		{AccountID: savings, On: from, Amount: 3000, Label: "deposit", Expected: true, Inside: true},
		{AccountID: checking, On: from, Amount: -1000, Label: "phone"},
	}
	got := LookAhead(map[int64]money.Cents{checking: 10000, savings: 500}, items, from, 2)
	checkPoint(t, "combined", got.Lowest, from, 9500, "phone")
	checkPoint(t, "checking", got.LowestByAccount[checking], from, 6000, "deposit")
	checkPoint(t, "savings", got.LowestByAccount[savings], from, 3500, "")
	if got.Points[0].Expected || !got.ByAccount[checking][0].Expected {
		t.Fatalf("expected: combined %+v, checking %+v", got.Points[0], got.ByAccount[checking][0])
	}
}
