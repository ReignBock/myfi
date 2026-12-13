package config

import (
	"errors"
	"io/fs"
	"log/slog"
	"net/netip"
	"strings"
	"syscall"
	"testing"
	_ "time/tzdata"
)

const (
	secretValue = "s3cr3t-client-value"
	dbValue     = "postgres://user:dbpass-xyz@db/myfi" //nolint:gosec // made-up test value
)

func validEnv() map[string]string {
	return map[string]string{
		"MYFI_PUBLIC_URL":         "https://myfi.example.com",
		"MYFI_DATABASE_URL":       dbValue,
		"MYFI_OIDC_ISSUER":        "https://id.example.com",
		"MYFI_OIDC_CLIENT_ID":     "myfi-client",
		"MYFI_OIDC_CLIENT_SECRET": secretValue,
		"MYFI_OIDC_USER_GROUPS":   "family",
		"MYFI_API_AUDIENCE":       "myfi-api",
	}
}

func load(env map[string]string, files map[string]string) (Config, error) {
	getenv := func(k string) string { return env[k] }
	readFile := func(p string) ([]byte, error) {
		s, ok := files[p]
		if !ok {
			return nil, &fs.PathError{Op: "open", Path: p, Err: fs.ErrNotExist}
		}
		return []byte(s), nil
	}
	return Load(getenv, readFile)
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := load(validEnv(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ListenAddr != ":8080" {
		t.Errorf("ListenAddr = %q", cfg.ListenAddr)
	}
	if cfg.PublicURL.String() != "https://myfi.example.com" {
		t.Errorf("PublicURL = %q", cfg.PublicURL)
	}
	if cfg.DatabaseURL != dbValue {
		t.Errorf("DatabaseURL = %q", cfg.DatabaseURL)
	}
	if cfg.OIDC.GroupsClaim != "groups" {
		t.Errorf("GroupsClaim = %q", cfg.OIDC.GroupsClaim)
	}
	if cfg.OIDC.Issuer != "https://id.example.com" || cfg.OIDC.ClientID != "myfi-client" ||
		cfg.OIDC.ClientSecret != secretValue || cfg.OIDC.APIAudience != "myfi-api" {
		t.Errorf("OIDC = %+v", cfg.OIDC)
	}
	if len(cfg.OIDC.UserGroups) != 1 || cfg.OIDC.UserGroups[0] != "family" {
		t.Errorf("UserGroups = %v", cfg.OIDC.UserGroups)
	}
	if len(cfg.OIDC.AdminGroups) != 0 {
		t.Errorf("AdminGroups = %v", cfg.OIDC.AdminGroups)
	}
	if cfg.TimeZone.String() != "UTC" {
		t.Errorf("TimeZone = %v", cfg.TimeZone)
	}
	if len(cfg.TrustedProxies) != 0 {
		t.Errorf("TrustedProxies = %v", cfg.TrustedProxies)
	}
	if cfg.LogLevel != slog.LevelInfo {
		t.Errorf("LogLevel = %v", cfg.LogLevel)
	}
}

func TestLoadAllValues(t *testing.T) {
	env := validEnv()
	env["MYFI_LISTEN_ADDR"] = "127.0.0.1:9000"
	env["MYFI_PUBLIC_URL"] = "https://myfi.example.com/"
	env["MYFI_OIDC_USER_GROUPS"] = " family, , kids ,"
	env["MYFI_OIDC_ADMIN_GROUPS"] = "admins"
	env["MYFI_OIDC_GROUPS_CLAIM"] = "roles"
	env["MYFI_TIMEZONE"] = "America/New_York"
	env["MYFI_TRUSTED_PROXIES"] = "10.0.0.0/8, 192.168.1.5, ::1"
	env["MYFI_LOG_LEVEL"] = "DeBuG"
	cfg, err := load(env, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ListenAddr != "127.0.0.1:9000" {
		t.Errorf("ListenAddr = %q", cfg.ListenAddr)
	}
	if cfg.PublicURL.String() != "https://myfi.example.com" {
		t.Errorf("PublicURL = %q", cfg.PublicURL)
	}
	if got := strings.Join(cfg.OIDC.UserGroups, "|"); got != "family|kids" {
		t.Errorf("UserGroups = %q", got)
	}
	if got := strings.Join(cfg.OIDC.AdminGroups, "|"); got != "admins" {
		t.Errorf("AdminGroups = %q", got)
	}
	if cfg.OIDC.GroupsClaim != "roles" {
		t.Errorf("GroupsClaim = %q", cfg.OIDC.GroupsClaim)
	}
	if cfg.TimeZone.String() != "America/New_York" {
		t.Errorf("TimeZone = %v", cfg.TimeZone)
	}
	want := []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("192.168.1.5/32"),
		netip.MustParsePrefix("::1/128"),
	}
	if len(cfg.TrustedProxies) != len(want) {
		t.Fatalf("TrustedProxies = %v", cfg.TrustedProxies)
	}
	for i := range want {
		if cfg.TrustedProxies[i] != want[i] {
			t.Errorf("TrustedProxies[%d] = %v, want %v", i, cfg.TrustedProxies[i], want[i])
		}
	}
	if cfg.LogLevel != slog.LevelDebug {
		t.Errorf("LogLevel = %v", cfg.LogLevel)
	}
}

func TestLogLevels(t *testing.T) {
	for in, want := range map[string]slog.Level{
		"debug": slog.LevelDebug, "info": slog.LevelInfo,
		"WARN": slog.LevelWarn, "Error": slog.LevelError,
	} {
		env := validEnv()
		env["MYFI_LOG_LEVEL"] = in
		cfg, err := load(env, nil)
		if err != nil || cfg.LogLevel != want {
			t.Errorf("%q: level %v err %v", in, cfg.LogLevel, err)
		}
	}
	env := validEnv()
	env["MYFI_LOG_LEVEL"] = "verbose"
	if _, err := load(env, nil); err == nil || !strings.Contains(err.Error(), "MYFI_LOG_LEVEL") {
		t.Errorf("err = %v", err)
	}
}

func TestFileVariant(t *testing.T) {
	env := validEnv()
	delete(env, "MYFI_OIDC_CLIENT_SECRET")
	env["MYFI_OIDC_CLIENT_SECRET_FILE"] = "/run/secrets/secret"
	files := map[string]string{"/run/secrets/secret": "from-file\n"}
	cfg, err := load(env, files)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.OIDC.ClientSecret != "from-file" {
		t.Errorf("ClientSecret = %q", cfg.OIDC.ClientSecret)
	}
}

func TestFileTrimsOnlyOneNewline(t *testing.T) {
	for in, want := range map[string]string{
		"v\n": "v", "v\r\n": "v", "v\r": "v\r", "v\n\r": "v\n\r", "v\n\n": "v\n", "v": "v",
	} {
		env := validEnv()
		delete(env, "MYFI_API_AUDIENCE")
		env["MYFI_API_AUDIENCE_FILE"] = "/f"
		cfg, err := load(env, map[string]string{"/f": in})
		if err != nil || cfg.OIDC.APIAudience != want {
			t.Errorf("%q: got %q err %v, want %q", in, cfg.OIDC.APIAudience, err, want)
		}
	}
}

func TestFileVariantWorksForEveryVariable(t *testing.T) {
	values := map[string]string{
		"MYFI_LISTEN_ADDR":        "127.0.0.1:9000",
		"MYFI_PUBLIC_URL":         "https://myfi.example.com",
		"MYFI_DATABASE_URL":       dbValue,
		"MYFI_OIDC_ISSUER":        "https://id.example.com",
		"MYFI_OIDC_CLIENT_ID":     "myfi-client",
		"MYFI_OIDC_CLIENT_SECRET": secretValue,
		"MYFI_OIDC_USER_GROUPS":   "family",
		"MYFI_OIDC_ADMIN_GROUPS":  "admins",
		"MYFI_OIDC_GROUPS_CLAIM":  "roles",
		"MYFI_API_AUDIENCE":       "myfi-api",
		"MYFI_TIMEZONE":           "America/Chicago",
		"MYFI_TRUSTED_PROXIES":    "10.0.0.0/8",
		"MYFI_LOG_LEVEL":          "warn",
	}
	env := map[string]string{}
	files := map[string]string{}
	for k, v := range values {
		env[k+"_FILE"] = "/files/" + k
		files["/files/"+k] = v + "\n"
	}
	cfg, err := load(env, files)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ListenAddr != "127.0.0.1:9000" || cfg.DatabaseURL != dbValue ||
		cfg.OIDC.Issuer != "https://id.example.com" || cfg.OIDC.ClientID != "myfi-client" ||
		cfg.OIDC.ClientSecret != secretValue || cfg.OIDC.APIAudience != "myfi-api" ||
		cfg.OIDC.GroupsClaim != "roles" || cfg.TimeZone.String() != "America/Chicago" ||
		cfg.LogLevel != slog.LevelWarn || len(cfg.TrustedProxies) != 1 ||
		len(cfg.OIDC.UserGroups) != 1 || len(cfg.OIDC.AdminGroups) != 1 ||
		cfg.PublicURL.String() != "https://myfi.example.com" {
		t.Errorf("config = %+v", cfg)
	}
}

func TestBothValueAndFileIsError(t *testing.T) {
	env := validEnv()
	env["MYFI_OIDC_CLIENT_SECRET_FILE"] = "/run/secrets/secret"
	files := map[string]string{"/run/secrets/secret": "x"}
	_, err := load(env, files)
	if err == nil {
		t.Fatal("want error")
	}
	if !strings.Contains(err.Error(), "MYFI_OIDC_CLIENT_SECRET") {
		t.Errorf("error does not name the variable: %v", err)
	}
	if strings.Contains(err.Error(), secretValue) {
		t.Errorf("error leaks the secret: %v", err)
	}
}

func TestUnreadableFileIsError(t *testing.T) {
	env := validEnv()
	delete(env, "MYFI_DATABASE_URL")
	env["MYFI_DATABASE_URL_FILE"] = "/missing"
	_, err := load(env, nil)
	if err == nil || !strings.Contains(err.Error(), "MYFI_DATABASE_URL_FILE") {
		t.Errorf("err = %v", err)
	}
}

func TestMissingRequiredListsAllMissing(t *testing.T) {
	_, err := load(map[string]string{}, nil)
	if err == nil {
		t.Fatal("want error")
	}
	for _, name := range []string{
		"MYFI_PUBLIC_URL", "MYFI_DATABASE_URL", "MYFI_OIDC_ISSUER", "MYFI_OIDC_CLIENT_ID",
		"MYFI_OIDC_CLIENT_SECRET", "MYFI_OIDC_USER_GROUPS", "MYFI_API_AUDIENCE",
	} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error does not name %s: %v", name, err)
		}
	}
}

