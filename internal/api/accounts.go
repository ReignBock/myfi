package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/api/gen"
	"github.com/ReignBock/myfi/internal/money"
)

// Amounts keep the bank's sign in accounts, transactions, balances and
// predictions: positive is money into the account. Amounts due, payments,
// planned payments and details are positive. Every predicted value goes out
// with its predicted flag.

func date(t time.Time) openapi_types.Date { return openapi_types.Date{Time: t} }

func datePtr(t *time.Time) *openapi_types.Date {
	if t == nil {
		return nil
	}
	d := date(*t)
	return &d
}

func timePtr(d *openapi_types.Date) *time.Time {
	if d == nil {
		return nil
	}
	t := d.Time
	return &t
}

func centsPtr(c *money.Cents) *int64 {
	if c == nil {
		return nil
	}
	v := int64(*c)
	return &v
}

func toCentsPtr(v *int64) *money.Cents {
	if v == nil {
		return nil
	}
	c := money.Cents(*v)
	return &c
}

// rateOf returns v as a rate. A value outside 0 to 100% becomes -1, which the
// service refuses, so a huge number cannot wrap into a valid one.
func rateOf(v int) money.RateBP {
	if v < 0 || v > int(money.MaxRateBP) {
		return -1
	}
	return money.RateBP(v)
}

func view(p *string) accounts.View {
	if p == nil {
		return accounts.ViewOurs
	}
	return accounts.View(*p)
}

func toAccount(a accounts.Account) gen.Account {
	out := gen.Account{Id: a.ID, OwnerId: int64(a.OwnerID), OwnerName: a.OwnerName, BankName: a.BankName, Name: a.Name,
		DisplayName: a.DisplayName, ShownName: a.ShownName(), Kind: gen.AccountKind(a.Kind), KindConfirmed: a.KindConfirmed,
		Currency: a.Currency, Manual: a.Manual, Hidden: a.Hidden, BalanceCents: int64(a.Balance), Predicted: a.Predicted,
		AvailableCents: centsPtr(a.Available), LastSyncedAt: a.LastSyncedAt, Rights: gen.Rights(a.Rights),
		LoanType: loanTypePtr(a.LoanType), BankSite: a.BankSite, LoginLink: a.LoginLink}
	if !a.BalanceOn.IsZero() {
		d := date(a.BalanceOn)
		out.BalanceOn = &d
	}
	if !a.StartingOn.IsZero() {
		d := date(a.StartingOn)
		out.StartingOn = &d
		s := int64(a.StartingBalance)
		out.StartingBalanceCents = &s
	}
	if !a.EarlierOn.IsZero() {
		d := date(a.EarlierOn)
		out.EarlierOn = &d
		e := int64(a.EarlierBalance)
		out.EarlierBalanceCents = &e
	}
	return out
}

// loanTypePtr is a loan's type as the API gives it, nil when not chosen.
func loanTypePtr(t *string) *gen.LoanType {
	if t == nil {
		return nil
	}
	v := gen.LoanType(*t)
	return &v
}

func toAccounts(as []accounts.Account) []gen.Account {
	out := make([]gen.Account, 0, len(as))
	for _, a := range as {
		out = append(out, toAccount(a))
	}
	return out
}

func toDue(d accounts.Due) gen.Due {
	out := gen.Due{AccountId: d.AccountID, AccountName: d.AccountName, Kind: gen.AccountKind(d.Kind), DueOn: date(d.DueOn),
		AmountCents: int64(d.Amount), PaidCents: int64(d.Paid), Covered: d.Covered, Overdue: d.Overdue, Handled: d.Handled,
		Predicted: d.Predicted, SinceOn: date(d.SinceOn), Payoff: d.Payoff, PromotionId: d.PromotionID, OverdueSince: datePtr(d.OverdueSince)}
	if d.PromotionName != "" {
		n := d.PromotionName
		out.PromotionName = &n
	}
	if d.Settled {
		v := true
		out.Settled = &v
	}
	if d.Moved {
		v := true
		out.Moved = &v
	}
	if d.Movable {
		v := true
		out.Movable = &v
	}
	if d.OnFinanceDay {
		v := true
		out.OnFinanceDay = &v
	}
	if d.Planned != nil {
		p := int64(*d.Planned)
		out.PlannedCents = &p
	}
	if d.HasFinanceDay {
		fd := date(d.FinanceDay)
		out.FinanceDay = &fd
	}
	return out
}

