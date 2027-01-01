package api

import (
	"context"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/api/gen"
	"github.com/ReignBock/myfi/internal/money"
)

func missing(field, what string) error {
	return &accounts.ValidationError{Field: field, Message: "Choose the " + what + "."}
}

// LinkTransaction links a transaction to a due date, a payment target, or the
// other half of a transfer.
func (s *Server) LinkTransaction(ctx context.Context, req gen.LinkTransactionRequestObject) (gen.LinkTransactionResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	b, tx := req.Body, req.TransactionId
	switch b.Kind {
	case gen.LinkInputKindBill:
		if b.BillId == nil {
			return nil, missing("billId", "bill")
		}
		if b.ScheduledOn == nil {
			return nil, missing("scheduledOn", "due date")
		}
		err = s.Accounts.LinkToDue(ctx, me, tx, *b.BillId, b.ScheduledOn.Time)
	case gen.LinkInputKindEntry:
		if b.GroupId == nil {
			return nil, missing("groupId", "group")
		}
		if b.EntryId == nil {
			return nil, missing("entryId", "payment")
		}
		err = s.Accounts.LinkToEntry(ctx, me, tx, *b.GroupId, *b.EntryId)
	case gen.LinkInputKindPayment:
		if b.TargetAccountId == nil {
			return nil, missing("targetAccountId", "card, loan, or promotion")
		}
		err = s.Accounts.LinkPayment(ctx, me, tx, *b.TargetAccountId, (*money.Cents)(b.ArrivedCents))
	case gen.LinkInputKindTransfer:
		if b.InTransactionId == nil {
			return nil, missing("inTransactionId", "money in on the other account")
		}
		err = s.Accounts.LinkTransfer(ctx, me, tx, *b.InTransactionId)
	default:
		return nil, &accounts.ValidationError{Field: "kind", Message: "Choose bill, entry, payment, or transfer."}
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
		var linked *bool
		if g.Linked {
			linked = &g.Linked
		}
		out = append(out, gen.Suggestion{Id: g.ID, TransactionId: g.TransactionID, AccountId: g.AccountID, AccountName: g.AccountName,
			PostedOn: date(g.PostedOn), AmountCents: int64(g.Amount), Currency: g.Currency, Description: g.Description,
			TargetKind: gen.SuggestionTargetKind(g.TargetKind), TargetId: g.TargetID, TargetName: g.TargetName, OtherSide: g.OtherSide, Linked: linked, GroupId: g.GroupID, BillId: g.BillID,
			ScheduledOn: datePtr(g.ScheduledOn), EntryId: g.EntryID,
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

// GetAutoConfirm shows the caller's auto-confirm switch for a target.
func (s *Server) GetAutoConfirm(ctx context.Context, req gen.GetAutoConfirmRequestObject) (gen.GetAutoConfirmResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	a, err := s.Accounts.AutoConfirmOf(ctx, me, req.TargetKind, req.TargetId)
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
	if err := s.Accounts.SetAutoConfirm(ctx, me, req.TargetKind, req.TargetId, req.Body.On); err != nil {
		return nil, err
	}
	a, err := s.Accounts.AutoConfirmOf(ctx, me, req.TargetKind, req.TargetId)
	if err != nil {
		return nil, err
	}
	return gen.SetAutoConfirm200JSONResponse(toAutoConfirm(a)), nil
}