func TestEmptyUserGroupsAfterParsingIsError(t *testing.T) {
	env := validEnv()
	env["MYFI_OIDC_USER_GROUPS"] = " , ,"
	_, err := load(env, nil)
	if err == nil || !strings.Contains(err.Error(), "MYFI_OIDC_USER_GROUPS") {
		t.Errorf("err = %v", err)
	}
}

func TestBadTimezone(t *testing.T) {
	env := validEnv()
	env["MYFI_TIMEZONE"] = "Mars/Olympus"
	_, err := load(env, nil)
	if err == nil || !strings.Contains(err.Error(), "MYFI_TIMEZONE") {
		t.Errorf("err = %v", err)
	}
}

func TestBadProxyCIDR(t *testing.T) {
	for _, in := range []string{"10.0.0.0/33", "not-an-ip", "10.0.0.0/8,bogus"} {
		env := validEnv()
		env["MYFI_TRUSTED_PROXIES"] = in
		_, err := load(env, nil)
		if err == nil || !strings.Contains(err.Error(), "MYFI_TRUSTED_PROXIES") {
			t.Errorf("%q: err = %v", in, err)
		}
	}
}

func TestPublicURLMustBeHTTPS(t *testing.T) {
	bad := []string{
		"http://myfi.example.com",
		"myfi.example.com",
		"https://myfi.example.com/app",
		"https://myfi.example.com/?a=b",
		"https://myfi.example.com/#frag",
		"ftp://myfi.example.com",
		"https://",
	}
	for _, in := range bad {
		env := validEnv()
		env["MYFI_PUBLIC_URL"] = in
		if _, err := load(env, nil); err == nil || !strings.Contains(err.Error(), "MYFI_PUBLIC_URL") {
			t.Errorf("%q: err = %v", in, err)
		}
	}
	good := map[string]string{
		"http://localhost:8080":         "http://localhost:8080",
		"http://127.0.0.1:8080/":        "http://127.0.0.1:8080",
		"http://[::1]:8080":             "http://[::1]:8080",
		"https://myfi.example.com:8443": "https://myfi.example.com:8443",
	}
	for in, want := range good {
		env := validEnv()
		env["MYFI_PUBLIC_URL"] = in
		cfg, err := load(env, nil)
		if err != nil {
			t.Errorf("%q: %v", in, err)
			continue
		}
		if cfg.PublicURL.String() != want {
			t.Errorf("%q: got %q want %q", in, cfg.PublicURL, want)
		}
	}
}

