package api

import (
	"encoding/json"
	"testing"
)

// A record's numbers keep every digit, even past what float64 holds
// exactly (2^53 + 1 here).
func TestToRecordKeepsDigits(t *testing.T) {
	t.Parallel()
	raw := json.RawMessage(`{"actualCents": 9007199254740993, "portions": [{"personId": 7, "bp": 5000}]}`)
	m, err := toRecord(raw)
	if err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"actualCents":9007199254740993,"portions":[{"bp":5000,"personId":7}]}`; string(out) != want {
		t.Fatalf("got %s, want %s", out, want)
	}
	for _, null := range []json.RawMessage{nil, json.RawMessage(`null`)} {
		if m, err := toRecord(null); m != nil || err != nil {
			t.Fatalf("%q: %v, %v", null, m, err)
		}
	}
}
