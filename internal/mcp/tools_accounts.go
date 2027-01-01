package mcp

import (
	"context"
	"fmt"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/api"
	"github.com/ReignBock/myfi/internal/money"
)

// detailsIn is a card, loan or promotion's terms. Each kind takes only its
// own fields.
type detailsIn struct {
	DueDay            int    `json:"due_day" jsonschema:"the day of the month a payment is due, 1 to 31, such as 25"`
	Rate              string `json:"rate" jsonschema:"yearly interest rate (APR) in percent, such as 6.49; 0 for a 0% loan"`
	MinPayment        string `json:"min_payment,omitempty" jsonschema:"card: the minimum payment in dollars, such as 35.00; or give min_payment_percent"`
	MinPaymentPercent string `json:"min_payment_percent,omitempty" jsonschema:"card: the minimum payment as a percent of the balance, such as 2"`
	MinPaymentFloor   string `json:"min_payment_floor,omitempty" jsonschema:"card with min_payment_percent: dollars the minimum never goes below, such as 35.00"`
	Payment           string `json:"payment,omitempty" jsonschema:"loan, promotion, or card with card_payment amount: the monthly payment in dollars, such as 334.30"`
	CardPayment       string `json:"card_payment,omitempty" jsonschema:"card: what each payment covers: due_date (the full balance by each due date, the default), finance_day (the full balance on every finance day) or amount (payment each due date). Left out, the card keeps its setting"`
	TermMonths        *int   `json:"term_months,omitempty" jsonschema:"loan: the term in months, such as 60; or give payoff_on"`
	PayoffOn          string `json:"payoff_on,omitempty" jsonschema:"loan: the payoff date, YYYY-MM-DD; or give term_months"`
	PromoEndOn        string `json:"promo_end_on,omitempty" jsonschema:"promotion: the date the promotional rate ends, YYYY-MM-DD"`
	PostPromoRate     string `json:"post_promo_rate,omitempty" jsonschema:"promotion: the yearly rate in percent after the promotion ends, such as 26.99"`
	PurchaseOn        string `json:"purchase_on,omitempty" jsonschema:"promotion: the purchase date, YYYY-MM-DD"`
	Purchase          string `json:"purchase,omitempty" jsonschema:"promotion: the purchase amount in dollars, such as 3000.00"`
	PayoffDays        *int   `json:"payoff_days,omitempty" jsonschema:"promotion: how many days before promo_end_on to pay it off, 1 to 1095; leave it out to pay it off by the end date"`
	Original          string `json:"original,omitempty" jsonschema:"loan: the amount borrowed in dollars, such as 250000.00"`
	FirstPaymentOn    string `json:"first_payment_on,omitempty" jsonschema:"loan: the first payment date, YYYY-MM-DD; the term counts from it"`
	LoanType          string `json:"loan_type,omitempty" jsonschema:"loan: mortgage, auto, student, personal or other; only a mortgage offers escrow in the app. Left out, the loan keeps its type"`
	PaidFromAccountID *int64 `json:"paid_from_account_id,omitempty" jsonschema:"the checking or savings account the payments come from, one you can edit; leaving it out clears it, except one you cannot see"`
	PaidFromClear     bool   `json:"paid_from_clear,omitempty" jsonschema:"the account's owner, with paid_from_account_id left out: true also clears a paying account you cannot see"`
}

// details reads d. A refused value names its argument under prefix.
func (d detailsIn) details(prefix string) (accounts.Details, error) {
	out := accounts.Details{DueDay: d.DueDay, TermMonths: d.TermMonths, PaidFromAccountID: d.PaidFromAccountID,
		PaidFromClear: d.PaidFromClear, CardPayment: d.CardPayment}
	var err error
	if out.RateBP, err = percentArg(prefix+"rate", d.Rate); err != nil {
		return accounts.Details{}, err
	}
	if out.MinPaymentCents, err = optDollarsArg(prefix+"min_payment", d.MinPayment); err != nil {
		return accounts.Details{}, err
	}
	minPercent, err := optPercentArg(prefix+"min_payment_percent", d.MinPaymentPercent)
	if err != nil {
		return accounts.Details{}, err
	}
	if minPercent != nil {
		bp := money.BasisPoints(*minPercent)
		out.MinPaymentBP = &bp
	}
	if out.MinPaymentFloorCents, err = optDollarsArg(prefix+"min_payment_floor", d.MinPaymentFloor); err != nil {
		return accounts.Details{}, err
	}
	if out.PaymentCents, err = optDollarsArg(prefix+"payment", d.Payment); err != nil {
		return accounts.Details{}, err
	}
	if out.PayoffOn, err = optDateArg(prefix+"payoff_on", d.PayoffOn); err != nil {
		return accounts.Details{}, err
	}
	if out.PromoEndOn, err = optDateArg(prefix+"promo_end_on", d.PromoEndOn); err != nil {
		return accounts.Details{}, err
	}
	if out.PostPromoRateBP, err = optPercentArg(prefix+"post_promo_rate", d.PostPromoRate); err != nil {
		return accounts.Details{}, err
	}
	if out.PurchaseOn, err = optDateArg(prefix+"purchase_on", d.PurchaseOn); err != nil {
		return accounts.Details{}, err
	}
	if out.PurchaseCents, err = optDollarsArg(prefix+"purchase", d.Purchase); err != nil {
		return accounts.Details{}, err
	}
	out.PayoffDays = d.PayoffDays
	if out.OriginalCents, err = optDollarsArg(prefix+"original", d.Original); err != nil {
		return accounts.Details{}, err
	}
	if out.FirstPaymentOn, err = optDateArg(prefix+"first_payment_on", d.FirstPaymentOn); err != nil {
		return accounts.Details{}, err
	}
	if d.LoanType != "" {
		out.LoanType = &d.LoanType
	}
	return out, nil
}

// escrowIn is one escrow entry of a loan.
type escrowIn struct {
	FromOn string `json:"from_on" jsonschema:"the first payment date the amount applies to, YYYY-MM-DD"`
	Amount string `json:"amount,omitempty" jsonschema:"set_escrow: dollars of each payment that go to escrow, such as 600.71"`
}

