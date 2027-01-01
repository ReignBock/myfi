package api_test

import (
	"testing"

	"github.com/ReignBock/myfi/internal/api/apitest"
)

type meDates struct {
	Dates struct {
		DateFormat string `json:"dateFormat"`
		Clock      string `json:"clock"`
	} `json:"dates"`
}

func readDates(t *testing.T, c *apitest.Client) meDates {
	t.Helper()
	var got meDates
	res := c.Do("GET", "/api/v1/me", nil)
	res.Decode(&got)
	if res.Status != 200 {
		t.Fatalf("me: %d %s", res.Status, res.Body)
	}
	return got
}

// TestDateSettings: the defaults, a save that /me returns afterwards, a value
// outside the listed ones refused with 400, and each person's own settings.
func TestDateSettings(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, casey := e.Person("Jordan"), e.Person("Casey")

	if got := readDates(t, e.As(jordan)); got.Dates.DateFormat != "mdy-short" || got.Dates.Clock != "12h" {
		t.Fatalf("defaults: %+v", got)
	}
	if got := readDates(t, e.AsAdmin()); got.Dates.DateFormat != "mdy-short" || got.Dates.Clock != "12h" {
		t.Fatalf("admin: %+v", got)
	}

	res := e.As(jordan).Do("PUT", "/api/v1/profile/date-settings", map[string]any{"dateFormat": "iso", "clock": "24h"})
	if res.Status != 200 {
		t.Fatalf("put: %d %s", res.Status, res.Body)
	}
	if got := readDates(t, e.As(jordan)); got.Dates.DateFormat != "iso" || got.Dates.Clock != "24h" {
		t.Fatalf("after put: %+v", got)
	}
	// Jordan's save changes only Jordan.
	if got := readDates(t, e.As(casey)); got.Dates.DateFormat != "mdy-short" || got.Dates.Clock != "12h" {
		t.Fatalf("casey: %+v", got)
	}

	for _, body := range []map[string]any{
		{"dateFormat": "ymd", "clock": "12h"},
		{"dateFormat": "iso", "clock": "13h"},
		{"dateFormat": "", "clock": "12h"},
		{"clock": "12h"},
		{"dateFormat": "iso"},
	} {
		if res := e.As(jordan).Do("PUT", "/api/v1/profile/date-settings", body); res.Status != 400 {
			t.Errorf("%v: %d %s", body, res.Status, res.Body)
		}
	}
	if got := readDates(t, e.As(jordan)); got.Dates.DateFormat != "iso" || got.Dates.Clock != "24h" {
		t.Fatalf("after refused puts: %+v", got)
	}
}

// TestDateSettingsIsSessionOnly: a bearer token gets 403, and an
// administrator has no settings to change.
func TestDateSettingsIsSessionOnly(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	all := []string{"read:splits", "write:splits", "read:accounts", "write:accounts"}
	body := map[string]any{"dateFormat": "iso", "clock": "24h"}
	if res := e.AsToken(jordan, all...).Do("PUT", "/api/v1/profile/date-settings", body); res.Status != 403 {
		t.Errorf("token: %d %s", res.Status, res.Body)
	}
	if res := e.AsAdmin().Do("PUT", "/api/v1/profile/date-settings", body); res.Status != 403 {
		t.Errorf("admin: %d %s", res.Status, res.Body)
	}
}
