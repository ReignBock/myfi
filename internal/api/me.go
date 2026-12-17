package api

import (
	"context"
	"errors"
	"net/http"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/api/gen"
	"github.com/ReignBock/myfi/internal/auth"
	"github.com/ReignBock/myfi/internal/splits"
)

// GetMe returns the caller's account, the install time zone, and today.
func (s *Server) GetMe(ctx context.Context, _ gen.GetMeRequestObject) (gen.GetMeResponseObject, error) {
	p, ok := auth.FromContext(ctx)
	if !ok {
		return nil, errors.New("no principal in context")
	}
	loc := s.Splits.Location()
	me := gen.Me{
		TimeZone: loc.String(),
		Today:    openapi_types.Date{Time: s.Splits.Now().In(loc)},
		Dates:    toDateSettings(accounts.DefaultDateSettings),
	}
	if p.Kind == auth.KindAdmin {
		me.Kind = gen.MeKindAdmin
		return gen.GetMe200JSONResponse(me), nil
	}
	me.Kind = gen.MeKindPerson
	m, err := s.Splits.Me(ctx, p.PersonID)
	if errors.Is(err, splits.ErrNotFound) {
		return gen.GetMe401ApplicationProblemPlusJSONResponse{ProblemApplicationProblemPlusJSONResponse: gen.ProblemApplicationProblemPlusJSONResponse{
			Type: "about:blank", Title: "Unauthorized", Status: http.StatusUnauthorized,
		}}, nil
	}
	if err != nil {
		return nil, err
	}
	person := toPerson(m)
	me.Person = &person
	d, err := s.Accounts.DateSettings(ctx, p.PersonID)
	if err != nil {
		return nil, err
	}
	me.Dates = toDateSettings(d)
	return gen.GetMe200JSONResponse(me), nil
}

// SetDateSettings saves how the caller sees dates and times. A value outside
// the listed ones answers 400, as a request that does not parse does.
func (s *Server) SetDateSettings(ctx context.Context, req gen.SetDateSettingsRequestObject) (gen.SetDateSettingsResponseObject, error) {
	me, err := actor(ctx)
	if err != nil {
		return nil, err
	}
	if !req.Body.DateFormat.Valid() || !req.Body.Clock.Valid() {
		return gen.SetDateSettings400ApplicationProblemPlusJSONResponse{
			ProblemApplicationProblemPlusJSONResponse: badRequest("Send a dateFormat and a clock from the listed values."),
		}, nil
	}
	in := accounts.DateSettings{DateFormat: string(req.Body.DateFormat), Clock: string(req.Body.Clock)}
	if err := s.Accounts.SetDateSettings(ctx, me, in); err != nil {
		return nil, err
	}
	return gen.SetDateSettings200JSONResponse(toDateSettings(in)), nil
}

func toDateSettings(d accounts.DateSettings) gen.DateSettings {
	return gen.DateSettings{DateFormat: gen.DateSettingsDateFormat(d.DateFormat), Clock: gen.DateSettingsClock(d.Clock)}
}
