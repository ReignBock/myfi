package accounts

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
)

// PayoffAccount is the savings account that pays off a 0% promotion. Chosen is
// false for the only savings account there is, which nobody had to choose.
type PayoffAccount struct {
	ID     int64
	Name   string
	Chosen bool
}

// payoffChoice is what is stored about the payoff account of a promotion: a promotion
// account, or a promotion inside a card. exists is false for a promotion account
// without details, and for a promotion that is not on the card.
type payoffChoice struct {
	owner          money.PersonID
	kind, currency string
	exists         bool
	name           string // of a promotion inside a card
	account        *int64
}

func readPayoffChoice(ctx context.Context, q querier, accountID int64, promotionID *int64) (payoffChoice, error) {
	sql := `select a.owner_id, a.kind, a.currency, d.account_id is not null, '', d.payoff_account_id
		from accounts a left join account_details d on d.account_id = a.id where a.id = $1 and a.removed_at is null`
	args := []any{accountID}
	if promotionID != nil {
		sql = `select a.owner_id, a.kind, a.currency, p.id is not null, coalesce(p.name, ''), p.payoff_account_id
			from accounts a left join promotions p on p.account_id = a.id and p.id = $2 where a.id = $1 and a.removed_at is null`
		args = append(args, *promotionID)
	}
	var c payoffChoice
	var owner int64
	err := q.QueryRow(ctx, sql, args...).Scan(&owner, &c.kind, &c.currency, &c.exists, &c.name, &c.account)
	if errors.Is(err, pgx.ErrNoRows) {
		return payoffChoice{}, ErrNotFound
	}
	if err != nil {
		return payoffChoice{}, fmt.Errorf("read the payoff account of account %d: %w", accountID, err)
	}
	c.owner = money.PersonID(owner)
	return c, nil
}

// payoffAccounts lists the accounts that can pay off the promotions of a person: the
// savings accounts in US dollars, not hidden, that the person sees.
func payoffAccounts(ctx context.Context, q querier, owner money.PersonID) ([]PayoffAccount, error) {
	rows, err := q.Query(ctx, `select a.id, coalesce(a.display_name, a.name) from accounts a
		where a.kind = $2 and a.currency = $3 and not a.hidden and `+seenAccount("$1")+` order by a.id`, int64(owner), KindSavings, usd)
	if err != nil {
		return nil, fmt.Errorf("list payoff accounts: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (PayoffAccount, error) {
		var a PayoffAccount
		err := r.Scan(&a.ID, &a.Name)
		return a, err
	})
	if err != nil {
		return nil, fmt.Errorf("list payoff accounts: %w", err)
	}
	return out, nil
}

// payoffAccountOf resolves the payoff account of a promotion for every viewer alike:
// whether a viewer may see it is for the caller to check. It is nil without one; pick
// is true when the owner of the promotion has two or more to choose from. promotionID is
// nil for a promotion account. A promotion in another currency than US dollars has none.
func payoffAccountOf(ctx context.Context, q querier, accountID int64, promotionID *int64) (acct *PayoffAccount, pick bool, err error) {
	chosen, from, err := payoffOptions(ctx, q, accountID, promotionID)
	if err != nil {
		return nil, false, err
	}
	acct, pick = resolvePayoff(chosen, from)
	return acct, pick, nil
}

// payoffOptions returns the chosen account of a promotion, nil without one, and the accounts
// that can pay it off, none for a promotion that takes no part.
func payoffOptions(ctx context.Context, q querier, accountID int64, promotionID *int64) (chosen *int64, from []PayoffAccount, err error) {
	c, err := readPayoffChoice(ctx, q, accountID, promotionID)
	if errors.Is(err, ErrNotFound) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if !c.exists || c.currency != usd || promotionID == nil && c.kind != KindPromotion {
		return nil, nil, nil
	}
	from, err = payoffAccounts(ctx, q, c.owner)
	return c.account, from, err
}