func toDues(ds []accounts.Due) []gen.Due {
	out := make([]gen.Due, 0, len(ds))
	for _, d := range ds {
		out = append(out, toDue(d))
	}
	return out
}

func toTransaction(t accounts.Transaction) gen.Transaction {
	links := make([]gen.LinkSummary, 0, len(t.Links))
	for _, l := range t.Links {
		s := gen.LinkSummary{Kind: gen.LinkSummaryKind(l.Kind), Automatic: l.Automatic, GroupId: l.GroupID, EntryId: l.EntryID, BillId: l.BillID, ScheduledOn: datePtr(l.ScheduledOn),
			TargetAccountId: l.TargetAccountID, CanSplit: trueOrNil(l.CanSplit)}
		if l.TargetName != "" {
			name := l.TargetName
			s.TargetName = &name
		}
		links = append(links, s)
	}
	repeat := gen.Repeat(t.Repeat)
	if repeat == "" {
		repeat = gen.RepeatNone
	}
	return gen.Transaction{Id: t.ID, AccountId: t.AccountID, PostedOn: date(t.PostedOn), AmountCents: int64(t.Amount),
		Description: t.Description, Source: gen.TransactionSource(t.Source), Pending: t.Pending, Repeat: repeat, Links: links,
		Match: toExpectedMatch(t.Match), Interest: t.Interest,
		BillDue: trueOrNil(t.BillDue), BillId: t.BillID, ScheduledOn: datePtr(t.ScheduledOn)}
}

// fromEntry reads an entry. A repeat left out is empty: none when adding,
// no change when changing.
func fromEntry(in *gen.EntryInput) accounts.EntryInput {
	out := accounts.EntryInput{PostedOn: in.PostedOn.Time, Amount: money.Cents(in.AmountCents), Description: in.Description}
	if in.Repeat != nil {
		out.Repeat = string(*in.Repeat)
	}
	return out
}

// A transaction page cursor is the last row's posted day and ID, as
// base64url("2006-01-02.<id>"). Clients treat it as opaque. The MCP tools
// use the same cursors.

// EncodeCursor writes a transaction page cursor. Nil gives nil.
func EncodeCursor(c *accounts.TxCursor) *string {
	if c == nil {
		return nil
	}
	s := base64.RawURLEncoding.EncodeToString([]byte(c.PostedOn.Format(time.DateOnly) + "." + strconv.FormatInt(c.ID, 10)))
	return &s
}

var errBadCursor = &accounts.ValidationError{Field: "cursor", Message: "This cursor is not valid. Start again from the first page."}

// DecodeCursor reads a transaction page cursor. Nil gives nil; one that is
// not valid is a validation error on "cursor".
func DecodeCursor(s *string) (*accounts.TxCursor, error) {
	if s == nil {
		return nil, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(*s)
	if err != nil {
		return nil, errBadCursor
	}
	day, id, ok := strings.Cut(string(raw), ".")
	if !ok {
		return nil, errBadCursor
	}
	on, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return nil, errBadCursor
	}
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil || n < 0 {
		return nil, errBadCursor
	}
	return &accounts.TxCursor{PostedOn: on, ID: n}, nil
}

// ListAccounts lists the accounts the caller can see in a view.
func (s *Server) ListAccounts(ctx context.Context, req gen.ListAccountsRequestObject) (gen.ListAccountsResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	as, err := s.Accounts.ListAccounts(ctx, me, view((*string)(req.Params.View)))
	if err != nil {
		return nil, err
	}
	return gen.ListAccounts200JSONResponse(toAccounts(as)), nil
}

