package accounts

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
	"github.com/ReignBock/myfi/internal/splits"
)

// More history actions.
const (
	ActionDetails          = "details.set"
	ActionPromotionAdded   = "promotion.added"
	ActionPromotionChanged = "promotion.changed"
	ActionPlannedSet       = "planned.set"
	ActionPlannedRemoved   = "planned.removed"
	ActionHandled          = "due.handled"
	ActionUnhandled        = "due.unhandled"
)

// How a card is paid.
const (
	CardPaymentDueDate    = "due_date"    // the full balance by each due date
	CardPaymentFinanceDay = "finance_day" // the full balance on every finance day
	CardPaymentAmount     = "amount"      // PaymentCents each due date
)

// maxTermMonths is the longest loan term accepted: 100 years.
const maxTermMonths = 1200

// maxPayoffDays is the most days before a promotion's end date it can be paid
// off: 3 years.
const maxPayoffDays = 1095

// Details are what SimpleFIN never supplies for a card, loan or promotion
// account. Each kind takes its own fields; the others stay nil.
//
//   - Card: DueDay, RateBP, and either MinPaymentCents or MinPaymentBP. A
//     percentage minimum may have MinPaymentFloorCents. CardPayment says how
//     it is paid, with PaymentCents only for CardPaymentAmount.
//   - Loan: DueDay, RateBP, PaymentCents, either TermMonths or PayoffOn, and
//     optionally OriginalCents, FirstPaymentOn and LoanType.
//   - Promotion account: DueDay, RateBP, PaymentCents, PromoEndOn,
//     PostPromoRateBP, and optionally PurchaseOn, PurchaseCents and
//     PayoffDays. Its PaymentCents may be 0.
//
// Amounts are positive cents. Rates are basis points.
type Details struct {
	// CardPayment is one of the CardPayment values, empty for other kinds. On
	// input, empty keeps a card's setting. An empty one reads as
	// CardPaymentDueDate.
	CardPayment          string
	DueDay               int
	RateBP               money.RateBP
	MinPaymentCents      *money.Cents
	MinPaymentBP         *money.BasisPoints
	MinPaymentFloorCents *money.Cents
	PaymentCents         *money.Cents
	TermMonths           *int
	PayoffOn             *time.Time
	PromoEndOn           *time.Time
	PostPromoRateBP      *money.RateBP
	// PurchaseOn and PurchaseCents are the promotion's purchase. PayoffDays is
	// how many days before PromoEndOn to pay it off, nil for the end date.
	PurchaseOn    *time.Time
	PurchaseCents *money.Cents
	PayoffDays    *int
	// OriginalCents is the amount a loan borrowed and FirstPaymentOn the date
	// of its first payment.
	OriginalCents  *money.Cents
	FirstPaymentOn *time.Time
	// LoanType is one of LoanTypes, nil until chosen. Only a mortgage offers
	// escrow on its screen; escrow set on any loan still counts.
	LoanType *string
	// PaidFromAccountID is the checking or savings account the payments come
	// from, nil when not chosen. Any kind of details takes it. The person who
	// sets it must be able to edit that account.
	PaidFromAccountID *int64
	// PaidFromClear, with PaidFromAccountID nil, clears a paying account the
	// actor cannot see. Only the account's owner can; for anyone else such an
	// account stays. It is input only: it is never stored.
	PaidFromClear bool

	terms schedule     // what its due dates follow from, read with the details
	kept  []keptPayoff // the payoffs that keep their date and amount
}

// detailsRecord is Details as account history stores it.
type detailsRecord struct {
	DueDay               int                `json:"dueDay"`
	RateBP               money.RateBP       `json:"rateBp"`
	MinPaymentCents      *money.Cents       `json:"minPaymentCents,omitempty"`
	MinPaymentBP         *money.BasisPoints `json:"minPaymentBp,omitempty"`
	MinPaymentFloorCents *money.Cents       `json:"minPaymentFloorCents,omitempty"`
	PaymentCents         *money.Cents       `json:"paymentCents,omitempty"`
	TermMonths           *int               `json:"termMonths,omitempty"`
	PayoffOn             *string            `json:"payoffOn,omitempty"`
	PromoEndOn           *string            `json:"promoEndOn,omitempty"`
	PostPromoRateBP      *money.RateBP      `json:"postPromoRateBp,omitempty"`
	PaidFromAccountID    *int64             `json:"paidFromAccountId,omitempty"`
	PurchaseOn           *string            `json:"purchaseOn,omitempty"`
	PurchaseCents        *money.Cents       `json:"purchaseCents,omitempty"`
	PayoffDays           *int               `json:"payoffDays,omitempty"`
	OriginalCents        *money.Cents       `json:"originalCents,omitempty"`
	FirstPaymentOn       *string            `json:"firstPaymentOn,omitempty"`
	LoanType             *string            `json:"loanType,omitempty"`
	CardPayment          string             `json:"cardPayment,omitempty"`
}

func (d Details) record() detailsRecord {
	// The default is left out.
	pay := d.CardPayment
	if pay == CardPaymentDueDate {
		pay = ""
	}
	return detailsRecord{d.DueDay, d.RateBP, d.MinPaymentCents, d.MinPaymentBP, d.MinPaymentFloorCents,
		d.PaymentCents, d.TermMonths, dateString(d.PayoffOn), dateString(d.PromoEndOn), d.PostPromoRateBP, d.PaidFromAccountID,
		dateString(d.PurchaseOn), d.PurchaseCents, d.PayoffDays,
		d.OriginalCents, dateString(d.FirstPaymentOn), d.LoanType, pay}
}

