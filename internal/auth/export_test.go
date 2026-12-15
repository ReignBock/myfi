package auth

import (
	"net/url"
	"time"
)

// SetNow replaces the clock that session expiry and refresh read.
func SetNow(a *Auth, now func() time.Time) { a.now = now }

// The reasons a token is refused, for tests that tell them apart.
const (
	ReasonVerification  = reasonVerification
	ReasonNoPerson      = reasonNoPerson
	ReasonAccessRemoved = reasonAccessRemoved
)

// PublicURL is the public URL Auth was built with.
func (a *Auth) PublicURL() *url.URL { return a.publicURL }
