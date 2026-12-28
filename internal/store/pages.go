package store

import (
	"archive/zip"
	"bufio"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/navanchauhan/exemplar-public/internal/change"
)

// Page is a document shared with people at its own address.
type Page struct {
	Doc       string         `json:"-"`
	Slug      string         `json:"slug"`
	URL       string         `json:"url"`
	Audience  string         `json:"audience"` // anyone, signed-in, owner
	Version   *int           `json:"version"`  // nil follows the latest text
	Caps      map[string]any `json:"capabilities"`
	Views     int            `json:"views"`
	Visitors  int            `json:"visitors"`
	CreatedAt string         `json:"created_at"`
}

// Stamp changes whenever previously issued page addresses must stop working.
func (p *Page) Stamp() string {
	v := 0
	if p.Version != nil {
		v = *p.Version
	}
	return Hash(fmt.Sprint(p.Slug, "|", p.Audience, "|", v, "|", p.CreatedAt))[:12]
}

func (s *Store) page(where, arg string) (*Page, error) {
	var p Page
	var v sql.NullInt64
	var caps string
	err := s.db.QueryRow(`SELECT p.doc_id,p.slug,p.audience,p.version,p.caps,p.created,
	 (SELECT coalesce(sum(n),0) FROM page_views w WHERE w.doc_id=p.doc_id),(SELECT count(DISTINCT visitor) FROM page_views w WHERE w.doc_id=p.doc_id)
	 FROM pages p JOIN docs d ON d.id=p.doc_id WHERE d.deleted IS NULL AND `+where+`=?`, arg).Scan(&p.Doc, &p.Slug, &p.Audience, &v, &caps, &p.CreatedAt, &p.Views, &p.Visitors)
	if err != nil {
		return nil, noRows(err)
	}
	if v.Valid {
		n := int(v.Int64)
		p.Version = &n
	}
	p.Caps = map[string]any{}
	json.Unmarshal([]byte(caps), &p.Caps)
	return &p, nil
}

func (s *Store) Page(doc string) (*Page, error)        { return s.page("p.doc_id", doc) }
func (s *Store) PageBySlug(slug string) (*Page, error) { return s.page("p.slug", slug) }

type PageIn struct {
	Slug     *string         `json:"slug"`
	Audience *string         `json:"audience"`
	Version  json.RawMessage `json:"version"`
	Caps     map[string]any  `json:"capabilities"`
}

var (
	slugRe   = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
	capNames = map[string]bool{"db": true, "room": true, "user": true, "assets": true, "downloads": true, "connectors": true, "sample": true, "comments": true}
)