// promotionIn is a 0% promotion inside a card.
type promotionIn struct {
	TransactionID *int64 `json:"transaction_id,omitempty" jsonschema:"a posted charge on the card to make the promotion from; its date, amount and description fill purchase_on, purchase and name, which are then left out"`
	Name          string `json:"name,omitempty" jsonschema:"what was bought, such as Laptop"`
	PurchaseOn    string `json:"purchase_on,omitempty" jsonschema:"the purchase date, YYYY-MM-DD"`
	EndOn         string `json:"end_on" jsonschema:"the date the promotion ends, YYYY-MM-DD"`
	Payment       string `json:"payment" jsonschema:"the monthly payment in dollars, such as 100.00; 0 when the lender takes none until the end"`
	PostPromoRate string `json:"post_promo_rate" jsonschema:"the yearly rate in percent after the promotion ends, such as 29.99"`
	Balance       string `json:"balance" jsonschema:"dollars the promotion still owes, positive, such as 1200.00"`
	Purchase      string `json:"purchase,omitempty" jsonschema:"the purchase amount in dollars, positive, such as 1500.00"`
	PayoffDays    *int   `json:"payoff_days,omitempty" jsonschema:"how many days before end_on to pay it off, 1 to 1095; leave it out to pay it off by the end date"`
}

// input reads p. A refused value names its argument under prefix.
func (p promotionIn) input(prefix string) (accounts.PromotionInput, error) {
	out := accounts.PromotionInput{Name: p.Name, TransactionID: p.TransactionID}
	var err error
	if p.TransactionID == nil || p.PurchaseOn != "" {
		if out.PurchaseOn, err = dateArg(prefix+"purchase_on", p.PurchaseOn); err != nil {
			return accounts.PromotionInput{}, err
		}
	}
	if out.EndOn, err = dateArg(prefix+"end_on", p.EndOn); err != nil {
		return accounts.PromotionInput{}, err
	}
	if out.PaymentCents, err = dollarsArg(prefix+"payment", p.Payment); err != nil {
		return accounts.PromotionInput{}, err
	}
	if out.PostPromoRateBP, err = percentArg(prefix+"post_promo_rate", p.PostPromoRate); err != nil {
		return accounts.PromotionInput{}, err
	}
	if out.Balance, err = dollarsArg(prefix+"balance", p.Balance); err != nil {
		return accounts.PromotionInput{}, err
	}
	if p.TransactionID == nil || p.Purchase != "" {
		if out.PurchaseCents, err = dollarsArg(prefix+"purchase", p.Purchase); err != nil {
			return accounts.PromotionInput{}, err
		}
	}
	out.PayoffDays = p.PayoffDays
	return out, nil
}

// promotionUpdateIn changes a promotion's payoff settings.
type promotionUpdateIn struct {
	Name            string `json:"name,omitempty" jsonschema:"a new name for the promotion, 1 to 60 characters"`
	Purchase        string `json:"purchase,omitempty" jsonschema:"the purchase amount in dollars, such as 1500.00"`
	PayoffDays      *int   `json:"payoff_days,omitempty" jsonschema:"how many days before the end date to pay it off, 1 to 1095"`
	ClearPayoffDays bool   `json:"clear_payoff_days,omitempty" jsonschema:"true pays it off by the end date again"`
}

// update reads u. A refused value names its argument under prefix.
func (u promotionUpdateIn) update(prefix string) (accounts.PromotionUpdate, error) {
	out := accounts.PromotionUpdate{PayoffDays: u.PayoffDays, ClearPayoffDays: u.ClearPayoffDays}
	if u.Name != "" {
		out.Name = &u.Name
	}
	var err error
	if out.PurchaseCents, err = optDollarsArg(prefix+"purchase", u.Purchase); err != nil {
		return accounts.PromotionUpdate{}, err
	}
	return out, nil
}

type createAccountIn struct {
	Name            string        `json:"name" jsonschema:"the account's name, such as Car loan"`
	Kind            string        `json:"kind" jsonschema:"checking, savings, card, loan, or promotion (a 0% financing plan of its own)"`
	StartingBalance string        `json:"starting_balance" jsonschema:"the balance in dollars on starting_on, with the bank's sign: negative when owed, such as -8412.00"`
	StartingOn      string        `json:"starting_on" jsonschema:"the date of the starting balance, YYYY-MM-DD"`
	Details         *detailsIn    `json:"details,omitempty" jsonschema:"card, loan or promotion terms"`
	Promotions      []promotionIn `json:"promotions,omitempty" jsonschema:"card only: 0% promotions inside the card"`
}

var createAccountSchema = enumSchema[createAccountIn](map[string][]string{"kind": accountKinds})

var createAccountTool = Tool{Name: "create_account", Ops: []string{"createManualAccount"}, Write: true,
	Register: registerCreateAccount}

func registerCreateAccount(s *sdk.Server, e env, t Tool) {
	writeTool(s, e, t, &sdk.Tool{
		Title:       "Create a manual account",
		InputSchema: createAccountSchema,
		Description: "Creates a manual account, with everything a statement or loan document gives, in one call. " +
			"Before calling, show the person every value you read from the document and ask them to confirm it. " +
			"Fields: name (such as \"Car loan\"); kind: checking, savings, card, loan, or promotion (a 0% financing " +
			"plan of its own); starting_balance: dollars on starting_on with the bank's sign, negative when owed " +
			"(\"-8412.00\"); starting_on: YYYY-MM-DD. " +
			"details, for a card, loan or promotion: due_day (1 to 31, such as 25); rate: yearly percent (\"6.49\", " +
			"\"0\" for 0%). A card adds min_payment (dollars, \"35.00\") or min_payment_percent (\"2\") with an " +
			"optional min_payment_floor (dollars), and optionally card_payment. A loan adds payment (monthly dollars, \"334.30\") and term_months " +
			"(60) or payoff_on (YYYY-MM-DD). A promotion adds payment, promo_end_on (YYYY-MM-DD) and post_promo_rate " +
			"(percent after it ends, \"26.99\"), and optionally purchase_on, purchase (dollars), payoff_days (days " +
			"before promo_end_on to pay it off). myFi estimates back-interest. " +
			"promotions, for a card only: each with name, purchase_on and end_on (YYYY-MM-DD), payment (monthly " +
			"dollars), post_promo_rate (percent), balance (dollars still owed, positive, \"1200.00\") and purchase " +
			"(dollars of the purchase, \"1500.00\"), and optionally payoff_days. " +
			"Amounts are dollar strings, never cents; rates are percent strings. If any part is refused, nothing " +
			"is created and the error names the part, such as promotions[1].end_on.",
		Annotations: adds(),
	}, func(ctx context.Context, in createAccountIn) (accountOut, error) {
		mi := accounts.ManualInput{Name: in.Name, Kind: in.Kind}
		var err error
		if mi.StartingBalance, err = signedDollarsArg("starting_balance", in.StartingBalance); err != nil {
			return accountOut{}, err
		}
		if mi.StartingOn, err = dateArg("starting_on", in.StartingOn); err != nil {
			return accountOut{}, err
		}
		if in.Details != nil {
			d, err := in.Details.details("details.")
			if err != nil {
				return accountOut{}, err
			}
			mi.Details = &d
		}
		for i, p := range in.Promotions {
			pi, err := p.input(fmt.Sprintf("promotions[%d].", i))
			if err != nil {
				return accountOut{}, err
			}
			mi.Promotions = append(mi.Promotions, pi)
		}
		a, err := e.d.Accounts.CreateManual(ctx, e.p.PersonID, mi)
		if err != nil {
			return accountOut{}, err
		}
		return toAccountOut(a), nil
	})
}

