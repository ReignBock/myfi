package httpserver_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/ReignBock/myfi/internal/httpserver"
)

// testPages stands in for the built pages, so these tests do not need
// `npm run build`.
func testPages() fstest.MapFS {
	return fstest.MapFS{
		"index.html":                         {Data: []byte("<!doctype html><title>myFi</title>")},
		"manifest.webmanifest":               {Data: []byte(`{"name":"myFi"}`)},
		"_app/version.json":                  {Data: []byte(`{"version":"1"}`)},
		"service-worker.js":                  {Data: []byte("self.addEventListener('fetch', () => {})")},
		".well-known/foo":                    {Data: []byte("hidden")},
		"_app/immutable/entry/start.abc1.js": {Data: []byte("export {}")},
		"_app/immutable/assets/empty/.keep":  {Data: []byte("")},
		".gitkeep":                           {Data: []byte("")},
	}
}

func pagesHandler(t *testing.T, pages fstest.MapFS) http.Handler {
	return newHandler(t, nil, nil, func(d *httpserver.Deps) { d.Pages = pages })
}

func TestSPAFallback(t *testing.T) {
	h := pagesHandler(t, testPages())
	for _, path := range []string{"/", "/splits", "/splits/3/months/2026-12", "/index.html"} {
		rec := do(h, newReq("GET", path, nil))
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), "<title>myFi</title>") {
			t.Errorf("%s: got %d %q", path, rec.Code, rec.Body.String())
		}
		// The app page is never kept, so Back after sign-out loads it afresh
		// instead of showing the previous person's page from memory.
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s: Cache-Control = %q", path, got)
		}
		if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/html") {
			t.Errorf("%s: Content-Type = %q", path, got)
		}
	}
	rec := do(h, newReq("HEAD", "/splits", nil))
	if rec.Code != 200 || rec.Body.Len() != 0 {
		t.Errorf("HEAD /splits: got %d, %d body bytes", rec.Code, rec.Body.Len())
	}
}

func TestSPAFallbackSkipsMissingFiles(t *testing.T) {
	h := pagesHandler(t, testPages())
	// A path with a file extension names a file: a missing one is a 404,
	// not the app page, so a broken asset link fails loudly. A path with a
	// dot-segment (a hidden file, /.well-known/...) is never an app route.
	for _, path := range []string{"/missing.js", "/_app/immutable/entry/gone.js", "/favicon.ico", "/.gitkeep", "/.well-known/foo", "/.well-known/missing", "/_app/.hidden"} {
		rec := do(h, newReq("GET", path, nil))
		if rec.Code != 404 || strings.Contains(rec.Body.String(), "myFi") {
			t.Errorf("%s: got %d %q", path, rec.Code, rec.Body.String())
		}
	}
}

func TestPagesNeverListDirectories(t *testing.T) {
	h := pagesHandler(t, testPages())
	for _, path := range []string{"/_app", "/_app/", "/_app/immutable/", "/_app/immutable/assets/empty/"} {
		rec := do(h, newReq("GET", path, nil))
		body := rec.Body.String()
		if strings.Contains(body, "version.json") || strings.Contains(body, "immutable") || strings.Contains(body, ".keep") {
			t.Errorf("%s: listed a directory: %d %q", path, rec.Code, body)
		}
	}
}

func TestAssetsImmutable(t *testing.T) {
	h := pagesHandler(t, testPages())
	rec := do(h, newReq("GET", "/_app/immutable/entry/start.abc1.js", nil))
	if rec.Code != 200 || rec.Body.String() != "export {}" {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Errorf("Cache-Control = %q", got)
	}
	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/javascript") {
		t.Errorf("Content-Type = %q", got)
	}
	if got := do(h, newReq("GET", "/manifest.webmanifest", nil)).Header().Get("Content-Type"); got != "application/manifest+json" {
		t.Errorf("manifest Content-Type = %q", got)
	}
	// Files outside _app/immutable keep their names across releases, so
	// browsers must check them again. The service worker must too, or a
	// new release would not replace the old one.
	for _, path := range []string{"/_app/version.json", "/manifest.webmanifest", "/service-worker.js"} {
		rec := do(h, newReq("GET", path, nil))
		if rec.Code != 200 {
			t.Fatalf("%s: status %d", path, rec.Code)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
			t.Errorf("%s: Cache-Control = %q", path, got)
		}
	}
}

