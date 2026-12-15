package present_test

import (
	"encoding/json"
	"testing"

	"github.com/ReignBock/myfi/internal/api/present"
)

func TestInt64(t *testing.T) {
	for name, tc := range map[string]struct {
		body    string
		present bool
		value   *int64
	}{
		"absent": {`{}`, false, nil},
		"null":   {`{"id": null}`, true, nil},
		"value":  {`{"id": 7}`, true, ptr(7)},
	} {
		var got struct {
			ID present.Int64 `json:"id"`
		}
		if err := json.Unmarshal([]byte(tc.body), &got); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got.ID.Present != tc.present || (got.ID.Value == nil) != (tc.value == nil) ||
			(tc.value != nil && *got.ID.Value != *tc.value) {
			t.Fatalf("%s = %+v", name, got.ID)
		}
	}
	var bad struct {
		ID present.Int64 `json:"id"`
	}
	if err := json.Unmarshal([]byte(`{"id": "x"}`), &bad); err == nil {
		t.Fatal("a string decoded")
	}
	for _, v := range []present.Int64{{}, {Present: true}, {Present: true, Value: ptr(7)}} {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		want := "null"
		if v.Value != nil {
			want = "7"
		}
		if string(b) != want {
			t.Fatalf("%+v marshals to %s", v, b)
		}
	}
}

func ptr(v int64) *int64 { return &v }

func TestString(t *testing.T) {
	for name, tc := range map[string]struct {
		body    string
		present bool
		value   *string
	}{
		"absent": {`{}`, false, nil},
		"null":   {`{"note": null}`, true, nil},
		"value":  {`{"note": "Hi"}`, true, sptr("Hi")},
		"empty":  {`{"note": ""}`, true, sptr("")},
	} {
		var got struct {
			Note present.String `json:"note"`
		}
		if err := json.Unmarshal([]byte(tc.body), &got); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got.Note.Present != tc.present || (got.Note.Value == nil) != (tc.value == nil) ||
			(tc.value != nil && *got.Note.Value != *tc.value) {
			t.Fatalf("%s = %+v", name, got.Note)
		}
	}
	var bad struct {
		Note present.String `json:"note"`
	}
	if err := json.Unmarshal([]byte(`{"note": 7}`), &bad); err == nil {
		t.Fatal("a number decoded")
	}
	for _, v := range []present.String{{}, {Present: true}, {Present: true, Value: sptr("Hi")}} {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		want := "null"
		if v.Value != nil {
			want = `"Hi"`
		}
		if string(b) != want {
			t.Fatalf("%+v marshals to %s", v, b)
		}
	}
}

func sptr(v string) *string { return &v }