// LoanTypes are the types a loan can have.
var LoanTypes = []string{"mortgage", "auto", "student", "personal", "other"}

func dateString(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.Format(time.DateOnly)
	return &s
}

func dateOfPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	d := months.DateOf(*t)
	return &d
}

// validate checks d for an account of kind and returns d with its dates
// normalized.
func (d Details) validate(kind string) (Details, error) {
	bad := func(field, msg string) (Details, error) {
		return Details{}, &ValidationError{Field: field, Message: msg}
	}
	if kind != KindCard && kind != KindLoan && kind != KindPromotion {
		return bad("kind", "Checking and savings accounts have no details.")
	}
	if d.DueDay < 1 || d.DueDay > 31 {
		return bad("dueDay", "Choose a due day from 1 to 31.")
	}
	if d.RateBP < 0 || d.RateBP > money.MaxRateBP {
		return bad("rateBp", "Enter a rate from 0% to 100%.")
	}
	if d.PostPromoRateBP != nil && (*d.PostPromoRateBP < 0 || *d.PostPromoRateBP > money.MaxRateBP) {
		return bad("postPromoRateBp", "Enter a rate from 0% to 100%.")
	}
	for _, c := range []struct {
		field string
		v     *money.Cents
	}{{"minPaymentCents", d.MinPaymentCents}, {"minPaymentFloorCents", d.MinPaymentFloorCents}, {"paymentCents", d.PaymentCents},
		{"purchaseCents", d.PurchaseCents}, {"originalCents", d.OriginalCents}} {
		// A promotion account's payment may be 0.
		if c.field == "paymentCents" && kind == KindPromotion && c.v != nil && *c.v == 0 {
			continue
		}
		if c.v != nil && (*c.v < 1 || *c.v > money.MaxBillCents) {
			return bad(c.field, money.AmountRange)
		}
	}
	if d.MinPaymentBP != nil && (*d.MinPaymentBP < 1 || *d.MinPaymentBP > money.Whole) {
		return bad("minPaymentBp", "Enter a percentage from 0.01% to 100%.")
	}
	if d.TermMonths != nil && (*d.TermMonths < 1 || *d.TermMonths > maxTermMonths) {
		return bad("termMonths", "Enter a term from 1 to 1200 months.")
	}
	if d.PayoffOn != nil && d.PayoffOn.IsZero() {
		return bad("payoffOn", "Enter the payoff date.")
	}
	if d.PromoEndOn != nil && d.PromoEndOn.IsZero() {
		return bad("promoEndOn", "Enter the promotion end date.")
	}
	if d.PurchaseOn != nil && d.PurchaseOn.IsZero() {
		return bad("purchaseOn", "Enter the purchase date.")
	}
	if d.FirstPaymentOn != nil && d.FirstPaymentOn.IsZero() {
		return bad("firstPaymentOn", "Enter the first payment date.")
	}
	if d.PayoffDays != nil && (*d.PayoffDays < 1 || *d.PayoffDays > maxPayoffDays) {
		return bad("payoffDays", "Enter 1 to 1095 days.")
	}
	if d.LoanType != nil && kind != KindLoan {
		return bad("loanType", "Only a loan has a type.")
	}
	if d.LoanType != nil && !slices.Contains(LoanTypes, *d.LoanType) {
		return bad("loanType", "Choose the loan's type.")
	}
	if d.CardPayment != "" && kind != KindCard {
		return bad("cardPayment", "Only a card takes this field.")
	}
	if !slices.Contains([]string{"", CardPaymentDueDate, CardPaymentFinanceDay, CardPaymentAmount}, d.CardPayment) {
		return bad("cardPayment", "Choose how you pay the card.")
	}
	// notFor names the first field set that the kind does not take.
	notFor := func(fields map[string]bool) string {
		for _, name := range []string{"minPaymentCents", "minPaymentBp", "minPaymentFloorCents", "paymentCents",
			"termMonths", "payoffOn", "promoEndOn", "postPromoRateBp", "purchaseOn", "purchaseCents", "payoffDays", "originalCents", "firstPaymentOn"} {
			if fields[name] {
				return name
			}
		}
		return ""
	}
	set := map[string]bool{
		"minPaymentCents": d.MinPaymentCents != nil, "minPaymentBp": d.MinPaymentBP != nil,
		"minPaymentFloorCents": d.MinPaymentFloorCents != nil, "paymentCents": d.PaymentCents != nil,
		"termMonths": d.TermMonths != nil, "payoffOn": d.PayoffOn != nil,
		"promoEndOn": d.PromoEndOn != nil, "postPromoRateBp": d.PostPromoRateBP != nil,
		"purchaseOn": d.PurchaseOn != nil, "purchaseCents": d.PurchaseCents != nil,
		"payoffDays":    d.PayoffDays != nil,
		"originalCents": d.OriginalCents != nil, "firstPaymentOn": d.FirstPaymentOn != nil,
	}
	only := func(allowed ...string) map[string]bool {
		extra := map[string]bool{}
		for k, v := range set {
			extra[k] = v
		}
		for _, a := range allowed {
			delete(extra, a)
		}
		return extra
	}
	switch kind {
	case KindCard:
		allowed := []string{"minPaymentCents", "minPaymentBp", "minPaymentFloorCents"}
		if d.CardPayment == CardPaymentAmount {
			allowed = append(allowed, "paymentCents")
			if d.PaymentCents == nil {
				return bad("paymentCents", "Enter the amount you pay each month.")
			}
		}
		if f := notFor(only(allowed...)); f != "" {
			return bad(f, "A card does not take this field.")
		}
		if (d.MinPaymentCents == nil) == (d.MinPaymentBP == nil) {
			return bad("minPaymentCents", "Enter the minimum payment as an amount or as a percentage, not both.")
		}
		if d.MinPaymentFloorCents != nil && d.MinPaymentBP == nil {
			return bad("minPaymentFloorCents", "A floor goes with a percentage minimum.")
		}
	case KindLoan:
		if f := notFor(only("paymentCents", "termMonths", "payoffOn", "originalCents", "firstPaymentOn")); f != "" {
			return bad(f, "A loan does not take this field.")
		}
		if d.PaymentCents == nil {
			return bad("paymentCents", "Enter the payment amount.")
		}
		if (d.TermMonths == nil) == (d.PayoffOn == nil) {
			return bad("termMonths", "Enter the term or the payoff date, not both.")
		}
	case KindPromotion:
		if f := notFor(only("paymentCents", "promoEndOn", "postPromoRateBp", "purchaseOn", "purchaseCents", "payoffDays")); f != "" {
			return bad(f, "A promotion does not take this field.")
		}
		if d.PaymentCents == nil {
			return bad("paymentCents", "Enter the payment amount.")
		}
		if d.PromoEndOn == nil {
			return bad("promoEndOn", "Enter the promotion end date.")
		}
		if d.PostPromoRateBP == nil {
			return bad("postPromoRateBp", "Enter the rate after the promotion ends.")
		}
		if d.PurchaseOn != nil && !months.DateOf(*d.PromoEndOn).After(months.DateOf(*d.PurchaseOn)) {
			return bad("promoEndOn", "The end date comes after the purchase date.")
		}
		if d.PurchaseOn != nil && payoffBeforePurchase(months.DateOf(*d.PromoEndOn), d.PayoffDays, months.DateOf(*d.PurchaseOn)) {
			return bad("payoffDays", payoffBeforeMessage)
		}
	}
	d.PayoffOn = dateOfPtr(d.PayoffOn)
	d.PromoEndOn = dateOfPtr(d.PromoEndOn)
	d.PurchaseOn = dateOfPtr(d.PurchaseOn)
	d.FirstPaymentOn = dateOfPtr(d.FirstPaymentOn)
	return d, nil
}