// CreateManualAccount adds a manual account.
func (s *Server) CreateManualAccount(ctx context.Context, req gen.CreateManualAccountRequestObject) (gen.CreateManualAccountResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	in := accounts.ManualInput{Name: req.Body.Name, Kind: string(req.Body.Kind),
		StartingBalance: money.Cents(req.Body.StartingBalanceCents), StartingOn: req.Body.StartingOn.Time}
	if req.Body.Details != nil {
		d := fromDetails(req.Body.Details)
		in.Details = &d
	}
	if req.Body.Promotions != nil {
		for _, p := range *req.Body.Promotions {
			in.Promotions = append(in.Promotions, fromPromotionInput(p))
		}
	}
	a, err := s.Accounts.CreateManual(ctx, me, in)
	if err != nil {
		return nil, err
	}
	return gen.CreateManualAccount201JSONResponse(toAccount(a)), nil
}

// GetAccount shows one account.
func (s *Server) GetAccount(ctx context.Context, req gen.GetAccountRequestObject) (gen.GetAccountResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	a, err := s.Accounts.GetAccount(ctx, me, req.AccountId)
	if err != nil {
		return nil, err
	}
	return gen.GetAccount200JSONResponse(toAccount(a)), nil
}

// UpdateAccount changes an account's display name, login page, kind or hidden flag.
func (s *Server) UpdateAccount(ctx context.Context, req gen.UpdateAccountRequestObject) (gen.UpdateAccountResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	a, err := s.Accounts.UpdateAccount(ctx, me, req.AccountId, accounts.AccountUpdate{DisplayName: req.Body.DisplayName,
		Kind: (*string)(req.Body.Kind), Hidden: req.Body.Hidden, LoginLink: req.Body.LoginLink})
	if err != nil {
		return nil, err
	}
	return gen.UpdateAccount200JSONResponse(toAccount(a)), nil
}

// RemoveAccount removes an account from myFi.
func (s *Server) RemoveAccount(ctx context.Context, req gen.RemoveAccountRequestObject) (gen.RemoveAccountResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Accounts.RemoveAccount(ctx, me, req.AccountId); err != nil {
		return nil, err
	}
	return gen.RemoveAccount204Response{}, nil
}

// ListAccountShares lists who an account is shared with.
func (s *Server) ListAccountShares(ctx context.Context, req gen.ListAccountSharesRequestObject) (gen.ListAccountSharesResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	shares, err := s.Accounts.Shares(ctx, me, req.AccountId)
	if err != nil {
		return nil, err
	}
	out := make(gen.ListAccountShares200JSONResponse, 0, len(shares))
	for _, sh := range shares {
		out = append(out, gen.Share{PersonId: int64(sh.PersonID), PersonName: sh.PersonName, Rights: gen.ShareRights(sh.Rights)})
	}
	return out, nil
}

// SetAccountShare gives a person view or edit rights, or removes them.
func (s *Server) SetAccountShare(ctx context.Context, req gen.SetAccountShareRequestObject) (gen.SetAccountShareResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	r := accounts.Rights(req.Body.Rights)
	if req.Body.Rights == gen.ShareInputRightsNone {
		r = ""
	}
	if err := s.Accounts.Share(ctx, me, req.AccountId, money.PersonID(req.PersonId), r); err != nil {
		return nil, err
	}
	return gen.SetAccountShare204Response{}, nil
}

// cardPayments are the API's names for how a card is paid.
var cardPayments = map[gen.CardPayment]string{
	gen.CardPaymentDueDate:    accounts.CardPaymentDueDate,
	gen.CardPaymentFinanceDay: accounts.CardPaymentFinanceDay,
	gen.CardPaymentAmount:     accounts.CardPaymentAmount,
}

