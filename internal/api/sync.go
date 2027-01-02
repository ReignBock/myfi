package api

import (
	"context"
	"errors"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/api/gen"
)

// SyncTimeout bounds one Sync now, from the API or MCP. The sync runs apart
// from the request, so a closed page or a gone client does not waste a counted
// request.
const SyncTimeout = 2 * time.Minute

func toConnection(c accounts.ConnectionInfo) gen.Connection {
	out := gen.Connection{Id: c.ID, Status: gen.ConnectionStatusConnected, LastSyncedAt: c.LastSyncedAt,
		GapFrom: c.GapFrom, GapUntil: c.GapUntil, HistoryComplete: c.BackfillDone, CreatedAt: c.CreatedAt}
	if !c.Connected {
		out.Status = gen.ConnectionStatusDisconnected
	}
	if !c.NextSyncNow.IsZero() {
		next := c.NextSyncNow.UTC()
		out.NextSyncNowAt = &next
		left := c.SyncNowLeft
		out.SyncNowLeft = &left
	}
	return out
}

// ListConnections lists the caller's SimpleFIN connections.
func (s *Server) ListConnections(ctx context.Context, _ gen.ListConnectionsRequestObject) (gen.ListConnectionsResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	cs, err := s.Accounts.Connections(ctx, me)
	if err != nil {
		return nil, err
	}
	out := make(gen.ListConnections200JSONResponse, 0, len(cs))
	for _, c := range cs {
		out = append(out, toConnection(c))
	}
	return out, nil
}

// ConnectSimplefin claims a setup token. The answer is the connection as
// the list shows it, never the token or the access URL.
func (s *Server) ConnectSimplefin(ctx context.Context, req gen.ConnectSimplefinRequestObject) (gen.ConnectSimplefinResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	c, err := s.Accounts.Connect(ctx, me, req.Body.SetupToken)
	if err != nil {
		return nil, err
	}
	cs, err := s.Accounts.Connections(ctx, me)
	if err != nil {
		return nil, err
	}
	for _, x := range cs {
		if x.ID == c.ID {
			return gen.ConnectSimplefin201JSONResponse(toConnection(x)), nil
		}
	}
	return nil, errors.New("connected, but the connection is not listed")
}

// DisconnectSimplefin disconnects the caller's connection.
func (s *Server) DisconnectSimplefin(ctx context.Context, req gen.DisconnectSimplefinRequestObject) (gen.DisconnectSimplefinResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Accounts.Disconnect(ctx, me, req.ConnectionId); err != nil {
		return nil, err
	}
	return gen.DisconnectSimplefin204Response{}, nil
}

// SyncNow syncs the caller's connection at once. It runs to the end even if
// the caller goes away, within its own time limit.
func (s *Server) SyncNow(ctx context.Context, req gen.SyncNowRequestObject) (gen.SyncNowResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), SyncTimeout)
	defer cancel()
	r, err := s.Accounts.SyncNow(sctx, me, req.ConnectionId)
	if err != nil {
		return nil, err
	}
	return gen.SyncNow200JSONResponse(gen.SyncResult{NextAllowed: r.NextAllowed.UTC(), Added: r.Added, Updated: r.Updated}), nil
}

