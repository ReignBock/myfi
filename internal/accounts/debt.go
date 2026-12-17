package accounts

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/financeday"
	"github.com/ReignBock/myfi/internal/money"
)

// The kinds of a debt item.
const (
	DebtCard          = "card"
	DebtLoan          = "loan"
	DebtPromotion     = "promotion"
	DebtCardPromotion = "cardPromotion"
)

// criticalMonths is how close a 0% promotion's end date makes it critical
// debt.
const criticalMonths = 3

// DebtItem is one row of a debt group: a card, a loan, a 0% promotion
// account, or a 0% promotion inside a card (PromotionID set, AccountID the
// card's). Name is the account's shown name, or "<promotion> on <card>".
// Owed is what it owes today, positive, 0 when in credit; a card's row owes
// what it owes outside its promotions, never below 0. Known is false when a
// promotion's amount is not known; Owed is then 0. Predicted is true when a
// predicted amount is part of Owed. EndOn is a promotion's end date, nil for
// a card, a loan, or a promotion account without one.
type DebtItem struct {
	AccountID   int64
	PromotionID *int64
	Name        string
	Kind        string
	Owed        money.Cents
	Known       bool
	Predicted   bool
	EndOn       *time.Time
	Currency    string
	Rights      Rights
	OwnerName   string
}

// DebtGroup is one debt card on the overview. Total is what its US dollar
// items owe. Predicted is true when a predicted amount is part of Total, or
// a US dollar promotion's amount is not known.
type DebtGroup struct {
	Total     money.Cents
	Predicted bool
	Items     []DebtItem
}

func (g *DebtGroup) add(d DebtItem) {
	g.Items = append(g.Items, d)
	if d.Currency != usd {
		return
	}
	g.Total += d.Owed
	g.Predicted = g.Predicted || (d.Predicted && d.Owed > 0) || !d.Known
}

// isCritical reports whether a promotion ending on end is critical debt today:
// its end date is within criticalMonths calendar months, or has passed.
func isCritical(end, today time.Time) bool {
	return !today.Before(end.AddDate(0, -criticalMonths, 0))
}

// debtGroups splits the cards, loans and 0% promotions in accts, in their
// order, into critical and long term debt. Cards and promotions ending within
// criticalMonths are critical; loans, later promotions and promotion
// accounts without an end date are long term. A card's promotions follow it
// in their own group, by end date, then ID, and come off its row as their
// plans give what they owe today. A promotion account owes its balance.
func (s *Service) debtGroups(ctx context.Context, tx pgx.Tx, accts []Account, days financeday.Days, today time.Time) (crit, longTerm DebtGroup, err error) {
	crit, longTerm = DebtGroup{Items: []DebtItem{}}, DebtGroup{Items: []DebtItem{}}
	place := func(d DebtItem) {
		if d.Kind == DebtCard || (d.EndOn != nil && isCritical(*d.EndOn, today)) {
			crit.add(d)
		} else {
			longTerm.add(d)
		}
	}
	for _, a := range accts {
		if a.Kind != KindCard && a.Kind != KindLoan && a.Kind != KindPromotion {
			continue
		}
		row := DebtItem{AccountID: a.ID, Name: a.ShownName(), Kind: a.Kind, Owed: owedOf(a.Balance), Known: true,
			Predicted: a.Predicted, Currency: a.Currency, Rights: a.Rights, OwnerName: a.OwnerName}
		switch a.Kind {
		case KindPromotion:
			det, err := readDetails(ctx, tx, a.ID)
			if err != nil {
				return DebtGroup{}, DebtGroup{}, err
			}
			if det != nil && det.PromoEndOn != nil {
				end := *det.PromoEndOn
				row.EndOn = &end
			}
			place(row)
		case KindCard:
			plans, err := readPlans(ctx, tx, dueAccountOf(a, s.loc), days, today)
			if err != nil {
				return DebtGroup{}, DebtGroup{}, err
			}
			slices.SortStableFunc(plans, func(x, y PromoPlan) int {
				if c := x.EndOn.Compare(y.EndOn); c != 0 {
					return c
				}
				return cmp.Compare(*x.PromotionID, *y.PromotionID)
			})
			promos := make([]DebtItem, 0, len(plans))
			for _, p := range plans {
				end, id := p.EndOn, *p.PromotionID
				promos = append(promos, DebtItem{AccountID: a.ID, PromotionID: &id, Name: p.Name + " on " + row.Name,
					Kind: DebtCardPromotion, Owed: p.Remaining, Known: !p.AmountUnknown, Predicted: p.RemainingPredicted,
					EndOn: &end, Currency: a.Currency, Rights: a.Rights, OwnerName: a.OwnerName})
				if !p.AmountUnknown {
					row.Owed = max(0, row.Owed-p.Remaining)
					row.Predicted = row.Predicted || (p.RemainingPredicted && p.Remaining > 0)
				}
			}
			place(row)
			for _, p := range promos {
				place(p)
			}
		default:
			place(row)
		}
	}
	return crit, longTerm, nil
}
