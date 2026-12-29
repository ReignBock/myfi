package accounts

import (
	"strings"
	"testing"
)

func TestWebLink(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"https://bank.example/login":            "https://bank.example/login",
		"  bank.example/login?a=1#top ":         "https://bank.example/login?a=1#top",
		"HTTPS://online.bank.example":           "https://online.bank.example",
		"https://bank.example:8443/sign-in":     "https://bank.example:8443/sign-in",
		"http://bank.example":                   "",
		"javascript:alert(1)":                   "",
		"javascript://bank.example/%0aalert(1)": "",
		"data:text/html,hi":                     "",
		"https://jordan:secret@bank.example":    "",
		"jordan@bank.example":                   "",
		"https://":                              "",
		"https://localhost/x":                   "",
		"my bank":                               "",
		"":                                      "",
		"https://bank.example/" + strings.Repeat("a", 2000): "",
	} {
		got, ok := webLink(in)
		if got != want || ok != (want != "") {
			t.Errorf("webLink(%q) = %q, %v, want %q", in, got, ok, want)
		}
	}
}

func TestBankSite(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"https://bank.example": "https://bank.example",
		"http://bank.example/": "https://bank.example/",
		"bank.example":         "https://bank.example",
		"ftp://bank.example":   "",
		"":                     "",
	} {
		got := bankSite(in)
		if (got == nil) != (want == "") || got != nil && *got != want {
			t.Errorf("bankSite(%q) = %v, want %q", in, got, want)
		}
	}
}
