package accounts

import (
	"context"
	"fmt"
	"time"

	"github.com/ReignBock/myfi/internal/money"
)

// DepositDetails is the deposit into a savings account as someone who sees that account
// reads it. FromAccountID is nil and FromName empty when they do not see the account it
// comes from. Reason is why it counts nothing (DepositNoFinanceDays and the others), ""
// when it counts. Only then do Arrived, the money in that counts, and Left, Done and Ticked,
// as in DepositStep, say where the current period is.
type DepositDetails struct {
	Amount        money.Cents
	FromAccountID *int64
	FromName      string
	Person        money.PersonID
	PersonName    string
	Reason        string
	Arrived, Left money.Cents
	Done, Ticked  bool
}

// depositDetails returns the deposit into a savings account as the actor, who sees that
// account, reads it, or nil without one.
func depositDetails(ctx context.Context, q querier, actor money.PersonID, accountID int64, today time.Time) (*DepositDetails, error) {
	d, err := depositStateOf(ctx, q, accountID, today)
	if err != nil || d == nil {
		return nil, err
	}
	out := &DepositDetails{Amount: d.Amount, Person: d.Person, Reason: d.stopped}
	if d.stopped == "" {
		out.Arrived, out.Left, out.Ticked = d.Arrived, d.allocated(), d.Ticked
		out.Done = out.Left == 0
	}
	var seen bool
	var name string
	if err := q.QueryRow(ctx, `select p.display_name, `+seenAccount("$1")+`, coalesce(a.display_name, a.name)
		from people p, accounts a where p.id = $2 and a.id = $3`, int64(actor), int64(d.Person), d.FromAccountID).
		Scan(&out.PersonName, &seen, &name); err != nil {
		return nil, fmt.Errorf("read the names of the savings deposit of account %d: %w", accountID, err)
	}
	if seen {
		out.FromAccountID, out.FromName = &d.FromAccountID, name
	}
	return out, nil
}
