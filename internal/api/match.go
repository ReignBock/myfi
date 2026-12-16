package api

import (
	"context"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/api/gen"
)

// UpdateMatch records answers to a transaction's match to an expected
// transaction: Got it, change or keep, and the note. An amount the enum
// does not list answers 400.
func (s *Server) UpdateMatch(ctx context.Context, req gen.UpdateMatchRequestObject) (gen.UpdateMatchResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	b := req.Body
	var in accounts.MatchUpdate
	if b.Acknowledge != nil {
		in.Acknowledge = *b.Acknowledge
	}
	if b.Amount != nil {
		if !b.Amount.Valid() {
			return gen.UpdateMatch400ApplicationProblemPlusJSONResponse{
				ProblemApplicationProblemPlusJSONResponse: badRequest("Send amount change or keep.")}, nil
		}
		amount := string(*b.Amount)
		in.Amount = &amount
	}
	if b.Note.Present {
		in.Note, in.ClearNote = b.Note.Value, b.Note.Value == nil
	}
	if err := s.Accounts.UpdateMatch(ctx, me, req.TransactionId, in); err != nil {
		return nil, err
	}
	return gen.UpdateMatch204Response{}, nil
}

// toExpectedMatch maps a match. Expected and Difference keep the bank's
// sign.
func toExpectedMatch(m *accounts.ExpectedMatch) *gen.ExpectedMatch {
	if m == nil {
		return nil
	}
	return &gen.ExpectedMatch{Description: m.Description, ExpectedOn: date(m.ExpectedOn), ExpectedCents: int64(m.Expected),
		DifferenceCents: int64(m.Difference), Repeat: gen.Repeat(m.Repeat), Automatic: m.Automatic,
		State: gen.ExpectedMatchState(m.State), Note: m.Note, Undoable: m.Undoable}
}