// payoffAccountFor returns what the actor, with rights have on the promotion's account, may
// know of its payoff account. An account that the actor does not see reads the same as none.
// pick is true when the promotion waits for a choice that the actor can make: with edit
// rights, and two or more accounts to choose from that they see.
func payoffAccountFor(ctx context.Context, q querier, actor money.PersonID, have Rights, accountID int64, promotionID *int64) (acct *PayoffAccount, pick bool, err error) {
	chosen, from, err := payoffOptions(ctx, q, accountID, promotionID)
	if err != nil {
		return nil, false, err
	}
	seen, err := payoffAccounts(ctx, q, actor)
	if err != nil {
		return nil, false, err
	}
	sees := func(a PayoffAccount) bool {
		return slices.ContainsFunc(seen, func(b PayoffAccount) bool { return b.ID == a.ID })
	}
	acct, pick = resolvePayoff(chosen, from)
	if acct != nil && !sees(*acct) {
		acct = nil
	}
	choices := 0
	for _, a := range from {
		if sees(a) {
			choices++
		}
	}
	return acct, pick && have.atLeast(RightsEdit) && choices > 1, nil
}

// resolvePayoff picks the payoff account of a promotion among from, the accounts that can
// pay it off: the chosen one, else the only one. pick is as in payoffAccountOf.
func resolvePayoff(chosen *int64, from []PayoffAccount) (acct *PayoffAccount, pick bool) {
	if chosen != nil {
		if i := slices.IndexFunc(from, func(a PayoffAccount) bool { return a.ID == *chosen }); i >= 0 {
			a := from[i]
			a.Chosen = true
			return &a, false
		}
	}
	if len(from) == 1 {
		a := from[0]
		return &a, false
	}
	return nil, len(from) > 1
}

// payoffAccountRecord is a choice of payoff account as account history stores it. ID
// and Name are those of a promotion inside a card.
type payoffAccountRecord struct {
	ID              *int64 `json:"id,omitempty"`
	Name            string `json:"name,omitempty"`
	PayoffAccountID *int64 `json:"payoffAccountId"`
}

// SetPayoffAccount chooses the savings account that pays off a promotion, or takes the
// choice back when payoffAccountID is nil. promotionID is nil for a promotion account. It
// needs edit rights on the promotion's account. Both the actor and the owner of the
// promotion must see the savings account, which is in US dollars and not hidden. The
// same choice again writes nothing.
func (s *Service) SetPayoffAccount(ctx context.Context, actor money.PersonID, accountID int64, promotionID, payoffAccountID *int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		ids := []int64{accountID}
		if payoffAccountID != nil {
			ids = append(ids, *payoffAccountID)
		}
		if err := lockAccounts(ctx, tx, ids...); err != nil {
			return err
		}
		return inAccount(ctx, tx, actor, accountID, RightsEdit, func(tx pgx.Tx, _ Rights) error {
			c, err := readPayoffChoice(ctx, tx, accountID, promotionID)
			if err != nil {
				return err
			}
			if promotionID != nil && !c.exists {
				return ErrNotFound
			}
			if promotionID == nil && c.kind != KindPromotion || c.currency != usd {
				return &ConflictError{Reason: "Only a promotion in US dollars has a payoff account."}
			}
			if !c.exists {
				return &ConflictError{Reason: "Enter the promotion's details first."}
			}
			if payoffAccountID != nil {
				if err := checkPayoffAccount(ctx, tx, actor, c.owner, *payoffAccountID); err != nil {
					return err
				}
			}
			if money.Same(c.account, payoffAccountID) {
				return nil
			}
			if promotionID == nil {
				_, err = tx.Exec(ctx, `update account_details set payoff_account_id = $2 where account_id = $1`, accountID, payoffAccountID)
			} else {
				_, err = tx.Exec(ctx, `update promotions set payoff_account_id = $2 where id = $1`, *promotionID, payoffAccountID)
			}
			if err != nil {
				return fmt.Errorf("store the payoff account: %w", err)
			}
			return record(ctx, tx, accountID, &actor, ActionPayoffAccount,
				payoffAccountRecord{promotionID, c.name, c.account}, payoffAccountRecord{promotionID, c.name, payoffAccountID})
		})
	})
}

// checkPayoffAccount checks that an account can pay off a promotion of owner, chosen by
// actor. Every refusal is the same ValidationError, so it tells nothing of an account
// that the actor does not see.
func checkPayoffAccount(ctx context.Context, q querier, actor, owner money.PersonID, accountID int64) error {
	bad := &ValidationError{Field: "payoffAccountId",
		Message: "Choose a savings account in US dollars that is not hidden and that you and the promotion's owner can see."}
	if _, err := rightsOn(ctx, q, actor, accountID); errors.Is(err, ErrNotFound) {
		return bad
	} else if err != nil {
		return err
	}
	from, err := payoffAccounts(ctx, q, owner)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(from, func(a PayoffAccount) bool { return a.ID == accountID }) {
		return bad
	}
	return nil
}
