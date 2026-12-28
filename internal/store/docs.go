package store

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/navanchauhan/exemplar-public/internal/change"
)

const (
	MaxText   = 8 << 20
	MaxFile   = 64 << 20
	snapEvery = 200
)

type DocMeta struct {
	ID         string  `json:"id"`
	Title      string  `json:"title"`
	Version    int     `json:"version"`
	Created    string  `json:"created_at"`
	Updated    string  `json:"updated_at"`
	Collection *string `json:"collection_id"`
	Parent     *string `json:"parent_id"`
	Deleted    *string `json:"deleted_at"`
	Snippet    string  `json:"snippet"`
	Open       *int    `json:"open_feedback,omitempty"` // absent for access that cannot read feedback
	Words      int     `json:"words"`
}

type File struct {
	Path string `json:"path"`
	Size int    `json:"size"`
	SHA  string `json:"sha256"`
	Mime string `json:"mime"`
}

type Doc struct {
	DocMeta
	Text  string  `json:"text"`
	Role  string  `json:"role"`
	Files []File  `json:"files"`
	Shelf *string `json:"collection_name"` // only for the author
}

type FileChange struct {
	Path    string  `json:"path"`
	Content *string `json:"content,omitempty"`
	Base64  *string `json:"content_base64,omitempty"`
	Delete  bool    `json:"delete,omitempty"`
	BaseSHA string  `json:"base_sha,omitempty"`
}

type fileOp struct {
	Path string `json:"path"`
	Old  string `json:"old,omitempty"`
	New  string `json:"new,omitempty"` // empty means deleted
	size int
	mime string
}

type Update struct {
	Version  int             `json:"version"`
	ClientID string          `json:"client_id"`
	Changes  json.RawMessage `json:"changes"`
	Files    json.RawMessage `json:"files,omitempty"`
	Author   json.RawMessage `json:"author"`
	Kind     string          `json:"kind"`
	Note     string          `json:"note,omitempty"`
	Created  string          `json:"created_at"`
}

// --- titles ---

var (
	fmRe       = regexp.MustCompile(`(?s)\A---\n(.*?\n)?---[ \t]*(?:\n|\z)`)
	fmTitleRe  = regexp.MustCompile(`(?m)^title:[ \t]*(.+?)[ \t]*$`)
	headRe     = regexp.MustCompile(`^#{1,6}[ \t]+(.*?)[ \t]*#*$`)
	linkRe     = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)(?:\{[^}]*\})?`)
	lineMarkRe = regexp.MustCompile(`(?m)^\s*(?:#{1,6}|[-*+>]|\d+[.)])\s+(?:\[[ xX]\]\s+)?`)
	tagRe      = regexp.MustCompile(`<[^>]+>`)
	markRe     = regexp.MustCompile("[*_`~]{1,3}([^*_`~]+)[*_`~]{1,3}")
)

// titleSpan finds the title and the byte range of its words in the text.
func titleSpan(text string) (title string, from, to int) {
	body := 0
	if m := fmRe.FindStringSubmatchIndex(text); m != nil {
		body = m[1]
		if t := fmTitleRe.FindStringSubmatchIndex(text[:m[1]]); t != nil {
			return strings.TrimSpace(Bare(strings.Trim(text[t[2]:t[3]], `"'`))), t[2], t[3]
		}
	}
	first, firstFrom, firstTo, fence, pos := "", 0, 0, "", body
	for _, line := range strings.SplitAfter(text[body:], "\n") {
		l := strings.TrimRight(line, "\n")
		trim := strings.TrimSpace(l)
		if strings.HasPrefix(trim, "```") || strings.HasPrefix(trim, "~~~") {
			if fence == "" {
				fence = trim[:3]
			} else if strings.HasPrefix(trim, fence) {
				fence = ""
			}
		} else if fence == "" {
			if m := headRe.FindStringSubmatchIndex(l); m != nil && m[2] < m[3] {
				return plain(l[m[2]:m[3]]), pos + m[2], pos + m[3]
			}
			if first == "" && trim != "" {
				first, firstFrom, firstTo = trim, pos+strings.Index(l, trim), pos+strings.Index(l, trim)+len(trim)
			}
		}
		pos += len(line)
		// A first plain line is the title unless a heading follows it closely.
		if first != "" && pos-firstFrom > 4096 {
			break
		}
	}
	if first == "" {
		return "", body, body
	}
	return plain(first), firstFrom, firstTo
}

// Bare leaves out HTML comments, which are the author's notes.
func Bare(s string) string { return noteRe.ReplaceAllString(s, "") }

var noteRe = regexp.MustCompile(`(?s)<!--.*?(?:-->|$)`)

func plain(s string) string {
	s = Bare(s)
	s = linkRe.ReplaceAllString(s, "$1")
	s = tagRe.ReplaceAllString(s, "")
	s = markRe.ReplaceAllString(s, "$1")
	return clip(strings.TrimLeft(s, "-*>#+ "), 200)
}

func Title(text string) string {
	t, _, _ := titleSpan(text)
	if t == "" {
		return "Untitled"
	}
	return t
}

