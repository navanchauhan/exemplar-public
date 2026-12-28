// Package porter moves work in and out: Markdown and Outline imports, and standalone exports.
package porter

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/navanchauhan/exemplar-public/internal/libs"
	"github.com/navanchauhan/exemplar-public/internal/render"
	"github.com/navanchauhan/exemplar-public/internal/store"
)

func Slug(title string) string {
	if s := store.Slug(title); s != "" {
		return s
	}
	return "untitled"
}

// Report is what an import did.
type Report struct {
	Documents   int      `json:"documents"`
	Created     int      `json:"created"`
	Updated     int      `json:"updated"`
	Unchanged   int      `json:"unchanged"`
	Collections int      `json:"collections"`
	Assets      int      `json:"assets"`
	AssetBytes  int      `json:"asset_bytes"`
	Links       int      `json:"links_rewritten"`
	Warnings    []string `json:"warnings"`
}

var (
	mdDest   = regexp.MustCompile(`(\]\(\s*<?)([^)\s>]+)`)
	attrDest = regexp.MustCompile(`(?i)(\s(?:src|href|poster|data)\s*=\s*["'])([^"']+)`)
	nearDest = regexp.MustCompile(`(?:\bfrom|\bimport)\s*\(?\s*["'](\.{1,2}/[^"']+)["']`)
	rootDest = regexp.MustCompile(`(["'` + "`" + `])(/[A-Za-z0-9][^"'` + "`" + `\s<>]*\.[A-Za-z0-9]{1,6})`)
)

const maxUnpacked = 1 << 30

func isDoc(n string) bool { e := strings.ToLower(path.Ext(n)); return e == ".md" || e == ".markdown" }

