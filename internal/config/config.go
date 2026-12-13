// Package config loads the server settings from MYFI_* environment variables.
// Each variable can also be given as MYFI_*_FILE, the path of a file that holds
// the value, for secrets mounted as files.
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// OIDC holds the sign-in provider settings.
type OIDC struct {
	Issuer, ClientID, ClientSecret, GroupsClaim, APIAudience string
	UserGroups, AdminGroups                                  []string
}

// Config holds every server setting.
type Config struct {
	ListenAddr     string
	PublicURL      *url.URL
	DatabaseURL    string
	OIDC           OIDC
	TimeZone       *time.Location
	TrustedProxies []netip.Prefix
	LogLevel       slog.Level
	// EncryptionKey is the 32-byte key that encrypts stored bank
	// credentials. It is nil when bank sync is not set up.
	EncryptionKey []byte
}

const prefix = "MYFI_"

// loader reads variables and collects every problem it meets. Messages name
// variables only. They never include a value, because values can be secrets.
type loader struct {
	getenv   func(string) string
	readFile func(string) ([]byte, error)
	errs     []error
	missing  []string
}

func (l *loader) fail(format string, args ...any) {
	l.errs = append(l.errs, fmt.Errorf(format, args...))
}

// value returns the value of MYFI_<name>, or the content of the file named by
// MYFI_<name>_FILE. The bool reports whether a non-empty value was found.
func (l *loader) value(name string) (string, bool) {
	full := prefix + name
	direct := l.getenv(full)
	path := l.getenv(full + "_FILE")
	switch {
	case direct != "" && path != "":
		l.fail("%s and %s_FILE are both set: set only one", full, full)
		return "", false
	case path != "":
		data, err := l.readFile(path)
		if err != nil {
			if reason := readReason(err); reason != "" {
				l.fail("%s_FILE cannot be read: %s", full, reason)
			} else {
				l.fail("%s_FILE cannot be read", full)
			}
			return "", false
		}
		s := string(data)
		if strings.HasSuffix(s, "\n") {
			s = strings.TrimSuffix(strings.TrimSuffix(s, "\n"), "\r")
		}
		// A file is given on purpose, so an empty one is a mistake even for
		// a setting with a default.
		if s == "" {
			l.fail("%s_FILE names an empty file", full)
			return "", false
		}
		return s, true
	default:
		return direct, direct != ""
	}
}

// readReason names why a file could not be read. It uses only the error kind,
// never the error text, so a wrapped value cannot reach the message.
func readReason(err error) string {
	var errno syscall.Errno
	switch {
	case errors.Is(err, fs.ErrPermission):
		return "permission denied"
	case errors.Is(err, fs.ErrNotExist):
		return "file does not exist"
	case errors.As(err, &errno):
		return errno.Error()
	default:
		return ""
	}
}

func (l *loader) optional(name, def string) string {
	if v, ok := l.value(name); ok {
		return v
	}
	return def
}

func (l *loader) required(name string) string {
	v, ok := l.value(name)
	if !ok && !l.hasError(name) {
		l.missing = append(l.missing, prefix+name)
	}
	return v
}

// hasError reports whether value already recorded a problem for this name, so
// a variable set twice or unreadable is not also reported as missing.
func (l *loader) hasError(name string) bool {
	full := prefix + name
	for _, e := range l.errs {
		if strings.HasPrefix(e.Error(), full+" ") || strings.HasPrefix(e.Error(), full+"_FILE ") {
			return true
		}
	}
	return false
}

func isLocalHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// parseURL checks a URL: absolute, https (http only for local hosts), with a
// host. When originOnly is set, it also rejects a path, query, and fragment.
func parseURL(raw string, originOnly bool) (*url.URL, string) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Hostname() == "" {
		return nil, "must be an absolute URL"
	}
	if strings.HasSuffix(u.Host, ":") {
		return nil, "must not have an empty port"
	}
	u.Scheme = strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	if port := u.Port(); port != "" {
		u.Host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		u.Host = "[" + host + "]"
	} else {
		u.Host = host
	}
	switch {
	case u.Scheme == "https":
	case u.Scheme == "http" && isLocalHost(u.Hostname()):
	default:
		return nil, "must use https (http is allowed only for localhost, 127.0.0.1, and ::1)"
	}
	if u.User != nil {
		return nil, "must not contain a user name or password"
	}
	if originOnly {
		if (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
			return nil, "must have only a scheme, host, and optional port"
		}
		u.Path, u.RawPath = "", ""
		// Drop the scheme's default port, so URLs built from the origin
		// (the OIDC redirect URL) match how the provider registered them.
		if p := u.Port(); (u.Scheme == "https" && p == "443") || (u.Scheme == "http" && p == "80") {
			if host := u.Hostname(); strings.Contains(host, ":") {
				u.Host = "[" + host + "]"
			} else {
				u.Host = host
			}
		}
	}
	return u, ""
}