// readDetails returns the account's details, or nil when none are set.
func readDetails(ctx context.Context, q querier, accountID int64) (*Details, error) {
	var d Details
	var rate int32
	var minCents, floor, payment, purchase, original *int64
	var minBP, postRate *int32
	err := q.QueryRow(ctx, `select due_day, rate_bp, min_payment_cents, min_payment_bp, min_payment_floor_cents,
			payment_cents, term_months, payoff_on, promo_end_on, post_promo_rate_bp, paid_from_account_id,
			purchase_on, purchase_cents, payoff_days, original_cents, first_payment_on, loan_type, coalesce(card_payment, '')
		from account_details where account_id = $1`, accountID).
		Scan(&d.DueDay, &rate, &minCents, &minBP, &floor, &payment, &d.TermMonths, &d.PayoffOn, &d.PromoEndOn, &postRate, &d.PaidFromAccountID,
			&d.PurchaseOn, &purchase, &d.PayoffDays, &original, &d.FirstPaymentOn, &d.LoanType, &d.CardPayment)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read details of account %d: %w", accountID, err)
	}
	d.RateBP = money.RateBP(rate)
	d.MinPaymentCents = toCents(minCents)
	d.MinPaymentFloorCents = toCents(floor)
	d.PaymentCents = toCents(payment)
	d.PurchaseCents = toCents(purchase)
	d.OriginalCents = toCents(original)
	if minBP != nil {
		v := money.BasisPoints(*minBP)
		d.MinPaymentBP = &v
	}
	if postRate != nil {
		v := money.RateBP(*postRate)
		d.PostPromoRateBP = &v
	}
	terms, err := readTerms(ctx, q, accountID)
	if err != nil {
		return nil, err
	}
	if d.terms = terms[0]; !slices.ContainsFunc(d.terms, func(t term) bool { return t.dueDay != 0 }) {
		d.terms = nil
	}
	d.kept, err = readKeptPayoffs(ctx, q, accountID)
	return &d, err
}

func toCents(v *int64) *money.Cents {
	if v == nil {
		return nil
	}
	c := money.Cents(*v)
	return &c
}

// SetDetails sets the details of a card, loan or promotion account. It needs
// edit rights. A change writes a history row; the same values write nothing.
func (s *Service) SetDetails(ctx context.Context, actor money.PersonID, accountID int64, in Details) error {
	return s.writePaying(ctx, actor, accountID, RightsEdit, func(tx pgx.Tx, _ Rights) error {
		return s.setDetailsTx(ctx, tx, actor, accountID, in)
	})
}