// Import reads an Outline Markdown export or any folder of Markdown. Top-level folders become collections.
func Import(st *store.Store, p *store.Principal, z *zip.Reader) (*Report, error) {
	rep := &Report{Warnings: []string{}}
	files, total := map[string]*zip.File{}, uint64(0)
	for _, f := range z.File {
		n := strings.TrimPrefix(f.Name, "./")
		if f.FileInfo().IsDir() || strings.HasPrefix(n, "__MACOSX/") || strings.HasPrefix(path.Base(n), ".") {
			continue
		}
		if path.Clean("/"+n) != "/"+n {
			return nil, bad("The zip holds an unsafe path: %q.", n)
		}
		if total += f.UncompressedSize64; total > maxUnpacked || f.UncompressedSize64 > store.MaxFile {
			return nil, &store.Err{Status: 413, Code: "too_large", Message: fmt.Sprintf("%s is too large to import.", n)}
		}
		if files[n] != nil {
			return nil, bad("The zip holds two files named %q. Rename one so that neither is lost.", n)
		}
		files[n] = f
	}
	var names []string
	for n := range files {
		if isDoc(n) {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return nil, bad("There are no Markdown files in that zip.")
	}
	ids, cols := map[string]string{}, map[string]*string{}
	for _, n := range names {
		if id, ok := st.SourceDoc("import:" + n); ok {
			ids[n] = id
		} else {
			ids[n] = store.NewID()
		}
		if c, _, nested := strings.Cut(n, "/"); nested && cols[c] == nil {
			id, err := st.SourceCollection(c)
			if err != nil {
				return nil, err
			}
			cols[c] = &id
		}
	}
	rep.Documents, rep.Collections = len(names), len(cols)
	bySuffix := func(p string) string { // site-root paths such as /assets/x.js inside a larger tree
		hit := ""
		for n := range files {
			if n == p || strings.HasSuffix(n, "/"+p) {
				if hit != "" {
					return ""
				}
				hit = n
			}
		}
		return hit
	}
	assets := map[string]bool{}
	var out []store.Import
	for _, n := range names {
		raw, err := unzip(files[n])
		if err != nil {
			return nil, bad("%s could not be read: %v", n, err)
		}
		if !utf8.Valid(raw) {
			rep.Warnings = append(rep.Warnings, n+": some bytes are not UTF-8 text and were replaced with \uFFFD.")
		}
		d := store.Import{ID: ids[n], Source: "import:" + n}
		dir := path.Dir(n)
		top, _, nested := strings.Cut(n, "/")
		if nested {
			d.Collection = cols[top]
		}
		for up := dir; up != "."; up = path.Dir(up) {
			if id, ok := ids[up+".md"]; ok {
				d.Parent = &id
				break
			}
		}
		sum, attached := store.SHA(raw), map[string]string{}
		var read [][3]string // attached code still to be searched for what it loads
		attach := func(src, as string) (string, error) {
			if have, ok := attached[src]; ok {
				return have, nil
			}
			if as == "" || strings.HasPrefix(as, "../") || as == ".." {
				as = path.Base(src)
			}
			for i, base := 2, as; ; i++ {
				taken := false
				for _, v := range attached {
					taken = taken || v == as
				}
				if !taken {
					break
				}
				as = strings.TrimSuffix(base, path.Ext(base)) + fmt.Sprint("-", i) + path.Ext(base)
			}
			b, err := unzip(files[src])
			if err != nil {
				return "", bad("%s could not be read: %v", src, err)
			}
			attached[src] = as
			if strings.Contains(" .js .mjs .css .html .htm ", " "+strings.ToLower(path.Ext(src))+" ") && len(b) < 4<<20 {
				read = append(read, [3]string{src, as, string(b)})
			}
			sum = store.Hash(sum + as + store.SHA(b))
			d.Files = append(d.Files, store.FileChange{Path: as, Base64: store.B64(b)})
			if !assets[src] {
				assets[src] = true
				rep.Assets++
				rep.AssetBytes += len(b)
			}
			return as, nil
		}
		var failed error
		fix := func(re *regexp.Regexp, text string) string {
			return re.ReplaceAllStringFunc(text, func(m string) string {
				g := re.FindStringSubmatch(m)
				dest := g[2]
				if re == attrDest {
					dest = html.UnescapeString(dest)
				}
				if strings.HasPrefix(dest, "#") || strings.HasPrefix(dest, "//") || strings.Contains(strings.SplitN(dest, "/", 2)[0], ":") {
					return m
				}
				clean, frag, _ := strings.Cut(dest, "#")
				clean, _, _ = strings.Cut(clean, "?")
				if u, err := url.PathUnescape(clean); err == nil {
					clean = u
				}
				if clean == "" {
					return m
				}
				if clean[0] == '/' {
					hit := bySuffix(strings.TrimPrefix(path.Clean(clean), "/"))
					if hit == "" || isDoc(hit) {
						if strings.Contains(clean, "attachments.redirect") {
							rep.Warnings = append(rep.Warnings, n+": an attachment was not included in the export ("+dest+")")
						}
						return m
					}
					if _, err := attach(hit, strings.TrimPrefix(path.Clean(clean), "/")); err != nil {
						failed = err
					}
					return m
				}
				hit := path.Join(dir, clean)
				if files[hit] == nil && nested { // Outline also writes paths relative to the collection
					hit = path.Join(top, clean)
				}
				if files[hit] == nil {
					return m
				}
				if id, ok := ids[hit]; ok {
					rep.Links++
					if frag != "" {
						frag = "#" + frag
					}
					return g[1] + "/d/" + id + frag
				}
				as, err := attach(hit, strings.TrimPrefix(hit, top+"/"))
				if err != nil {
					failed = err
					return m
				}
				return g[1] + (&url.URL{Path: as}).EscapedPath()
			})
		}
		d.Text = fix(rootDest, fix(attrDest, fix(mdDest, string(raw))))
		for i := 0; i < len(read) && failed == nil; i++ {
			src, as, text := read[i][0], read[i][1], read[i][2]
			for _, m := range rootDest.FindAllStringSubmatch(text, -1) {
				p := strings.TrimPrefix(path.Clean(m[2]), "/")
				if hit := bySuffix(p); hit != "" && !isDoc(hit) && failed == nil {
					_, failed = attach(hit, p)
				}
			}
			for _, re := range []*regexp.Regexp{nearDest, cssURL} {
				for _, m := range re.FindAllStringSubmatch(text, -1) {
					if hit := path.Join(path.Dir(src), m[1]); files[hit] != nil && !isDoc(hit) && failed == nil {
						_, failed = attach(hit, path.Join(path.Dir(as), m[1]))
					}
				}
			}
		}
		if failed != nil {
			return nil, failed
		}
		d.Raw = sum
		out = append(out, d)
	}
	res, err := st.PutImports(p, out)
	if err != nil {
		return nil, err
	}
	for i, r := range res {
		switch r {
		case "created":
			rep.Created++
		case "updated":
			rep.Updated++
		case "edited":
			rep.Warnings = append(rep.Warnings, names[i]+": changed in the export, but you have edited it here. Yours was kept.")
			fallthrough
		default:
			rep.Unchanged++
		}
	}
	return rep, nil
}

func unzip(f *zip.File) ([]byte, error) {
	r, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, store.MaxFile+1))
	if err == nil && len(b) > store.MaxFile {
		err = fmt.Errorf("larger than %d MB", store.MaxFile>>20)
	}
	return b, err
}