type updateAccountIn struct {
	AccountID       int64              `json:"account_id"`
	Action          string             `json:"action" jsonschema:"update, set_details, add_promotion, update_promotion, set_escrow, remove_escrow, or remove"`
	DisplayName     *string            `json:"display_name,omitempty" jsonschema:"update: the name people see; empty clears it"`
	Kind            *string            `json:"kind,omitempty" jsonschema:"update: checking, savings, card, loan, or promotion"`
	LoginLink       *string            `json:"login_link,omitempty" jsonschema:"update: the https address of the bank's login page; empty clears it"`
	Hidden          *bool              `json:"hidden,omitempty" jsonschema:"update: true hides the account from totals"`
	Details         *detailsIn         `json:"details,omitempty" jsonschema:"set_details: the terms, as in create_account"`
	Promotion       *promotionIn       `json:"promotion,omitempty" jsonschema:"add_promotion: the promotion, as in create_account"`
	PromotionID     *int64             `json:"promotion_id,omitempty" jsonschema:"update_promotion: the promotion inside the card, from get_account's promotions"`
	PromotionUpdate *promotionUpdateIn `json:"promotion_update,omitempty" jsonschema:"update_promotion: the changes; a field left out stays as it is"`
	Escrow          *escrowIn          `json:"escrow,omitempty" jsonschema:"set_escrow and remove_escrow: the loan's escrow entry"`
}

type updateAccountOut struct {
	Account          *accountOut   `json:"account,omitempty"`
	Promotion        *promotionOut `json:"promotion,omitempty"`
	PromotionUpdated bool          `json:"promotion_updated,omitempty"`
	DetailsSet       bool          `json:"details_set,omitempty"`
	EscrowSet        bool          `json:"escrow_set,omitempty"`
	EscrowRemoved    bool          `json:"escrow_removed,omitempty"`
	Removed          bool          `json:"removed,omitempty"`
}

var updateAccountActions = actionsOf[updateAccountIn](
	action{"update", "display_name kind login_link hidden"},
	action{"set_details", "details"},
	action{"add_promotion", "promotion"},
	action{"update_promotion", "promotion_id promotion_update"},
	action{"set_escrow", "escrow"},
	action{"remove_escrow", "escrow"},
	action{"remove", ""},
)

var updateAccountSchema = updateAccountActions.schema(map[string][]string{"kind": accountKinds})

var updateAccountTool = Tool{Name: "update_account",
	Ops: []string{"updateAccount", "setAccountDetails", "addPromotion", "updatePromotion", "setEscrow", "removeEscrow",
		"removeAccount"}, Write: true,
	Register: registerUpdateAccount}

func registerUpdateAccount(s *sdk.Server, e env, t Tool) {
	actionTool(s, e, t, &sdk.Tool{
		Title:       "Change an account",
		InputSchema: updateAccountSchema,
		Description: "Changes an account (account_id from overview). action update sets any of display_name, login_link, " +
			"kind and hidden. action set_details replaces a card, loan or promotion's terms with details, as in " +
			"create_account, from the next due date on: past ones keep their date and amount; " +
			"details.paid_from_account_id names the checking or savings account its payments come " +
			"from. action add_promotion adds a 0% promotion to a card, as in create_account; its balance " +
			"is the positive amount still owed and purchase the amount of the purchase. action update_promotion " +
			"changes a promotion inside a card (promotion_id) with promotion_update: any of name, purchase (dollars), " +
			"payoff_days (days before the end date to pay it off), or clear_payoff_days. action set_escrow sets the part of each loan " +
			"payment that goes to escrow, with escrow: from_on (the first payment date it applies to) and amount " +
			"(dollars); an entry on the same date is replaced. action remove_escrow removes the entry from " +
			"escrow.from_on. action remove removes the account and all its data " +
			"from myFi. Amounts are dollar strings such as \"334.30\"; rates are percent strings such as \"6.49\".",
	}, updateAccountActions, func(ctx context.Context, in updateAccountIn) (updateAccountOut, error) {
		me, id := e.p.PersonID, in.AccountID
		switch in.Action {
		case "update":
			a, err := e.d.Accounts.UpdateAccount(ctx, me, id, accounts.AccountUpdate{DisplayName: in.DisplayName,
				Kind: in.Kind, Hidden: in.Hidden, LoginLink: in.LoginLink})
			if err != nil {
				return updateAccountOut{}, err
			}
			out := toAccountOut(a)
			return updateAccountOut{Account: &out}, nil
		case "set_details":
			if in.Details == nil {
				return updateAccountOut{}, toolMessage("details: Give the details to set.")
			}
			d, err := in.Details.details("details.")
			if err != nil {
				return updateAccountOut{}, err
			}
			if d.LoanType == nil {
				// Left out, a loan keeps its type, so changing only the rate
				// does not take away a mortgage's escrow.
				if old, err := e.d.Accounts.Details(ctx, me, id); err == nil && old != nil && old.LoanType != nil {
					d.LoanType = old.LoanType
				}
			}
			if err := e.d.Accounts.SetDetails(ctx, me, id, d); err != nil {
				return updateAccountOut{}, fieldAs(err, under("details."))
			}
			return updateAccountOut{DetailsSet: true}, nil
		case "add_promotion":
			if in.Promotion == nil {
				return updateAccountOut{}, toolMessage("promotion: Give the promotion to add.")
			}
			pi, err := in.Promotion.input("promotion.")
			if err != nil {
				return updateAccountOut{}, err
			}
			p, err := e.d.Accounts.AddPromotion(ctx, me, id, pi)
			if err != nil {
				return updateAccountOut{}, fieldAs(err, under("promotion."))
			}
			out := toPromotionOut(p)
			return updateAccountOut{Promotion: &out}, nil
		case "update_promotion":
			if in.PromotionID == nil {
				return updateAccountOut{}, toolMessage("promotion_id: Give the promotion to change.")
			}
			if in.PromotionUpdate == nil {
				return updateAccountOut{}, toolMessage("promotion_update: Give the changes to make.")
			}
			u, err := in.PromotionUpdate.update("promotion_update.")
			if err != nil {
				return updateAccountOut{}, err
			}
			if err := e.d.Accounts.UpdatePromotion(ctx, me, id, *in.PromotionID, u); err != nil {
				return updateAccountOut{}, fieldAs(err, under("promotion_update."))
			}
			return updateAccountOut{PromotionUpdated: true}, nil
		case "set_escrow", "remove_escrow":
			if in.Escrow == nil {
				return updateAccountOut{}, toolMessage("escrow: Give the escrow entry.")
			}
			from, err := dateArg("escrow.from_on", in.Escrow.FromOn)
			if err != nil {
				return updateAccountOut{}, err
			}
			if in.Action == "remove_escrow" {
				if from.IsZero() {
					return updateAccountOut{}, toolMessage("escrow.from_on: Enter the date the amount starts.")
				}
				if err := e.d.Accounts.RemoveEscrow(ctx, me, id, from); err != nil {
					return updateAccountOut{}, fieldAs(err, under("escrow."))
				}
				return updateAccountOut{EscrowRemoved: true}, nil
			}
			// A missing amount is 0, which the service refuses by name.
			var amount money.Cents
			if in.Escrow.Amount != "" {
				if amount, err = dollarsArg("escrow.amount", in.Escrow.Amount); err != nil {
					return updateAccountOut{}, err
				}
			}
			if err := e.d.Accounts.SetEscrow(ctx, me, id, from, amount); err != nil {
				return updateAccountOut{}, fieldAs(err, under("escrow."))
			}
			return updateAccountOut{EscrowSet: true}, nil
		default: // remove
			if err := e.d.Accounts.RemoveAccount(ctx, me, id); err != nil {
				return updateAccountOut{}, err
			}
			return updateAccountOut{Removed: true}, nil
		}
	})
}

