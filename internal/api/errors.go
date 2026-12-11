package api

import (
	"encoding/json"
	"net/http"

	"github.com/ReignBock/myfi/internal/api/gen"
)

// problem writes an RFC 9457 problem response with type about:blank.
func problem(w http.ResponseWriter, status int, title, detail string) {
	p := gen.Problem{Type: "about:blank", Title: title, Status: status}
	if detail != "" {
		p.Detail = &detail
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(p)
}

// problemStatus writes a problem whose title is the standard status text.
func problemStatus(w http.ResponseWriter, status int, detail string) {
	problem(w, status, http.StatusText(status), detail)
}