func toDetails(d accounts.Details) gen.AccountDetails {
	out := gen.AccountDetails{DueDay: d.DueDay, RateBp: int(d.RateBP), MinPaymentCents: centsPtr(d.MinPaymentCents),
		MinPaymentFloorCents: centsPtr(d.MinPaymentFloorCents), PaymentCents: centsPtr(d.PaymentCents),
		TermMonths: d.TermMonths, PayoffOn: datePtr(d.PayoffOn), PromoEndOn: datePtr(d.PromoEndOn),
		PurchaseOn: datePtr(d.PurchaseOn), PurchaseCents: centsPtr(d.PurchaseCents), PayoffDays: d.PayoffDays,
		OriginalCents:  centsPtr(d.OriginalCents),
		FirstPaymentOn: datePtr(d.FirstPaymentOn), PaidFromAccountId: d.PaidFromAccountID,
		LoanType: loanTypePtr(d.LoanType)}
	for api, stored := range cardPayments {
		if stored == d.CardPayment {
			out.CardPayment = &api
		}
	}
	if d.MinPaymentBP != nil {
		v := int(*d.MinPaymentBP)
		out.MinPaymentBp = &v
	}
	if d.PostPromoRateBP != nil {
		v := int(*d.PostPromoRateBP)
		out.PostPromoRateBp = &v
	}
	return out
}

func fromDetails(in *gen.AccountDetails) accounts.Details {
	out := accounts.Details{DueDay: in.DueDay, RateBP: rateOf(in.RateBp), MinPaymentCents: toCentsPtr(in.MinPaymentCents),
		MinPaymentFloorCents: toCentsPtr(in.MinPaymentFloorCents), PaymentCents: toCentsPtr(in.PaymentCents),
		TermMonths: in.TermMonths, PayoffOn: timePtr(in.PayoffOn), PromoEndOn: timePtr(in.PromoEndOn),
		PurchaseOn: timePtr(in.PurchaseOn), PurchaseCents: toCentsPtr(in.PurchaseCents), PayoffDays: in.PayoffDays,
		OriginalCents:     toCentsPtr(in.OriginalCents),
		FirstPaymentOn:    timePtr(in.FirstPaymentOn),
		PaidFromAccountID: in.PaidFromAccountId, PaidFromClear: in.PaidFromClear != nil && *in.PaidFromClear}
	if in.CardPayment != nil {
		// An unknown value goes on as sent, for the service to refuse.
		v, ok := cardPayments[*in.CardPayment]
		if !ok {
			v = string(*in.CardPayment)
		}
		out.CardPayment = v
	}
	if in.LoanType != nil {
		v := string(*in.LoanType)
		out.LoanType = &v
	}
	if in.MinPaymentBp != nil {
		// Outside 0 to 100% becomes 0, which the service refuses.
		v := money.BasisPoints(0)
		if *in.MinPaymentBp > 0 && *in.MinPaymentBp <= int(money.Whole) {
			v = money.BasisPoints(*in.MinPaymentBp)
		}
		out.MinPaymentBP = &v
	}
	if in.PostPromoRateBp != nil {
		v := rateOf(*in.PostPromoRateBp)
		out.PostPromoRateBP = &v
	}
	return out
}

// GetAccountDetails shows a card, loan or promotion's details.
func (s *Server) GetAccountDetails(ctx context.Context, req gen.GetAccountDetailsRequestObject) (gen.GetAccountDetailsResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	d, err := s.Accounts.Details(ctx, me, req.AccountId)
	if err != nil {
		return nil, err
	}
	var out gen.DetailsView
	if d != nil {
		v := toDetails(*d)
		out.Details = &v
	}
	return gen.GetAccountDetails200JSONResponse(out), nil
}

// SetAccountDetails sets a card, loan or promotion's details.
func (s *Server) SetAccountDetails(ctx context.Context, req gen.SetAccountDetailsRequestObject) (gen.SetAccountDetailsResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Accounts.SetDetails(ctx, me, req.AccountId, fromDetails(req.Body)); err != nil {
		return nil, err
	}
	return gen.SetAccountDetails204Response{}, nil
}

