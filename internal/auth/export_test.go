package auth

import "time"

// SetNow replaces the clock that session expiry and refresh read.
func SetNow(a *Auth, now func() time.Time) { a.now = now }

// SameOrigin exposes the Origin check for table tests.
var SameOrigin = sameOrigin