// setDetailsTx is SetDetails inside the caller's transaction, after the
// caller has checked the actor's rights. It makes the bill of the account's
// payment, or brings it in line. The payer of a split one who changes Paid from
// changes that of the split too. The past due dates stay as they were: see terms.go.
func (s *Service) setDetailsTx(ctx context.Context, tx pgx.Tx, actor money.PersonID, accountID int64, in Details) error {
	var kind string
	if err := tx.QueryRow(ctx, `select kind from accounts where id = $1`, accountID).Scan(&kind); err != nil {
		return fmt.Errorf("read account %d: %w", accountID, err)
	}
	cur, err := readDetails(ctx, tx, accountID)
	if err != nil {
		return err
	}
	// A change that does not say how the card is paid keeps it.
	if kind == KindCard && in.CardPayment == "" && cur != nil {
		in.CardPayment = cur.CardPayment
		if in.CardPayment == CardPaymentAmount && in.PaymentCents == nil {
			in.PaymentCents = cur.PaymentCents
		}
	}
	d, err := in.validate(kind)
	if err != nil {
		return err
	}
	// An unchanged paying account is not checked again: an editor with only
	// view rights on it can still change the other details. They must still see
	// it, so a guess at an account they cannot see is refused the same way
	// whether or not it matches.
	var curFrom *int64
	if cur != nil {
		curFrom = cur.PaidFromAccountID
	}
	if d.PaidFromAccountID != nil && !money.Same(curFrom, d.PaidFromAccountID) {
		if err := checkPaidFrom(ctx, tx, actor, *d.PaidFromAccountID, "paidFromAccountId"); err != nil {
			return err
		}
	} else if d.PaidFromAccountID != nil {
		if _, err := rightsOn(ctx, tx, actor, *d.PaidFromAccountID); errors.Is(err, ErrNotFound) {
			return &ValidationError{Field: "paidFromAccountId", Message: paidFromMessage}
		} else if err != nil {
			return err
		}
	}
	// A paying account the actor cannot see stays: they cannot have meant to
	// clear what they were never shown. The owner's explicit clear removes it.
	if d.PaidFromAccountID == nil && cur != nil && cur.PaidFromAccountID != nil {
		owner := false
		if in.PaidFromClear {
			if err := tx.QueryRow(ctx, `select owner_id = $2 from accounts where id = $1`, accountID, int64(actor)).Scan(&owner); err != nil {
				return fmt.Errorf("read account %d: %w", accountID, err)
			}
		}
		if _, err := rightsOn(ctx, tx, actor, *cur.PaidFromAccountID); errors.Is(err, ErrNotFound) && !owner {
			d.PaidFromAccountID = cur.PaidFromAccountID
		} else if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
	}
	var before *detailsRecord
	if cur != nil {
		r := cur.record()
		before = &r
	}
	after := d.record()
	if before != nil && reflect.DeepEqual(*before, after) {
		return nil
	}
	was := cur
	if cur != nil {
		if was, err = s.startOfDay(ctx, tx, actor, accountID, cur); err != nil {
			return err
		}
	}
	var shown []Due
	if kind == KindPromotion && cur != nil {
		if shown, err = s.ownersDue(ctx, tx, accountID); err != nil {
			return err
		}
	}
	if err := storeDetails(ctx, tx, accountID, d); err != nil {
		return err
	}
	a, err := s.readDueAccount(ctx, tx, accountID)
	if err != nil {
		return err
	}
	if b, sp, ok, err := accountBill(ctx, tx, accountID); err != nil {
		return err
	} else if ok && sp != nil && was != nil {
		if err := s.noteDetails(ctx, tx, b, *sp, *was); err != nil {
			return err
		}
	}
	if err := s.startTerm(ctx, tx, termChange{account: a, to: d.term(), shown: shown}); err != nil {
		return err
	}
	if err := s.checkPayoff(ctx, tx, a); err != nil {
		return err
	}
	if err := s.followTerms(ctx, tx, accountID); err != nil {
		return err
	}
	// A new end date makes earlier dismissals of the warning stale: the warning
	// stays until the new end.
	if cur == nil || !equalDate(cur.PromoEndOn, d.PromoEndOn) {
		if _, err := tx.Exec(ctx, `delete from promotion_dismissals where account_id = $1 and promotion_id is null`, accountID); err != nil {
			return fmt.Errorf("clear dismissed warnings: %w", err)
		}
	}
	if err := record(ctx, tx, accountID, &actor, ActionDetails, before, after); err != nil {
		return err
	}
	if cur != nil && !money.Same(cur.PaidFromAccountID, d.PaidFromAccountID) {
		if _, sp, _, err := accountBill(ctx, tx, accountID); err != nil {
			return err
		} else if sp != nil && sp.Payer == actor {
			if err := storePaying(ctx, tx, sp, d.PaidFromAccountID); err != nil {
				return err
			}
		}
	}
	if err := s.followDetails(ctx, tx, actor, accountID, was); err != nil {
		return err
	}
	_, sp, _, err := accountBill(ctx, tx, accountID)
	if err != nil || sp == nil {
		return err
	}
	return s.splits.JoinHistory(ctx, tx, sp.GroupID)
}