func toPromotion(p accounts.Promotion) gen.Promotion {
	out := gen.Promotion{Id: p.ID, AccountId: p.AccountID, Name: p.Name, PurchaseOn: date(p.PurchaseOn), EndOn: date(p.EndOn),
		PaymentCents: int64(p.PaymentCents), PostPromoRateBp: int(p.PostPromoRateBP), BalanceCents: int64(p.Balance),
		BalanceOn: date(p.BalanceOn), PayoffDays: p.PayoffDays,
		TransactionId: p.TransactionID}
	// 0 means the promotion was added before purchase amounts were asked for.
	if p.PurchaseCents > 0 {
		v := int64(p.PurchaseCents)
		out.PurchaseCents = &v
	}
	return out
}

// ListPromotions lists the promotions inside a card.
func (s *Server) ListPromotions(ctx context.Context, req gen.ListPromotionsRequestObject) (gen.ListPromotionsResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	ps, err := s.Accounts.Promotions(ctx, me, req.AccountId)
	if err != nil {
		return nil, err
	}
	out := make(gen.ListPromotions200JSONResponse, 0, len(ps))
	for _, p := range ps {
		out = append(out, toPromotion(p))
	}
	return out, nil
}

func fromPromotionInput(b gen.PromotionInput) accounts.PromotionInput {
	out := accounts.PromotionInput{EndOn: b.EndOn.Time,
		PaymentCents: money.Cents(b.PaymentCents), PostPromoRateBP: rateOf(b.PostPromoRateBp), Balance: money.Cents(b.BalanceCents),
		PayoffDays: b.PayoffDays, TransactionID: b.TransactionId}
	if b.Name != nil {
		out.Name = *b.Name
	}
	if b.PurchaseOn != nil {
		out.PurchaseOn = b.PurchaseOn.Time
	}
	if b.PurchaseCents != nil {
		out.PurchaseCents = money.Cents(*b.PurchaseCents)
	}
	return out
}

// AddPromotion adds a promotion inside a card.
func (s *Server) AddPromotion(ctx context.Context, req gen.AddPromotionRequestObject) (gen.AddPromotionResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	p, err := s.Accounts.AddPromotion(ctx, me, req.AccountId, fromPromotionInput(*req.Body))
	if err != nil {
		return nil, err
	}
	return gen.AddPromotion201JSONResponse(toPromotion(p)), nil
}

// ListAccountDue lists an account's amounts due.
func (s *Server) ListAccountDue(ctx context.Context, req gen.ListAccountDueRequestObject) (gen.ListAccountDueResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	ds, err := s.Accounts.DueFor(ctx, me, req.AccountId)
	if err != nil {
		return nil, err
	}
	return gen.ListAccountDue200JSONResponse(toDues(ds)), nil
}

// SetPlannedPayment plans a card payment for one due date.
func (s *Server) SetPlannedPayment(ctx context.Context, req gen.SetPlannedPaymentRequestObject) (gen.SetPlannedPaymentResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	amount := money.Cents(req.Body.AmountCents)
	if err := s.Accounts.SetPlannedPayment(ctx, me, req.AccountId, req.DueOn.Time, &amount); err != nil {
		return nil, err
	}
	return gen.SetPlannedPayment204Response{}, nil
}

// RemovePlannedPayment removes a planned card payment.
func (s *Server) RemovePlannedPayment(ctx context.Context, req gen.RemovePlannedPaymentRequestObject) (gen.RemovePlannedPaymentResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Accounts.SetPlannedPayment(ctx, me, req.AccountId, req.DueOn.Time, nil); err != nil {
		return nil, err
	}
	return gen.RemovePlannedPayment204Response{}, nil
}

// MarkDueHandled marks a past amount due handled: the regular payment, or a payoff.
func (s *Server) MarkDueHandled(ctx context.Context, req gen.MarkDueHandledRequestObject) (gen.MarkDueHandledResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	item := accounts.DueItem{Payoff: req.Params.Payoff != nil && *req.Params.Payoff, PromotionID: req.Params.PromotionId}
	if err := s.Accounts.MarkHandled(ctx, me, req.AccountId, req.DueOn.Time, item); err != nil {
		return nil, err
	}
	return gen.MarkDueHandled204Response{}, nil
}

