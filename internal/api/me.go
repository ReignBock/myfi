package api

import (
	"context"
	"errors"
	"net/http"

	openapi_types "github.com/oapi-codegen/runtime/types"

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
	return gen.GetMe200JSONResponse(me), nil
}