// storeDetails stores the details d of an account.
func storeDetails(ctx context.Context, tx pgx.Tx, accountID int64, d Details) error {
	if _, err := tx.Exec(ctx, `insert into account_details (account_id, due_day, rate_bp, min_payment_cents, min_payment_bp,
				min_payment_floor_cents, payment_cents, term_months, payoff_on, promo_end_on, post_promo_rate_bp,
				paid_from_account_id, purchase_on, purchase_cents, payoff_days,
				original_cents, first_payment_on, loan_type, card_payment)
			values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, nullif($19, ''))
			on conflict (account_id) do update set due_day = excluded.due_day, rate_bp = excluded.rate_bp,
				min_payment_cents = excluded.min_payment_cents, min_payment_bp = excluded.min_payment_bp,
				min_payment_floor_cents = excluded.min_payment_floor_cents, payment_cents = excluded.payment_cents,
				term_months = excluded.term_months, payoff_on = excluded.payoff_on,
				promo_end_on = excluded.promo_end_on, post_promo_rate_bp = excluded.post_promo_rate_bp,
				paid_from_account_id = excluded.paid_from_account_id, purchase_on = excluded.purchase_on,
				purchase_cents = excluded.purchase_cents, payoff_days = excluded.payoff_days,
				original_cents = excluded.original_cents, first_payment_on = excluded.first_payment_on,
				loan_type = excluded.loan_type, card_payment = excluded.card_payment`,
		accountID, d.DueDay, int32(d.RateBP), d.MinPaymentCents, d.MinPaymentBP, d.MinPaymentFloorCents,
		d.PaymentCents, d.TermMonths, d.PayoffOn, d.PromoEndOn, d.PostPromoRateBP, d.PaidFromAccountID,
		d.PurchaseOn, d.PurchaseCents, d.PayoffDays, d.OriginalCents, d.FirstPaymentOn, d.LoanType, d.CardPayment); err != nil {
		return fmt.Errorf("store details: %w", err)
	}
	return nil
}

// startOfDay makes the changes of the details on one day one change. It brings a locked
// account whose bill a group splits back to how it was before the first of them, while
// nothing but the details changed since, and returns the details of then. Else it returns
// cur, the details of now. The caller makes the next change and brings the entries in line.
func (s *Service) startOfDay(ctx context.Context, tx pgx.Tx, actor money.PersonID, accountID int64, cur *Details) (*Details, error) {
	b, sp, ok, err := accountBill(ctx, tx, accountID)
	if err != nil || !ok || sp == nil {
		return cur, err
	}
	was, err := s.detailsBefore(ctx, tx, b)
	if err != nil || was == nil {
		return cur, err
	}
	if err := storeDetails(ctx, tx, accountID, was.details); err != nil {
		return nil, err
	}
	a, err := s.readDueAccount(ctx, tx, accountID)
	if err != nil {
		return nil, err
	}
	if err := s.startTerm(ctx, tx, termChange{account: a, to: was.details.term()}); err != nil {
		return nil, err
	}
	if err := s.bringDetailsBack(ctx, tx, actor, b, *sp, *was); err != nil {
		return nil, err
	}
	return readDetails(ctx, tx, accountID)
}

// followDetails is followAccount after the details of a locked account changed from was. The
// payments that a new amount leaves free go to the due dates still open.
func (s *Service) followDetails(ctx context.Context, tx pgx.Tx, actor money.PersonID, accountID int64, was *Details) error {
	det, err := readDetails(ctx, tx, accountID)
	if err != nil {
		return err
	}
	b, sp, ok, err := accountBill(ctx, tx, accountID)
	if err != nil {
		return err
	}
	if !ok || sp == nil || was == nil {
		return s.followAccount(ctx, tx, actor, accountID, nil)
	}
	if same, err := sameTerms(ctx, tx, accountID); err != nil {
		return err
	} else if same {
		if err := s.followAccount(ctx, tx, actor, accountID, nil); err != nil {
			return err
		}
		return noteDetailsAfter(ctx, tx, b)
	}
	if err := s.followAccount(ctx, tx, actor, accountID, s.newDetails(was, det)); err != nil {
		return err
	}
	if b, sp, ok, err = accountBill(ctx, tx, accountID); err != nil || !ok || sp == nil {
		return err
	}
	if err := s.freeForNew(ctx, tx, accountID, sp, was, det); err != nil {
		return err
	}
	if err := s.givePayments(ctx, tx, &actor, b, sp, change{}); err != nil {
		return err
	}
	return noteDetailsAfter(ctx, tx, b)
}

