package splits_test

import (
	"slices"
	"testing"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

func TestBillsForIncludesFutureRecurringBills(t *testing.T) {
	r := newRecurGroup(t, "2026-12-16")
	f := r.f
	riley := f.person("Riley")

	// In range: an Electric bill on Dec 3 paid by Jordan, 60/40.
	dec3, err := r.svc.CreateBill(f.ctx, r.jordan, r.group.ID, splits.BillInput{BillTypeID: r.electric.ID,
		Payee: "Utility Co", Payer: r.jordan, Date: day(t, "2026-12-03"), Actual: cents(12000)})
	if err != nil {
		t.Fatal(err)
	}
	// Out of range, and deleted.
	if _, err := r.svc.CreateBill(f.ctx, r.jordan, r.group.ID, splits.BillInput{BillTypeID: r.electric.ID,
		Payee: "Utility Co", Payer: r.jordan, Date: day(t, "2026-11-20"), Actual: cents(5000)}); err != nil {
		t.Fatal(err)
	}
	gone, err := r.svc.CreateBill(f.ctx, r.jordan, r.group.ID, splits.BillInput{BillTypeID: r.electric.ID,
		Payee: "Utility Co", Payer: r.jordan, Date: day(t, "2026-12-05"), Actual: cents(7000)})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.svc.DeleteBill(f.ctx, r.jordan, r.group.ID, gone.ID); err != nil {
		t.Fatal(err)
	}
	// A group Casey is not in.
	other := f.house(r.jordan, riley)
	otherType := r.f.billType(other.ID, "Water", map[money.PersonID]int{r.jordan: 5000, riley: 5000})
	if _, err := r.svc.CreateBill(f.ctx, r.jordan, other.ID, splits.BillInput{BillTypeID: otherType,
		Payee: "Water Co", Payer: r.jordan, Date: day(t, "2026-12-04"), Actual: cents(4000)}); err != nil {
		t.Fatal(err)
	}
	// Rent from January: none is made yet, so January and February come
	// from the recurring bill.
	rent := r.createRecurring(t, splits.RecurringInput{BillTypeID: r.electric.ID, Payee: "Landlord", Payer: r.jordan,
		Expected: 90000, DayOfMonth: 31, StartMonth: month(t, "2027-01")})

	got, err := r.svc.BillsFor(f.ctx, r.casey, day(t, "2026-12-01"), day(t, "2027-02-28"))
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		id       int64
		date     string
		payee    string
		payer    money.PersonID
		expected bool
		shares   []money.Share
	}
	var rows []row
	for _, b := range got {
		rows = append(rows, row{b.ID, b.Date.Format("2006-01-02"), b.Payee, b.Payer, b.Expected != nil, b.Shares})
		if b.ID == 0 && (b.RecurringBillID == nil || *b.RecurringBillID != rent.ID) {
			t.Fatalf("future bill %+v does not name its recurring bill", b)
		}
	}
	want := []row{
		{dec3.ID, "2026-12-03", "Utility Co", r.jordan, false, []money.Share{{Person: r.jordan, Amount: 7200}, {Person: r.casey, Amount: 4800}}},
		{0, "2027-01-31", "Landlord", r.jordan, true, []money.Share{{Person: r.jordan, Amount: 54000}, {Person: r.casey, Amount: 36000}}},
		{0, "2027-02-28", "Landlord", r.jordan, true, []money.Share{{Person: r.jordan, Amount: 54000}, {Person: r.casey, Amount: 36000}}},
	}
	if !slices.EqualFunc(rows, want, func(a, b row) bool {
		return a.id == b.id && a.date == b.date && a.payee == b.payee && a.payer == b.payer && a.expected == b.expected &&
			slices.Equal(a.shares, b.shares)
	}) {
		t.Fatalf("bills for Casey = %+v, want %+v", rows, want)
	}

	// Once January's bill is made, it comes from the table, not twice.
	r.setNow(t, "2027-01-02")
	r.generate(t)
	got, err = r.svc.BillsFor(f.ctx, r.casey, day(t, "2027-01-01"), day(t, "2027-02-28"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID == 0 || got[1].ID != 0 {
		t.Fatalf("after January is made = %+v, want the made bill then February", got)
	}

	// Riley, in the other group only, gets only its bill.
	got, err = r.svc.BillsFor(f.ctx, riley, day(t, "2026-12-01"), day(t, "2027-02-28"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Payee != "Water Co" {
		t.Fatalf("bills for Riley = %+v, want only the water bill", got)
	}
}