func splitList(s string) []string {
	var out []string
	for _, item := range strings.Split(s, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

// Load reads the settings. getenv and readFile are injected so tests need
// neither the real environment nor the real file system. Load reports every
// problem in one error.
func Load(getenv func(string) string, readFile func(string) ([]byte, error)) (Config, error) {
	l := &loader{getenv: getenv, readFile: readFile}
	var cfg Config

	cfg.ListenAddr = l.optional("LISTEN_ADDR", ":8080")

	if raw := l.required("PUBLIC_URL"); raw != "" {
		u, msg := parseURL(raw, true)
		if msg != "" {
			l.fail("MYFI_PUBLIC_URL %s", msg)
		} else {
			cfg.PublicURL = u
		}
	}

	cfg.DatabaseURL = l.required("DATABASE_URL")

	cfg.OIDC.Issuer = l.required("OIDC_ISSUER")
	if cfg.OIDC.Issuer != "" {
		if _, msg := parseURL(cfg.OIDC.Issuer, false); msg != "" {
			l.fail("MYFI_OIDC_ISSUER %s", msg)
		}
	}
	cfg.OIDC.ClientID = l.required("OIDC_CLIENT_ID")
	cfg.OIDC.ClientSecret = l.required("OIDC_CLIENT_SECRET")
	cfg.OIDC.APIAudience = l.required("API_AUDIENCE")
	// An ID token's aud is the client ID. With the same audience, an ID
	// token would pass as an API access token.
	if cfg.OIDC.APIAudience != "" && cfg.OIDC.APIAudience == cfg.OIDC.ClientID {
		l.fail("MYFI_API_AUDIENCE must differ from MYFI_OIDC_CLIENT_ID")
	}
	cfg.OIDC.GroupsClaim = l.optional("OIDC_GROUPS_CLAIM", "groups")

	if raw, ok := l.value("OIDC_USER_GROUPS"); !ok {
		if !l.hasError("OIDC_USER_GROUPS") {
			l.missing = append(l.missing, prefix+"OIDC_USER_GROUPS")
		}
	} else if cfg.OIDC.UserGroups = splitList(raw); len(cfg.OIDC.UserGroups) == 0 {
		l.fail("MYFI_OIDC_USER_GROUPS must list at least one group")
	}
	if raw, ok := l.value("OIDC_ADMIN_GROUPS"); ok {
		cfg.OIDC.AdminGroups = splitList(raw)
	}

	tz := l.optional("TIMEZONE", "UTC")
	loc, err := time.LoadLocation(tz)
	switch {
	case tz == "Local":
		// Local is the container's zone, not a choice: it must be named.
		l.fail("MYFI_TIMEZONE must be an IANA time zone name, not Local")
	case err != nil:
		l.fail("MYFI_TIMEZONE is not a known IANA time zone")
	default:
		cfg.TimeZone = loc
	}

	if raw, ok := l.value("TRUSTED_PROXIES"); ok {
		for _, item := range splitList(raw) {
			if p, err := netip.ParsePrefix(item); err == nil {
				cfg.TrustedProxies = append(cfg.TrustedProxies, unmapPrefix(p))
			} else if a, err := netip.ParseAddr(item); err == nil {
				a = a.Unmap()
				cfg.TrustedProxies = append(cfg.TrustedProxies, netip.PrefixFrom(a, a.BitLen()))
			} else {
				l.fail("MYFI_TRUSTED_PROXIES has an item that is not a CIDR or an IP address")
				break
			}
		}
	}

	if raw, ok := l.value("ENCRYPTION_KEY"); ok {
		key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(raw))
		switch {
		case err != nil:
			l.fail("MYFI_ENCRYPTION_KEY must be base64")
		case len(key) != 32:
			l.fail("MYFI_ENCRYPTION_KEY must decode to exactly 32 bytes")
		default:
			cfg.EncryptionKey = key
		}
	}

	switch strings.ToLower(l.optional("LOG_LEVEL", "info")) {
	case "debug":
		cfg.LogLevel = slog.LevelDebug
	case "info":
		cfg.LogLevel = slog.LevelInfo
	case "warn":
		cfg.LogLevel = slog.LevelWarn
	case "error":
		cfg.LogLevel = slog.LevelError
	default:
		l.fail("MYFI_LOG_LEVEL must be one of debug, info, warn, error")
	}

	if len(l.missing) > 0 {
		l.errs = append([]error{fmt.Errorf("missing required variables: %s", strings.Join(l.missing, ", "))}, l.errs...)
	}
	if len(l.errs) > 0 {
		return Config{}, errors.Join(l.errs...)
	}
	return cfg, nil
}

// unmapPrefix masks p and turns a 4in6 prefix (::ffff:a.b.c.d/n, n >= 96) into
// the IPv4 prefix, so it matches plain IPv4 remote addresses.
func unmapPrefix(p netip.Prefix) netip.Prefix {
	p = p.Masked()
	if a := p.Addr(); a.Is4In6() && p.Bits() >= 96 {
		return netip.PrefixFrom(a.Unmap(), p.Bits()-96)
	}
	return p
}