// PreviewUnmarkDueHandled lists the payments that UnmarkDueHandled would move.
func (s *Server) PreviewUnmarkDueHandled(ctx context.Context, req gen.PreviewUnmarkDueHandledRequestObject) (gen.PreviewUnmarkDueHandledResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	item := accounts.DueItem{Payoff: req.Params.Payoff != nil && *req.Params.Payoff, PromotionID: req.Params.PromotionId}
	moves, err := s.Accounts.PreviewUnmark(ctx, me, req.AccountId, req.DueOn.Time, item)
	if err != nil {
		return nil, err
	}
	out := make(gen.PreviewUnmarkDueHandled200JSONResponse, len(moves))
	for i, m := range moves {
		out[i] = gen.PaymentMove{PostedOn: date(m.On), AmountCents: int64(m.Amount), Yours: m.Yours, CountsFor: []openapi_types.Date{}}
		for _, on := range m.For {
			out[i].CountsFor = append(out[i].CountsFor, date(on))
		}
	}
	return out, nil
}

// UnmarkDueHandled takes back MarkDueHandled.
func (s *Server) UnmarkDueHandled(ctx context.Context, req gen.UnmarkDueHandledRequestObject) (gen.UnmarkDueHandledResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	item := accounts.DueItem{Payoff: req.Params.Payoff != nil && *req.Params.Payoff, PromotionID: req.Params.PromotionId}
	if err := s.Accounts.UnmarkHandled(ctx, me, req.AccountId, req.DueOn.Time, item); err != nil {
		return nil, err
	}
	return gen.UnmarkDueHandled204Response{}, nil
}

