// Package web embeds the writing app.
package web

import (
	"embed"
	"encoding/json"
	"io/fs"
	"strings"
	"sync"
)

//go:embed all:dist
var dist embed.FS

func FS() fs.FS { f, _ := fs.Sub(dist, "dist"); return f }

var entry = sync.OnceValue(func() (m struct{ JS, CSS, Host string }) {
	b, _ := dist.ReadFile("dist/manifest.json")
	json.Unmarshal(b, &m)
	return
})

func Entry() (js, css string) { return entry().JS, entry().CSS }
func Host() string            { return entry().Host }

// Version changes whenever embedded assets change, so they can be cached for good.
var Version = sync.OnceValue(func() string {
	b, _ := dist.ReadFile("dist/version.txt")
	return strings.TrimSpace(string(b))
})
