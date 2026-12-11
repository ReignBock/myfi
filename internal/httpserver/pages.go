package httpserver

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

const (
	immutablePrefix = "_app/immutable/"
	cacheImmutable  = "public, max-age=31536000, immutable"
	cacheRevalidate = "no-cache"
)

// pagesHandler serves the built pages from fsys. A path without a file
// extension that names no file gets index.html, so the app's own router
// handles it. A path with an extension that names no file answers 404. It
// never lists a directory and never serves a hidden file.
func pagesHandler(fsys fs.FS) http.Handler {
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
		if !hidden(name) && serveFile(w, r, fsys, name) {
			return
		}
		if path.Ext(clean) == "" && serveFile(w, r, fsys, "index.html") {
			return
		}
		http.NotFound(w, r)
	})
}

// hidden reports whether any part of name starts with a dot, such as the
// placeholder that keeps the build directory in git.
func hidden(name string) bool {
	for part := range strings.SplitSeq(name, "/") {
		if strings.HasPrefix(part, ".") {
			return true
		}
	}
	return false
}

// serveFile writes the regular file name and reports whether it existed.
func serveFile(w http.ResponseWriter, r *http.Request, fsys fs.FS, name string) bool {
	f, err := fsys.Open(name)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	content, ok := f.(io.ReadSeeker)
	if !ok {
		data, err := io.ReadAll(f)
		if err != nil {
			return false
		}
		content = strings.NewReader(string(data))
	}
	if strings.HasPrefix(name, immutablePrefix) {
		w.Header().Set("Cache-Control", cacheImmutable)
	} else {
		w.Header().Set("Cache-Control", cacheRevalidate)
	}
	// ServeContent sets the type from the extension, and handles HEAD and
	// Range. Embedded files have no modification time, so no Last-Modified.
	http.ServeContent(w, r, path.Base(name), time.Time{}, content)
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