type shareAccountIn struct {
	AccountID int64  `json:"account_id"`
	PersonID  int64  `json:"person_id" jsonschema:"the person, from overview's people"`
	Rights    string `json:"rights" jsonschema:"view, edit, or none (stop sharing)"`
}

type shareAccountOut struct {
	AccountID int64  `json:"account_id"`
	PersonID  int64  `json:"person_id"`
	Rights    string `json:"rights"`
}

var shareAccountSchema = enumSchema[shareAccountIn](map[string][]string{"rights": {"view", "edit", "none"}})

var shareAccountTool = Tool{Name: "share_account", Ops: []string{"setAccountShare"}, Write: true,
	Register: registerShareAccount}

func registerShareAccount(s *sdk.Server, e env, t Tool) {
	writeTool(s, e, t, &sdk.Tool{
		Title:       "Share an account",
		InputSchema: shareAccountSchema,
		Description: "Shares an account you own with a person: rights view lets them see it, edit lets them change " +
			"it too, and none stops sharing it with them.",
	}, func(ctx context.Context, in shareAccountIn) (shareAccountOut, error) {
		var r accounts.Rights
		switch in.Rights {
		case "view", "edit":
			r = accounts.Rights(in.Rights)
		case "none":
		default:
			return shareAccountOut{}, toolMessage("rights: Choose view, edit, or none.")
		}
		if err := e.d.Accounts.Share(ctx, e.p.PersonID, in.AccountID, money.PersonID(in.PersonID), r); err != nil {
			return shareAccountOut{}, err
		}
		return shareAccountOut(in), nil
	})
}

type planPaymentIn struct {
	AccountID   int64  `json:"account_id"`
	Action      string `json:"action" jsonschema:"plan, remove_plan, mark_handled, preview_unmark, unmark_handled, or dismiss_warning"`
	DueOn       string `json:"due_on,omitempty" jsonschema:"every action but dismiss_warning: the due date, YYYY-MM-DD, from get_account's due list"`
	Amount      string `json:"amount,omitempty" jsonschema:"plan: dollars you plan to pay, positive, such as 150.00"`
	PromotionID *int64 `json:"promotion_id,omitempty" jsonschema:"dismiss_warning, and mark_handled, preview_unmark and unmark_handled with payoff: the promotion inside a card; leave it out for a promotion account"`
	Payoff      bool   `json:"payoff,omitempty" jsonschema:"mark_handled, preview_unmark and unmark_handled: true for the payoff due on due_on, not the regular payment"`
}

type planPaymentOut struct {
	AccountID int64     `json:"account_id"`
	DueOn     string    `json:"due_on,omitempty"`
	Planned   string    `json:"planned,omitempty" jsonschema:"dollars planned, after plan"`
	Handled   bool      `json:"handled,omitempty" jsonschema:"true after mark_handled"`
	Dismissed bool      `json:"dismissed,omitempty" jsonschema:"true after dismiss_warning"`
	Moves     []moveOut `json:"moves,omitempty" jsonschema:"preview_unmark: the payments that unmark_handled would move; left out when none moves"`
}

type moveOut struct {
	PostedOn  string   `json:"posted_on" jsonschema:"the day of the payment, YYYY-MM-DD"`
	Amount    string   `json:"amount" jsonschema:"dollars"`
	Yours     bool     `json:"yours" jsonschema:"true when it is from an account of yours"`
	CountsFor []string `json:"counts_for" jsonschema:"the due dates it then counts for, YYYY-MM-DD"`
}

var planPaymentActions = actionsOf[planPaymentIn](
	action{"plan", "due_on amount"},
	action{"remove_plan", "due_on"},
	action{"mark_handled", "due_on payoff promotion_id"},
	action{"preview_unmark", "due_on payoff promotion_id"},
	action{"unmark_handled", "due_on payoff promotion_id"},
	action{"dismiss_warning", "promotion_id"},
)

