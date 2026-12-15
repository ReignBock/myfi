package auth

import (
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// Middleware resolves the request's credentials into a Principal and calls
// next. A request with an Authorization header is judged by it alone: a bad
// token gets 401 here. A request with no credentials, or with a session
// cookie that is not valid, goes to next with no principal, and the API
// answers 401. An unsafe method that
// carries a session cookie must send an Origin equal to the public URL's
// origin, else it gets 403 here.
func (a *Auth) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A request with an Authorization header acts only on that header.
		// It never falls back to the cookie, and the Origin check below does
		// not apply: a browser does not attach this header by itself.
		if header := r.Header.Get("Authorization"); header != "" {
			r, done := a.bearer(w, r, header)
			if !done {
				next.ServeHTTP(w, r)
			}
			return
		}

		ck, err := r.Cookie(SessionCookie)
		if err != nil {
			next.ServeHTTP(w, r)
			return
		}
		if unsafeMethod(r.Method) && !sameOrigin(a.publicURL, r.Header.Get("Origin")) {
			problem(w, http.StatusForbidden, "The request did not come from this site.")
			return
		}
		p, ok, err := a.sessionPrincipal(r.Context(), ck.Value)
		if err != nil {
			a.log().LogAttrs(r.Context(), slog.LevelError, "session lookup", slog.Any("error", err))
			problem(w, http.StatusInternalServerError, "")
			return
		}
		if ok {
			r = r.WithContext(WithPrincipal(r.Context(), p))
		}
		next.ServeHTTP(w, r)
	})
}

func unsafeMethod(m string) bool {
	return m != http.MethodGet && m != http.MethodHead && m != http.MethodOptions
}

// originKey returns scheme://host[:port] in lowercase, without the default
// port of the scheme.
func originKey(u *url.URL) string {
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	if port != "" || strings.Contains(host, ":") {
		if port == "" {
			return scheme + "://[" + host + "]"
		}
		return scheme + "://" + net.JoinHostPort(host, port)
	}
	return scheme + "://" + host
}

// SameOrigin reports whether an Origin header names the public URL's
// origin. A missing or "null" Origin never matches.
func SameOrigin(public *url.URL, origin string) bool { return sameOrigin(public, origin) }

// sameOrigin reports whether an Origin header names the public URL's origin.
// A missing or "null" Origin never matches.
func sameOrigin(public *url.URL, origin string) bool {
	if public == nil || origin == "" || origin == "null" {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil || u.Scheme == "" || u.Host == "" || u.User != nil ||
		u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return false
	}
	return originKey(u) == originKey(public)
}

// problem writes an RFC 9457 problem, like the API's own errors.
func problem(w http.ResponseWriter, status int, detail string) {
	body := map[string]any{"type": "about:blank", "title": http.StatusText(status), "status": status}
	if detail != "" {
		body["detail"] = detail
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
