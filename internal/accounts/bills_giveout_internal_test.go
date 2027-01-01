package accounts

import (
	"errors"
	"maps"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/money"
)

// TestLinkedPaymentGoesByDate: a payment that is linked late takes the due date of its day
// from a later part payment of another person, which goes to the next due date. When that
// would leave the other person with less, the link is refused. The board it starts from
// stays as it is.
func TestLinkedPaymentGoesByDate(t *testing.T) {
	t.Parallel()
	const jordan, casey, october, november = 1, 2, 1, 2
	on := func(month time.Month, day int) time.Time { return time.Date(2026, month, day, 0, 0, 0, 0, time.UTC) }
	due := func(id int64, month time.Month, amount money.Cents) splitDue {
		d := splitDue{covered: true, start: on(month, 1)}
		d.ID, d.Expected, d.share.amount = id, &amount, amount
		return d
	}
	pay := func(id, payer, dueID int64, day time.Time, amount money.Cents) accountPayment {
		return accountPayment{payer: payer, inGroup: true, paymentLink: paymentLink{id: id, on: day, amount: amount, dueID: dueID}}
	}
	for name, c := range map[string]struct {
		dues []splitDue
		want placed // nil when the link is refused
	}{
		"room for both":            {[]splitDue{due(october, time.October, 10000), due(november, time.November, 10000)}, placed{10: 0, 11: 1}},
		"nowhere else for Casey's": {[]splitDue{due(october, time.October, 10000)}, nil},
	} {
		p := accountPlan{dues: c.dues}
		pays := []accountPayment{pay(10, jordan, 0, on(time.October, 5), 10000), pay(11, casey, october, on(time.November, 4), 5000)}
		board, got, err := p.giveAll(pays, change{added: 10})
		var refused *ConflictError
		if errors.As(err, &refused) != (c.want == nil) || !maps.Equal(got, c.want) {
			t.Errorf("%s: %v, %v, want %v", name, got, err, c.want)
		}
		if p.dues[0].links != 0 || p.dues[0].paid != 0 {
			t.Errorf("%s: the board given changed: %+v", name, p.dues[0])
		}
		if c.want != nil && (board.dues[0].paid != 10000 || board.dues[1].paid != 5000) {
			t.Errorf("%s: October has %d and November %d", name, board.dues[0].paid, board.dues[1].paid)
		}
	}
}