var planPaymentSchema = planPaymentActions.schema(nil)

var planPaymentTool = Tool{Name: "plan_payment",
	Ops:   []string{"setPlannedPayment", "removePlannedPayment", "markDueHandled", "previewUnmarkDueHandled", "unmarkDueHandled", "dismissPromotionWarning"},
	Write: true, Register: registerPlanPayment}

func registerPlanPayment(s *sdk.Server, e env, t Tool) {
	actionTool(s, e, t, &sdk.Tool{
		Title:       "Plan a payment",
		InputSchema: planPaymentSchema,
		Description: "Works on one due date, or one 0% promotion, of an account (account_id from overview). Every action but " +
			"dismiss_warning needs due_on, from get_account. " +
			"action plan sets the amount you plan to pay on a card's due date: amount is a positive dollar string " +
			"such as \"150.00\". action remove_plan removes that plan. Both are refused once the due date has passed. action mark_handled marks a past due date " +
			"of a card, loan or promotion paid another way (paid without a payment myFi can link), so it no longer shows as overdue; with payoff true it marks the payoff due that day " +
			"(give promotion_id for a promotion inside a card), apart from the regular payment. action unmark_handled takes that back with the same arguments, so the amount is due again; " +
			"it is refused while a group shares the due date and its month is settled, and for a due date with moved true. It can move a payment to that due date from a later one, " +
			"which is then unpaid: action preview_unmark lists those payments and changes nothing. Use it first, and when it lists any, " +
			"ask the person before unmark_handled. mark_handled then puts them back. It is refused when it would change nothing: the due date is paid, and its payment can count for no other one. action dismiss_warning hides " +
			"a 0% promotion's warning from overview's needs_attention, for you only, once the promotion has ended " +
			"(give promotion_id for a promotion inside a card); before then the warning stays.",
	}, planPaymentActions, func(ctx context.Context, in planPaymentIn) (planPaymentOut, error) {
		me := e.p.PersonID
		out := planPaymentOut{AccountID: in.AccountID, DueOn: in.DueOn}
		if in.Action == "dismiss_warning" {
			if err := e.d.Accounts.DismissPromotionWarning(ctx, me, in.AccountID, in.PromotionID); err != nil {
				return planPaymentOut{}, err
			}
			out.Dismissed = true
			return out, nil
		}
		due, err := dateArg("due_on", in.DueOn)
		if err != nil {
			return planPaymentOut{}, err
		}
		switch in.Action {
		case "plan":
			amount, err := dollarsArg("amount", in.Amount)
			if err != nil {
				return planPaymentOut{}, err
			}
			if err := e.d.Accounts.SetPlannedPayment(ctx, me, in.AccountID, due, &amount); err != nil {
				return planPaymentOut{}, err
			}
			out.Planned = money.FormatDollars(amount)
		case "remove_plan":
			if err := e.d.Accounts.SetPlannedPayment(ctx, me, in.AccountID, due, nil); err != nil {
				return planPaymentOut{}, err
			}
		case "mark_handled":
			if err := e.d.Accounts.MarkHandled(ctx, me, in.AccountID, due, accounts.DueItem{Payoff: in.Payoff, PromotionID: in.PromotionID}); err != nil {
				return planPaymentOut{}, err
			}
			out.Handled = true
		case "preview_unmark":
			moves, err := e.d.Accounts.PreviewUnmark(ctx, me, in.AccountID, due, accounts.DueItem{Payoff: in.Payoff, PromotionID: in.PromotionID})
			if err != nil {
				return planPaymentOut{}, err
			}
			for _, m := range moves {
				o := moveOut{PostedOn: m.On.Format(dateOnly), Amount: money.FormatDollars(m.Amount), Yours: m.Yours, CountsFor: []string{}}
				for _, on := range m.For {
					o.CountsFor = append(o.CountsFor, on.Format(dateOnly))
				}
				out.Moves = append(out.Moves, o)
			}
		case "unmark_handled":
			if err := e.d.Accounts.UnmarkHandled(ctx, me, in.AccountID, due, accounts.DueItem{Payoff: in.Payoff, PromotionID: in.PromotionID}); err != nil {
				return planPaymentOut{}, err
			}
		}
		return out, nil
	})
}

type saveEntryIn struct {
	Action         string `json:"action" jsonschema:"add, add_expected, update, delete, or handled"`
	AccountID      int64  `json:"account_id,omitempty" jsonschema:"add and add_expected: the account"`
	OtherAccountID int64  `json:"other_account_id,omitempty" jsonschema:"add only: the account on the other side of the transaction, which money out goes to and money in comes from; leave out for none"`
	TransactionID  int64  `json:"transaction_id,omitempty" jsonschema:"update, delete and handled: the transaction"`
	PostedOn       string `json:"posted_on,omitempty" jsonschema:"add, add_expected and update: the date, YYYY-MM-DD"`
	Amount         string `json:"amount,omitempty" jsonschema:"add, add_expected and update: in the account's currency, with the bank's sign: negative is money out, such as -45.99"`
	Description    string `json:"description,omitempty" jsonschema:"add, add_expected and update: what it was, such as Grocer"`
	Repeat         string `json:"repeat,omitempty" jsonschema:"add_expected and update of an expected transaction: none, monthly, or yearly; add: only none; leave out for none when adding and to keep it when changing"`
}

type saveEntryOut struct {
	Transaction *transactionOut `json:"transaction,omitempty"`
	Deleted     bool            `json:"deleted,omitempty"`
	Handled     bool            `json:"handled,omitempty" jsonschema:"true after handled"`
}

var saveEntryActions = actionsOf[saveEntryIn](
	action{"add", "account_id other_account_id posted_on amount description repeat"},
	action{"add_expected", "account_id posted_on amount description repeat"},
	action{"update", "transaction_id posted_on amount description repeat"},
	action{"delete", "transaction_id"},
	action{"handled", "transaction_id"},
)

var saveEntrySchema = saveEntryActions.schema(map[string][]string{
	"repeat": {accounts.RepeatNone, accounts.RepeatMonthly, accounts.RepeatYearly},
})

var saveEntryTool = Tool{Name: "save_entry",
	Ops:   []string{"addEntry", "addExpected", "updateEntry", "deleteEntry", "markExpectedHandled"},
	Write: true, Register: registerSaveEntry}

