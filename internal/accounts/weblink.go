package accounts

import (
	"net/url"
	"strings"
)

const maxLink = 2000

const linkMessage = "Enter a web address that starts with https://, up to 2000 characters."

// webLink reads a web address a person opens from an account. An address
// without a scheme gets https. Only https passes, with a dotted host and no
// user or password in it, so a link never runs a script or holds a login.
func webLink(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.User != nil || !strings.Contains(strings.Trim(u.Hostname(), "."), ".") {
		return "", false
	}
	out := u.String()
	if len(out) > maxLink {
		return "", false
	}
	return out, true
}

// bankSite is the bank's website as SimpleFIN sent it, nil when it sent none
// or one myFi does not link to. The protocol allows a bare domain name. An
// http address becomes https.
func bankSite(raw string) *string {
	s := strings.TrimSpace(raw)
	if len(s) > 7 && strings.EqualFold(s[:7], "http://") {
		s = s[7:]
	}
	if l, ok := webLink(s); ok {
		return &l
	}
	return nil
}

type loginRecord struct {
	LoginLink *string `json:"loginLink"`
}
