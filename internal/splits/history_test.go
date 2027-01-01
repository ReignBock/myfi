package splits

import "testing"

func TestJSONOrNullTypedNil(t *testing.T) {
	t.Parallel()
	var (
		ptr *entryRecord
		sl  []transferRecord
		mp  map[string]int
	)
	for name, v := range map[string]any{"untyped": nil, "pointer": ptr, "slice": sl, "map": mp} {
		got, err := jsonOrNull(v)
		if err != nil || got != nil {
			t.Errorf("%s: got %v, %v; want SQL null", name, got, err)
		}
	}
	for name, v := range map[string]any{"empty slice": []int{}, "struct": struct{}{}, "pointer": &entryRecord{}} {
		got, err := jsonOrNull(v)
		if err != nil || got == nil {
			t.Errorf("%s: got %v, %v; want JSON", name, got, err)
		}
	}
	if got, _ := jsonOrNull([]int{}); got == nil || *got != "[]" {
		t.Errorf("empty slice = %v", got)
	}
}
