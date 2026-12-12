// Package web holds the built pages for the Go server to embed.
//
// `npm run build` writes them to web/build. A fresh clone has only the
// placeholder web/build/.gitkeep, which keeps the embed pattern valid, so Go
// builds and tests run before the pages are built. The `all:` prefix includes
// that dot file; the server never serves hidden files.
package web

import "embed"

// Build is the web/build directory. Use fs.Sub(Build, "build") to serve it.
//
//go:embed all:build
var Build embed.FS