func bad(f string, a ...any) error {
	return &store.Err{Status: 400, Code: "bad_request", Message: fmt.Sprintf(f, a...)}
}

func ExportMarkdown(w io.Writer, d *store.Doc, src render.Source) error {
	z := zip.NewWriter(w)
	f, err := z.Create(Slug(d.Title) + ".md")
	if err != nil {
		return err
	}
	io.WriteString(f, d.Text)
	for _, x := range d.Files {
		b, ok := src.File(x.Path)
		if !ok {
			continue
		}
		if f, err = z.Create(x.Path); err != nil {
			return err
		}
		f.Write(b)
	}
	return z.Close()
}

// ExportSite writes a folder that works on any static host, at any path, with nothing else running.
func ExportSite(ctx context.Context, d *store.Doc, src render.Source) ([]byte, []string, error) {
	only := *d
	only.Files = render.Used(d.Text, d.Files, src)
	d = &only
	pg := render.Render(d.Text, render.Options{Export: true, Files: d.Files, Source: src})
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	done, warnings := map[string]bool{}, []string{}
	put := func(name string, b []byte) error {
		if done[name] {
			return nil
		}
		done[name] = true
		f, err := z.Create(name)
		if err == nil {
			_, err = f.Write(b)
		}
		return err
	}
	page, more := localize(ctx, pg.HTML, put)
	warnings = append(warnings, more...)
	if err := put("index.html", page); err != nil {
		return nil, nil, err
	}
	need := []string{"page.css", "page.js"}
	if len(pg.Figures) > 0 {
		need = append(need, "figure.js")
	}
	expanded := map[string]bool{}
	for l := range pg.Libs {
		need = append(need, "lib/"+l)
	}
	for i := 0; i < len(need); i++ {
		b, ok := libs.Read(need[i])
		if !ok {
			return nil, nil, fmt.Errorf("missing bundled file %s", need[i])
		}
		if err := put("_x/"+need[i], b); err != nil {
			return nil, nil, err
		}
		if l, ok := strings.CutPrefix(need[i], "lib/"); ok && !expanded[l] {
			for _, d := range libs.Deps(l) {
				if expanded[d] = true; d != l {
					need = append(need, "lib/"+d)
				}
			}
		} else if need[i] == "page.css" {
			for _, m := range cssURL.FindAllSubmatch(b, -1) {
				if n := strings.TrimPrefix(string(m[1]), "./"); strings.HasPrefix(n, "font/") {
					need = append(need, n)
				}
			}
		}
	}
	for _, f := range pg.Figures {
		if !f.OK {
			warnings = append(warnings, f.Path+" does not build, so the page shows its error: "+f.Summary())
			continue
		}
		if err := put("_x/fig/"+f.Hash()+".js", f.JS); err != nil {
			return nil, nil, err
		}
		for _, r := range f.Remote {
			warnings = append(warnings, f.Path+" loads "+r+" from the network.")
		}
	}
	own := map[string]bool{}
	for _, f := range d.Files {
		own[f.Path] = true
	}
	for _, f := range d.Files {
		if b, ok := src.File(f.Path); ok {
			if err := put(f.Path, render.Rebase(f.Path, b, func(n string) bool { return own[n] })); err != nil {
				return nil, nil, err
			}
		}
	}
	if err := z.Close(); err != nil {
		return nil, nil, err
	}
	return buf.Bytes(), warnings, nil
}

func jsonNames(fs []store.File) string {
	n := []string{}
	for _, f := range fs {
		n = append(n, f.Path)
	}
	b, _ := json.Marshal(n)
	return string(b)
}

var (
	remoteTag = regexp.MustCompile(`(?i)(<(script|link|img|source|video|audio|iframe|model-viewer)\b[^>]*?\s(?:src|href)\s*=\s*["'])((?:https?:)?//[^"']+)(["'][^>]*>)`)
	guards    = regexp.MustCompile(`(?i)\s(?:integrity|crossorigin)\s*=\s*(?:"[^"]*"|'[^']*')`)
	imports   = regexp.MustCompile(`(?:from|import)\s*\(?\s*["']((?:https?:)?//[^"']+)["']`)
	cssURL    = regexp.MustCompile(`url\(\s*["']?([^"')]+)["']?\s*\)`)
)

