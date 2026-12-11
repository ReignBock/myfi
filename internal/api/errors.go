package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/ReignBock/myfi/internal/admin"
	"github.com/ReignBock/myfi/internal/api/gen"
	"github.com/ReignBock/myfi/internal/splits"
)

// problem writes an RFC 9457 problem response with type about:blank.
func problem(w http.ResponseWriter, status int, title, detail string) {
	writeProblem(w, gen.Problem{Type: "about:blank", Title: title, Status: status}, detail)
}

func writeProblem(w http.ResponseWriter, p gen.Problem, detail string) {
	if detail != "" {
		p.Detail = &detail
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(p)
}

// problemStatus writes a problem whose title is the standard status text.
func problemStatus(w http.ResponseWriter, status int, detail string) {
	problem(w, status, http.StatusText(status), detail)
}

// validationProblem writes a 422 that names the field.
func validationProblem(w http.ResponseWriter, field, message string) {
	writeProblem(w, gen.Problem{
		Type:   "about:blank",
		Title:  http.StatusText(http.StatusUnprocessableEntity),
		Status: http.StatusUnprocessableEntity,
		Field:  &field,
	}, message)
}

// serviceError answers an error an operation returned. The splits and admin
// services' errors become 404, 422 (with the field), and 409 (with the
// reason). Any other error is logged and answers 500 with no detail.
func serviceError(log *slog.Logger) func(http.ResponseWriter, *http.Request, error) {
	return func(w http.ResponseWriter, r *http.Request, err error) {
		var (
			ve  *splits.ValidationError
			ce  *splits.ConflictError
			ave *admin.ValidationError
			ace *admin.ConflictError
		)
		switch {
		case errors.Is(err, splits.ErrNotFound):
			problemStatus(w, http.StatusNotFound, "Not found, or not shared with you.")
		case errors.Is(err, admin.ErrNotFound):
			problemStatus(w, http.StatusNotFound, "No person has that ID.")
		case errors.As(err, &ve):
			validationProblem(w, ve.Field, ve.Message)
		case errors.As(err, &ave):
			validationProblem(w, ave.Field, ave.Message)
		case errors.As(err, &ce):
			problemStatus(w, http.StatusConflict, ce.Reason)
		case errors.As(err, &ace):
			problemStatus(w, http.StatusConflict, ace.Reason)
		default:
			log.LogAttrs(r.Context(), slog.LevelError, "api error",
				slog.String("path", r.URL.Path), slog.Any("error", err))
			problemStatus(w, http.StatusInternalServerError, "")
		}
	}
}
