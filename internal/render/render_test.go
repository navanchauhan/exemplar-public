package render

import (
	"os"
	"strings"
	"testing"

	"github.com/navanchauhan/exemplar-public/internal/store"
)

type files map[string]string

func (f files) File(p string) ([]byte, bool) { s, ok := f[p]; return []byte(s), ok }
func (f files) list() (out []store.File) {
	for k := range f {
		out = append(out, store.File{Path: k})
	}
	return
}

func page_(src string, f files) *Page { return Render(src, Options{Files: f.list(), Source: f}) }

func TestRebase(t *testing.T) {
	has := func(p string) bool { return p == "assets/a/b.js" || p == "assets/x.png" }
	for _, c := range [][3]string{
		{"assets/a/main.js", `import {b} from '/assets/a/b.js'; import("/assets/a/b.js"); import "/other.js"; fetch("/assets/x.png")`, `import {b} from './../../assets/a/b.js'; import("./../../assets/a/b.js"); import "/other.js"; fetch("/assets/x.png")`},
		{"s.css", `a{background:url("/assets/x.png")} b{background:url(//cdn.test/x.png)}`, `a{background:url("./assets/x.png")} b{background:url(//cdn.test/x.png)}`},
		{"notes.txt", `from '/assets/a/b.js'`, `from '/assets/a/b.js'`},
	} {
		if g := string(Rebase(c[0], []byte(c[1]), has)); g != c[2] {
			t.Errorf("%s: %s", c[0], g)
		}
	}
}

func TestDialect(t *testing.T) {
	b, err := os.ReadFile("../../.spec/conformance/fixtures/everything.md")
	if err != nil {
		t.Skip(err)
	}
	h := string(page_(string(b), files{"fig/a.js": "import {s} from './s.js'; export default r => { r.textContent = s }", "fig/s.js": "export const s = 1", "assets/posts/x/viz.js": ""}).HTML)
	if strings.Contains(h, "math-error") || strings.Contains(h, "figure-error") {
		t.Error("something failed to render")
	}
	if os.Getenv("SHOW") != "" {
		t.Log(h)
	}
}

func TestSmall(t *testing.T) {
	for src, want := range map[string]string{
		"a thought":                         "<h1>a thought</h1>",
		"It cost $5 and then $6 more.":      "<h1>It cost $5 and then $6 more.</h1>",
		"# T\n\nIf $x$ then \\(y\\).":       "<math",
		"# T\n\n[a](/d/abcdefgh12)":         `data-doc="abcdefgh12"`,
		"# T\n\na ==b== c == d":             "<mark>b</mark> c == d",
		"# T\n\n$$\nnever closed":           "<p>$$\nnever closed</p>",
		"# T\n\n![x](nope.js)":              "not attached",
		"# T\n\n<div>\nunclosed\n\n**b**":   "<strong>b</strong>",
		"# T\n\n```js run\ndisplay(1)\n```": "figure-root",
	} {
		if h := string(page_(src, nil).HTML); !strings.Contains(h, want) {
			t.Errorf("%q: wanted %q in\n%s", src, want, h[strings.Index(h, "<main"):])
		}
	}
}

func TestFolds(t *testing.T) {
	const open = "<details>\n<summary>S</summary>\n\n"
	for src, want := range map[string]string{
		open + "a *b*\n</details>\n\nc *d*":                                   "</summary>\n\n<p>a <em>b</em></p>\n</details>\n<p>c <em>d</em></p>",
		open + "a *b*</details>\n\nc *d*":                                     "<p>a <em>b</em></details></p>\n<p>c <em>d</em></p>",
		open + open + "*in*\n\n</details>\n\n*out*\n</details>":               "<p><em>in</em></p>\n</details>\n<p><em>out</em></p>\n</details>",
		open + "```\n</details>\n```\n\n*b*\n</details>":                      "</code></pre>\n<p><em>b</em></p>\n</details>",
		"- one\n\n  <details>\n\n  *b*\n\n  </details>\n- two":                "<details>\n\n<p><em>b</em></p>\n</details>\n</li>\n<li>",
		"<DETAILS open>\r\n<summary>S</summary>\r\n\r\n*b*\r\n</DETAILS>\r\n": "<p><em>b</em></p>\n</DETAILS>",
		open + "- list\n- *b*\n</details>\nc":                                 "</ul>\n</details>",
		"<details>\n\n<summary>S</summary>\n<p>*b*</p>\n</details>":           "<p>*b*</p>",
		"<details>\n<summary>S</summary>\n*b*\n</details>":                    "</summary>\n*b*\n</details>",
		open + "never *b*": "<em>b</em>",
	} {
		if h := string(page_("# T\n\n"+src, nil).HTML); !strings.Contains(h, want) || strings.Count(strings.ToLower(h), "<summary>") > strings.Count(strings.ToLower(src), "<summary>") {
			t.Errorf("%q: wanted %q in\n%s", src, want, h[strings.Index(h, "<main"):])
		}
	}
}

func TestBuilds(t *testing.T) {
	f := files{"a.js": "import * as T from 'three';\nimport {OrbitControls} from 'three/addons/controls/OrbitControls.js';\nimport d from './d.json';\nexport default r => new OrbitControls(new T.Camera, r, d)", "d.json": `{"x":1}`,
		"b.js": "\nexport default function (", "c.js": "export const x = 1", "d.js": "import 'lodash'; export default 1", "r.tsx": "import {useState} from 'react';\nexport default function App() { const [n] = useState<number>(1); return <b>{n}</b> }"}
	if b := Build(f, "a.js", ""); !b.OK || len(b.Libs) != 1 {
		t.Error(b.Summary(), b.Libs)
	}
	if b := Build(f, "r.tsx", ""); !b.OK {
		t.Error(b.Summary())
	}
	for p, want := range map[string]string{"b.js": "b.js:2:", "c.js": "default export", "d.js": "not a built-in"} {
		if b := Build(f, p, ""); b.OK || !strings.Contains(b.Summary(), want) {
			t.Errorf("%s: %q", p, b.Summary())
		}
	}
	if b := Build(f, "cell-1.js", cellModule("import * as d3 from 'd3';\nconst x = 1;\nreturn )")); b.OK || b.Problems[0].Line != 3 {
		t.Errorf("cell line: %+v", b.Problems)
	}
}