func snippet(text string) string {
	if m := fmRe.FindStringIndex(text); m != nil {
		text = text[m[1]:]
	}
	_, _, to := titleSpan(text)
	rest := text[min(to, len(text)):]
	if len(rest) > 1200 {
		cut := 1200
		for !utf8.RuneStart(rest[cut]) {
			cut--
		}
		rest = rest[:cut]
	}
	return clip(strings.Join(strings.Fields(plain(lineMarkRe.ReplaceAllString(rest, ""))), " "), 160)
}

// --- reading ---

const metaCols = `d.id,d.title,d.version,d.created,d.updated,d.collection_id,d.parent_id,d.deleted,d.text,
 (SELECT count(*) FROM threads t LEFT JOIN reviews r ON r.id=t.review_id WHERE t.doc_id=d.id AND t.kind<>'proposal' AND t.resolved IS NULL AND r.ignored IS NULL)+
 (SELECT count(*) FROM proposals p LEFT JOIN reviews r ON r.id=p.review_id WHERE p.doc_id=d.id AND p.status='pending' AND r.ignored IS NULL)`

func scanMeta(r interface{ Scan(...any) error }) (DocMeta, string, error) {
	var m DocMeta
	var c, p, x sql.NullString
	var text string
	err := r.Scan(&m.ID, &m.Title, &m.Version, &m.Created, &m.Updated, &c, &p, &x, &text, &m.Open)
	m.Collection, m.Parent, m.Deleted = ptr(c), ptr(p), ptr(x)
	if err == nil {
		m.Snippet, m.Words = snippet(text), len(strings.Fields(text))
	}
	return m, text, err
}

func (s *Store) meta(q querier, id string) (DocMeta, string, error) {
	m, t, err := scanMeta(q.QueryRow(`SELECT `+metaCols+` FROM docs d WHERE d.id=?`, id))
	return m, t, noRows(err)
}

// Get reads a document at a version; 0 means now.
func (s *Store) Get(p *Principal, id string, version int) (*Doc, error) {
	if err := s.Require(p, id, "view"); err != nil {
		return nil, err
	}
	d, err := s.get(id, version, p.Role)
	if err != nil {
		return nil, err
	}
	return d, d.show(s.db, p)
}

// show removes what this access may not know, and tells the author where the document is filed.
func (d *Doc) show(q querier, p *Principal) error {
	if err := d.DocMeta.show(q, p, shelves{}); err != nil || p.Kind != "owner" || d.Collection == nil {
		return err
	}
	err := q.QueryRow(`SELECT name FROM collections WHERE id=?`, *d.Collection).Scan(&d.Shelf)
	if errors.Is(err, sql.ErrNoRows) { // removed since the document was read
		d.Collection, err = nil, nil
	}
	return err
}

// shelves remembers, for one answer, which collections the caller may know about.
type shelves map[string]bool

func (seen shelves) of(q querier, p *Principal, id string) (yes bool, err error) {
	yes, known := seen[id]
	if !known {
		if yes, err = seesCollection(q, p, id); err == nil {
			seen[id] = yes
		}
	}
	return
}

// show removes what this access may not know.
func (m *DocMeta) show(q querier, p *Principal, seen shelves) error {
	if m.Collection != nil {
		if yes, err := seen.of(q, p, *m.Collection); err != nil {
			return err
		} else if !yes {
			m.Collection = nil
		}
	}
	if !Allows(p.Role, "comment") {
		m.Open = nil
	}
	if m.Parent != nil && (p.Doc != "" || p.Collection != "") && require(q, p, *m.Parent, "view") != nil {
		m.Parent = nil
	}
	return nil
}

// unnamed is how everyone but the author appears to access that cannot read feedback.
func unnamed(author json.RawMessage) json.RawMessage {
	var a Actor
	if json.Unmarshal(author, &a) == nil && a.Kind == "owner" {
		return author
	}
	return json.RawMessage(js(Actor{Kind: "guest", Name: "A collaborator"}))
}

// Redact removes the names and words of reviewers from the history for access that cannot read feedback.
func Redact(p *Principal, us []Update) []Update {
	if Allows(p.Role, "comment") {
		return us
	}
	out := append([]Update(nil), us...)
	for i := range out {
		if a := unnamed(out[i].Author); out[i].Kind == "accept" || string(a) != string(out[i].Author) {
			out[i].Author, out[i].Note = a, ""
		}
	}
	return out
}

func (s *Store) get(id string, version int, role string) (*Doc, error) {
	m, text, err := s.meta(s.db, id)
	if err != nil {
		return nil, err
	}
	d := &Doc{DocMeta: m, Text: text, Role: role}
	if version > 0 && version != m.Version {
		if d.Text, err = textAt(s.db, id, version); err != nil {
			return nil, err
		}
		d.Version, d.Title = version, Title(d.Text)
	}
	d.Files, err = filesAt(s.db, id, d.Version)
	return d, err
}

