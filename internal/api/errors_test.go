package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/admin"
	"github.com/ReignBock/myfi/internal/api/gen"
	"github.com/ReignBock/myfi/internal/splits"
)

// TestDescribeMatchesServiceError: Describe gives the status, field and
// message that serviceError writes, for every error it maps.
func TestDescribeMatchesServiceError(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		err  error
	}{
		{"splits not found", splits.ErrNotFound},
		{"accounts not found", accounts.ErrNotFound},
		{"wrapped not found", fmt.Errorf("read: %w", accounts.ErrNotFound)},
		{"admin not found", admin.ErrNotFound},
		{"forbidden", accounts.ErrForbidden},
		{"bill forbidden", fmt.Errorf("change: %w", accounts.ErrBillForbidden)},
		{"splits validation", &splits.ValidationError{Field: "name", Message: "A name is required."}},
		{"admin validation", &admin.ValidationError{Field: "group", Message: "Unknown group."}},
		{"accounts validation", &accounts.ValidationError{Field: "details.dueDay", Message: "Choose a due day."}},
		{"splits conflict", &splits.ConflictError{Reason: "Already settled."}},
		{"admin conflict", &admin.ConflictError{Reason: "Last administrator."}},
		{"accounts conflict", &accounts.ConflictError{Reason: "Only a card holds promotions."}},
		{"sync limit", &accounts.SyncLimitError{NextAllowed: time.Date(2026, 11, 15, 13, 0, 0, 0, time.UTC)}},
		{"unknown", errors.New("database down")},
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			serviceError(log)(rec, httptest.NewRequestWithContext(context.Background(), "GET", "/x", nil), c.err)
			var p gen.Problem
			if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
				t.Fatal(err)
			}
			status, field, message := Describe(c.err)
			if status != rec.Code || status != p.Status {
				t.Errorf("status %d, serviceError %d", status, rec.Code)
			}
			if got := deref(p.Field); got != field {
				t.Errorf("field %q, serviceError %q", field, got)
			}
			if got := deref(p.Detail); got != message {
				t.Errorf("message %q, serviceError %q", message, got)
			}
		})
	}
	if status, _, message := Describe(errors.New("x")); status != http.StatusInternalServerError || message != "" {
		t.Errorf("unknown: %d %q", status, message)
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