func TestPagesRejectUnsafeMethods(t *testing.T) {
	h := pagesHandler(t, testPages())
	rec := do(h, newReq("POST", "/splits", nil))
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" {
		t.Fatalf("got %d, Allow %q", rec.Code, rec.Header().Get("Allow"))
	}
}

func TestPagesWithoutIndexAnswer404(t *testing.T) {
	h := pagesHandler(t, fstest.MapFS{".gitkeep": {Data: []byte("")}})
	for _, path := range []string{"/", "/splits"} {
		if rec := do(h, newReq("GET", path, nil)); rec.Code != 404 {
			t.Errorf("%s: got %d", path, rec.Code)
		}
	}
}

func TestUnknownAPIPathIsJSON404(t *testing.T) {
	api := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("api")) })
	auth := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("auth")) })
	cases := []struct {
		name string
		mod  func(*httpserver.Deps)
		path string
	}{
		{"api exact", func(d *httpserver.Deps) { d.API, d.Auth = api, auth }, "/api"},
		{"auth exact", func(d *httpserver.Deps) { d.API, d.Auth = api, auth }, "/auth"},
		{"api unwired", nil, "/api/unknown"},
		{"auth unwired", nil, "/auth/unknown"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHandler(t, nil, nil, func(d *httpserver.Deps) {
				d.Pages = testPages()
				if c.mod != nil {
					c.mod(d)
				}
			})
			rec := do(h, newReq("GET", c.path, nil))
			if rec.Code != 404 {
				t.Fatalf("status = %d, body %q", rec.Code, rec.Body.String())
			}
			if got := rec.Header().Get("Content-Type"); got != "application/problem+json" {
				t.Errorf("Content-Type = %q", got)
			}
			var p struct {
				Type   string `json:"type"`
				Title  string `json:"title"`
				Status int    `json:"status"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
				t.Fatalf("body %q: %v", rec.Body.String(), err)
			}
			if p.Type != "about:blank" || p.Title != "Not Found" || p.Status != 404 {
				t.Errorf("problem = %+v", p)
			}
		})
	}
}

func TestPagesRevalidateWithETag(t *testing.T) {
	h := pagesHandler(t, testPages())
	for _, path := range []string{"/", "/splits", "/_app/immutable/entry/start.abc1.js", "/manifest.webmanifest"} {
		first := do(h, newReq("GET", path, nil))
		etag := first.Header().Get("ETag")
		if first.Code != 200 || !strings.HasPrefix(etag, `"`) || len(etag) < 10 {
			t.Fatalf("%s: got %d, ETag %q", path, first.Code, etag)
		}
		req := newReq("GET", path, nil)
		req.Header.Set("If-None-Match", etag)
		second := do(h, req)
		if second.Code != http.StatusNotModified || second.Body.Len() != 0 {
			t.Errorf("%s with If-None-Match: got %d, %d body bytes", path, second.Code, second.Body.Len())
		}
		req = newReq("GET", path, nil)
		req.Header.Set("If-None-Match", `"stale"`)
		if rec := do(h, req); rec.Code != 200 {
			t.Errorf("%s with a stale ETag: got %d", path, rec.Code)
		}
	}
	// Different content has a different ETag; the fallback shares index.html's.
	idx := do(h, newReq("GET", "/", nil)).Header().Get("ETag")
	if js := do(h, newReq("GET", "/_app/immutable/entry/start.abc1.js", nil)).Header().Get("ETag"); js == idx {
		t.Errorf("two files share ETag %s", idx)
	}
	if spa := do(h, newReq("GET", "/splits", nil)).Header().Get("ETag"); spa != idx {
		t.Errorf("fallback ETag %s, index ETag %s", spa, idx)
	}
}
