package config

import (
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// TestDeployDocListsEverySetting checks docs/deploy.md against the variables
// Load reads. The list comes from Load itself, so a new setting without docs
// fails here, and so does a documented setting that Load no longer reads.
func TestDeployDocListsEverySetting(t *testing.T) {
	env := validEnv()
	read := map[string]bool{}
	getenv := func(k string) string {
		if !strings.HasSuffix(k, "_FILE") {
			read[k] = true
		}
		return env[k]
	}
	if _, err := Load(getenv, func(string) ([]byte, error) { return nil, nil }); err != nil {
		t.Fatal(err)
	}
	if len(read) == 0 {
		t.Fatal("Load read no variables")
	}

	data, err := os.ReadFile("../../docs/deploy.md")
	if err != nil {
		t.Fatal(err)
	}
	doc := string(data)
	var names []string
	for name := range read {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		// Each setting has a row in the settings table.
		if !strings.Contains(doc, "| `"+name+"` |") {
			t.Errorf("docs/deploy.md has no settings row for %s", name)
		}
	}
	if !strings.Contains(doc, "_FILE") {
		t.Error("docs/deploy.md does not describe the _FILE form")
	}
	for _, name := range regexp.MustCompile(`MYFI_[A-Z0-9_]*[A-Z0-9]`).FindAllString(doc, -1) {
		base := strings.TrimSuffix(name, "_FILE")
		if !read[base] {
			t.Errorf("docs/deploy.md names %s, which Load does not read", name)
		}
	}
}