func Slug(title string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(title) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
		if b.Len() > 50 {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}

// capable accepts only a declaration that says plainly what is wanted.
func capable(name string, v any) bool {
	if b, ok := v.(bool); ok {
		return name != "connectors" || !b
	}
	l, ok := v.([]any)
	if name != "connectors" || !ok {
		return false
	}
	for _, x := range l {
		m, _ := x.(map[string]any)
		c, _ := m["connector"].(string)
		ts, ok := m["tools"].([]any)
		if c == "" || !ok {
			return false
		}
		for _, t := range ts {
			if s, _ := t.(string); s == "" {
				return false
			}
		}
	}
	return true
}

// PutPage publishes a document or changes how it is published. New pages show the version current now.
func (s *Store) PutPage(doc string, in PageIn) (*Page, error) {
	cur, err := s.Page(doc)
	if err != nil && !isMissing(err) {
		return nil, err
	}
	m, _, err := s.meta(s.db, doc)
	if err != nil {
		return nil, err
	}
	fresh := cur == nil
	if fresh {
		slug := strings.Trim(Slug(m.Title)+"-"+NewID()[:6], "-")
		cur = &Page{Doc: doc, Slug: slug, Audience: "owner", Version: &m.Version, Caps: map[string]any{}, CreatedAt: Now()}
	}
	if in.Slug != nil {
		if cur.Slug = strings.TrimSpace(*in.Slug); !slugRe.MatchString(cur.Slug) || len(cur.Slug) > 80 {
			return nil, fail(400, "bad_request", "An address can use lowercase letters, digits and single hyphens.")
		}
	}
	if in.Audience != nil {
		if cur.Audience = *in.Audience; cur.Audience != "anyone" && cur.Audience != "signed-in" && cur.Audience != "owner" {
			return nil, fail(400, "bad_request", "audience must be anyone, signed-in or owner.")
		}
	}
	if len(in.Version) > 0 {
		cur.Version = nil
		if json.Unmarshal(in.Version, &cur.Version) != nil || cur.Version != nil && (*cur.Version < 1 || *cur.Version > m.Version) {
			return nil, fail(400, "bad_request", "version must be an existing version, or null to follow the latest.")
		}
	}
	if in.Caps != nil {
		for k, v := range in.Caps {
			if !capNames[k] {
				return nil, fail(400, "bad_request", "%q is not something a page can use.", k)
			}
			if !capable(k, v) {
				return nil, fail(400, "bad_request", "%q must be true or false%s.", k, map[bool]string{true: ", or a list like [{\"connector\": \"name\", \"tools\": [\"tool\"]}]"}[k == "connectors"])
			}
			if l, ok := v.([]any); v == false || ok && len(l) == 0 {
				delete(in.Caps, k)
			}
		}
		cur.Caps = in.Caps
	}
	err = s.Write(func(t *Tx) error {
		var n int
		if t.QueryRow(`SELECT count(*) FROM pages WHERE slug=? AND doc_id<>?`, cur.Slug, doc).Scan(&n); n > 0 {
			return fail(409, "slug_taken", "Another page already uses that address.")
		}
		_, err := t.Exec(`INSERT INTO pages VALUES(?,?,?,?,?,?) ON CONFLICT(doc_id) DO UPDATE SET slug=excluded.slug,audience=excluded.audience,version=excluded.version,caps=excluded.caps`, doc, cur.Slug, cur.Audience, cur.Version, js(cur.Caps), cur.CreatedAt)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.Page(doc)
}

// DeletePage takes the page down. What visitors saved goes with it.
func (s *Store) DeletePage(doc string) error {
	return s.Write(func(t *Tx) error {
		for _, x := range []string{"pages", "page_views", "page_data", "page_assets"} {
			if _, err := t.Exec(`DELETE FROM `+x+` WHERE doc_id=?`, doc); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) View(doc, visitor string) error {
	return s.Write(func(t *Tx) error {
		_, err := t.Exec(`INSERT INTO page_views VALUES(?,?,?,1) ON CONFLICT DO UPDATE SET n=n+1`, doc, time.Now().UTC().Format("2006-01-02"), visitor)
		return err
	})
}

// --- what pages remember ---

type Row struct {
	Path    string          `json:"path"`
	Data    json.RawMessage `json:"data"`
	Updated string          `json:"updated_at"`
}

const (
	maxRow      = 256 << 10
	maxRows     = 20000
	maxPageData = 64 << 20
	MaxAsset    = 20 << 20
	maxAssets   = 512 << 20
)

func (s *Store) PageRow(doc, path string) (*Row, error) {
	r := Row{Path: path}
	var d string
	err := s.db.QueryRow(`SELECT data,updated FROM page_data WHERE doc_id=? AND path=?`, doc, path).Scan(&d, &r.Updated)
	r.Data = json.RawMessage(d)
	return &r, noRows(err)
}

type RowQuery struct {
	Where [][3]any
	Order [2]string
	Limit int
}

// PageRows lists the direct children of a collection.
func (s *Store) PageRows(doc, col string, q RowQuery) ([]Row, error) {
	rows, err := s.db.Query(`SELECT path,data,updated FROM page_data WHERE doc_id=? AND path>? AND path<? ORDER BY path`, doc, col+"/", col+"0")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type item struct {
		Row
		v map[string]any
	}
	var got []item
	for rows.Next() {
		var x item
		var d string
		if err := rows.Scan(&x.Path, &d, &x.Updated); err != nil {
			return nil, err
		}
		if strings.Contains(x.Path[len(col)+1:], "/") {
			continue
		}
		x.Data = json.RawMessage(d)
		json.Unmarshal(x.Data, &x.v)
		keep := true
		for _, w := range q.Where {
			f, _ := w[0].(string)
			op, _ := w[1].(string)
			keep = keep && holds(field(x.v, f), op, w[2])
		}
		if keep {
			got = append(got, x)
		}
	}
	if f := q.Order[0]; f != "" {
		sort.SliceStable(got, func(i, j int) bool {
			c := cmp(field(got[i].v, f), field(got[j].v, f))
			if q.Order[1] == "desc" {
				return c > 0
			}
			return c < 0
		})
	}
	if q.Limit > 0 && len(got) > q.Limit {
		got = got[:q.Limit]
	}
	out := make([]Row, len(got))
	for i := range got {
		out[i] = got[i].Row
	}
	return out, rows.Err()
}

func field(v map[string]any, path string) any {
	var cur any = v
	for _, k := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = m[k]
	}
	return cur
}

func kindOf(v any) int {
	switch v.(type) {
	case nil:
		return 0
	case bool:
		return 1
	case float64:
		return 2
	case string:
		return 3
	}
	return 4
}

func cmp(a, b any) int {
	if x, y := kindOf(a), kindOf(b); x != y {
		return x - y
	}
	switch x := a.(type) {
	case float64:
		switch y := b.(float64); {
		case x < y:
			return -1
		case x > y:
			return 1
		}
		return 0
	case bool:
		if x == b.(bool) {
			return 0
		} else if x {
			return 1
		}
		return -1
	case string:
		return strings.Compare(x, b.(string))
	}
	return strings.Compare(js(a), js(b))
}

func holds(v any, op string, want any) bool {
	switch op {
	case "==":
		return cmp(v, want) == 0
	case "!=":
		return cmp(v, want) != 0
	case "in", "array-contains":
		set, val := want, v
		if op == "array-contains" {
			set, val = v, want
		}
		l, _ := set.([]any)
		for _, x := range l {
			if cmp(x, val) == 0 {
				return true
			}
		}
		return false
	}
	if kindOf(v) != kindOf(want) {
		return false
	}
	c := cmp(v, want)
	return op == "<" && c < 0 || op == "<=" && c <= 0 || op == ">" && c > 0 || op == ">=" && c >= 0
}

func (s *Store) SetPageRow(doc, path, writer string, data json.RawMessage, merge bool) (*Row, error) {
	r := &Row{Path: path, Updated: Now()}
	return r, s.Write(func(t *Tx) error {
		var in map[string]any
		if json.Unmarshal(data, &in) != nil || in == nil {
			return fail(400, "bad_request", "Data must be a JSON object.")
		}
		var old string
		had := t.QueryRow(`SELECT data FROM page_data WHERE doc_id=? AND path=?`, doc, path).Scan(&old) == nil
		if had && merge {
			var was map[string]any
			json.Unmarshal([]byte(old), &was)
			for k, v := range in {
				was[k] = v
			}
			in = was
		}
		r.Data = json.RawMessage(js(in))
		if len(r.Data) > maxRow {
			return fail(413, "too_large", "One saved item can hold up to %d KB.", maxRow>>10)
		}
		var n, size int
		t.QueryRow(`SELECT count(*),coalesce(sum(length(data)),0) FROM page_data WHERE doc_id=?`, doc).Scan(&n, &size)
		if !had && n >= maxRows || size+len(r.Data) > maxPageData {
			return fail(413, "too_large", "This page's storage is full.")
		}
		_, err := t.Exec(`INSERT INTO page_data VALUES(?,?,?,?,?) ON CONFLICT DO UPDATE SET data=excluded.data,writer=excluded.writer,updated=excluded.updated`, doc, path, string(r.Data), writer, r.Updated)
		return err
	})
}

func (s *Store) DeletePageRow(doc, path string) error {
	return s.Write(func(t *Tx) error {
		_, err := t.Exec(`DELETE FROM page_data WHERE doc_id=? AND path=?`, doc, path)
		return err
	})
}

type Asset struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Size    int    `json:"size"`
	Mime    string `json:"mime"`
	Created string `json:"created_at"`
	SHA     string `json:"-"`
}

func (s *Store) PageAssets(doc, only string) ([]Asset, error) {
	rows, err := s.db.Query(`SELECT id,name,size,mime,created,sha FROM page_assets WHERE doc_id=? AND (?='' OR id=?) ORDER BY created`, doc, only, only)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Asset{}
	for rows.Next() {
		var a Asset
		if err := rows.Scan(&a.ID, &a.Name, &a.Size, &a.Mime, &a.Created, &a.SHA); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) AddPageAsset(doc, name string, b []byte) (*Asset, error) {
	a := &Asset{ID: NewID(), Name: clip(name, 120), Size: len(b), Mime: Mime(name), Created: Now(), SHA: SHA(b)}
	return a, s.Write(func(t *Tx) error {
		var n int
		if t.QueryRow(`SELECT coalesce(sum(size),0) FROM page_assets WHERE doc_id=?`, doc).Scan(&n); n+len(b) > maxAssets {
			return fail(413, "too_large", "This page's uploads are full.")
		}
		if err := putBlob(t, a.SHA, b); err != nil {
			return err
		}
		_, err := t.Exec(`INSERT INTO page_assets VALUES(?,?,?,?,?,?,?)`, a.ID, doc, a.SHA, a.Size, a.Mime, a.Name, a.Created)
		return err
	})
}

// --- connectors ---

type ConnTool struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	ReadOnly    bool   `json:"read_only,omitempty"`
}

// Connector is an MCP server the author has connected. Its headers may hold secrets and are never serialized.
type Connector struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	URL     string            `json:"url"`
	Tools   []ConnTool        `json:"tools"`
	Created string            `json:"created_at"`
	Headers map[string]string `json:"-"`
}

func (s *Store) Connectors() ([]Connector, error) {
	rows, err := s.db.Query(`SELECT id,name,url,headers,tools,created FROM connectors ORDER BY name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Connector{}
	for rows.Next() {
		var c Connector
		var h, t string
		if err := rows.Scan(&c.ID, &c.Name, &c.URL, &h, &t, &c.Created); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(h), &c.Headers)
		json.Unmarshal([]byte(t), &c.Tools)
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) AddConnector(c *Connector) error {
	c.ID, c.Created = NewID(), Now()
	return s.Write(func(t *Tx) error {
		var n int
		if t.QueryRow(`SELECT count(*) FROM connectors WHERE name=?`, c.Name).Scan(&n); n > 0 {
			return fail(400, "bad_request", "A connector called %q already exists.", c.Name)
		}
		_, err := t.Exec(`INSERT INTO connectors VALUES(?,?,?,?,?,?)`, c.ID, c.Name, c.URL, js(c.Headers), js(c.Tools), c.Created)
		return err
	})
}

func (s *Store) DeleteConnector(id string) error {
	return s.Write(func(t *Tx) error {
		r, err := t.Exec(`DELETE FROM connectors WHERE id=?`, id)
		if err != nil {
			return err
		}
		if n, _ := r.RowsAffected(); n == 0 {
			return errNotFound
		}
		return nil
	})
}

// --- archive ---

// Access secrets, people, sessions and connectors are deliberately left out.
var legacyTables = []string{"collections", "docs", "updates", "snapshots", "file_versions", "anchors", "reviews", "threads", "comments", "proposals", "decisions", "pages", "page_data", "page_assets"}

var projectTables = append(legacyTables, "projects", "reports", "agents", "activity", "mail")

// homes came later within v3, so an archive may lack it.
var archived = append(projectTables, "orders", "homes", "attachments")

const archiveFormat = "exemplar-archive/v3"

// Archive writes one consistent picture of everything the author owns.
func (s *Store) Archive(w io.Writer) error {
	tx, err := s.rd.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	z := zip.NewWriter(w)
	f, err := z.Create("exemplar.json")
	if err != nil {
		return err
	}
	fmt.Fprintln(f, js(map[string]any{"format": archiveFormat, "created_at": Now(), "note": "documents/ holds readable copies. db/ and blobs/ hold everything, for: exemplar restore <this file>"}))
	for _, table := range archived {
		if f, err = z.Create("db/" + table + ".ndjson"); err != nil {
			return err
		}
		rows, err := tx.Query(`SELECT * FROM ` + table)
		if err != nil {
			return err
		}
		cols, _ := rows.Columns()
		b := bufio.NewWriter(f)
		for rows.Next() {
			vals, ptrs := make([]any, len(cols)), make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				rows.Close()
				return err
			}
			rec := map[string]any{}
			for i, c := range cols {
				if x, ok := vals[i].([]byte); ok {
					vals[i] = string(x)
				}
				rec[c] = vals[i]
			}
			b.WriteString(js(rec))
			b.WriteByte('\n')
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if err := b.Flush(); err != nil {
			return err
		}
	}
	docs, err := tx.Query(`SELECT id,title,text FROM docs WHERE deleted IS NULL`)
	if err != nil {
		return err
	}
	for docs.Next() {
		var id, title, text string
		docs.Scan(&id, &title, &text)
		if f, err = z.Create("documents/" + strings.Trim(Slug(title)+"-"+id, "-") + ".md"); err != nil {
			return err
		}
		io.WriteString(f, text)
	}
	docs.Close()
	blobs, err := tx.Query(`SELECT sha,data FROM blobs`)
	if err != nil {
		return err
	}
	defer blobs.Close()
	for blobs.Next() {
		var sha string
		var data []byte
		if err := blobs.Scan(&sha, &data); err != nil {
			return err
		}
		if f, err = z.Create("blobs/" + sha); err != nil {
			return err
		}
		f.Write(data)
	}
	if err := blobs.Err(); err != nil {
		return err
	}
	return z.Close()
}

// Restore fills an empty store from an archive, all or nothing. Restored pages start out private.
func (s *Store) Restore(z *zip.Reader) (docs int, err error) {
	if empty, err := s.Empty(); err != nil || !empty {
		return 0, fail(409, "not_empty", "This storage already holds work. Restore into an empty folder.")
	}
	files := map[string]*zip.File{}
	for _, f := range z.File {
		files[f.Name] = f
	}
	head := files["exemplar.json"]
	if head == nil {
		return 0, fail(400, "bad_archive", "That is not an Exemplar archive.")
	}
	var info struct{ Format string }
	if b, e := readZip(head); e != nil || json.Unmarshal(b, &info) != nil || (info.Format != archiveFormat && info.Format != "exemplar-archive/v2" && info.Format != "exemplar-archive/v1") {
		return 0, fail(400, "bad_archive", "This archive has a format this version cannot read.")
	}
	err = s.Write(func(t *Tx) error {
		tables := archived
		if info.Format == "exemplar-archive/v2" {
			tables = projectTables
		}
		if info.Format == "exemplar-archive/v1" {
			tables = legacyTables
		}
		for _, table := range tables {
			f := files["db/"+table+".ndjson"]
			if f == nil && (table == "homes" || table == "attachments") {
				continue
			}
			if f == nil {
				return fail(400, "bad_archive", "The archive is missing %s.", table)
			}
			known := map[string]bool{}
			cr, err := t.Query(`SELECT name FROM pragma_table_info(?)`, table)
			if err != nil {
				return err
			}
			for cr.Next() {
				var n string
				cr.Scan(&n)
				known[n] = true
			}
			cr.Close()
			r, err := f.Open()
			if err != nil {
				return err
			}
			dec := json.NewDecoder(r)
			dec.UseNumber()
			for {
				var rec map[string]any
				if e := dec.Decode(&rec); e == io.EOF {
					break
				} else if e != nil {
					return fail(400, "bad_archive", "%s is damaged: %v", f.Name, e)
				}
				var cols, marks []string
				var vals []any
				for k, v := range rec {
					if !known[k] {
						return fail(400, "bad_archive", "%s has an unknown column.", f.Name)
					}
					if n, ok := v.(json.Number); ok {
						v, _ = n.Int64()
					}
					if table == "pages" && k == "audience" {
						v = "owner"
					}
					cols, marks, vals = append(cols, k), append(marks, "?"), append(vals, v)
				}
				if _, err := t.Exec(`INSERT INTO `+table+`(`+strings.Join(cols, ",")+`) VALUES(`+strings.Join(marks, ",")+`)`, vals...); err != nil {
					return fail(400, "bad_archive", "%s: %v", f.Name, err)
				}
				if table == "docs" {
					docs++
					id, _ := rec["id"].(string)
					s.touch(id)
				}
			}
			r.Close()
		}
		for name, f := range files {
			sha, ok := strings.CutPrefix(name, "blobs/")
			if !ok || sha == "" {
				continue
			}
			b, err := readZip(f)
			if err != nil || SHA(b) != sha {
				return fail(400, "bad_archive", "A file in the archive is damaged (%s).", sha[:min(12, len(sha))])
			}
			if err := putBlob(t, sha, b); err != nil {
				return err
			}
		}
		if _, err := t.Exec(oldAnchors); err != nil {
			return err
		}
		var lost int
		t.QueryRow(`SELECT count(*) FROM (SELECT sha FROM file_versions WHERE sha IS NOT NULL UNION SELECT sha FROM page_assets UNION SELECT sha FROM attachments) WHERE sha NOT IN (SELECT sha FROM blobs)`).Scan(&lost)
		if lost > 0 {
			return fail(400, "bad_archive", "%d attached files are missing from the archive.", lost)
		}
		return unify(t.Tx)
	})
	return
}

func readZip(f *zip.File) ([]byte, error) {
	r, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(r)
}

// --- import ---

// Import is one document from another system. Source identifies it across repeated imports.
type Import struct {
	ID, Text, Source string
	Raw              string // hash of what the other system held, text and files
	Collection       *string
	Parent           *string
	Files            []FileChange
}

// SourceDoc finds a previously imported document.
func (s *Store) SourceDoc(source string) (id string, ok bool) {
	return id, s.db.QueryRow(`SELECT id FROM docs WHERE source=?`, source).Scan(&id) == nil
}

// SourceCollection finds or creates the collection an import belongs to.
func (s *Store) SourceCollection(name string) (string, error) {
	id := NewID()
	return id, s.Write(func(t *Tx) error {
		if t.QueryRow(`SELECT id FROM collections WHERE source=?`, "import:"+name).Scan(&id) == nil {
			return nil
		}
		return newCollection(t, id, clip(name, 100), "import:"+name, Now())
	})
}

// PutImports writes a whole import or none of it. Documents the author has since edited are left alone.
func (s *Store) PutImports(p *Principal, in []Import) (outcome []string, err error) {
	err = s.Write(func(t *Tx) error {
		for _, d := range in {
			d.Text = strings.ReplaceAll(strings.TrimPrefix(d.Text, "\ufeff"), "\r\n", "\n")
			mark := func(text string) string { return d.Raw + ":" + Hash(text) }
			var id, text string
			var was sql.NullString
			var v int
			e := t.QueryRow(`SELECT id,text,version,source_hash FROM docs WHERE source=?`, d.Source).Scan(&id, &text, &v, &was)
			if e == sql.ErrNoRows {
				id, _, err := s.CreateTx(t, p, NewDoc{ID: d.ID, Text: d.Text, Collection: d.Collection, Source: d.Source})
				if err != nil {
					return err
				}
				if len(d.Files) > 0 {
					if _, err := s.apply(t, Commit{Doc: id, By: p, Files: d.Files, Kind: "import", Note: "Attached files"}); err != nil {
						return err
					}
				}
				t.QueryRow(`SELECT text FROM docs WHERE id=?`, id).Scan(&text)
				t.Exec(`UPDATE docs SET source_hash=? WHERE id=?`, mark(text), id)
				outcome = append(outcome, "created")
				continue
			}
			if e != nil {
				return e
			}
			raw, sum, _ := strings.Cut(was.String, ":")
			switch {
			case raw == d.Raw:
				outcome = append(outcome, "unchanged")
			case sum != Hash(text):
				outcome = append(outcome, "edited")
			default:
				if _, err := s.apply(t, Commit{Doc: id, By: p, Edits: change.Diff(text, change.Clean(d.Text)), Files: d.Files, Kind: "import", Note: "Imported again"}); err != nil {
					return err
				}
				t.QueryRow(`SELECT text FROM docs WHERE id=?`, id).Scan(&text)
				t.Exec(`UPDATE docs SET source_hash=? WHERE id=?`, mark(text), id)
				outcome = append(outcome, "updated")
			}
		}
		for i, d := range in { // parents may come later in the archive than their children
			if d.Parent != nil && outcome[i] == "created" {
				if _, err := t.Exec(`UPDATE docs SET parent_id=? WHERE id=?`, *d.Parent, d.ID); err != nil {
					return err
				}
			}
		}
		return nil
	})
	return
}

func B64(b []byte) *string { s := base64.StdEncoding.EncodeToString(b); return &s }