// freeForNew takes the payments off the due dates that the split sp shares when the new
// details give this month a due date before them, and the old ones gave it none. So the
// oldest goes to that one, which nobody shares, and givePayments brings the others back.
func (s *Service) freeForNew(ctx context.Context, tx pgx.Tx, accountID int64, sp *splits.Split, was, det *Details) error {
	a, err := s.readDueAccount(ctx, tx, accountID)
	if err != nil {
		return err
	}
	month := months.Of(s.today())
	if had, ok := was.dates().on(month); ok && !had.Before(months.DateOf(a.createdAt)) {
		return nil
	}
	on, ok := det.dates().on(month)
	if !ok || on.Before(s.today()) || !on.Before(sp.FromOn) {
		return nil
	}
	days, err := financeDaysOf(ctx, tx, sp.Payer)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update payment_links l set bill_due_id = null from bill_dues d
		where d.id = l.bill_due_id and l.target_account_id = $1 and l.snap_posted_on >= $2 and d.scheduled_on >= $3 and d.closed_at is null
			and not `+splits.DueSettledSQL("d.id"), accountID, startOf(on, days, det), sp.FromOn); err != nil {
		return fmt.Errorf("free the payments of account %d: %w", accountID, err)
	}
	return nil
}

// ownersDue returns an account's amounts due as its owner sees them.
func (s *Service) ownersDue(ctx context.Context, tx pgx.Tx, accountID int64) ([]Due, error) {
	a, err := s.readDueAccount(ctx, tx, accountID)
	if err != nil {
		return nil, err
	}
	var owner int64
	if err := tx.QueryRow(ctx, `select owner_id from accounts where id = $1`, accountID).Scan(&owner); err != nil {
		return nil, fmt.Errorf("read the owner of account %d: %w", accountID, err)
	}
	days, err := financeDaysOf(ctx, tx, money.PersonID(owner))
	if err != nil {
		return nil, err
	}
	return dueItems(ctx, tx, a, days, s.today())
}

// Details returns an account's details, or nil when none are set. Anyone who
// can see the account can read them. PaidFromAccountID is nil for someone
// who cannot see that account.
func (s *Service) Details(ctx context.Context, actor money.PersonID, accountID int64) (*Details, error) {
	var out *Details
	err := s.readAccount(ctx, actor, accountID, RightsView, func(tx pgx.Tx, _ Rights) (err error) {
		out, err = readDetails(ctx, tx, accountID)
		if err != nil || out == nil || out.PaidFromAccountID == nil {
			return err
		}
		if _, err := rightsOn(ctx, tx, actor, *out.PaidFromAccountID); errors.Is(err, ErrNotFound) {
			out.PaidFromAccountID = nil
		} else if err != nil {
			return err
		}
		return nil
	})
	return out, err
}

// PromotionInput adds a 0% promotion inside a card. Balance is the remaining
// amount owed, positive. PurchaseCents is the amount of the purchase. PayoffDays
// is how many days before EndOn to pay it off, nil for the end date.
// PaymentCents may be 0: some lenders take no payment until the end.
type PromotionInput struct {
	Name            string
	PurchaseOn      time.Time
	EndOn           time.Time
	PaymentCents    money.Cents
	PostPromoRateBP money.RateBP
	Balance         money.Cents
	PurchaseCents   money.Cents
	PayoffDays      *int
	// TransactionID is a charge on the card the promotion comes from. Its
	// date and amount are the purchase date and amount, and its description
	// is the name when Name is empty.
	TransactionID *int64
}

// Promotion is a 0% promotion inside a card. Balance is its latest confirmed
// remaining balance with the bank's sign: negative when owed. BalanceOn is
// that balance's day. PurchaseCents is 0 for a promotion added before
// purchase amounts were asked for.
type Promotion struct {
	ID              int64
	AccountID       int64
	Name            string
	PurchaseOn      time.Time
	EndOn           time.Time
	PaymentCents    money.Cents
	PostPromoRateBP money.RateBP
	Balance         money.Cents
	BalanceOn       time.Time
	PurchaseCents   money.Cents
	PayoffDays      *int
	// TransactionID is the charge the promotion was made from, nil when it
	// was typed in.
	TransactionID *int64
}

type promotionRecord struct {
	ID              int64        `json:"id"`
	Name            string       `json:"name"`
	PurchaseOn      string       `json:"purchaseOn"`
	EndOn           string       `json:"endOn"`
	PaymentCents    money.Cents  `json:"paymentCents"`
	PostPromoRateBP money.RateBP `json:"postPromoRateBp"`
	BalanceCents    money.Cents  `json:"balanceCents"`
	PurchaseCents   money.Cents  `json:"purchaseCents,omitempty"`
	PayoffDays      *int         `json:"payoffDays,omitempty"`
	TransactionID   *int64       `json:"transactionId,omitempty"`
}

func (p Promotion) record() promotionRecord {
	return promotionRecord{p.ID, p.Name, p.PurchaseOn.Format(time.DateOnly), p.EndOn.Format(time.DateOnly),
		p.PaymentCents, p.PostPromoRateBP, p.Balance, p.PurchaseCents, p.PayoffDays, p.TransactionID}
}

// promotionChangeRecord is what UpdatePromotion changes, as account history
// stores it.
type promotionChangeRecord struct {
	ID            int64       `json:"id"`
	Name          string      `json:"name"`
	PurchaseCents money.Cents `json:"purchaseCents,omitempty"`
	PayoffDays    *int        `json:"payoffDays,omitempty"`
}

// checkPromotionSettings checks a promotion's purchase amount and payoff
// days.
func checkPromotionSettings(purchase money.Cents, payoffDays *int, purchaseOn, endOn time.Time) error {
	if purchase < 1 || purchase > money.MaxBillCents {
		return &ValidationError{Field: "purchaseCents", Message: money.AmountRange}
	}
	if payoffDays != nil && (*payoffDays < 1 || *payoffDays > maxPayoffDays) {
		return &ValidationError{Field: "payoffDays", Message: "Enter 1 to 1095 days."}
	}
	if payoffBeforePurchase(endOn, payoffDays, purchaseOn) {
		return &ValidationError{Field: "payoffDays", Message: payoffBeforeMessage}
	}
	return nil
}

// AddPromotion adds a 0% promotion inside a card. It needs edit rights. The
// promotion's balance is stored as a confirmed balance dated today.
func (s *Service) AddPromotion(ctx context.Context, actor money.PersonID, accountID int64, in PromotionInput) (Promotion, error) {
	var out Promotion
	err := s.writeAccount(ctx, actor, accountID, RightsEdit, func(tx pgx.Tx, _ Rights) (err error) {
		out, err = s.addPromotionTx(ctx, tx, actor, accountID, in)
		return err
	})
	if err != nil {
		return Promotion{}, err
	}
	return out, nil
}

// addPromotionTx is AddPromotion inside the caller's transaction, after the
// caller has checked the actor's rights.
func (s *Service) addPromotionTx(ctx context.Context, tx pgx.Tx, actor money.PersonID, accountID int64, in PromotionInput) (Promotion, error) {
	var kind string
	if err := tx.QueryRow(ctx, `select kind from accounts where id = $1`, accountID).Scan(&kind); err != nil {
		return Promotion{}, fmt.Errorf("read account %d: %w", accountID, err)
	}
	if in.TransactionID != nil {
		if err := fromTransaction(ctx, tx, accountID, &in); err != nil {
			return Promotion{}, err
		}
	}
	// The fields are checked before the kind, so a request with a bad field
	// answers 422 whatever the kind.
	name := strings.TrimSpace(in.Name)
	if n := utf8.RuneCountInString(name); n < 1 || n > maxName {
		return Promotion{}, &ValidationError{Field: "name", Message: "A name is 1 to 60 characters."}
	}
	if in.PurchaseOn.IsZero() {
		return Promotion{}, &ValidationError{Field: "purchaseOn", Message: "Enter the purchase date."}
	}
	purchase, end := months.DateOf(in.PurchaseOn), months.DateOf(in.EndOn)
	if !end.After(purchase) {
		return Promotion{}, &ValidationError{Field: "endOn", Message: "The end date comes after the purchase date."}
	}
	if in.PaymentCents < 0 || in.PaymentCents > money.MaxBillCents {
		return Promotion{}, &ValidationError{Field: "paymentCents", Message: money.AmountRangeZero}
	}
	if in.PostPromoRateBP < 0 || in.PostPromoRateBP > money.MaxRateBP {
		return Promotion{}, &ValidationError{Field: "postPromoRateBp", Message: "Enter a rate from 0% to 100%."}
	}
	if in.Balance < 1 || in.Balance > money.MaxBillCents {
		return Promotion{}, &ValidationError{Field: "balanceCents", Message: money.AmountRange}
	}
	if err := checkPromotionSettings(in.PurchaseCents, in.PayoffDays, purchase, end); err != nil {
		return Promotion{}, err
	}
	if kind != KindCard {
		return Promotion{}, &ConflictError{Reason: "Only a card holds promotions."}
	}
	today := s.today()
	var id int64
	if err := tx.QueryRow(ctx, `insert into promotions (account_id, name, purchase_on, end_on, payment_cents, post_promo_rate_bp,
			purchase_cents, payoff_days, transaction_id)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9) returning id`, accountID, name, purchase, end, int64(in.PaymentCents),
		int32(in.PostPromoRateBP), int64(in.PurchaseCents), in.PayoffDays, in.TransactionID).Scan(&id); err != nil {
		return Promotion{}, fmt.Errorf("add promotion: %w", err)
	}
	if _, err := tx.Exec(ctx, `insert into confirmed_balances (account_id, promotion_id, on_day, balance_cents, confirmed_by)
		values ($1, $2, $3, $4, $5)`, accountID, id, today, -int64(in.Balance), int64(actor)); err != nil {
		return Promotion{}, fmt.Errorf("store promotion balance: %w", err)
	}
	out := Promotion{ID: id, AccountID: accountID, Name: name, PurchaseOn: purchase, EndOn: end,
		PaymentCents: in.PaymentCents, PostPromoRateBP: in.PostPromoRateBP, Balance: -in.Balance, BalanceOn: today,
		PurchaseCents: in.PurchaseCents, PayoffDays: in.PayoffDays, TransactionID: in.TransactionID}
	a, err := s.readDueAccount(ctx, tx, accountID)
	if err != nil {
		return Promotion{}, err
	}
	if err := s.startTerm(ctx, tx, termChange{account: a, promotion: id, to: term{payoffOn: payoffDate(end, in.PayoffDays)}}); err != nil {
		return Promotion{}, err
	}
	return out, record(ctx, tx, accountID, &actor, ActionPromotionAdded, nil, out.record())
}

// fromTransaction fills in's purchase date, purchase amount and, when empty,
// name from the charge in.TransactionID. The charge must be a posted charge
// on the account that is not already a promotion's.
func fromTransaction(ctx context.Context, tx pgx.Tx, accountID int64, in *PromotionInput) error {
	var on time.Time
	var amount int64
	var desc string
	var pending, taken, paying bool
	err := tx.QueryRow(ctx, `select t.posted_on, t.amount_cents, t.description, t.pending,
			exists (select 1 from promotions p where p.transaction_id = t.id),
			exists (select 1 from payment_links l where l.transaction_id = t.id)
		from transactions t where t.id = $1 and t.account_id = $2 and t.source <> 'expected'`,
		*in.TransactionID, accountID).Scan(&on, &amount, &desc, &pending, &taken, &paying)
	if err == nil && paying {
		return &ValidationError{Field: "transactionId", Message: "A payment to another account cannot be a promotion."}
	}
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (amount >= 0 || pending) {
		return &ValidationError{Field: "transactionId", Message: "Choose a posted charge on this card."}
	}
	if err != nil {
		return fmt.Errorf("read transaction %d: %w", *in.TransactionID, err)
	}
	if taken {
		return &ConflictError{Reason: "This transaction is already a promotion."}
	}
	in.PurchaseOn, in.PurchaseCents = on, money.Cents(-amount)
	if strings.TrimSpace(in.Name) == "" {
		in.Name = cutRunes(strings.TrimSpace(desc), maxName)
	}
	return nil
}

// cutRunes returns s cut to at most n runes.
func cutRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return strings.TrimSpace(string(r[:n]))
	}
	return s
}

// PromotionUpdate changes a promotion's settings. A nil field stays as it
// is. ClearPayoffDays removes the payoff days; it wins over a value given
// with it.
type PromotionUpdate struct {
	Name            *string
	PurchaseCents   *money.Cents
	PayoffDays      *int
	ClearPayoffDays bool
}

// UpdatePromotion changes the name, purchase amount or payoff days of a
// promotion inside the account. It needs edit
// rights. A change writes a history row; the same values write nothing.
func (s *Service) UpdatePromotion(ctx context.Context, actor money.PersonID, accountID, promotionID int64, in PromotionUpdate) error {
	return s.writeAccount(ctx, actor, accountID, RightsEdit, func(tx pgx.Tx, _ Rights) error {
		promos, err := readPromotions(ctx, tx, accountID)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(promos, func(p Promotion) bool { return p.ID == promotionID })
		if i < 0 {
			return ErrNotFound
		}
		cur := promos[i]
		next := cur
		if in.Name != nil {
			next.Name = strings.TrimSpace(*in.Name)
			if n := utf8.RuneCountInString(next.Name); n < 1 || n > maxName {
				return &ValidationError{Field: "name", Message: "A name is 1 to 60 characters."}
			}
		}
		if in.PurchaseCents != nil {
			next.PurchaseCents = *in.PurchaseCents
		}
		if in.PayoffDays != nil {
			next.PayoffDays = in.PayoffDays
		}
		if in.ClearPayoffDays {
			next.PayoffDays = nil
		}
		if err := checkPromotionSettings(next.PurchaseCents, next.PayoffDays, next.PurchaseOn, next.EndOn); err != nil {
			return err
		}
		before := promotionChangeRecord{cur.ID, cur.Name, cur.PurchaseCents, cur.PayoffDays}
		after := promotionChangeRecord{next.ID, next.Name, next.PurchaseCents, next.PayoffDays}
		if reflect.DeepEqual(before, after) {
			return nil
		}
		shown, err := s.ownersDue(ctx, tx, accountID)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `update promotions set name = $2, purchase_cents = $3, payoff_days = $4
			where id = $1`, promotionID, next.Name, int64(next.PurchaseCents), next.PayoffDays); err != nil {
			return fmt.Errorf("update promotion: %w", err)
		}
		a, err := s.readDueAccount(ctx, tx, accountID)
		if err != nil {
			return err
		}
		if err := s.startTerm(ctx, tx, termChange{account: a, promotion: promotionID, to: term{payoffOn: payoffDate(next.EndOn, next.PayoffDays)}, shown: shown}); err != nil {
			return err
		}
		return record(ctx, tx, accountID, &actor, ActionPromotionChanged, before, after)
	})
}

// Promotions lists the promotions inside a card, by purchase date. Anyone who
// can see the account can read them.
func (s *Service) Promotions(ctx context.Context, actor money.PersonID, accountID int64) ([]Promotion, error) {
	var out []Promotion
	err := s.readAccount(ctx, actor, accountID, RightsView, func(tx pgx.Tx, _ Rights) (err error) {
		out, err = readPromotions(ctx, tx, accountID)
		return err
	})
	return out, err
}

func readPromotions(ctx context.Context, q querier, accountID int64) ([]Promotion, error) {
	rows, err := q.Query(ctx, `select p.id, p.account_id, p.name, p.purchase_on, p.end_on, p.payment_cents, p.post_promo_rate_bp,
			coalesce(b.balance_cents, 0), coalesce(b.on_day, p.purchase_on), coalesce(p.purchase_cents, 0), p.payoff_days,
			p.transaction_id
		from promotions p
		left join lateral (
			select balance_cents, on_day from confirmed_balances
			where promotion_id = p.id order by on_day desc, id desc limit 1
		) b on true
		where p.account_id = $1 order by p.purchase_on, p.id`, accountID)
	if err != nil {
		return nil, fmt.Errorf("list promotions: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Promotion, error) {
		var p Promotion
		var payment, balance, purchase int64
		var rate int32
		err := r.Scan(&p.ID, &p.AccountID, &p.Name, &p.PurchaseOn, &p.EndOn, &payment, &rate, &balance, &p.BalanceOn,
			&purchase, &p.PayoffDays, &p.TransactionID)
		p.PaymentCents, p.PostPromoRateBP, p.Balance = money.Cents(payment), money.RateBP(rate), money.Cents(balance)
		p.PurchaseCents = money.Cents(purchase)
		return p, err
	})
	if err != nil {
		return nil, fmt.Errorf("list promotions: %w", err)
	}
	if out == nil {
		out = []Promotion{}
	}
	return out, nil
}

// equalDate reports whether two optional dates are both nil or the same day.
func equalDate(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}