// ListTransactions lists a page of an account's transactions.
func (s *Server) ListTransactions(ctx context.Context, req gen.ListTransactionsRequestObject) (gen.ListTransactionsResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	after, err := DecodeCursor(req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	limit := 100
	if req.Params.Limit != nil {
		if limit = *req.Params.Limit; limit < 1 || limit > 100 {
			return nil, &accounts.ValidationError{Field: "limit", Message: "Enter a number from 1 to 100."}
		}
	}
	page, next, err := s.Accounts.TransactionPage(ctx, me, req.AccountId, timePtr(req.Params.Since), timePtr(req.Params.Until), after, limit)
	if err != nil {
		return nil, err
	}
	out := gen.TransactionPage{Transactions: make([]gen.Transaction, 0, len(page)), NextCursor: EncodeCursor(next)}
	for _, t := range page {
		out.Transactions = append(out.Transactions, toTransaction(t))
	}
	return gen.ListTransactions200JSONResponse(out), nil
}

// AddEntry adds a manually added transaction to a manual account.
func (s *Server) AddEntry(ctx context.Context, req gen.AddEntryRequestObject) (gen.AddEntryResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	b := req.Body
	in := fromEntry(&gen.EntryInput{PostedOn: b.PostedOn, AmountCents: b.AmountCents, Description: b.Description, Repeat: b.Repeat})
	var t accounts.Transaction
	if b.OtherAccountId != nil {
		t, err = s.Accounts.AddEntryBetween(ctx, me, req.AccountId, *b.OtherAccountId, in)
	} else {
		t, err = s.Accounts.AddEntry(ctx, me, req.AccountId, in)
	}
	if err != nil {
		return nil, err
	}
	return gen.AddEntry201JSONResponse(toTransaction(t)), nil
}

// AddExpected adds an expected transaction. Money out is refused: that is a bill.
func (s *Server) AddExpected(ctx context.Context, req gen.AddExpectedRequestObject) (gen.AddExpectedResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	t, err := s.Accounts.AddExpected(ctx, me, req.AccountId, fromEntry(req.Body))
	if err != nil {
		return nil, err
	}
	return gen.AddExpected201JSONResponse(toTransaction(t)), nil
}

// UpdateEntry changes a manually added or expected transaction.
func (s *Server) UpdateEntry(ctx context.Context, req gen.UpdateEntryRequestObject) (gen.UpdateEntryResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	t, err := s.Accounts.UpdateEntry(ctx, me, req.TransactionId, fromEntry(req.Body))
	if err != nil {
		return nil, err
	}
	return gen.UpdateEntry200JSONResponse(toTransaction(t)), nil
}

// DeleteEntry removes a manually added or expected transaction.
func (s *Server) DeleteEntry(ctx context.Context, req gen.DeleteEntryRequestObject) (gen.DeleteEntryResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Accounts.DeleteEntry(ctx, me, req.TransactionId); err != nil {
		return nil, err
	}
	return gen.DeleteEntry204Response{}, nil
}

// MarkExpectedHandled closes an expected transaction that will not be
// matched.
func (s *Server) MarkExpectedHandled(ctx context.Context, req gen.MarkExpectedHandledRequestObject) (gen.MarkExpectedHandledResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Accounts.MarkExpectedHandled(ctx, me, req.TransactionId); err != nil {
		return nil, err
	}
	return gen.MarkExpectedHandled204Response{}, nil
}

// ListPredictions lists an account's predicted balances. Each is marked
// predicted.
func (s *Server) ListPredictions(ctx context.Context, req gen.ListPredictionsRequestObject) (gen.ListPredictionsResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	ps, err := s.Accounts.Predictions(ctx, me, req.AccountId)
	if err != nil {
		return nil, err
	}
	out := make(gen.ListPredictions200JSONResponse, 0, len(ps))
	for _, p := range ps {
		out = append(out, toPrediction(p))
	}
	return out, nil
}

// ConfirmBalance stores a confirmed balance.
func (s *Server) ConfirmBalance(ctx context.Context, req gen.ConfirmBalanceRequestObject) (gen.ConfirmBalanceResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	b := req.Body
	if err := s.Accounts.Confirm(ctx, me, req.AccountId, b.PromotionId, b.OnDay.Time, money.Cents(b.BalanceCents)); err != nil {
		return nil, err
	}
	return gen.ConfirmBalance204Response{}, nil
}

// ListAccountPayments lists the payments linked to an account.
func (s *Server) ListAccountPayments(ctx context.Context, req gen.ListAccountPaymentsRequestObject) (gen.ListAccountPaymentsResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	ps, err := s.Accounts.PaymentLinks(ctx, me, req.AccountId)
	if err != nil {
		return nil, err
	}
	out := make(gen.ListAccountPayments200JSONResponse, 0, len(ps))
	for _, p := range ps {
		out = append(out, gen.PaymentLink{PostedOn: date(p.PostedOn), AmountCents: int64(p.Amount), Description: p.Description,
			AccountName: p.AccountName, Automatic: p.Automatic, TransactionId: p.TransactionID, InBalance: p.InBalance})
	}
	return out, nil
}

// historyRecord reads a stored history record. Null or empty is nil.
func historyRecord(raw json.RawMessage) (*map[string]any, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

// ListAccountHistory lists an account's recorded changes.
func (s *Server) ListAccountHistory(ctx context.Context, req gen.ListAccountHistoryRequestObject) (gen.ListAccountHistoryResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	hs, err := s.Accounts.History(ctx, me, req.AccountId)
	if err != nil {
		return nil, err
	}
	out := make(gen.ListAccountHistory200JSONResponse, 0, len(hs))
	for _, h := range hs {
		e, err := toAccountHistoryEntry(h)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

func toAccountHistoryEntry(h accounts.HistoryEntry) (gen.AccountHistoryEntry, error) {
	e := gen.AccountHistoryEntry{Id: h.ID, At: h.At, Action: h.Action, ViaAi: h.ViaAI}
	if h.ActorID != nil {
		e.Actor = &gen.Person{Id: int64(*h.ActorID), Name: h.ActorName}
	}
	var err error
	if e.Before, err = historyRecord(h.Before); err != nil {
		return gen.AccountHistoryEntry{}, err
	}
	if e.After, err = historyRecord(h.After); err != nil {
		return gen.AccountHistoryEntry{}, err
	}
	return e, nil
}
