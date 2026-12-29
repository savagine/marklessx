// Package webui embeds the web interface.
package webui

import (
	"embed"
	"io/fs"
)

//go:embed all:static
var files embed.FS

// FS is the root of the site.
func FS() fs.FS {
	s, err := fs.Sub(files, "static")
	if err != nil {
		panic(err)
	}
	return s
}
