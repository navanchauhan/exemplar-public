package render

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"path"
	"regexp"
	"strings"

	chtml "github.com/alecthomas/chroma/v2/formatters/html"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"
	"github.com/navanchauhan/exemplar-public/internal/libs"
	"github.com/navanchauhan/exemplar-public/internal/store"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// Page is one rendered document and everything it needs to run.
type Page struct {
	HTML    []byte
	Figures []*Built
	Libs    map[string]bool // files under _x/lib
	Remote  []string        // addresses the page will load from other hosts
}

type Options struct {
	Export bool // no identifiers, no links back into the app
	Files  []store.File
	Source Source
}

type page struct {
	Options
	out   Page
	has   map[string]bool
	n     int
	src   []byte
	title string
}

func jsonString(s string) string { b, _ := json.Marshal(s); return string(b) }

var frontMatter = regexp.MustCompile(`(?s)\A---\n(.*?\n)?---[ \t]*(?:\n|\z)`)

// Front reads simple "key: value" front matter.
func Front(s string) (map[string]string, string) {
	m := frontMatter.FindStringSubmatchIndex(s)
	if m == nil {
		return nil, s
	}
	kv := map[string]string{}
	if m[2] >= 0 {
		for _, l := range strings.Split(s[m[2]:m[3]], "\n") {
			if k, v, ok := strings.Cut(l, ":"); ok {
				kv[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"'`)
			}
		}
	}
	return kv, s[m[1]:]
}

// ids leaves the author's notes out of heading addresses.
type ids struct{ parser.IDs }

func (x ids) Generate(v []byte, k ast.NodeKind) []byte {
	return x.IDs.Generate(bytes.TrimSpace([]byte(store.Bare(string(v)))), k)
}

// Used picks the attached files a published page needs: those the draft, or a file already picked, mentions by path, by
// name or by folder.
func Used(src string, files []store.File, from Source) []store.File {
	text := withoutNotes(src)
	in := map[string]bool{}
	for again := true; again; {
		again = false
		for _, f := range files {
			if in[f.Path] || !mentions(text, f.Path) {
				continue
			}
			in[f.Path], again = true, true
			if b, ok := from.File(f.Path); ok && readable[strings.ToLower(path.Ext(f.Path))] {
				text += "\n" + string(b)
			}
		}
	}
	out := []store.File{}
	for _, f := range files {
		if in[f.Path] {
			out = append(out, f)
		}
	}
	return out
}

var readable = map[string]bool{".js": true, ".mjs": true, ".ts": true, ".tsx": true, ".jsx": true, ".css": true, ".html": true, ".htm": true, ".json": true, ".gltf": true, ".svg": true, ".md": true}

func mentions(text, file string) bool {
	base := path.Base(file)
	for _, n := range []string{base, (&url.URL{Path: base}).EscapedPath()} {
		if strings.Contains(text, n) {
			return true
		}
	}
	if bare := strings.TrimSuffix(base, path.Ext(base)); IsCode(file) { // import "./scale"
		for _, q := range `"'` + "`" {
			if strings.Contains(text, "/"+bare+string(q)) {
				return true
			}
		}
	}
	for d := path.Dir(file); d != "."; d = path.Dir(d) { // fetch("data/" + name), `data/${name}`
		for _, end := range []string{`"`, "'", "`", "$"} {
			if strings.Contains(text, path.Base(d)+"/"+end) {
				return true
			}
		}
	}
	return false
}

// Render builds the page for a document's text.
func Render(src string, o Options) *Page {
	p := &page{Options: o, has: map[string]bool{}, title: store.Title(src)}
	p.out.Libs = map[string]bool{}
	names := []string{}
	for _, f := range o.Files {
		p.has[f.Path] = true
		names = append(names, f.Path)
	}
	front, body := Front(src)
	p.src = []byte(body)
	md := markdown(p)
	pc := parser.NewContext()
	doc := md.Parser().Parse(text.NewReader(p.src), parser.WithContext(parser.NewContext(parser.WithIDs(ids{pc.IDs()}))))
	ast.Walk(doc, func(n ast.Node, in bool) (ast.WalkStatus, error) {
		switch n := n.(type) {
		case *ast.Link:
			n.Title = []byte(strings.TrimSpace(store.Bare(string(n.Title))))
		case *ast.Image:
			n.Title = []byte(strings.TrimSpace(store.Bare(string(n.Title))))
		}
		return ast.WalkContinue, nil
	})
	p.promoteTitle(doc)
	var b bytes.Buffer
	if err := md.Renderer().Render(&b, p.src, doc); err != nil {
		b.WriteString(`<pre class="figure-error">` + html.EscapeString(err.Error()) + `</pre>`)
	}
	main := p.rewrite(withoutNotes(b.String()))
	filesJSON, _ := json.Marshal(names)
	var h strings.Builder
	h.WriteString("<!doctype html>\n<html lang=\"" + html.EscapeString(or(front["lang"], "en")) + "\">\n<head>\n<meta charset=\"utf-8\">\n<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n")
	h.WriteString("<title>" + html.EscapeString(p.title) + "</title>\n")
	if d := strings.TrimSpace(store.Bare(front["description"])); d != "" {
		h.WriteString(`<meta name="description" content="` + html.EscapeString(d) + "\">\n")
	}
	h.WriteString(`<meta property="og:title" content="` + html.EscapeString(p.title) + "\">\n<link rel=\"stylesheet\" href=\"_x/page.css\">\n")
	h.WriteString(`<script src="_x/page.js" data-files="` + html.EscapeString(string(filesJSON)) + "\"></script>\n</head>\n<body>\n<main class=\"post\">\n")
	h.WriteString(main)
	h.WriteString("\n</main>\n</body>\n</html>\n")
	p.out.HTML = []byte(h.String())
	if strings.Contains(main, `class="mermaid"`) {
		p.out.Libs["mermaid.js"] = true
	}
	if strings.Contains(main, "<model-viewer") {
		p.out.Libs["model-viewer.js"] = true
	}
	for _, m := range remoteRef.FindAllStringSubmatch(main, -1) {
		p.out.Remote = append(p.out.Remote, html.UnescapeString(m[1]))
	}
	for _, f := range p.out.Figures {
		for _, l := range f.Libs {
			p.out.Libs[l] = true
		}
		p.out.Remote = append(p.out.Remote, f.Remote...)
	}
	return &p.out
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// promoteTitle makes a first plain line the page's heading when nothing else claims to be one.
func (p *page) promoteTitle(doc ast.Node) {
	var para ast.Node
	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
		if n.Kind() == ast.KindHeading {
			return
		}
		if n.Kind() == ast.KindParagraph && para == nil && n.PreviousSibling() == nil {
			para = n
		}
	}
	if para == nil || para.Lines().Len() != 1 {
		return
	}
	first := para.Lines().At(0)
	if first.Len() > 200 {
		return
	}
	for c := para.FirstChild(); c != nil; c = c.NextSibling() {
		if c.Kind() == ast.KindImage { // an opening picture or figure is not a title
			return
		}
	}
	h := ast.NewHeading(1)
	for c := para.FirstChild(); c != nil; {
		next := c.NextSibling()
		h.AppendChild(h, c)
		c = next
	}
	doc.ReplaceChild(doc, para, h)
}

func (p *page) RegisterFuncs(r renderer.NodeRendererFuncRegisterer) {
	r.Register(kindMath, func(w util.BufWriter, _ []byte, n ast.Node, in bool) (ast.WalkStatus, error) {
		if in {
			m := n.(*mathNode)
			w.WriteString(TeX(m.src, m.display))
		}
		return ast.WalkContinue, nil
	})
	r.Register(kindMathBlock, func(w util.BufWriter, src []byte, n ast.Node, in bool) (ast.WalkStatus, error) {
		if in {
			w.WriteString(TeX(string(n.Lines().Value(src)), true) + "\n")
		}
		return ast.WalkContinue, nil
	})
	r.Register(kindMark, wrap("<mark>", "</mark>"))
	r.Register(kindIsland, func(w util.BufWriter, src []byte, n ast.Node, in bool) (ast.WalkStatus, error) {
		if in {
			w.Write(n.Lines().Value(src))
			w.WriteString("\n")
		}
		return ast.WalkContinue, nil
	})
	r.Register(kindFold, func(w util.BufWriter, src []byte, node ast.Node, in bool) (ast.WalkStatus, error) {
		n := node.(*fold)
		switch {
		case in:
			w.Write(n.head.Value(src))
		case n.tail != nil:
			w.Write(n.tail)
			w.WriteByte('\n')
		case !n.inText:
			w.WriteString("</details>\n")
		}
		return ast.WalkContinue, nil
	})
	r.Register(kindCallout, func(w util.BufWriter, _ []byte, n ast.Node, in bool) (ast.WalkStatus, error) {
		if in {
			w.WriteString(`<div class="callout ` + n.(*callout).tone + `" role="note">` + "\n")
		} else {
			w.WriteString("</div>\n")
		}
		return ast.WalkContinue, nil
	})
	r.Register(ast.KindFencedCodeBlock, p.fence)
	r.Register(ast.KindImage, p.image)
	r.Register(ast.KindParagraph, p.paragraph)
	r.Register(ast.KindLink, p.link)
}

func wrap(a, b string) renderer.NodeRendererFunc {
	return func(w util.BufWriter, _ []byte, _ ast.Node, in bool) (ast.WalkStatus, error) {
		if in {
			w.WriteString(a)
		} else {
			w.WriteString(b)
		}
		return ast.WalkContinue, nil
	}
}

var formatter = chtml.New(chtml.WithClasses(true), chtml.PreventSurroundingPre(true))

func highlight(code, lang string) string {
	l := lexers.Get(lang)
	if l == nil || lang == "" {
		return html.EscapeString(code)
	}
	it, err := l.Tokenise(nil, code)
	var b bytes.Buffer
	if err != nil || formatter.Format(&b, styles.Fallback, it) != nil {
		return html.EscapeString(code)
	}
	return b.String()
}

func (p *page) fence(w util.BufWriter, src []byte, node ast.Node, in bool) (ast.WalkStatus, error) {
	if !in {
		return ast.WalkContinue, nil
	}
	n := node.(*ast.FencedCodeBlock)
	info := ""
	if n.Info != nil {
		info = string(n.Info.Value(src))
	}
	code := string(n.Lines().Value(src))
	words := strings.Fields(strings.NewReplacer("{", " ", "}", " ").Replace(info))
	lang := ""
	if len(words) > 0 {
		lang = words[0]
	}
	switch {
	case lang == "mermaid":
		w.WriteString(`<pre class="mermaid">` + html.EscapeString(code) + "</pre>\n")
	case lang == "math" || lang == "latex" && len(words) > 1 && words[1] == "render":
		w.WriteString(TeX(code, true) + "\n")
	case len(words) > 1 && words[1] == "run" && IsCode("."+alias(lang)):
		p.n++
		entry := fmt.Sprintf("cell-%d.%s", p.n, alias(lang))
		p.figure(w, Build(p.Source, entry, cellModule(code)), "", attrs(info))
	case lang == "html" && len(words) > 1 && words[1] == "run":
		w.WriteString(code + "\n")
	default:
		cls := ""
		if lang != "" {
			cls = ` class="language-` + html.EscapeString(lang) + `"`
		}
		w.WriteString("<pre><code" + cls + ">" + highlight(code, lang) + "</code></pre>\n")
	}
	return ast.WalkSkipChildren, nil
}

func alias(l string) string {
	switch l {
	case "javascript":
		return "js"
	case "typescript":
		return "ts"
	}
	return l
}

// figure writes the mount point for built code, or its error in the same place.
func (p *page) figure(w util.BufWriter, b *Built, caption string, a map[string]string) {
	p.out.Figures = append(p.out.Figures, b)
	id := fmt.Sprintf("figure-%d", len(p.out.Figures))
	cls := "interactive"
	if _, ok := a["wide"]; ok {
		cls += " wide"
	}
	w.WriteString(`<figure class="` + cls + `">`)
	if b.OK {
		style := ""
		if h := px(a["height"]); h != "" {
			style = ` style="min-height:` + h + `"`
		}
		w.WriteString(`<div class="figure-root" id="` + id + `"` + style + `></div><script type="module">import{run}from"./_x/figure.js";run("` + id + `",()=>import("./_x/fig/` + b.hash + `.js"))</script>`)
	} else {
		w.WriteString(`<pre class="figure-error" role="alert">` + html.EscapeString(b.Path+" did not build\n"+b.Summary()) + `</pre>`)
	}
	if caption != "" {
		w.WriteString("<figcaption>" + caption + "</figcaption>")
	}
	w.WriteString("</figure>\n")
}

func (b *Built) Hash() string { return b.hash }

func (b *Built) Summary() string {
	var l []string
	for _, e := range b.Problems {
		at := ""
		if e.Line > 0 {
			at = fmt.Sprintf("%s:%d:%d: ", e.File, e.Line, e.Column)
		}
		l = append(l, at+e.Text)
	}
	return strings.Join(l, "\n")
}

var (
	attrRe = regexp.MustCompile(`([a-z][\w-]*)(?:=("[^"]*"|[^\s"}]+))?`)
	pxRe   = regexp.MustCompile(`^\d{1,4}(px|rem|vh|%)?$`)
	sizeRe = regexp.MustCompile(`^\s*=(\d+)x(\d+)?\s*$`)
)

func attrs(s string) map[string]string {
	out := map[string]string{}
	if i := strings.IndexByte(s, '{'); i >= 0 {
		s = s[i+1:]
	}
	for _, m := range attrRe.FindAllStringSubmatch(s, -1) {
		out[m[1]] = strings.Trim(m[2], `"`)
	}
	return out
}

func px(v string) string {
	if !pxRe.MatchString(v) {
		return ""
	}
	if v[len(v)-1] >= '0' && v[len(v)-1] <= '9' {
		v += "px"
	}
	return v
}

// lone reports an image that stands by itself, optionally followed by {attributes}.
func lone(n ast.Node, src []byte) (*ast.Image, map[string]string) {
	im, ok := n.FirstChild().(*ast.Image)
	if !ok {
		return nil, nil
	}
	rest := ""
	for c := im.NextSibling(); c != nil; c = c.NextSibling() {
		t, ok := c.(*ast.Text)
		if !ok {
			return nil, nil
		}
		rest += string(t.Segment.Value(src))
	}
	rest = strings.TrimSpace(rest)
	if rest != "" && !(rest[0] == '{' && rest[len(rest)-1] == '}') {
		return nil, nil
	}
	return im, attrs(rest)
}

func (p *page) paragraph(w util.BufWriter, src []byte, n ast.Node, in bool) (ast.WalkStatus, error) {
	im, a := lone(n, src)
	if im == nil {
		if in {
			w.WriteString("<p>")
		} else {
			w.WriteString("</p>\n")
		}
		return ast.WalkContinue, nil
	}
	if !in {
		return ast.WalkContinue, nil
	}
	p.media(w, src, im, a, true)
	return ast.WalkSkipChildren, nil
}

func (p *page) image(w util.BufWriter, src []byte, n ast.Node, in bool) (ast.WalkStatus, error) {
	if in {
		p.media(w, src, n.(*ast.Image), map[string]string{}, false)
	}
	return ast.WalkSkipChildren, nil
}

func plainText(n ast.Node, src []byte) string {
	var b strings.Builder
	ast.Walk(n, func(c ast.Node, in bool) (ast.WalkStatus, error) {
		if t, ok := c.(*ast.Text); ok && in {
			b.Write(t.Segment.Value(src))
		} else if s, ok := c.(*ast.String); ok && in {
			b.Write(s.Value)
		} else if m, ok := c.(*mathNode); ok && in {
			b.WriteString(m.src)
		}
		return ast.WalkContinue, nil
	})
	return b.String()
}

func (p *page) local(dest string) (string, bool) {
	d, err := url.PathUnescape(strings.SplitN(strings.SplitN(dest, "#", 2)[0], "?", 2)[0])
	if err != nil {
		return "", false
	}
	d = path.Clean(strings.TrimPrefix(strings.TrimPrefix(d, "./"), "/"))
	return d, p.has[d]
}

func (p *page) media(w util.BufWriter, src []byte, n *ast.Image, a map[string]string, block bool) {
	dest, alt, title := string(n.Destination), plainText(n, src), string(n.Title)
	if m := sizeRe.FindStringSubmatch(title); m != nil { // Outline's " =400x300"
		title, a["width"], a["height"] = "", m[1], m[2]
	}
	file, mine := p.local(dest)
	ext := strings.ToLower(path.Ext(file))
	caption := html.EscapeString(or(title, alt))
	ref := html.EscapeString(dest)
	if mine {
		ref = html.EscapeString((&url.URL{Path: file}).EscapedPath())
	}
	size := ""
	for _, k := range []string{"width", "height"} {
		if v := px(a[k]); v != "" {
			size += k + ":" + v + ";"
		}
	}
	if size != "" {
		size = ` style="` + size + `"`
	}
	wrapFig := func(cls, inner string) {
		if _, ok := a["wide"]; ok {
			cls += " wide"
		}
		w.WriteString(`<figure class="` + strings.TrimSpace(cls) + `">` + inner)
		if caption != "" {
			w.WriteString("<figcaption>" + caption + "</figcaption>")
		}
		w.WriteString("</figure>\n")
	}
	switch {
	case block && IsCode(file):
		if !mine {
			p.figure(w, &Built{Path: file, Problems: []Problem{{Text: "This file is not attached to the document."}}}, caption, a)
			return
		}
		p.figure(w, Build(p.Source, file, ""), caption, a)
	case block && ext == ".html" && mine:
		h := or(px(a["height"]), "420px")
		wrapFig("interactive", `<iframe src="`+ref+`" title="`+html.EscapeString(alt)+`" style="width:100%;height:`+h+`"></iframe>`)
	case block && (ext == ".glb" || ext == ".gltf"):
		wrapFig("interactive", `<model-viewer src="`+ref+`" alt="`+html.EscapeString(alt)+`" camera-controls touch-action="pan-y" shadow-intensity="1"`+size+`></model-viewer>`)
	case block && ext == ".stl" && mine:
		p.figure(w, Build(p.Source, "stl-"+store.Hash(file)[:8]+".js", stlViewer(file)), caption, a)
	case ext == ".mp4" || ext == ".webm" || ext == ".mov":
		wrapFig("", `<video src="`+ref+`" controls playsinline preload="metadata"`+size+`></video>`)
	case ext == ".mp3" || ext == ".m4a" || ext == ".wav" || ext == ".ogg":
		wrapFig("", `<audio src="`+ref+`" controls preload="metadata"></audio>`)
	case block:
		wrapFig("", `<img src="`+ref+`" alt="`+html.EscapeString(alt)+`" loading="lazy"`+size+`>`)
	default:
		w.WriteString(`<img src="` + ref + `" alt="` + html.EscapeString(alt) + `"` + size + `>`)
	}
}

func stlViewer(file string) string {
	return `import * as T from "three"; import {STLLoader} from "three/addons/loaders/STLLoader.js"; import {OrbitControls} from "three/addons/controls/OrbitControls.js";
export default async function (root, ctx) {
  const w = root.clientWidth, h = Math.max(320, Math.round(w * .6)), r = new T.WebGLRenderer({antialias: true, alpha: true});
  r.setPixelRatio(Math.min(devicePixelRatio, 2)); r.setSize(w, h); root.append(r.domElement);
  const g = await new STLLoader().loadAsync(ctx.url(` + quoteJS(file) + `)); g.center(); g.computeBoundingSphere(); const d = g.boundingSphere.radius;
  const s = new T.Scene(), c = new T.PerspectiveCamera(40, w / h, d / 50, d * 50); c.position.set(d * 1.6, d * 1.2, d * 2.2);
  s.add(new T.Mesh(g, new T.MeshStandardMaterial({color: 0x8b7bd8, roughness: .6})), new T.HemisphereLight(0xffffff, 0x555566, 2.4)); const k = new T.DirectionalLight(0xffffff, 2); k.position.set(1, 2, 3); s.add(k);
  const o = new OrbitControls(c, r.domElement), draw = () => r.render(s, c); o.addEventListener("change", draw); o.update(); draw(); return () => r.dispose();
}`
}

var docLink = regexp.MustCompile(`^(?:https?://[^/]+)?/d/([a-z0-9]{8,40})$`)

func (p *page) link(w util.BufWriter, _ []byte, node ast.Node, in bool) (ast.WalkStatus, error) {
	n := node.(*ast.Link)
	dest := string(n.Destination)
	if m := docLink.FindStringSubmatch(dest); m != nil {
		switch {
		case p.Export && in:
			w.WriteString("<span>")
		case p.Export:
			w.WriteString("</span>")
		case in:
			w.WriteString(`<a href="#" data-doc="` + m[1] + `">`)
		default:
			w.WriteString("</a>")
		}
		return ast.WalkContinue, nil
	}
	if !in {
		w.WriteString("</a>")
		return ast.WalkContinue, nil
	}
	if f, ok := p.local(dest); ok {
		dest = (&url.URL{Path: f}).EscapedPath()
	}
	w.WriteString(`<a href="` + html.EscapeString(string(util.URLEscape([]byte(dest), false))) + `"`)
	if len(n.Title) > 0 {
		w.WriteString(` title="` + html.EscapeString(string(n.Title)) + `"`)
	}
	if strings.HasPrefix(dest, "http") {
		w.WriteString(` target="_blank" rel="noopener"`)
	}
	w.WriteString(">")
	return ast.WalkContinue, nil
}

var (
	refAttr   = regexp.MustCompile(`(?i)(<[a-z][^>]*?\s(?:src|href|poster|data)\s*=\s*)(["'])(/[^"'/][^"']*)(["'])`)
	remoteRef = regexp.MustCompile(`(?i)<(?:script|link|img|source|video|audio|iframe|model-viewer)\b[^>]*?\s(?:src|href)\s*=\s*["']((?:https?:)?//[^"']+)["']`)
	knownCDN  = []struct {
		re  *regexp.Regexp
		lib string
	}{
		{regexp.MustCompile(`^https://(?:d3js\.org/d3\.v7(?:\.min)?\.js|cdn\.jsdelivr\.net/npm/d3@7[^"']*|unpkg\.com/d3@7[^"']*|cdnjs\.cloudflare\.com/ajax/libs/d3/7[^"']*)$`), "d3.min.js"},
		{regexp.MustCompile(`^https://unpkg\.com/leaflet@1\.9[^/]*/dist/leaflet\.js$`), "leaflet.min.js"},
		{regexp.MustCompile(`^https://unpkg\.com/leaflet@1\.9[^/]*/dist/leaflet\.css$`), "leaflet.css"},
		{regexp.MustCompile(`^https://ajax\.googleapis\.com/ajax/libs/model-viewer/[34]\.[^/]+/model-viewer\.min\.js$`), "model-viewer.js"},
	}
	cdnAttr = regexp.MustCompile(`(?i)(<(?:script|link)\b[^>]*?\s(?:src|href)\s*=\s*)(["'])(https://[^"']+)(["'])`)
	integ   = regexp.MustCompile(`(?i)\s(?:integrity|crossorigin)\s*=\s*(?:"[^"]*"|'[^']*')`)
	mmImp   = regexp.MustCompile(`https://cdn\.jsdelivr\.net/npm/mermaid@[^"'\s]+\.mjs`)
)

var (
	rootImport = regexp.MustCompile(`(\bfrom\s*|\bimport\s*\(?\s*)(["'])(/[^"'/][^"']*)(["'])`)
	rootURL    = regexp.MustCompile(`(url\(\s*["']?)(/[^"')/][^"')]*)()(["']?\s*\))`)
)

// Rebase makes a script's imports and a stylesheet's urls that start at the site root find the document's own files,
// wherever the page is served. Addresses a script passes to fetch are handled in the page, where the base is known.
func Rebase(name string, b []byte, has func(string) bool) []byte {
	re, g1 := rootImport, 3
	switch strings.ToLower(path.Ext(name)) {
	case ".js", ".mjs", ".html", ".htm":
	case ".css":
		re, g1 = rootURL, 2
	default:
		return b
	}
	up := "./" + strings.Repeat("../", strings.Count(name, "/"))
	return re.ReplaceAllFunc(b, func(m []byte) []byte {
		g := re.FindSubmatch(m)
		p := strings.SplitN(string(g[g1]), "?", 2)[0][1:]
		if d, err := url.PathUnescape(p); err != nil || !has(d) {
			return m
		}
		pre := string(g[1])
		if g1 == 3 {
			pre += string(g[2])
		}
		return []byte(pre + up + string(g[g1][1:]) + string(g[4]))
	})
}

// withoutNotes drops HTML comments. In a draft they are notes to its author. Scripts and styles are left as written.
func withoutNotes(s string) string {
	var b strings.Builder
	for {
		m := noteOr.FindStringSubmatchIndex(s)
		if m == nil {
			break
		}
		if m[2] >= 0 { // <script>, <style> or <textarea>
			end := strings.Index(strings.ToLower(s[m[1]:]), "</"+strings.ToLower(s[m[2]:m[3]]))
			if end < 0 {
				break
			}
			b.WriteString(s[:m[1]+end])
			s = s[m[1]+end:]
			continue
		}
		b.WriteString(s[:m[0]])
		end := strings.Index(s[m[1]:], "-->")
		if end < 0 {
			s = ""
			break
		}
		s = s[m[1]+end+3:]
	}
	return b.String() + s
}

var noteOr = regexp.MustCompile(`(?i)<(script|style|textarea)\b|<!--`)

// rewrite points raw HTML at this page's own files and at the bundled copies of well-known libraries.
func (p *page) rewrite(s string) string {
	s = refAttr.ReplaceAllStringFunc(s, func(m string) string {
		g := refAttr.FindStringSubmatch(m)
		if f, ok := p.local(html.UnescapeString(g[3])); ok {
			return g[1] + g[2] + html.EscapeString((&url.URL{Path: f}).EscapedPath()) + g[4]
		}
		return m
	})
	s = cdnAttr.ReplaceAllStringFunc(s, func(m string) string {
		g := cdnAttr.FindStringSubmatch(m)
		for _, k := range knownCDN {
			if k.re.MatchString(g[3]) {
				p.out.Libs[k.lib] = true
				return integ.ReplaceAllString(g[1], "") + g[2] + "_x/lib/" + k.lib + g[4]
			}
		}
		return m
	})
	s = string(Rebase("index.html", []byte(s), func(f string) bool { return p.has[f] }))
	return mmImp.ReplaceAllStringFunc(s, func(string) string { p.out.Libs["mermaid.js"] = true; return "./_x/lib/mermaid.js" })
}

// Asset serves a page's supporting files under _x/.
func Asset(pg func() *Page, name string) ([]byte, string, bool) {
	if h, ok := strings.CutPrefix(name, "fig/"); ok {
		for _, f := range pg().Figures {
			if f.OK && f.hash+".js" == h {
				return f.JS, "text/javascript; charset=utf-8", true
			}
		}
		return nil, "", false
	}
	b, ok := libs.Read(name)
	return b, store.Mime(name), ok
}
