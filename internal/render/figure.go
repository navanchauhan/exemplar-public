package render

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/navanchauhan/exemplar-public/internal/libs"
	"github.com/navanchauhan/exemplar-public/internal/store"
)

// Problem is one build error in the author's own file coordinates.
type Problem struct {
	Text   string `json:"text"`
	File   string `json:"file"`
	Line   int    `json:"line"`
	Column int    `json:"column"`
}

type Built struct {
	Path     string    `json:"path"`
	OK       bool      `json:"ok"`
	Problems []Problem `json:"errors"`
	JS       []byte    `json:"-"`
	Libs     []string  `json:"-"`
	Assets   []string  `json:"-"` // document files the code refers to
	Remote   []string  `json:"-"`
	hash     string
}

// Source gives the builder a document's files.
type Source interface {
	File(path string) ([]byte, bool)
}

var builds struct {
	sync.Mutex
	m map[string]*Built
}

var codeExt = map[string]api.Loader{".js": api.LoaderJS, ".mjs": api.LoaderJS, ".ts": api.LoaderTS, ".jsx": api.LoaderJSX, ".tsx": api.LoaderTSX}

func IsCode(p string) bool { _, ok := codeExt[strings.ToLower(path.Ext(p))]; return ok }

var importLine = regexp.MustCompile(`(?m)^[ \t]*import\b[^;\n]*(?:\{[^}]*\}[^;\n]*)?;?[ \t]*$`)

// cellModule turns a bare code cell into a module, keeping line numbers where they were.
func cellModule(code string) string {
	if strings.Contains(code, "export default") {
		return code
	}
	var imports []string
	body := importLine.ReplaceAllStringFunc(code, func(m string) string {
		imports = append(imports, strings.TrimSpace(m))
		return strings.Repeat("\n", strings.Count(m, "\n"))
	})
	return strings.Join(imports, " ") + " export default async function (root, ctx) { const figure = root, {width, display} = ctx; " + body + "\n}"
}

