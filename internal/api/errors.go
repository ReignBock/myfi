package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/ReignBock/myfi/internal/accounts"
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

// fieldProblem writes a problem with the status that names the field.
func fieldProblem(w http.ResponseWriter, status int, field, message string) {
	writeProblem(w, gen.Problem{
		Type:   "about:blank",
		Title:  http.StatusText(status),
		Status: status,
		Field:  &field,
	}, message)
}

// serviceError answers an error an operation returned. The splits and admin
// services' errors become 404, 422 (with the field), and 409 (with the
// reason). The accounts service's become 404, 403 (rights too low), 400
// (with the field), and 409 (with the reason, and for Sync now when it can
// next run). Any other error is logged and answers 500 with no detail.
func serviceError(log *slog.Logger) func(http.ResponseWriter, *http.Request, error) {
	return func(w http.ResponseWriter, r *http.Request, err error) {
		var (
			ve  *splits.ValidationError
			ce  *splits.ConflictError
			ave *admin.ValidationError
			ace *admin.ConflictError
			cve *accounts.ValidationError
			cce *accounts.ConflictError
			sle *accounts.SyncLimitError
		)
		switch {
		case errors.Is(err, splits.ErrNotFound), errors.Is(err, accounts.ErrNotFound):
			problemStatus(w, http.StatusNotFound, "Not found, or not shared with you.")
		case errors.Is(err, admin.ErrNotFound):
			problemStatus(w, http.StatusNotFound, "No person has that ID.")
		case errors.Is(err, accounts.ErrForbidden):
			problemStatus(w, http.StatusForbidden, "Your rights on this account do not allow this.")
		case errors.As(err, &ve):
			fieldProblem(w, http.StatusUnprocessableEntity, ve.Field, ve.Message)
		case errors.As(err, &ave):
			fieldProblem(w, http.StatusUnprocessableEntity, ave.Field, ave.Message)
		case errors.As(err, &cve):
			fieldProblem(w, http.StatusBadRequest, cve.Field, cve.Message)
		case errors.As(err, &ce):
			problemStatus(w, http.StatusConflict, ce.Reason)
		case errors.As(err, &ace):
			problemStatus(w, http.StatusConflict, ace.Reason)
		case errors.As(err, &cce):
			problemStatus(w, http.StatusConflict, cce.Reason)
		case errors.As(err, &sle):
			next := sle.NextAllowed.UTC()
			writeProblem(w, gen.Problem{Type: "about:blank", Title: http.StatusText(http.StatusConflict),
				Status: http.StatusConflict, NextAllowed: &next}, sle.Error())
		default:
			log.LogAttrs(r.Context(), slog.LevelError, "api error",
				slog.String("path", r.URL.Path), slog.Any("error", err))
			problemStatus(w, http.StatusInternalServerError, "")
		}
	}
}
