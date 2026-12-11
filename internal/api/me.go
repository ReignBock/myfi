package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/ReignBock/myfi/internal/api/gen"
	"github.com/ReignBock/myfi/internal/auth"
)

// GetMe returns the caller's account, the install time zone, and today.
func (s *Server) GetMe(ctx context.Context, _ gen.GetMeRequestObject) (gen.GetMeResponseObject, error) {
	p, ok := auth.FromContext(ctx)
	if !ok {
		return nil, errors.New("no principal in context")
	}
	now := s.Now().In(s.Loc)
	me := gen.Me{
		TimeZone: s.Loc.String(),
		Today:    openapi_types.Date{Time: now},
	}
	if p.Kind == auth.KindAdmin {
		me.Kind = gen.MeKindAdmin
		return gen.GetMe200JSONResponse(me), nil
	}
	me.Kind = gen.MeKindPerson
	person := gen.Person{Id: int64(p.PersonID), Name: p.Name}
	var name string
	var picture *string
	err := s.DB.QueryRow(ctx, `select display_name, picture_url from people where id = $1`, int64(p.PersonID)).Scan(&name, &picture)
	switch {
	case err == nil:
		person.Name, person.PictureUrl = name, picture
	case errors.Is(err, pgx.ErrNoRows):
		return gen.GetMe401ApplicationProblemPlusJSONResponse{ProblemApplicationProblemPlusJSONResponse: gen.ProblemApplicationProblemPlusJSONResponse{
			Type: "about:blank", Title: "Unauthorized", Status: http.StatusUnauthorized,
		}}, nil
	default:
		return nil, fmt.Errorf("load person %d: %w", p.PersonID, err)
	}
	me.Person = &person
	return gen.GetMe200JSONResponse(me), nil
}