func registerSaveEntry(s *sdk.Server, e env, t Tool) {
	actionTool(s, e, t, &sdk.Tool{
		Title:       "Save a transaction manually",
		InputSchema: saveEntrySchema,
		Description: "action add enters a transaction in a manual account. With other_account_id it also enters the " +
			"opposite amount in that manual account and links the two; a payment to a card, loan or 0% promotion is linked as one, a synced checking or savings account gets an expected transaction until the bank reports the real one, and a synced debt gets none. action add_expected enters money " +
			"you expect to come in, in any account: an expected transaction, which changes no total. Money you expect to pay is a bill: " +
			"add it with save_bill. Both need account_id, posted_on, amount and " +
			"description. An expected transaction can repeat: repeat monthly or yearly. action update changes a " +
			"manually added or expected transaction: transaction_id and all of posted_on, amount and description; " +
			"repeat left out keeps it. action delete removes one: transaction_id. action handled marks an " +
			"expected transaction paid another way (in cash, or from an account myFi does not track), so no real one will match it: transaction_id; a one-off one is removed and a " +
			"repeating one moves to its next date. amount is text in the account's currency, with the bank's sign: negative is " +
			"money out (\"-45.99\"), positive is money in (\"2000.00\"). Transactions synced from a bank cannot be changed.",
	}, saveEntryActions, func(ctx context.Context, in saveEntryIn) (saveEntryOut, error) {
		me := e.p.PersonID
		switch in.Action {
		case "delete":
			if err := e.d.Accounts.DeleteEntry(ctx, me, in.TransactionID); err != nil {
				return saveEntryOut{}, err
			}
			return saveEntryOut{Deleted: true}, nil
		case "handled":
			if err := e.d.Accounts.MarkExpectedHandled(ctx, me, in.TransactionID); err != nil {
				return saveEntryOut{}, err
			}
			return saveEntryOut{Handled: true}, nil
		}
		ei := accounts.EntryInput{Description: in.Description, Repeat: in.Repeat}
		var err error
		if ei.PostedOn, err = dateArg("posted_on", in.PostedOn); err != nil {
			return saveEntryOut{}, err
		}
		if ei.Amount, err = signedDollarsArg("amount", in.Amount); err != nil {
			return saveEntryOut{}, err
		}
		var tx accounts.Transaction
		switch in.Action {
		case "add":
			if in.OtherAccountID != 0 {
				tx, err = e.d.Accounts.AddEntryBetween(ctx, me, in.AccountID, in.OtherAccountID, ei)
			} else {
				tx, err = e.d.Accounts.AddEntry(ctx, me, in.AccountID, ei)
			}
		case "add_expected":
			tx, err = e.d.Accounts.AddExpected(ctx, me, in.AccountID, ei)
		default:
			tx, err = e.d.Accounts.UpdateEntry(ctx, me, in.TransactionID, ei)
		}
		if err != nil {
			return saveEntryOut{}, err
		}
		// The transaction is saved already, so a failed lookup only leaves its currency out.
		var currency string
		if a, err := e.d.Accounts.GetAccount(ctx, me, tx.AccountID); err == nil {
			currency = a.Currency
		}
		out := toTransactionOut(tx, currency)
		return saveEntryOut{Transaction: &out}, nil
	})
}

type confirmBalanceIn struct {
	AccountID   int64  `json:"account_id"`
	PromotionID *int64 `json:"promotion_id,omitempty" jsonschema:"a promotion inside the card, from get_account; leave out for the account itself"`
	OnDay       string `json:"on_day" jsonschema:"the date of the balance, YYYY-MM-DD, today or earlier"`
	Balance     string `json:"balance" jsonschema:"dollars with the bank's sign: negative when owed, such as -8000.00"`
}

type confirmBalanceOut struct {
	AccountID   int64  `json:"account_id"`
	PromotionID *int64 `json:"promotion_id,omitempty"`
	OnDay       string `json:"on_day"`
	Balance     string `json:"balance"`
}

var confirmBalanceTool = Tool{Name: "confirm_balance", Ops: []string{"confirmBalance"}, Write: true,
	Register: registerConfirmBalance}

func registerConfirmBalance(s *sdk.Server, e env, t Tool) {
	writeTool(s, e, t, &sdk.Tool{
		Title: "Confirm a balance",
		Description: "Records the balance of a manual account, or of a promotion inside a card, on a day, such as " +
			"from a statement. Predictions start from it. balance is a dollar string with the bank's sign: " +
			"negative when owed (\"-8000.00\"). A promotion's balance is zero or negative.",
	}, func(ctx context.Context, in confirmBalanceIn) (confirmBalanceOut, error) {
		on, err := dateArg("on_day", in.OnDay)
		if err != nil {
			return confirmBalanceOut{}, err
		}
		bal, err := signedDollarsArg("balance", in.Balance)
		if err != nil {
			return confirmBalanceOut{}, err
		}
		if err := e.d.Accounts.Confirm(ctx, e.p.PersonID, in.AccountID, in.PromotionID, on, bal); err != nil {
			return confirmBalanceOut{}, err
		}
		return confirmBalanceOut{AccountID: in.AccountID, PromotionID: in.PromotionID, OnDay: on.Format(dateOnly),
			Balance: money.FormatDollars(bal)}, nil
	})
}

type addCommentIn struct {
	TransactionID int64  `json:"transaction_id"`
	Body          string `json:"body" jsonschema:"the comment, 1 to 500 characters"`
}

var addCommentTool = Tool{Name: "add_comment", Ops: []string{"addComment"}, Write: true, Register: registerAddComment}

func registerAddComment(s *sdk.Server, e env, t Tool) {
	writeTool(s, e, t, &sdk.Tool{
		Title:       "Comment on a transaction",
		Description: "Adds your comment to a transaction (transaction_id from list_transactions). Everyone who sees the account sees it.",
		Annotations: adds(),
	}, func(ctx context.Context, in addCommentIn) (commentOut, error) {
		c, err := e.d.Accounts.Comment(ctx, e.p.PersonID, in.TransactionID, in.Body)
		if err != nil {
			return commentOut{}, err
		}
		return commentOut{ID: c.ID, PersonID: int64(c.PersonID), PersonName: c.PersonName, Body: c.Body, At: c.At}, nil
	})
}