func toAttention(as []accounts.Attention) []gen.Attention {
	out := make([]gen.Attention, 0, len(as))
	for _, a := range as {
		g := gen.Attention{Kind: gen.AttentionKind(a.Kind), ConnectionId: a.ConnectionID, AccountId: a.AccountID,
			AccountName: a.AccountName, Code: a.Code, Message: a.Message, At: a.At, Level: gen.AttentionLevel(a.Level)}
		if a.Kind == accounts.KindAttentionPromotion {
			// The service carries the promotion's name in Message.
			name, amount, overdue, currency := a.Message, int64(a.Amount), int64(a.Overdue), a.Currency
			unknown, predicted, ended := a.AmountUnknown, a.Predicted, a.Ended
			g.PromotionName, g.PromotionId, g.AmountCents, g.OverdueCents = &name, a.PromotionID, &amount, &overdue
			g.Currency, g.AmountUnknown, g.Predicted, g.PayoffOn, g.EndOn = &currency, &unknown, &predicted, datePtr(a.PayoffOn), datePtr(a.EndOn)
			g.BackInterestCents, g.Ended = centsPtr(a.BackInterest), &ended
			if a.SavingsChecked {
				checked, short := true, int64(a.SavingsShort)
				g.SavingsChecked, g.SavingsShortCents = &checked, &short
				g.SavingsAccountId, g.SavingsAccountName = a.SavingsAccountID, &a.SavingsAccountName
			}
		}
		if a.Kind == accounts.KindAttentionShortfall {
			// The service carries the first short payoff's promotion name in Message
			// and what its payoff account lacks for it in Amount.
			name, short, predicted := a.Message, int64(a.Amount), a.Predicted
			total, count := int64(a.TotalShort), a.ShortCount
			g.PromotionName, g.PromotionId, g.AmountCents, g.Predicted = &name, a.PromotionID, &short, &predicted
			g.PayoffOn, g.TotalShortCents, g.ShortCount = datePtr(a.PayoffOn), &total, &count
			totalPredicted := a.TotalShortPredicted
			g.TotalShortPredicted, g.SavingsAccountId, g.SavingsAccountName = &totalPredicted, a.SavingsAccountID, &a.SavingsAccountName
		}
		if a.Kind == accounts.KindAttentionRate {
			implied, typed := int(a.ImpliedBP), int(a.TypedBP)
			g.TransactionId, g.InterestOn, g.RateFrom = a.TransactionID, datePtr(a.InterestOn), datePtr(a.RateFrom)
			canEdit, estimated := a.CanEdit, true
			g.ImpliedBp, g.TypedBp = &implied, &typed
			g.CanEdit, g.Estimated = &canEdit, &estimated
		}
		switch a.Kind {
		case accounts.KindAttentionDue, accounts.KindAttentionDifference, accounts.KindAttentionLatePay, accounts.KindAttentionLink,
			accounts.KindAttentionBill:
			amount, currency := int64(a.Amount), a.Currency
			g.AmountCents, g.Currency, g.On = &amount, &currency, datePtr(a.On)
			if a.Name != "" {
				name := a.Name
				g.Name = &name
			}
			if a.Panel != "" {
				panel := a.Panel
				g.Panel = &panel
			}
			g.TransactionId, g.PromotionId = a.TransactionID, a.PromotionID
			g.BillId, g.GroupId, g.EntryId, g.ScheduledOn = a.BillID, a.GroupID, a.EntryID, datePtr(a.ScheduledOn)
			if a.Kind == accounts.KindAttentionDue {
				payoff, predicted := a.Payoff, a.Predicted
				g.Payoff, g.Predicted, g.OverdueSince = &payoff, &predicted, datePtr(a.OverdueSince)
			}
			if a.Kind == accounts.KindAttentionDifference {
				expected := int64(a.Expected)
				g.ExpectedCents = &expected
			}
		case accounts.KindAttentionPredictions:
			count := a.Count
			g.Count = &count
		case accounts.KindAttentionDepositRaise, accounts.KindAttentionDepositCorrect:
			amount, count, predicted := int64(a.Amount), a.Count, a.Predicted
			g.AmountCents, g.Count, g.Predicted, g.FromAccountId = &amount, &count, &predicted, a.FromAccountID
			if a.Expected > 0 { // 0 without a deposit
				expected := int64(a.Expected)
				g.ExpectedCents = &expected
			}
		}
		out = append(out, g)
	}
	return out
}

// ListAttention lists what needs the caller's attention.
func (s *Server) ListAttention(ctx context.Context, _ gen.ListAttentionRequestObject) (gen.ListAttentionResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	as, err := s.Accounts.NeedsAttention(ctx, me)
	if err != nil {
		return nil, err
	}
	return gen.ListAttention200JSONResponse{Items: toAttention(as.Items), Incomplete: as.Incomplete}, nil
}

// GetFinanceDays shows the caller's finance days.
func (s *Server) GetFinanceDays(ctx context.Context, _ gen.GetFinanceDaysRequestObject) (gen.GetFinanceDaysResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	days, err := s.Accounts.FinanceDays(ctx, me)
	if err != nil {
		return nil, err
	}
	return gen.GetFinanceDays200JSONResponse(gen.FinanceDays{Days: days}), nil
}

// SetFinanceDays replaces the caller's finance days.
func (s *Server) SetFinanceDays(ctx context.Context, req gen.SetFinanceDaysRequestObject) (gen.SetFinanceDaysResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Accounts.SetFinanceDays(ctx, me, req.Body.Days); err != nil {
		return nil, err
	}
	days, err := s.Accounts.FinanceDays(ctx, me)
	if err != nil {
		return nil, err
	}
	return gen.SetFinanceDays200JSONResponse(gen.FinanceDays{Days: days}), nil
}