func TestIssuerMustBeAbsoluteHTTPS(t *testing.T) {
	for _, in := range []string{"id.example.com", "http://id.example.com", "/relative"} {
		env := validEnv()
		env["MYFI_OIDC_ISSUER"] = in
		if _, err := load(env, nil); err == nil || !strings.Contains(err.Error(), "MYFI_OIDC_ISSUER") {
			t.Errorf("%q: err = %v", in, err)
		}
	}
	env := validEnv()
	env["MYFI_OIDC_ISSUER"] = "http://localhost:9999"
	if _, err := load(env, nil); err != nil {
		t.Errorf("local issuer: %v", err)
	}
}

func TestAllProblemsReportedTogether(t *testing.T) {
	env := validEnv()
	env["MYFI_TIMEZONE"] = "Mars/Olympus"
	env["MYFI_LOG_LEVEL"] = "loud"
	env["MYFI_TRUSTED_PROXIES"] = "bogus"
	_, err := load(env, nil)
	if err == nil {
		t.Fatal("want error")
	}
	for _, name := range []string{"MYFI_TIMEZONE", "MYFI_LOG_LEVEL", "MYFI_TRUSTED_PROXIES"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error does not name %s: %v", name, err)
		}
	}
}

func TestErrorsNeverContainSecrets(t *testing.T) {
	const marker = "marker-from-file-9f3"
	env := validEnv()
	delete(env, "MYFI_OIDC_CLIENT_SECRET")
	delete(env, "MYFI_DATABASE_URL")
	delete(env, "MYFI_PUBLIC_URL")
	env["MYFI_OIDC_CLIENT_SECRET_FILE"] = "/s"
	env["MYFI_DATABASE_URL_FILE"] = "/db"
	env["MYFI_PUBLIC_URL_FILE"] = "/url"
	env["MYFI_OIDC_ISSUER"] = "nope"
	env["MYFI_TIMEZONE_FILE"] = "/tz"
	env["MYFI_LOG_LEVEL_FILE"] = "/ll"
	env["MYFI_TRUSTED_PROXIES_FILE"] = "/tp"
	env["MYFI_OIDC_USER_GROUPS"] = ","
	files := map[string]string{
		"/s": secretValue, "/db": dbValue,
		"/url": "http://" + marker + ".example.com/" + marker,
		"/tz":  marker, "/ll": marker, "/tp": marker,
	}
	_, err := load(env, files)
	if err == nil {
		t.Fatal("want error")
	}
	for _, name := range []string{"MYFI_PUBLIC_URL", "MYFI_TIMEZONE", "MYFI_LOG_LEVEL", "MYFI_TRUSTED_PROXIES", "MYFI_OIDC_USER_GROUPS"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("file contents were not checked, no error for %s: %v", name, err)
		}
	}
	for _, s := range []string{secretValue, "dbpass-xyz", dbValue, marker} {
		if strings.Contains(err.Error(), s) {
			t.Errorf("error leaks %q: %v", s, err)
		}
	}
	// A failing read must not leak either.
	env2 := validEnv()
	delete(env2, "MYFI_OIDC_CLIENT_SECRET")
	env2["MYFI_OIDC_CLIENT_SECRET_FILE"] = "/s"
	readFile := func(string) ([]byte, error) { return nil, errors.New("boom " + secretValue) }
	_, err = Load(func(k string) string { return env2[k] }, readFile)
	if err == nil || !strings.Contains(err.Error(), "MYFI_OIDC_CLIENT_SECRET_FILE") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), secretValue) {
		t.Errorf("read error leaks: %v", err)
	}
}

