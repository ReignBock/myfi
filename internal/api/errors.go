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

// Describe maps an error a service returned to the HTTP status, the field,
// and the message that serviceError writes. field is empty unless the error
// names one. An error it does not know is 500 with an empty message. A
// *accounts.SyncLimitError is 409 with its text; serviceError also writes
// when the sync can next run.
func Describe(err error) (status int, field, message string) {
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
		return http.StatusNotFound, "", "Not found, or not shared with you."
	case errors.Is(err, admin.ErrNotFound):
		return http.StatusNotFound, "", "No person has that ID."
	case errors.Is(err, accounts.ErrBillForbidden):
		return http.StatusForbidden, "", "Your rights on this bill do not allow this."
	case errors.Is(err, accounts.ErrForbidden):
		return http.StatusForbidden, "", "Your rights on this account do not allow this."
	case errors.As(err, &ve):
		return http.StatusUnprocessableEntity, ve.Field, ve.Message
	case errors.As(err, &ave):
		return http.StatusUnprocessableEntity, ave.Field, ave.Message
	case errors.As(err, &cve):
		return http.StatusUnprocessableEntity, cve.Field, cve.Message
	case errors.As(err, &ce):
		return http.StatusConflict, "", ce.Reason
	case errors.As(err, &ace):
		return http.StatusConflict, "", ace.Reason
	case errors.As(err, &cce):
		return http.StatusConflict, "", cce.Reason
	case errors.As(err, &sle):
		return http.StatusConflict, "", sle.Error()
	}
	return http.StatusInternalServerError, "", ""
}

// serviceError answers an error an operation returned, as Describe says:
// 404, 422 (with the field), 409 (with the reason), and 403. Sync now's
// limit also carries when it can next run. Any other error is logged and
// answers 500 with no detail.
func serviceError(log *slog.Logger) func(http.ResponseWriter, *http.Request, error) {
	return func(w http.ResponseWriter, r *http.Request, err error) {
		status, field, message := Describe(err)
		var sle *accounts.SyncLimitError
		switch {
		case errors.As(err, &sle):
			next := sle.NextAllowed.UTC()
			writeProblem(w, gen.Problem{Type: "about:blank", Title: http.StatusText(status),
				Status: status, NextAllowed: &next}, message)
		case status == http.StatusInternalServerError:
			log.LogAttrs(r.Context(), slog.LevelError, "api error",
				slog.String("path", r.URL.Path), slog.Any("error", err))
			problemStatus(w, status, "")
		case status == http.StatusUnprocessableEntity:
			fieldProblem(w, status, field, message)
		default:
			problemStatus(w, status, message)
		}
	}
}
