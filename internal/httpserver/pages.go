package httpserver

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"
)

const (
	immutablePrefix = "_app/immutable/"
	cacheImmutable  = "public, max-age=31536000, immutable"
	cacheRevalidate = "no-cache"
	// cacheNever keeps index.html out of the browser's caches, including the
	// back-forward cache: Back after sign-out loads the app afresh and never
	// shows the previous person's page. The service worker still saves it for
	// offline use, because the Cache API ignores this header.
	cacheNever = "no-store"
)

// contentTypes covers extensions the standard library's table lacks.
var contentTypes = map[string]string{
	".webmanifest": "application/manifest+json",
}

// pagesHandler serves the built pages from fsys.
//
// A path whose last segment has no extension and names no file gets
// index.html, so the app's own router handles it. App routes must therefore
// never have a dot in their last segment. A missing path with an extension
// answers 404. A path with any segment that starts with a dot answers 404,
// with no fallback: it never serves a hidden file, such as the placeholder
// that keeps the build directory in git, and /.well-known/... is not an app
// route. It never lists a directory.
//
// Each file gets a strong ETag, the hash of its content, so browsers can
// revalidate with If-None-Match and get 304. The pages never change while the
// server runs, so each ETag is computed once and kept.
func pagesHandler(fsys fs.FS) http.Handler {
	var etags sync.Map // file name -> quoted ETag
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		clean := path.Clean("/" + r.URL.Path)
		name := strings.TrimPrefix(clean, "/")
		if name == "" {
			name = "index.html"
		}
		if hidden(name) {
			http.NotFound(w, r)
			return
		}
		if serveFile(w, r, fsys, name, &etags) {
			return
		}
		if path.Ext(clean) == "" && serveFile(w, r, fsys, "index.html", &etags) {
			return
		}
		http.NotFound(w, r)
	})
}

// hidden reports whether any part of name starts with a dot.
func hidden(name string) bool {
	for part := range strings.SplitSeq(name, "/") {
		if strings.HasPrefix(part, ".") {
			return true
		}
	}
	return false
}

// serveFile writes the regular file name and reports whether it existed.
func serveFile(w http.ResponseWriter, r *http.Request, fsys fs.FS, name string, etags *sync.Map) bool {
	f, err := fsys.Open(name)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return false
	}
	etag, ok := etags.Load(name)
	if !ok {
		sum := sha256.Sum256(data)
		etag, _ = etags.LoadOrStore(name, `"`+hex.EncodeToString(sum[:16])+`"`)
	}
	h := w.Header()
	h.Set("ETag", etag.(string))
	switch {
	case name == "index.html":
		h.Set("Cache-Control", cacheNever)
	case strings.HasPrefix(name, immutablePrefix):
		h.Set("Cache-Control", cacheImmutable)
	default:
		h.Set("Cache-Control", cacheRevalidate)
	}
	if ct, ok := contentTypes[path.Ext(name)]; ok {
		h.Set("Content-Type", ct)
	}
	// ServeContent sets any other type from the extension, answers
	// If-None-Match with 304, and handles HEAD and Range. Embedded files have
	// no modification time, so there is no Last-Modified.
	http.ServeContent(w, r, path.Base(name), time.Time{}, bytes.NewReader(data))
	return true
}

// notFoundProblem answers 404 as an RFC 9457 problem, the same shape the API
// uses, so API clients never receive the HTML page.
func notFoundProblem(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNotFound)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"type":   "about:blank",
		"title":  http.StatusText(http.StatusNotFound),
		"status": http.StatusNotFound,
	})
}

var errNoIndex = errors.New("pages have no index.html")

// CheckPages reports an error when fsys has no index.html, as in a fresh
// clone before `npm run build`.
func CheckPages(fsys fs.FS) error {
	info, err := fs.Stat(fsys, "index.html")
	if err != nil || !info.Mode().IsRegular() {
		return errNoIndex
	}
	return nil
}