func TestPublicURLNormalized(t *testing.T) {
	env := validEnv()
	for in, want := range map[string]string{
		"HTTPS://MyFi.Example.COM:8443/": "https://myfi.example.com:8443",
		"http://LOCALHOST:8080":          "http://localhost:8080",
		// A default port is dropped, so the redirect URL matches the
		// provider registration.
		"https://myfi.example.com:443/": "https://myfi.example.com",
		"HTTP://localhost:80":           "http://localhost",
		"http://[::1]:80":               "http://[::1]",
		"https://[::1]:443":             "https://[::1]",
		"https://myfi.example.com:80":   "https://myfi.example.com:80",
		"http://localhost:443":          "http://localhost:443",
	} {
		env["MYFI_PUBLIC_URL"] = in
		cfg, err := load(env, nil)
		if err != nil || cfg.PublicURL.String() != want {
			t.Errorf("%q: got %v err %v", in, cfg.PublicURL, err)
		}
	}
	for _, in := range []string{"https://myfi.example.com:", "http://localhost:"} {
		env["MYFI_PUBLIC_URL"] = in
		if _, err := load(env, nil); err == nil || !strings.Contains(err.Error(), "MYFI_PUBLIC_URL") {
			t.Errorf("%q: err = %v", in, err)
		}
	}
}

