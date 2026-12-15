// Package present holds request field types that record whether the key was
// sent. A required field that may be null (ruling R24) uses one: the handler
// answers 400 when the key is absent, and null clears. An optional field
// whose null clears and whose absence keeps uses one too.
package present

import "encoding/json"

// Int64 is an integer that may be null. Present is false when the key was
// not in the body; Value is nil for null.
type Int64 struct {
	Present bool
	Value   *int64
}

// UnmarshalJSON runs only when the key is in the body, null included.
func (v *Int64) UnmarshalJSON(b []byte) error {
	v.Present = true
	v.Value = nil
	return json.Unmarshal(b, &v.Value)
}

// MarshalJSON writes the value, or null.
func (v Int64) MarshalJSON() ([]byte, error) {
	return json.Marshal(v.Value)
}

// String is text that may be null. Present is false when the key was not
// in the body; Value is nil for null.
type String struct {
	Present bool
	Value   *string
}

// UnmarshalJSON runs only when the key is in the body, null included.
func (v *String) UnmarshalJSON(b []byte) error {
	v.Present = true
	v.Value = nil
	return json.Unmarshal(b, &v.Value)
}

// MarshalJSON writes the value, or null.
func (v String) MarshalJSON() ([]byte, error) {
	return json.Marshal(v.Value)
}