// localize brings remote scripts, styles and media into the export and reports what has to stay remote.
func localize(ctx context.Context, page []byte, put func(string, []byte) error) ([]byte, []string) {
	var warn []string
	got := map[string]string{}
	budget := 40
	fetch := func(u string) (string, bool) {
		if n, ok := got[u]; ok {
			return n, n != ""
		}
		got[u] = ""
		if budget--; budget < 0 {
			return "", false
		}
		b, t, err := get(ctx, u)
		if err != nil {
			return "", false
		}
		pu, _ := url.Parse(u)
		ext := path.Ext(pu.Path)
		if ext == "" || len(ext) > 6 {
			ext = map[string]string{"text/css": ".css", "text/javascript": ".js", "application/javascript": ".js", "image/png": ".png", "image/jpeg": ".jpg", "image/svg+xml": ".svg"}[strings.SplitN(t, ";", 2)[0]]
		}
		if ext == ".css" {
			b = cssURL.ReplaceAllFunc(b, func(m []byte) []byte {
				ref := string(cssURL.FindSubmatch(m)[1])
				r, err := pu.Parse(ref)
				if strings.HasPrefix(ref, "data:") || strings.HasPrefix(ref, "#") || err != nil {
					return m
				}
				x, _, err := get(ctx, r.String())
				if err != nil {
					warn = append(warn, "A stylesheet loads "+r.String()+" from the network.")
					return []byte("url(" + r.String() + ")")
				}
				n := store.SHA(x)[:16] + path.Ext(r.Path)
				put("remote/"+n, x)
				return []byte("url(" + n + ")")
			})
		}
		n := "remote/" + store.SHA(b)[:16] + ext
		if put(n, b) != nil {
			return "", false
		}
		got[u] = n
		return n, true
	}
	page = remoteTag.ReplaceAllFunc(page, func(m []byte) []byte {
		g := remoteTag.FindSubmatch(m)
		u := html.UnescapeString(string(g[3]))
		if strings.HasPrefix(u, "//") {
			u = "https:" + u
		}
		tag := strings.ToLower(string(g[2]))
		if tag == "link" && !strings.Contains(strings.ToLower(string(m)), "stylesheet") {
			return m
		}
		if tag != "iframe" {
			if n, ok := fetch(u); ok {
				return append(append(guards.ReplaceAll(g[1], nil), n...), guards.ReplaceAll(g[4], nil)...)
			}
		}
		warn = append(warn, "The page loads "+u+" from the network.")
		return m
	})
	for _, m := range imports.FindAllSubmatch(page, -1) {
		warn = append(warn, "A script in the page imports "+string(m[1])+" from the network.")
	}
	return page, warn
}

// Only public addresses: a document must not be able to read this machine's network through an export.
var outside = &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{
	TLSHandshakeTimeout: 8 * time.Second,
	DialContext: (&net.Dialer{Timeout: 8 * time.Second, Control: func(_, addr string, _ syscall.RawConn) error {
		h, port, _ := net.SplitHostPort(addr)
		ip := net.ParseIP(h)
		if ip == nil || !Public(ip) || port != "443" && port != "80" {
			return fmt.Errorf("%s is not a public address", addr)
		}
		return nil
	}}).DialContext,
}}

var reserved = func() (out []*net.IPNet) {
	for _, c := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "198.18.0.0/15", "240.0.0.0/4", "64:ff9b::/96", "2002::/16", "fd7a:115c:a1e0::/48"} {
		_, n, _ := net.ParseCIDR(c)
		out = append(out, n)
	}
	return
}()

func Public(ip net.IP) bool {
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	for _, n := range reserved {
		if n.Contains(ip) {
			return false
		}
	}
	return true
}

func get(ctx context.Context, u string) ([]byte, string, error) {
	r, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, "", err
	}
	r.Header.Set("User-Agent", "Mozilla/5.0 (compatible; static-export)")
	res, err := outside.Do(r)
	if err != nil {
		return nil, "", err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, "", fmt.Errorf("%s", res.Status)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 32<<20+1))
	if len(b) > 32<<20 {
		err = fmt.Errorf("too large")
	}
	return b, res.Header.Get("Content-Type"), err
}
