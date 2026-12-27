package api

import (
	"context"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/api/gen"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

func missing(field, what string) error {
	return &accounts.ValidationError{Field: field, Message: "Choose the " + what + "."}
}

// LinkTransaction links a transaction to a bill, a payment target, or the
// other half of a transfer.
func (s *Server) LinkTransaction(ctx context.Context, req gen.LinkTransactionRequestObject) (gen.LinkTransactionResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	b, tx := req.Body, req.TransactionId
	switch b.Kind {
	case gen.LinkInputKindBill:
		switch {
		case b.ScheduledOn != nil && b.GroupId != nil:
			return nil, &accounts.ValidationError{Field: "groupId", Message: "Choose a due date of a bill or a payment in a group's month, not both."}
		case b.ScheduledOn != nil && b.BillId == nil:
			return nil, missing("billId", "bill")
		case b.ScheduledOn != nil:
			err = s.Accounts.LinkToDue(ctx, me, tx, *b.BillId, b.ScheduledOn.Time)
		case b.GroupId == nil:
			return nil, missing("groupId", "group")
		case b.BillId == nil:
			return nil, missing("billId", "bill")
		default:
			err = s.Accounts.LinkToBill(ctx, me, tx, *b.GroupId, *b.BillId)
		}
	case gen.LinkInputKindPayment:
		if b.TargetAccountId == nil {
			return nil, missing("targetAccountId", "card, loan, or promotion")
		}
		err = s.Accounts.LinkPayment(ctx, me, tx, *b.TargetAccountId)
	case gen.LinkInputKindTransfer:
		if b.InTransactionId == nil {
			return nil, missing("inTransactionId", "money in on the other account")
		}
		err = s.Accounts.LinkTransfer(ctx, me, tx, *b.InTransactionId)
	default:
		return nil, &accounts.ValidationError{Field: "kind", Message: "Choose bill, payment, or transfer."}
	}
	if err != nil {
		return nil, err
	}
	return gen.LinkTransaction204Response{}, nil
}

// UnlinkTransaction removes a transaction's links.
func (s *Server) UnlinkTransaction(ctx context.Context, req gen.UnlinkTransactionRequestObject) (gen.UnlinkTransactionResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Accounts.Unlink(ctx, me, req.TransactionId); err != nil {
		return nil, err
	}
	return gen.UnlinkTransaction204Response{}, nil
}

// CreateBillFromTransaction makes a shared bill from a transaction and links
// the two.
func (s *Server) CreateBillFromTransaction(ctx context.Context, req gen.CreateBillFromTransactionRequestObject) (gen.CreateBillFromTransactionResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	b := req.Body
	in := splits.BillInput{BillTypeID: b.BillTypeId, Payee: b.Payee}
	if b.PayerId != nil {
		in.Payer = money.PersonID(*b.PayerId)
	}
	if b.Date != nil {
		in.Date = b.Date.Time
	}
	if b.Comment != nil {
		in.Comment = *b.Comment
	}
	if b.Portions != nil {
		in.Portions = fromPortions(*b.Portions)
	}
	bill, err := s.Accounts.CreateBillFrom(ctx, me, req.TransactionId, b.GroupId, in)
	if err != nil {
		return nil, err
	}
	return gen.CreateBillFromTransaction201JSONResponse(toBill(bill)), nil
}

// GetBill shows a bill with its linked transactions. A link's amount is
// what it spent, positive.
func (s *Server) GetBill(ctx context.Context, req gen.GetBillRequestObject) (gen.GetBillResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	b, err := s.Splits.GetBill(ctx, me, req.GroupId, req.BillId)
	if err != nil {
		return nil, err
	}
	links, err := s.Accounts.BillLinks(ctx, me, req.GroupId, req.BillId)
	if err != nil {
		return nil, err
	}
	out := toBill(b)
	list := make([]gen.BillLink, 0, len(links))
	for _, l := range links {
		list = append(list, gen.BillLink{PostedOn: date(l.PostedOn), AmountCents: -int64(l.Amount), Description: l.Description,
			AccountName: l.AccountName, Automatic: l.Automatic, TransactionId: l.TransactionID})
	}
	out.Links = &list
	return gen.GetBill200JSONResponse(out), nil
}

func toComment(c accounts.Comment) gen.Comment {
	return gen.Comment{Id: c.ID, TransactionId: c.TransactionID, Person: gen.Person{Id: int64(c.PersonID), Name: c.PersonName},
		Body: c.Body, At: c.At}
}

// ListComments lists a transaction's comments.
func (s *Server) ListComments(ctx context.Context, req gen.ListCommentsRequestObject) (gen.ListCommentsResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	cs, err := s.Accounts.Comments(ctx, me, req.TransactionId)
	if err != nil {
		return nil, err
	}
	out := make(gen.ListComments200JSONResponse, 0, len(cs))
	for _, c := range cs {
		out = append(out, toComment(c))
	}
	return out, nil
}

// AddComment comments on a transaction.
func (s *Server) AddComment(ctx context.Context, req gen.AddCommentRequestObject) (gen.AddCommentResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	c, err := s.Accounts.Comment(ctx, me, req.TransactionId, req.Body.Body)
	if err != nil {
		return nil, err
	}
	return gen.AddComment201JSONResponse(toComment(c)), nil
}

// ListSuggestions lists the caller's open link suggestions.
func (s *Server) ListSuggestions(ctx context.Context, _ gen.ListSuggestionsRequestObject) (gen.ListSuggestionsResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	gs, err := s.Accounts.Suggestions(ctx, me)
	if err != nil {
		return nil, err
	}
	out := make(gen.ListSuggestions200JSONResponse, 0, len(gs))
	for _, g := range gs {
		// groupId and targetId open a split together, so a due date without one
		// yet gives its group's name only.
		target, group := g.TargetID, g.GroupID
		if g.EntryID != nil {
			target = *g.EntryID
		} else {
			group = nil
		}
		out = append(out, gen.Suggestion{Id: g.ID, TransactionId: g.TransactionID, AccountId: g.AccountID, AccountName: g.AccountName,
			PostedOn: date(g.PostedOn), AmountCents: int64(g.Amount), Description: g.Description,
			TargetKind: gen.SuggestionTargetKind(g.TargetKind), TargetId: target, TargetName: g.TargetName, GroupId: group, BillId: g.BillID,
			GroupName: g.GroupName, TargetOn: datePtr(g.TargetOn), TargetAmountCents: centsPtr(g.TargetAmount),
			ShareCents: centsPtr(g.Share), PaidCents: centsPtr(g.Paid), Score: g.Score})
	}
	return out, nil
}

// AcceptSuggestion makes the link a suggestion proposes.
func (s *Server) AcceptSuggestion(ctx context.Context, req gen.AcceptSuggestionRequestObject) (gen.AcceptSuggestionResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Accounts.Accept(ctx, me, req.SuggestionId); err != nil {
		return nil, err
	}
	return gen.AcceptSuggestion204Response{}, nil
}

// RejectSuggestion turns a suggestion down.
func (s *Server) RejectSuggestion(ctx context.Context, req gen.RejectSuggestionRequestObject) (gen.RejectSuggestionResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Accounts.Reject(ctx, me, req.SuggestionId); err != nil {
		return nil, err
	}
	return gen.RejectSuggestion204Response{}, nil
}

func toAutoConfirm(a accounts.AutoConfirm) gen.AutoConfirm {
	return gen.AutoConfirm{On: a.On, Streak: a.Streak, Offered: a.Offered}
}

// autoKind returns the service's target kind for the API's: "recurring" is a
// bill, and the service refuses what the API does not know.
func autoKind(kind string) string {
	switch kind {
	case "recurring":
		return accounts.AutoBill
	case accounts.AutoBill:
		return ""
	}
	return kind
}

// GetAutoConfirm shows the caller's auto-confirm switch for a target.
func (s *Server) GetAutoConfirm(ctx context.Context, req gen.GetAutoConfirmRequestObject) (gen.GetAutoConfirmResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	a, err := s.Accounts.AutoConfirmOf(ctx, me, autoKind(req.TargetKind), req.TargetId)
	if err != nil {
		return nil, err
	}
	return gen.GetAutoConfirm200JSONResponse(toAutoConfirm(a)), nil
}

// SetAutoConfirm turns the caller's auto-confirm switch on or off.
func (s *Server) SetAutoConfirm(ctx context.Context, req gen.SetAutoConfirmRequestObject) (gen.SetAutoConfirmResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Accounts.SetAutoConfirm(ctx, me, autoKind(req.TargetKind), req.TargetId, req.Body.On); err != nil {
		return nil, err
	}
	a, err := s.Accounts.AutoConfirmOf(ctx, me, autoKind(req.TargetKind), req.TargetId)
	if err != nil {
		return nil, err
	}
	return gen.SetAutoConfirm200JSONResponse(toAutoConfirm(a)), nil
}
