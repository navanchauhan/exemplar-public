// Package libs embeds the figure libraries, page runtime and fonts that rendered pages use.
package libs

import (
	"archive/zip"
	"bytes"
	"embed"
	"io"
	"io/fs"
	"path"
	"strings"
	"sync"
)

//go:embed all:dist
var dist embed.FS

// Read returns an embedded asset such as "page.css" or "lib/three.js".
func Read(name string) ([]byte, bool) {
	b, err := fs.ReadFile(dist, "dist/"+path.Clean(name))
	return b, err == nil
}

// Modules maps import names to the shared file that provides them.
var Modules = map[string]string{
	"three": "three.js", "three/webgpu": "three-webgpu.js", "three/tsl": "three-tsl.js", "d3": "d3.js", "@observablehq/plot": "plot.js", "mermaid": "mermaid.js", "leaflet": "leaflet.js",
	"plotly": "plotly.js", "plotly.js": "plotly.js", "plotly.js-dist-min": "plotly.js", "chart.js": "chart.js", "chart.js/auto": "chart.js", "mathjs": "mathjs.js", "model-viewer": "model-viewer.js", "@google/model-viewer": "model-viewer.js",
	"react": "react.js", "react-dom": "react-dom.js", "react-dom/client": "react-dom-client.js", "react/jsx-runtime": "react-jsx-runtime.js",
}

// Deps lists every file a shared module pulls in, itself included.
func Deps(name string) []string {
	seen := map[string]bool{}
	var walk func(string)
	walk = func(n string) {
		if seen[n] {
			return
		}
		b, ok := Read("lib/" + n)
		if !ok {
			return
		}
		seen[n] = true
		s := string(b)
		for _, q := range []string{`"./`, `'./`} {
			for i := 0; ; {
				j := strings.Index(s[i:], q)
				if j < 0 {
					break
				}
				i += j + 3
				if e := strings.IndexByte(s[i:], q[0]); e > 0 && e < 80 && strings.HasSuffix(s[i:i+e], ".js") {
					walk(s[i : i+e])
				}
			}
		}
		if n == "leaflet.css" || n == "leaflet.min.js" {
			for _, im := range []string{"layers.png", "layers-2x.png", "marker-icon.png", "marker-icon-2x.png", "marker-shadow.png"} {
				seen["images/"+im] = true
			}
		}
	}
	walk(name)
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	return out
}

var addons = sync.OnceValue(func() map[string]*zip.File {
	b, _ := Read("addons.zip")
	m := map[string]*zip.File{}
	if z, err := zip.NewReader(bytes.NewReader(b), int64(len(b))); err == nil {
		for _, f := range z.File {
			m[f.Name] = f
		}
	}
	return m
})

// Addon reads a three.js addon source, such as "controls/OrbitControls.js".
func Addon(name string) (string, bool) {
	f := addons()[path.Clean(name)]
	if f == nil {
		return "", false
	}
	r, err := f.Open()
	if err != nil {
		return "", false
	}
	defer r.Close()
	b, err := io.ReadAll(r)
	return string(b), err == nil
}