// Build bundles a figure. Shared libraries stay external; everything else is inlined.
func Build(src Source, entry, code string) *Built {
	key := entry + "\x00" + code
	out := &Built{Path: entry, Problems: []Problem{}}
	uses, assets, remote, read := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]string{}
	load := func(p string) (string, bool) {
		if p == entry && code != "" {
			return code, true
		}
		b, ok := src.File(p)
		if ok {
			read[p] = store.SHA(b)
		}
		return string(b), ok
	}
	if prev := cached(key, load); prev != nil {
		return prev
	}
	react := strings.HasSuffix(entry, "x")
	start := `export { default } from "doc:` + entry + `"; export * from "doc:` + entry + `";`
	if react {
		start += ` import {createElement as h, isValidElement} from "react"; import {createRoot} from "react-dom/client";
export function __react(root, C, ctx) { const r = createRoot(root); r.render(isValidElement(C) ? C : h(C, {ctx})); ctx.signal.addEventListener("abort", () => r.unmount()); }`
	}
	plugin := api.Plugin{Name: "document", Setup: func(b api.PluginBuild) {
		b.OnResolve(api.OnResolveOptions{Filter: ".*"}, func(a api.OnResolveArgs) (api.OnResolveResult, error) {
			p := a.Path
			if f, ok := libs.Modules[p]; ok {
				uses[f] = true
				return api.OnResolveResult{Path: "../lib/" + f, External: true}, nil
			}
			for _, pre := range []string{"three/addons/", "three/examples/jsm/"} {
				if strings.HasPrefix(p, pre) {
					n := strings.TrimPrefix(p, pre)
					if path.Ext(n) == "" {
						n += ".js"
					}
					return api.OnResolveResult{Path: n, Namespace: "addon"}, nil
				}
			}
			if strings.HasPrefix(p, "https://") || strings.HasPrefix(p, "http://") {
				remote[p] = true
				return api.OnResolveResult{Path: p, External: true}, nil
			}
			if a.Namespace == "addon" && strings.HasPrefix(p, ".") {
				return api.OnResolveResult{Path: path.Join(path.Dir(a.Importer), p), Namespace: "addon"}, nil
			}
			switch {
			case strings.HasPrefix(p, "doc:"):
				p = strings.TrimPrefix(p, "doc:")
			case strings.HasPrefix(p, "./"), strings.HasPrefix(p, "../"):
				p = path.Join(path.Dir(a.Importer), p)
			case strings.HasPrefix(p, "/"):
				p = p[1:]
			default:
				return api.OnResolveResult{}, fmt.Errorf("%q is not a built-in library. Attach the file and import it with ./, or use one of: three, d3, @observablehq/plot, mermaid, leaflet, plotly, chart.js, mathjs, react", p)
			}
			for _, try := range []string{p, p + ".js", p + ".ts", p + ".tsx", p + ".jsx", p + "/index.js", p + "/index.ts"} {
				if _, ok := load(try); ok {
					return api.OnResolveResult{Path: try, Namespace: "doc"}, nil
				}
			}
			return api.OnResolveResult{}, fmt.Errorf("%s is not attached to this document", p)
		})
		b.OnLoad(api.OnLoadOptions{Filter: ".*", Namespace: "addon"}, func(a api.OnLoadArgs) (api.OnLoadResult, error) {
			s, ok := libs.Addon(a.Path)
			if !ok {
				return api.OnLoadResult{}, fmt.Errorf("three has no addon %s", a.Path)
			}
			return api.OnLoadResult{Contents: &s, Loader: api.LoaderJS}, nil
		})
		b.OnLoad(api.OnLoadOptions{Filter: ".*", Namespace: "doc"}, func(a api.OnLoadArgs) (api.OnLoadResult, error) {
			s, _ := load(a.Path)
			l, ok := codeExt[strings.ToLower(path.Ext(a.Path))]
			if ok {
				return api.OnLoadResult{Contents: &s, Loader: l}, nil
			}
			switch strings.ToLower(path.Ext(a.Path)) {
			case ".json":
				l = api.LoaderJSON
			case ".csv", ".tsv", ".txt", ".glsl", ".vert", ".frag", ".wgsl", ".md", ".svgtext":
				l = api.LoaderText
			case ".css":
				s = "const s = document.createElement('style'); s.textContent = " + quoteJS(s) + "; document.head.append(s);"
				l = api.LoaderJS
			default:
				assets[a.Path] = true
				s = "export default new URL(" + quoteJS(a.Path) + ", document.baseURI).href;"
				l = api.LoaderJS
			}
			return api.OnLoadResult{Contents: &s, Loader: l}, nil
		})
	}}
	r := api.Build(api.BuildOptions{
		Stdin: &api.StdinOptions{Contents: start, Loader: api.LoaderJS, Sourcefile: "entry"}, Bundle: true, Format: api.FormatESModule, Target: api.ES2022, Write: false, LogLevel: api.LogLevelSilent,
		Plugins: []api.Plugin{plugin}, JSX: api.JSXAutomatic, MinifyWhitespace: true, MinifySyntax: true, LegalComments: api.LegalCommentsNone, Outfile: "figure.js", LogLimit: 20,
	})
	for _, e := range r.Errors {
		p := Problem{Text: e.Text, File: entry}
		if e.Location != nil && e.Location.File != "entry" {
			p.File, p.Line, p.Column = strings.TrimPrefix(e.Location.File, "doc:"), e.Location.Line, e.Location.Column+1
		}
		if strings.HasPrefix(e.Text, "No matching export") && strings.Contains(e.Text, `"default"`) {
			p.Text = "A figure needs a default export: export default function (root) { … }"
		}
		out.Problems = append(out.Problems, p)
	}
	if out.OK = len(r.Errors) == 0 && len(r.OutputFiles) > 0; out.OK {
		out.JS = r.OutputFiles[0].Contents
		out.hash = store.SHA(out.JS)[:16]
	}
	out.Libs, out.Assets, out.Remote = keys(uses), keys(assets), keys(remote)
	remember(key, read, out)
	return out
}

type memo struct {
	read map[string]string
	out  *Built
}

var memos = map[string]memo{}

func cached(key string, load func(string) (string, bool)) *Built {
	builds.Lock()
	m, ok := memos[key]
	builds.Unlock()
	if !ok || !m.out.OK {
		return nil
	}
	for p, sha := range m.read {
		if s, ok := load(p); !ok || store.SHA([]byte(s)) != sha {
			return nil
		}
	}
	return m.out
}

func remember(key string, read map[string]string, out *Built) {
	cp := map[string]string{}
	for k, v := range read {
		cp[k] = v
	}
	builds.Lock()
	defer builds.Unlock()
	if len(memos) > 400 {
		memos = map[string]memo{}
	}
	memos[key] = memo{cp, out}
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func quoteJS(s string) string {
	return strings.NewReplacer("</", `<\/`, "\u2028", `\u2028`, "\u2029", `\u2029`).Replace(fmt.Sprintf("%s", jsonString(s)))
}

// Check syntax-checks one code file that no figure uses directly.
func Check(src Source, p string, code []byte) *Built {
	l, ok := codeExt[strings.ToLower(path.Ext(p))]
	if !ok {
		return nil
	}
	r := api.Transform(string(code), api.TransformOptions{Loader: l, Sourcefile: p, JSX: api.JSXAutomatic, LogLevel: api.LogLevelSilent})
	out := &Built{Path: p, OK: len(r.Errors) == 0, Problems: []Problem{}}
	for _, e := range r.Errors {
		q := Problem{Text: e.Text, File: p}
		if e.Location != nil {
			q.Line, q.Column = e.Location.Line, e.Location.Column+1
		}
		out.Problems = append(out.Problems, q)
	}
	return out
}