type linkTransactionIn struct {
	TransactionID   int64  `json:"transaction_id" jsonschema:"the transaction; for transfer, the money out"`
	Action          string `json:"action" jsonschema:"bill, entry, payment, transfer, unlink, or match"`
	BillID          *int64 `json:"bill_id,omitempty" jsonschema:"bill: the bill, from list_bills, get_month, get_finance_day, overview, list_transactions or list_suggestions"`
	ScheduledOn     string `json:"scheduled_on,omitempty" jsonschema:"bill: the due date it pays, by its scheduled_on, YYYY-MM-DD"`
	GroupID         *int64 `json:"group_id,omitempty" jsonschema:"entry: the group of the payment"`
	EntryID         *int64 `json:"entry_id,omitempty" jsonschema:"entry: the payment, from get_month with to_link"`
	TargetAccountID *int64 `json:"target_account_id,omitempty" jsonschema:"payment: the card, loan or promotion paid"`
	Arrived         string `json:"arrived,omitempty" jsonschema:"payment: what arrived, positive, such as 54.00, in the currency of target_account_id; only when that is another currency than the transaction's"`
	InTransactionID *int64 `json:"in_transaction_id,omitempty" jsonschema:"transfer: the money in on the other account"`
	Acknowledge     bool   `json:"acknowledge,omitempty" jsonschema:"match: true for Got it: you saw that the amount is more than 1% off"`
	Amount          string `json:"amount,omitempty" jsonschema:"match: for a repeating bill, after Got it: change sets its expected amount to what was paid from now on, keep leaves it"`
}

type linkTransactionOut struct {
	TransactionID int64 `json:"transaction_id"`
	Linked        bool  `json:"linked" jsonschema:"true when the transaction is now linked"`
}

var linkTransactionActions = actionsOf[linkTransactionIn](
	action{"bill", "bill_id scheduled_on"},
	action{"entry", "group_id entry_id"},
	action{"payment", "target_account_id arrived"},
	action{"transfer", "in_transaction_id"},
	action{"unlink", ""},
	action{"match", "acknowledge amount"},
)

var linkTransactionSchema = linkTransactionActions.schema(map[string][]string{"amount": {accounts.AmountChange, accounts.AmountKeep}})

var linkTransactionTool = Tool{Name: "link_transaction",
	Ops: []string{"linkTransaction", "unlinkTransaction", "updateMatch"}, Write: true,
	Register: registerLinkTransaction}

func registerLinkTransaction(s *sdk.Server, e env, t Tool) {
	actionTool(s, e, t, &sdk.Tool{
		Title:       "Link a transaction",
		InputSchema: linkTransactionSchema,
		Description: "Links a transaction (transaction_id from list_transactions) to what it paid. " +
			"action bill links money out to one due date of a bill: bill_id and scheduled_on, both from the same answer of get_bill, list_bills, get_month, get_finance_day, overview, list_transactions or list_suggestions; " +
			"what was paid becomes the total of its links. The transaction and the due date must be in the same currency; one that a " +
			"group splits is in US dollars. A transaction that no bill fits becomes one with save_bill add, or is split alone with save_split. " +
			"action entry links money out to an unpaid payment of a split that ended, on a bill you cannot see: group_id and entry_id from " +
			"get_month with to_link. action payment links money out to the card, loan or promotion it paid: target_account_id. When that account is in another currency, ask the person what arrived there and " +
			"send it as arrived. " +
			"action transfer pairs money out with the money in on another account: in_transaction_id; the dates must be " +
			"at most 3 days apart, and the amounts must match when both accounts are in one currency. action unlink removes the transaction's links, undoes " +
			"a match to an expected transaction, makes a bill's due date unpaid again, and deletes the split of the transaction alone. " +
			"action match answers the transaction's match to a " +
			"bill's due date (match in list_transactions), for everyone who sees the account: acknowledge true " +
			"is Got it for a match in state different; amount change or keep answers a match whose amount_offer is true, " +
			"sent with acknowledge true while its state is different, as the app does. " +
			"To say why an amount differs, use add_comment.",
	}, linkTransactionActions, func(ctx context.Context, in linkTransactionIn) (linkTransactionOut, error) {
		me, tx := e.p.PersonID, in.TransactionID
		out := linkTransactionOut{TransactionID: tx, Linked: true}
		var err error
		switch in.Action {
		case "bill":
			switch {
			case in.BillID == nil:
				return out, toolMessage("bill_id: Choose the bill.")
			case in.ScheduledOn == "":
				return out, toolMessage("scheduled_on: Choose the due date.")
			}
			var on time.Time
			if on, err = dateArg("scheduled_on", in.ScheduledOn); err != nil {
				return out, err
			}
			err = e.d.Accounts.LinkToDue(ctx, me, tx, *in.BillID, on)
		case "entry":
			switch {
			case in.GroupID == nil:
				return out, toolMessage("group_id: Choose the group.")
			case in.EntryID == nil:
				return out, toolMessage("entry_id: Choose the payment.")
			}
			err = e.d.Accounts.LinkToEntry(ctx, me, tx, *in.GroupID, *in.EntryID)
		case "payment":
			if in.TargetAccountID == nil {
				return out, toolMessage("target_account_id: Choose the card, loan, or promotion.")
			}
			var arrived *money.Cents
			if arrived, err = optDollarsArg("arrived", in.Arrived); err != nil {
				return out, err
			}
			err = e.d.Accounts.LinkPayment(ctx, me, tx, *in.TargetAccountID, arrived)
		case "transfer":
			if in.InTransactionID == nil {
				return out, toolMessage("in_transaction_id: Choose the money in on the other account.")
			}
			err = e.d.Accounts.LinkTransfer(ctx, me, tx, *in.InTransactionID)
		case "unlink":
			err = e.d.Accounts.Unlink(ctx, me, tx)
			out.Linked = false
		case "match":
			err = e.d.Accounts.UpdateMatch(ctx, me, tx, in.matchUpdate())
		}
		if err != nil {
			return linkTransactionOut{}, err
		}
		return out, nil
	})
}

type answerSuggestionIn struct {
	SuggestionID int64  `json:"suggestion_id" jsonschema:"the suggestion, from list_suggestions"`
	Action       string `json:"action" jsonschema:"accept or reject"`
}

type answerSuggestionOut struct {
	SuggestionID int64 `json:"suggestion_id"`
	Accepted     bool  `json:"accepted" jsonschema:"true when the link was made, false when the suggestion was turned down"`
}

var answerSuggestionActions = actionsOf[answerSuggestionIn](
	action{"accept", ""},
	action{"reject", ""},
)