func textAt(q querier, id string, version int) (string, error) {
	var base int
	var text string
	if err := q.QueryRow(`SELECT version,text FROM snapshots WHERE doc_id=? AND version<=? ORDER BY version DESC LIMIT 1`, id, version).Scan(&base, &text); err != nil {
		return "", fail(404, "not_found", "There is no version %d.", version)
	}
	ups, err := updatesBetween(q, id, base, version)
	if err != nil {
		return "", err
	}
	if base+len(ups) != version {
		return "", fail(404, "not_found", "There is no version %d.", version)
	}
	t := change.FromString(text)
	for _, u := range ups {
		e, err := change.Parse(u.Changes, len(t))
		if err != nil {
			return "", err
		}
		t = change.Apply(t, e)
	}
	return t.String(), nil
}

func updatesBetween(q querier, id string, after, upto int) ([]Update, error) {
	rows, err := q.Query(`SELECT version,client_id,changes,files,author,kind,note,created FROM updates WHERE doc_id=? AND version>? AND version<=? ORDER BY version`, id, after, upto)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Update{}
	for rows.Next() {
		var u Update
		var ch, au string
		var f sql.NullString
		if err := rows.Scan(&u.Version, &u.ClientID, &ch, &f, &au, &u.Kind, &u.Note, &u.Created); err != nil {
			return nil, err
		}
		u.Changes, u.Author = json.RawMessage(ch), json.RawMessage(au)
		if f.Valid {
			u.Files = json.RawMessage(f.String)
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) Updates(p *Principal, id string, since int) ([]Update, int, error) {
	if err := s.Require(p, id, "view"); err != nil {
		return nil, 0, err
	}
	u, err := updatesBetween(s.db, id, since, 1<<40)
	v := since
	if len(u) > 0 {
		v = u[len(u)-1].Version
	} else {
		s.db.QueryRow(`SELECT version FROM docs WHERE id=?`, id).Scan(&v)
	}
	return Redact(p, u), v, err
}

func filesAt(q querier, id string, version int) ([]File, error) {
	rows, err := q.Query(`SELECT path,size,sha,mime FROM file_versions f WHERE doc_id=? AND sha IS NOT NULL AND version=(SELECT max(version) FROM file_versions g WHERE g.doc_id=f.doc_id AND g.path=f.path AND g.version<=?) ORDER BY path`, id, version)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []File{}
	for rows.Next() {
		var f File
		if err := rows.Scan(&f.Path, &f.Size, &f.SHA, &f.Mime); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Store) Blob(sha string) ([]byte, error) {
	var b []byte
	return b, noRows(s.db.QueryRow(`SELECT data FROM blobs WHERE sha=?`, sha).Scan(&b))
}

type ListOpts struct {
	Q, Collection string
	Trash         bool
}

func (s *Store) List(p *Principal, o ListOpts) ([]DocMeta, error) {
	if err := s.Alive(p); err != nil {
		return nil, err
	}
	if p.Role == "" {
		return []DocMeta{}, nil
	}
	where, args := []string{"d.deleted IS NULL"}, []any{}
	if o.Trash {
		if p.Role != "owner" {
			return []DocMeta{}, nil
		}
		where[0] = "d.deleted IS NOT NULL"
	}
	if p.Doc != "" {
		where, args = append(where, "d.id=?"), append(args, p.Doc)
	}
	if c := p.Collection; c != "" {
		where, args = append(where, "d.collection_id=?"), append(args, c)
	}
	seen := shelves{}
	if o.Collection != "" {
		if yes, err := seen.of(s.db, p, o.Collection); err != nil || !yes {
			return []DocMeta{}, err
		}
		where, args = append(where, "d.collection_id=?"), append(args, o.Collection)
	}
	order := "d.updated DESC"
	if q := strings.TrimSpace(o.Q); q != "" {
		if err := s.reindex(); err != nil {
			return nil, err
		}
		var terms []string
		for _, w := range strings.FieldsFunc(q, func(r rune) bool { return r == '"' || r == ' ' || r == '\t' || r == '*' }) {
			terms = append(terms, `"`+w+`"*`)
		}
		like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q) + "%"
		if len(terms) == 0 {
			return []DocMeta{}, nil
		}
		where = append(where, `(d.id IN (SELECT id FROM fts WHERE fts MATCH ?) OR d.title LIKE ? ESCAPE '\' OR d.text LIKE ? ESCAPE '\')`)
		args = append(args, strings.Join(terms, " "), like, like, like)
		order = `(d.title LIKE ? ESCAPE '\') DESC, d.updated DESC`
	}
	rows, err := s.db.Query(`SELECT `+metaCols+` FROM docs d WHERE `+strings.Join(where, " AND ")+` ORDER BY `+order+` LIMIT 2000`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DocMeta{}
	for rows.Next() {
		m, text, err := scanMeta(rows)
		if err != nil {
			return nil, err
		}
		if err := m.show(s.db, p, seen); err != nil {
			return nil, err
		}
		if o.Q != "" {
			if hit := around(text, o.Q); hit != "" {
				m.Snippet = hit
			}
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func around(text, q string) string {
	low, lq := strings.ToLower(text), strings.ToLower(strings.TrimSpace(q))
	i := strings.Index(low, lq)
	if i < 0 {
		if w := strings.Fields(lq); len(w) > 0 {
			i = strings.Index(low, w[0])
		}
	}
	if i < 0 || len(low) != len(text) {
		return ""
	}
	a, b := max(0, i-50), min(len(text), i+110)
	for a > 0 && !utf8.RuneStart(text[a]) {
		a--
	}
	for b < len(text) && !utf8.RuneStart(text[b]) {
		b++
	}
	return strings.Join(strings.Fields(text[a:b]), " ")
}

func (s *Store) reindex() error {
	s.dmu.Lock()
	ids := s.dirty
	s.dirty = map[string]bool{}
	s.dmu.Unlock()
	if len(ids) == 0 {
		return nil
	}
	return s.Write(func(t *Tx) error {
		for id := range ids {
			t.Exec(`DELETE FROM fts WHERE id=?`, id)
			if _, err := t.Exec(`INSERT INTO fts(id,title,body) SELECT id,title,text FROM docs WHERE id=?`, id); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) touch(id string) { s.dmu.Lock(); s.dirty[id] = true; s.dmu.Unlock() }

// --- writing ---

type Commit struct {
	Doc      string
	By       *Principal
	Edits    []change.Edit
	Files    []FileChange
	Kind     string
	ClientID string
	Note     string
}

// apply is the only way a document changes: text and files move together to the next version.
func (s *Store) apply(t *Tx, c Commit) (int, error) {
	var text string
	var v int
	if err := t.QueryRow(`SELECT text,version FROM docs WHERE id=?`, c.Doc).Scan(&text, &v); err != nil {
		return 0, noRows(err)
	}
	old := change.FromString(text)
	next := change.Apply(old, c.Edits)
	nt := next.String()
	if len(nt) > MaxText {
		return 0, fail(413, "too_large", "A document can hold up to %d MB of text.", MaxText>>20)
	}
	v++
	ops, err := prepareFiles(t, c.Doc, v, c.Files)
	if err != nil {
		return 0, err
	}
	var filesJSON any
	if len(ops) > 0 {
		filesJSON = js(ops)
	}
	now := Now()
	if _, err := t.Exec(`INSERT INTO updates VALUES(?,?,?,?,?,?,?,?,?,?)`, c.Doc, v, string(change.Encode(c.Edits, len(old))), filesJSON, js(c.By.Actor()), c.By.Key(), c.ClientID, c.Kind, c.Note, now); err != nil {
		return 0, err
	}
	if _, err := t.Exec(`UPDATE docs SET text=?,title=?,version=?,updated=? WHERE id=?`, nt, Title(nt), v, now, c.Doc); err != nil {
		return 0, err
	}
	if v%snapEvery == 0 {
		t.Exec(`INSERT OR REPLACE INTO snapshots VALUES(?,?,?)`, c.Doc, v, nt)
	}
	moved, err := s.moveAnchors(t, c.Doc, v, old, next, c.Edits, c.Kind)
	if err != nil {
		return 0, err
	}
	ups, err := updatesBetween(t, c.Doc, v-1, v)
	if err != nil {
		return 0, err
	}
	t.activity(c.By, c.Doc, c.Doc, "revision", fmt.Sprintf("Revision %d", v), "")
	t.emit(c.Doc, "update", map[string]any{"version": v, "updates": ups})
	if moved || len(ops) > 0 {
		t.emit(c.Doc, "feedback", map[string]any{"version": v})
	}
	s.touch(c.Doc)
	return v, nil
}

var badPath = regexp.MustCompile(`(^|/)\.\.?(/|$)|//|^/|/$|[\x00-\x1f\\]`)

func CleanPath(p string) (string, error) {
	if p == "" || len(p) > 400 || badPath.MatchString(p) || !utf8.ValidString(p) || p == "index.html" || strings.HasPrefix(p, "_x/") {
		return "", fail(400, "bad_path", "%q is not a usable file path.", clip(p, 80))
	}
	return p, nil
}

func (f FileChange) bytes() ([]byte, error) {
	switch {
	case f.Content != nil:
		return []byte(*f.Content), nil
	case f.Base64 != nil:
		b, err := base64.StdEncoding.DecodeString(*f.Base64)
		if err != nil {
			return nil, fail(400, "bad_request", "%s: content_base64 is not valid base64.", f.Path)
		}
		return b, nil
	}
	return nil, fail(400, "bad_request", "%s: send content, content_base64 or delete.", f.Path)
}

var types = map[string]string{".js": "text/javascript", ".mjs": "text/javascript", ".ts": "text/plain", ".tsx": "text/plain", ".jsx": "text/plain", ".md": "text/markdown", ".glb": "model/gltf-binary", ".gltf": "model/gltf+json",
	".stl": "model/stl", ".wasm": "application/wasm", ".csv": "text/csv", ".json": "application/json", ".svg": "image/svg+xml", ".webp": "image/webp", ".avif": "image/avif", ".mp4": "video/mp4", ".webm": "video/webm", ".mp3": "audio/mpeg", ".woff2": "font/woff2"}

func Mime(p string) string {
	ext := strings.ToLower(path.Ext(p))
	m := types[ext]
	if m == "" {
		m = mime.TypeByExtension(ext)
	}
	if m == "" {
		return "application/octet-stream"
	}
	if strings.HasPrefix(m, "text/") && !strings.Contains(m, "charset") {
		m += "; charset=utf-8"
	}
	return m
}

func currentSHA(q querier, doc, p string) string {
	var sha sql.NullString
	q.QueryRow(`SELECT sha FROM file_versions WHERE doc_id=? AND path=? ORDER BY version DESC LIMIT 1`, doc, p).Scan(&sha)
	return sha.String
}

func prepareFiles(t *Tx, doc string, v int, in []FileChange) ([]fileOp, error) {
	var ops []fileOp
	seen := map[string]bool{}
	for _, f := range in {
		p, err := CleanPath(f.Path)
		if err != nil {
			return nil, err
		}
		if seen[p] {
			return nil, fail(400, "bad_request", "%s appears twice.", p)
		}
		seen[p] = true
		cur := currentSHA(t, doc, p)
		if f.BaseSHA != "" && f.BaseSHA != cur && !(f.BaseSHA == "none" && cur == "") {
			return nil, fail(409, "stale_file", "%s changed since it was read.", p).with("path", p).with("current_sha", cur)
		}
		op := fileOp{Path: p, Old: cur}
		if f.Delete {
			if cur == "" {
				continue
			}
			t.Exec(`INSERT INTO file_versions VALUES(?,?,?,NULL,0,'')`, doc, p, v)
			ops = append(ops, op)
			continue
		}
		b, err := f.bytes()
		if err != nil {
			return nil, err
		}
		if len(b) > MaxFile {
			return nil, fail(413, "too_large", "%s is larger than %d MB.", p, MaxFile>>20)
		}
		op.New, op.size, op.mime = SHA(b), len(b), Mime(p)
		if op.New == cur {
			continue
		}
		if err := putBlob(t, op.New, b); err != nil {
			return nil, err
		}
		if _, err := t.Exec(`INSERT INTO file_versions VALUES(?,?,?,?,?,?)`, doc, p, v, op.New, op.size, op.mime); err != nil {
			return nil, err
		}
		ops = append(ops, op)
	}
	if len(ops) == 0 {
		return nil, nil
	}
	now, err := filesAt(t, doc, v)
	if err != nil {
		return nil, err
	}
	have := map[string]bool{}
	for _, f := range now {
		have[f.Path] = true
	}
	for _, f := range now {
		for d := path.Dir(f.Path); d != "."; d = path.Dir(d) {
			if have[d] {
				return nil, fail(400, "bad_path", "%s is a file, so %s cannot be inside it.", d, f.Path)
			}
		}
	}
	return ops, nil
}

func putBlob(t *Tx, sha string, b []byte) error {
	if b == nil {
		b = []byte{}
	}
	_, err := t.Exec(`INSERT OR IGNORE INTO blobs VALUES(?,?)`, sha, b)
	return err
}

type NewDoc struct {
	ID         string  `json:"id"`
	Text       string  `json:"text"`
	Collection *string `json:"collection_id"`
	Parent     *string `json:"parent_id"`
	Source     string  `json:"-"`
	SourceHash string  `json:"-"`
}

var idRe = regexp.MustCompile(`^[a-z0-9]{8,40}$`)

func (s *Store) CreateTx(t *Tx, p *Principal, n NewDoc) (id string, created bool, err error) {
	if err = alive(t, p); err != nil {
		return
	}
	if p.Doc != "" || !Allows(p.Role, "edit") {
		return "", false, fail(403, "forbidden", "This access cannot create documents.")
	}
	if n.ID == "" {
		n.ID = NewID()
	} else if !idRe.MatchString(n.ID) {
		return "", false, fail(400, "bad_request", "id must be 8 to 40 lowercase letters and digits.")
	}
	if p.Collection != "" {
		if n.Collection != nil && *n.Collection != p.Collection {
			return "", false, errNotFound
		}
		n.Collection = &p.Collection
	}
	var have int
	t.QueryRow(`SELECT count(*) FROM docs WHERE id=?`, n.ID).Scan(&have)
	if have > 0 {
		return n.ID, false, require(t, p, n.ID, "view")
	}
	if err = checkPlace(t, p, n.ID, n.Collection, n.Parent); err != nil {
		return
	}
	text := change.Clean(n.Text)
	if len(text) > MaxText {
		return "", false, fail(413, "too_large", "A document can hold up to %d MB of text.", MaxText>>20)
	}
	now := Now()
	if _, err = t.Exec(`INSERT INTO docs VALUES(?,?,?,?,?,1,?,?,NULL,?,?)`, n.ID, n.Collection, n.Parent, Title(text), text, now, now, null(n.Source), null(n.SourceHash)); err != nil {
		return
	}
	kind := "create"
	if n.Source != "" {
		kind = "import"
	}
	if _, err = t.Exec(`INSERT INTO updates VALUES(?,1,?,NULL,?,?,'',?,'',?)`, n.ID, string(change.Encode([]change.Edit{{Ins: text}}, 0)), js(p.Actor()), p.Key(), kind, now); err != nil {
		return
	}
	if _, err = t.Exec(`INSERT INTO snapshots VALUES(?,1,?)`, n.ID, text); err != nil {
		return
	}
	t.activity(p, n.ID, n.ID, "revision", "Revision 1", "")
	s.touch(n.ID)
	return n.ID, true, nil
}

func checkPlace(q querier, p *Principal, id string, col, parent *string) error {
	if parent != nil && *parent != "" && p.Collection != "" && isMissing(require(q, p, *parent, "view")) {
		return fail(400, "bad_request", "That parent document does not exist.")
	}
	if col != nil && *col != "" {
		if yes, err := seesCollection(q, p, *col); err != nil {
			return err
		} else if !yes {
			return fail(400, "bad_request", "That collection does not exist.")
		}
	}
	for up, hops := parent, 0; up != nil && *up != ""; hops++ {
		if *up == id || hops > 100 {
			return fail(400, "bad_request", "A document cannot be placed inside itself.")
		}
		var next sql.NullString
		if q.QueryRow(`SELECT parent_id FROM docs WHERE id=?`, *up).Scan(&next) != nil {
			return fail(400, "bad_request", "That parent document does not exist.")
		}
		up = ptr(next)
	}
	return nil
}

func (s *Store) Create(p *Principal, n NewDoc) (*Doc, bool, error) {
	var id string
	var created bool
	err := s.Write(func(t *Tx) (err error) { id, created, err = s.CreateTx(t, p, n); return })
	if err != nil {
		return nil, false, err
	}
	d, err := s.get(id, 0, p.Role)
	if err != nil {
		return nil, false, err
	}
	return d, created, d.show(s.db, p)
}

// Push appends collaborative updates made against exactly the current version.
func (s *Store) Push(p *Principal, id string, version int, client string, raws []json.RawMessage) (int, error) {
	v := version
	err := s.Write(func(t *Tx) error {
		if err := require(t, p, id, "edit"); err != nil {
			return err
		}
		var cur int
		var text string
		t.QueryRow(`SELECT version,text FROM docs WHERE id=?`, id).Scan(&cur, &text)
		if cur != version {
			return fail(409, "version_conflict", "The document is at version %d.", cur).with("version", cur)
		}
		if len(raws) > 2000 {
			return fail(400, "bad_request", "Send at most 2000 updates at once.")
		}
		cc := change.FromString(text)
		for _, r := range raws {
			e, err := change.ParseOver(r, cc)
			if err != nil {
				return fail(400, "bad_changes", "The change set does not fit the document, or would split a character.")
			}
			cc = change.Apply(cc, e)
			if v, err = s.apply(t, Commit{Doc: id, By: p, Edits: e, Kind: "edit", ClientID: clip(client, 64)}); err != nil {
				return err
			}
		}
		return nil
	})
	return v, err
}

// WriteText replaces the whole text. A stale base is refused, or merged only when nothing newer is touched.
func (s *Store) WriteText(p *Principal, id, text string, base int, merge bool, note string) (v int, changed, merged bool, err error) {
	text = change.Clean(text)
	err = s.Write(func(t *Tx) error {
		if err := require(t, p, id, "edit"); err != nil {
			return err
		}
		var cur string
		t.QueryRow(`SELECT version,text FROM docs WHERE id=?`, id).Scan(&v, &cur)
		if base > v || base < 1 {
			return fail(400, "bad_request", "base_version %d does not exist.", base)
		}
		edits := change.Diff(cur, text)
		if base != v {
			was, err := textAt(t, id, base)
			if err != nil {
				return err
			}
			stale := func() *Err {
				return fail(409, "stale_base", "Version %d is no longer current; the document is at version %d. Read it again, or retry with merge.", base, v).with("base_version", base).with("version", v)
			}
			if !merge {
				return stale()
			}
			ups, err := updatesBetween(t, id, base, v)
			if err != nil {
				return err
			}
			if edits, err = rebase(was, change.Diff(was, text), ups); err != nil {
				return stale().with("conflict", err.Error())
			}
			merged = true
		}
		if len(edits) == 0 {
			return nil
		}
		changed = true
		v, err = s.apply(t, Commit{Doc: id, By: p, Edits: edits, Kind: "api", Note: clip(note, 200)})
		return err
	})
	return
}

// rebase carries edits over later updates and refuses when a later update touched the same words.
func rebase(was string, edits []change.Edit, ups []Update) ([]change.Edit, error) {
	t := change.FromString(was)
	cur := append([]change.Edit(nil), edits...)
	for _, u := range ups {
		e, err := change.Parse(u.Changes, len(t))
		if err != nil {
			return nil, err
		}
		for i, c := range cur {
			for _, x := range e {
				// Touching or crossing ranges are a conflict; the author decides, not the merge.
				if x.From <= c.To && x.To >= c.From {
					return nil, fail(409, "conflict", "Version %d changed the same place.", u.Version)
				}
			}
			n := c.To - c.From
			cur[i].From = change.MapPos(c.From, e, true)
			cur[i].To = cur[i].From + n
		}
		t = change.Apply(t, e)
	}
	return change.Normalize(cur, len(t))
}

func (s *Store) SetFiles(p *Principal, id string, files []FileChange) (int, []File, error) {
	var v int
	err := s.Write(func(t *Tx) (err error) {
		if err = require(t, p, id, "edit"); err != nil {
			return err
		}
		if len(files) == 0 || len(files) > 500 {
			return fail(400, "bad_request", "Send between 1 and 500 files.")
		}
		same := true
		for _, f := range files { // an unchanged batch should not make a new version
			cur := currentSHA(t, id, f.Path)
			b, e := []byte(nil), error(nil)
			if !f.Delete {
				b, e = f.bytes()
			}
			if e != nil || f.Delete != (cur == "") || !f.Delete && SHA(b) != cur || f.BaseSHA != "" {
				same = false
			}
		}
		if same {
			return t.QueryRow(`SELECT version FROM docs WHERE id=?`, id).Scan(&v)
		}
		v, err = s.apply(t, Commit{Doc: id, By: p, Files: files, Kind: "files"})
		return err
	})
	if err != nil {
		return 0, nil, err
	}
	fs, err := filesAt(s.db, id, v)
	return v, fs, err
}

func (s *Store) Revert(p *Principal, id string, to int) (v int, err error) {
	err = s.Write(func(t *Tx) error {
		if err := require(t, p, id, "edit"); err != nil {
			return err
		}
		var cur string
		t.QueryRow(`SELECT version,text FROM docs WHERE id=?`, id).Scan(&v, &cur)
		if to < 1 || to > v {
			return fail(404, "not_found", "There is no version %d.", to)
		}
		was, err := textAt(t, id, to)
		if err != nil {
			return err
		}
		fc, err := fileDelta(t, id, v, to)
		if err != nil {
			return err
		}
		v, err = s.apply(t, Commit{Doc: id, By: p, Edits: change.Diff(cur, was), Files: fc, Kind: "revert", Note: "Restored version " + itoa(to)})
		return err
	})
	return
}

func fileDelta(q querier, id string, from, to int) ([]FileChange, error) {
	a, err := filesAt(q, id, from)
	if err != nil {
		return nil, err
	}
	b, err := filesAt(q, id, to)
	if err != nil {
		return nil, err
	}
	want, have := map[string]string{}, map[string]string{}
	for _, f := range b {
		want[f.Path] = f.SHA
	}
	var out []FileChange
	for _, f := range a {
		have[f.Path] = f.SHA
		if want[f.Path] == "" {
			out = append(out, FileChange{Path: f.Path, Delete: true})
		}
	}
	for _, f := range b {
		if have[f.Path] != f.SHA {
			var d []byte
			if err := q.QueryRow(`SELECT data FROM blobs WHERE sha=?`, f.SHA).Scan(&d); err != nil {
				return nil, err
			}
			e := base64.StdEncoding.EncodeToString(d)
			out = append(out, FileChange{Path: f.Path, Base64: &e})
		}
	}
	return out, nil
}

type Patch struct {
	Title      *string         `json:"title"`
	Collection json.RawMessage `json:"collection_id"`
	Parent     json.RawMessage `json:"parent_id"`
}

func (s *Store) Patch(p *Principal, id string, in Patch) (*DocMeta, error) {
	err := s.Write(func(t *Tx) error {
		if err := require(t, p, id, "edit"); err != nil {
			return err
		}
		if in.Title != nil {
			if err := s.rename(t, p, id, *in.Title); err != nil {
				return err
			}
		}
		if in.Collection == nil && in.Parent == nil {
			return nil
		}
		if p.Doc != "" || p.Collection != "" {
			return fail(403, "forbidden", "This access cannot move documents.")
		}
		m, _, err := s.meta(t, id)
		if err != nil {
			return err
		}
		if in.Parent != nil {
			m.Parent = nil
			if json.Unmarshal(in.Parent, &m.Parent) != nil {
				return fail(400, "bad_request", "parent_id must be a string or null.")
			}
		}
		if in.Collection != nil {
			m.Collection = nil
			if json.Unmarshal(in.Collection, &m.Collection) != nil {
				return fail(400, "bad_request", "collection_id must be a string or null.")
			}
			if in.Parent == nil {
				m.Parent = nil
			}
		}
		if err := checkPlace(t, p, id, m.Collection, m.Parent); err != nil {
			return err
		}
		if m.Parent != nil { // children live where their parent lives
			var c sql.NullString
			t.QueryRow(`SELECT collection_id FROM docs WHERE id=?`, *m.Parent).Scan(&c)
			m.Collection = ptr(c)
		}
		if err := movesUnseen(t, p, id, m.Collection); err != nil {
			return err
		}
		_, err = t.Exec(`WITH RECURSIVE kids(id) AS (VALUES(?) UNION SELECT d.id FROM docs d JOIN kids k ON d.parent_id=k.id) UPDATE docs SET collection_id=? WHERE id IN kids`, id, m.Collection)
		if err == nil {
			_, err = t.Exec(`UPDATE docs SET parent_id=? WHERE id=?`, m.Parent, id)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	m, _, err := s.meta(s.db, id)
	if err != nil {
		return nil, err
	}
	return &m, m.show(s.db, p, shelves{})
}

func (s *Store) rename(t *Tx, p *Principal, id, title string) error {
	title = strings.Join(strings.Fields(change.Clean(title)), " ")
	if title == "" || len(title) > 400 {
		return fail(400, "bad_request", "A title needs between 1 and 400 characters.")
	}
	var text string
	t.QueryRow(`SELECT text FROM docs WHERE id=?`, id).Scan(&text)
	_, a, b := titleSpan(text)
	e := change.Edit{From: change.Len(text[:a]), To: change.Len(text[:b]), Ins: title}
	if a == b { // nothing written yet, or only front matter
		if text != "" {
			e.Ins = "# " + title + "\n\n"
		}
	}
	if text[a:b] == title {
		return nil
	}
	_, err := s.apply(t, Commit{Doc: id, By: p, Edits: []change.Edit{e}, Kind: "api", Note: "Renamed"})
	return err
}

func (s *Store) SetDeleted(p *Principal, id string, gone bool) (*DocMeta, error) {
	err := s.Write(func(t *Tx) error {
		if err := require(t, p, id, "owner"); err != nil {
			return err
		}
		var at any
		if gone {
			at = Now()
		}
		if _, err := t.Exec(`UPDATE docs SET deleted=? WHERE id=?`, at, id); err != nil {
			return err
		}
		t.emit(id, "access", "")
		return nil
	})
	if err != nil {
		return nil, err
	}
	m, _, err := s.meta(s.db, id)
	return &m, err
}

type Revision struct {
	Version int             `json:"version"`
	From    int             `json:"from_version"`
	Author  json.RawMessage `json:"author"`
	Kind    string          `json:"kind"`
	Note    string          `json:"note"`
	Created string          `json:"created_at"`
}

// History groups a sitting's worth of typing into one entry; every version inside stays reachable.
func (s *Store) History(p *Principal, id string) (int, []Revision, error) {
	if err := s.Require(p, id, "view"); err != nil {
		return 0, nil, err
	}
	rows, err := s.db.Query(`SELECT version,author,author_key,kind,note,created FROM updates WHERE doc_id=? ORDER BY version`, id)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	var out []Revision
	var lastKey string
	var last time.Time
	v := 0
	for rows.Next() {
		var r Revision
		var au, key string
		if err := rows.Scan(&r.Version, &au, &key, &r.Kind, &r.Note, &r.Created); err != nil {
			return 0, nil, err
		}
		v = r.Version
		r.Author, r.From = json.RawMessage(au), r.Version-1
		if !Allows(p.Role, "comment") {
			if a := unnamed(r.Author); r.Kind == "accept" || string(a) != au {
				r.Author, r.Note = a, ""
			}
		}
		at, _ := time.Parse(time.RFC3339, r.Created)
		if k := len(out); k > 0 && r.Kind == "edit" && out[k-1].Kind == "edit" && key == lastKey && at.Sub(last) < 10*time.Minute {
			out[k-1].Version, out[k-1].Created = r.Version, r.Created
		} else {
			out = append(out, r)
		}
		lastKey, last = key, at
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Version > out[j].Version })
	return v, out, rows.Err()
}

func (s *Store) DiffVersions(p *Principal, id string, from, to int) ([]change.Seg, []map[string]any, error) {
	if err := s.Require(p, id, "view"); err != nil {
		return nil, nil, err
	}
	a, err := textAt(s.db, id, from)
	if err != nil {
		return nil, nil, err
	}
	b, err := textAt(s.db, id, to)
	if err != nil {
		return nil, nil, err
	}
	fa, _ := filesAt(s.db, id, from)
	fb, _ := filesAt(s.db, id, to)
	old := map[string]string{}
	for _, f := range fa {
		old[f.Path] = f.SHA
	}
	files := []map[string]any{}
	for _, f := range fb {
		if o, ok := old[f.Path]; !ok {
			files = append(files, map[string]any{"path": f.Path, "op": "add"})
		} else if o != f.SHA {
			files = append(files, map[string]any{"path": f.Path, "op": "modify"})
		}
		delete(old, f.Path)
	}
	for _, f := range fa {
		if _, ok := old[f.Path]; ok {
			files = append(files, map[string]any{"path": f.Path, "op": "delete"})
		}
	}
	segs := change.Segments(a, b)
	if segs == nil {
		segs = []change.Seg{}
	}
	return segs, files, nil
}

func itoa(n int) string { return js(n) }
