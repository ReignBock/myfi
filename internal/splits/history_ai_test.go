package splits_test

import (
	"testing"

	"github.com/ReignBock/myfi/internal/origin"
)

func TestRecordMarksAI(t *testing.T) {
	b := newBillGroup(t)
	b.create(t, b.input(t, "2026-11-01"))
	if _, err := b.f.svc.CreateBill(origin.WithAI(b.f.ctx), b.jordan, b.group.ID, b.input(t, "2026-11-02")); err != nil {
		t.Fatal(err)
	}
	var plain, ai int
	if err := b.f.db.QueryRow(b.f.ctx, `select count(*) filter (where not via_ai), count(*) filter (where via_ai)
		from history where kind = 'bill.created'`).Scan(&plain, &ai); err != nil {
		t.Fatal(err)
	}
	if plain != 1 || ai != 1 {
		t.Fatalf("bill.created rows: %d plain, %d AI; want 1 and 1", plain, ai)
	}
}