func TestProxyIPv4Mapped(t *testing.T) {
	env := validEnv()
	env["MYFI_TRUSTED_PROXIES"] = "::ffff:10.0.0.1, ::ffff:192.168.0.0/112"
	cfg, err := load(env, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []netip.Prefix{netip.MustParsePrefix("10.0.0.1/32"), netip.MustParsePrefix("192.168.0.0/16")}
	if len(cfg.TrustedProxies) != 2 || cfg.TrustedProxies[0] != want[0] || cfg.TrustedProxies[1] != want[1] {
		t.Errorf("TrustedProxies = %v, want %v", cfg.TrustedProxies, want)
	}
}

func TestAPIAudienceMustDifferFromClientID(t *testing.T) {
	env := validEnv()
	env["MYFI_API_AUDIENCE"] = env["MYFI_OIDC_CLIENT_ID"]
	_, err := load(env, nil)
	if err == nil || !strings.Contains(err.Error(), "MYFI_API_AUDIENCE must differ from MYFI_OIDC_CLIENT_ID") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "myfi-client") {
		t.Errorf("error echoes the value: %v", err)
	}
}

func TestUnreadableFileReportsReason(t *testing.T) {
	for name, readErr := range map[string]error{
		"permission denied":   &fs.PathError{Op: "open", Path: "/s", Err: fs.ErrPermission},
		"file does not exist": &fs.PathError{Op: "open", Path: "/s", Err: syscall.ENOENT},
		"is a directory":      &fs.PathError{Op: "read", Path: "/s", Err: syscall.EISDIR},
	} {
		env := validEnv()
		delete(env, "MYFI_OIDC_CLIENT_SECRET")
		env["MYFI_OIDC_CLIENT_SECRET_FILE"] = "/s"
		_, err := Load(func(k string) string { return env[k] }, func(string) ([]byte, error) { return nil, readErr })
		if err == nil || !strings.Contains(err.Error(), "MYFI_OIDC_CLIENT_SECRET_FILE cannot be read: "+name) {
			t.Errorf("%s: err = %v", name, err)
		}
		if err != nil && strings.Contains(err.Error(), "missing") {
			t.Errorf("%s: unreadable file also reported as missing: %v", name, err)
		}
	}
	// An error of unknown shape gives no reason, so it cannot leak a value.
	env := validEnv()
	delete(env, "MYFI_OIDC_CLIENT_SECRET")
	env["MYFI_OIDC_CLIENT_SECRET_FILE"] = "/s"
	_, err := Load(func(k string) string { return env[k] }, func(string) ([]byte, error) {
		return nil, &fs.PathError{Op: "open", Path: "/s", Err: errors.New(secretValue)}
	})
	if err == nil || strings.Contains(err.Error(), secretValue) {
		t.Errorf("err = %v", err)
	}
}