var answerSuggestionSchema = answerSuggestionActions.schema(nil)

var answerSuggestionTool = Tool{Name: "answer_suggestion", Ops: []string{"acceptSuggestion", "rejectSuggestion"},
	Write: true, Register: registerAnswerSuggestion}

func registerAnswerSuggestion(s *sdk.Server, e env, t Tool) {
	actionTool(s, e, t, &sdk.Tool{
		Title:       "Answer a link suggestion",
		InputSchema: answerSuggestionSchema,
		Description: "action accept makes the link a suggestion proposes (suggestion_id from list_suggestions). " +
			"action reject turns it down.",
	}, answerSuggestionActions, func(ctx context.Context, in answerSuggestionIn) (answerSuggestionOut, error) {
		me := e.p.PersonID
		var err error
		switch in.Action {
		case "accept":
			err = e.d.Accounts.Accept(ctx, me, in.SuggestionID)
		case "reject":
			err = e.d.Accounts.Reject(ctx, me, in.SuggestionID)
		}
		if err != nil {
			return answerSuggestionOut{}, err
		}
		return answerSuggestionOut{SuggestionID: in.SuggestionID, Accepted: in.Action == "accept"}, nil
	})
}

type setAutoConfirmIn struct {
	AccountID *int64 `json:"account_id,omitempty" jsonschema:"a card, loan or promotion: confirm payments to it"`
	BillID    *int64 `json:"bill_id,omitempty" jsonschema:"a split bill that repeats, from list_bills: confirm links to its due dates"`
	On        bool   `json:"on"`
}

var setAutoConfirmTool = Tool{Name: "set_auto_confirm", Ops: []string{"setAutoConfirm"}, Write: true,
	Register: registerSetAutoConfirm}

func registerSetAutoConfirm(s *sdk.Server, e env, t Tool) {
	writeTool(s, e, t, &sdk.Tool{
		Title: "Turn auto-confirm on or off",
		Description: "Turns your auto-confirm switch on or off for a card, loan or promotion (account_id) or for a " +
			"split bill that repeats (bill_id). Give exactly one. While on, myFi makes the links it suggests for " +
			"that target without asking. It can be turned on only after you accept three suggestions for the " +
			"target in a row. Returns the switch.",
	}, func(ctx context.Context, in setAutoConfirmIn) (autoConfirmOut, error) {
		var kind, arg string
		var id int64
		switch {
		case (in.AccountID == nil) == (in.BillID == nil):
			return autoConfirmOut{}, toolMessage("Give account_id or bill_id, exactly one.")
		case in.AccountID != nil:
			kind, arg, id = accounts.AutoAccount, "account_id", *in.AccountID
		default:
			kind, arg, id = accounts.AutoBill, "bill_id", *in.BillID
		}
		me := e.p.PersonID
		if err := e.d.Accounts.SetAutoConfirm(ctx, me, kind, id, in.On); err != nil {
			return autoConfirmOut{}, fieldAs(err, func(f string) string {
				if f == "target_id" {
					return arg
				}
				return f
			})
		}
		ac, err := e.d.Accounts.AutoConfirmOf(ctx, me, kind, id)
		if err != nil {
			return autoConfirmOut{}, err
		}
		return *toAutoConfirmOut(ac), nil
	})
}

type setFinanceDaysIn struct {
	Days []int `json:"days" jsonschema:"the days of the month you sit down and do your finances, 1 to 31, each once, such as [1, 15]; empty clears them"`
}

type setFinanceDaysOut struct {
	FinanceDays []int `json:"finance_days"`
}

var setFinanceDaysTool = Tool{Name: "set_finance_days", Ops: []string{"setFinanceDays"}, Write: true,
	Register: registerSetFinanceDays}

func registerSetFinanceDays(s *sdk.Server, e env, t Tool) {
	writeTool(s, e, t, &sdk.Tool{
		Title: "Set your finance days",
		Description: "Replaces your finance days: the days of the month you sit down and do your finances. " +
			"They are not paydays: pay dates play no part. A payment belongs to your last finance day " +
			"before its due date.",
	}, func(ctx context.Context, in setFinanceDaysIn) (setFinanceDaysOut, error) {
		me := e.p.PersonID
		if err := e.d.Accounts.SetFinanceDays(ctx, me, in.Days); err != nil {
			return setFinanceDaysOut{}, err
		}
		days, err := e.d.Accounts.FinanceDays(ctx, me)
		if err != nil {
			return setFinanceDaysOut{}, err
		}
		return setFinanceDaysOut{FinanceDays: append([]int{}, days...)}, nil
	})
}

type syncNowIn struct {
	ConnectionID int64 `json:"connection_id" jsonschema:"your bank connection, from overview"`
}

type syncNowOut struct {
	NextAllowed time.Time `json:"next_allowed" jsonschema:"when Sync now may run again"`
	Added       int       `json:"added" jsonschema:"transactions added"`
	Updated     int       `json:"updated" jsonschema:"transactions changed"`
}

var syncNowTool = Tool{Name: "sync_now", Ops: []string{"syncNow"}, Write: true, Register: registerSyncNow}

func registerSyncNow(s *sdk.Server, e env, t Tool) {
	writeTool(s, e, t, &sdk.Tool{
		Title: "Sync a bank connection now",
		Description: "Reads new transactions and balances from one of your bank connections now, instead of " +
			"waiting for the daily sync. It may run again only after next_allowed.",
		Annotations: adds(),
	}, func(ctx context.Context, in syncNowIn) (syncNowOut, error) {
		// As in the API, the sync runs to the end even if the client goes away,
		// within its own time limit. WithoutCancel keeps the context's values,
		// so changes the sync makes, such as auto-confirmed links, carry the AI
		// mark. No goroutine starts.
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), api.SyncTimeout)
		defer cancel()
		r, err := e.d.Accounts.SyncNow(sctx, e.p.PersonID, in.ConnectionID)
		if err != nil {
			return syncNowOut{}, err
		}
		return syncNowOut{NextAllowed: r.NextAllowed.UTC(), Added: r.Added, Updated: r.Updated}, nil
	})
}

// matchUpdate is the match action's answers.
func (in linkTransactionIn) matchUpdate() accounts.MatchUpdate {
	out := accounts.MatchUpdate{Acknowledge: in.Acknowledge}
	if in.Amount != "" {
		amount := in.Amount
		out.Amount = &amount
	}
	return out
}