func TestEmptyFileForRequiredSecretIsReportedEmpty(t *testing.T) {
	for _, content := range []string{"", "\n"} {
		env := validEnv()
		delete(env, "MYFI_OIDC_CLIENT_SECRET")
		env["MYFI_OIDC_CLIENT_SECRET_FILE"] = "/s"
		_, err := load(env, map[string]string{"/s": content})
		if err == nil || !strings.Contains(err.Error(), "MYFI_OIDC_CLIENT_SECRET_FILE names an empty file") {
			t.Errorf("%q: err = %v", content, err)
		}
		if err != nil && strings.Contains(err.Error(), "missing") {
			t.Errorf("%q: empty file reported as missing: %v", content, err)
		}
	}
}

func TestEmptyFileForOptionalSettingIsError(t *testing.T) {
	for _, name := range []string{"MYFI_LOG_LEVEL", "MYFI_OIDC_ADMIN_GROUPS", "MYFI_TRUSTED_PROXIES", "MYFI_LISTEN_ADDR"} {
		env := validEnv()
		env[name+"_FILE"] = "/empty"
		_, err := load(env, map[string]string{"/empty": ""})
		if err == nil || !strings.Contains(err.Error(), name+"_FILE names an empty file") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestTimezoneLocalIsRejected(t *testing.T) {
	env := validEnv()
	env["MYFI_TIMEZONE"] = "Local"
	_, err := load(env, nil)
	if err == nil || !strings.Contains(err.Error(), "MYFI_TIMEZONE must be an IANA time zone name, not Local") {
		t.Errorf("err = %v", err)
	}
}

// A made-up 32-byte key: 32 bytes of 'k', standard base64 with padding.
const keyValue = "a2tra2tra2tra2tra2tra2tra2tra2tra2tra2tra2s="

func TestEncryptionKeyOptional(t *testing.T) {
	cfg, err := load(validEnv(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.EncryptionKey != nil {
		t.Errorf("EncryptionKey = %v, want nil", cfg.EncryptionKey)
	}
}

func TestEncryptionKeyBase64(t *testing.T) {
	env := validEnv()
	env["MYFI_ENCRYPTION_KEY"] = keyValue
	cfg, err := load(env, nil)
	if err != nil {
		t.Fatal(err)
	}
	if string(cfg.EncryptionKey) != strings.Repeat("k", 32) {
		t.Errorf("EncryptionKey = %q", cfg.EncryptionKey)
	}
}

func TestEncryptionKeyFile(t *testing.T) {
	env := validEnv()
	env["MYFI_ENCRYPTION_KEY_FILE"] = "/run/secrets/key"
	cfg, err := load(env, map[string]string{"/run/secrets/key": " " + keyValue + "\n"})
	if err != nil {
		t.Fatal(err)
	}
	if string(cfg.EncryptionKey) != strings.Repeat("k", 32) {
		t.Errorf("EncryptionKey = %q", cfg.EncryptionKey)
	}
}

func TestEncryptionKeyInvalid(t *testing.T) {
	cases := map[string]string{
		"short":      "c2hvcnQ=",
		"not base64": "not-base64-!!!-leaky-value",
		"too long":   strings.Repeat("a2tr", 12),
	}
	for name, v := range cases {
		t.Run(name, func(t *testing.T) {
			env := validEnv()
			env["MYFI_ENCRYPTION_KEY"] = v
			_, err := load(env, nil)
			if err == nil {
				t.Fatal("no error")
			}
			if !strings.Contains(err.Error(), "MYFI_ENCRYPTION_KEY") {
				t.Errorf("error does not name the setting: %v", err)
			}
			if strings.Contains(err.Error(), v) {
				t.Errorf("error contains the value: %v", err)
			}
		})
	}
}

func TestEncryptionKeyWrongLengthFromFile(t *testing.T) {
	env := validEnv()
	env["MYFI_ENCRYPTION_KEY_FILE"] = "/k"
	_, err := load(env, map[string]string{"/k": "c2hvcnQ=\n"})
	if err == nil || !strings.Contains(err.Error(), "MYFI_ENCRYPTION_KEY") || strings.Contains(err.Error(), "c2hvcnQ=") {
		t.Fatalf("err = %v", err)
	}
}
