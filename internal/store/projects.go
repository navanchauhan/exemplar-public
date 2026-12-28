package store

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const projectSchema = `
CREATE TABLE IF NOT EXISTS projects(id TEXT NOT NULL,revision INTEGER NOT NULL,content TEXT NOT NULL,PRIMARY KEY(id,revision));
CREATE TABLE IF NOT EXISTS reports(id TEXT PRIMARY KEY,project TEXT NOT NULL,doc TEXT NOT NULL,content TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS reports_project ON reports(project);
`

type Source struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	URL   string `json:"url,omitempty"`
	Text  string `json:"text"`
}
type Criterion struct {
	Kind       string `json:"kind"`
	Label      string `json:"label,omitempty"`
	Value      string `json:"value,omitempty"`
	Source     string `json:"source_id,omitempty"`
	Path       string `json:"path,omitempty"`
	Column     string `json:"column,omitempty"`
	Expression string `json:"expression,omitempty"`
}
type ProjectInput struct {
	Name         string      `json:"name"`
	Brief        string      `json:"brief"`
	Requirements string      `json:"requirements"`
	Documents    []string    `json:"documents"`
	Sources      []Source    `json:"sources"`
	Checks       []Criterion `json:"checks"`
}
type Project struct {
	ProjectInput
	ID       string `json:"id"`
	Revision int    `json:"revision"`
	Pin      string `json:"pin"`
	Created  string `json:"created_at"`
	By       *Actor `json:"created_by,omitempty"` // absent on projects older than agents' own
}
type Assessment struct {
	Kind        string `json:"kind"`
	Label       string `json:"label"`
	Status      string `json:"status"`
	Enforcement string `json:"enforcement"`
	Detail      string `json:"detail"`
}
type Report struct {
	ID       string       `json:"id"`
	Project  string       `json:"project_id"`
	Revision int          `json:"project_revision"`
	Pin      string       `json:"project_pin"`
	Doc      string       `json:"doc_id"`
	Version  int          `json:"version"`
	Proposal string       `json:"proposal_id,omitempty"`
	Created  string       `json:"created_at"`
	Checks   []Assessment `json:"checks"`
	Verdict  string       `json:"verdict"`
	Actor    Actor        `json:"actor"`
}

var sourceKey = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,79}$`)

func (in *ProjectInput) validate() error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 250 || in.Documents == nil || len(in.Documents) > 500 || len(in.Sources) > 500 || len(in.Checks) > 100 || len(js(in)) > 8<<20 {
		return fail(400, "bad_project", "Provide a name, document list, and a brief with at most 100 checks.")
	}
	if in.Sources == nil {
		in.Sources = []Source{}
	}
	if in.Checks == nil {
		in.Checks = []Criterion{}
	}
	used := map[string]bool{}
	for _, d := range in.Documents {
		if d == "" || used[d] {
			return fail(400, "bad_project", "Choose each document once.")
		}
		used[d] = true
	}
	used = map[string]bool{}
	for _, s := range in.Sources {
		if s.URL != "" {
			u, err := url.Parse(s.URL)
			if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
				return fail(400, "bad_source", "Use an HTTP or HTTPS address without embedded credentials.")
			}
		}
		k := strings.ToLower(s.ID)
		if !sourceKey.MatchString(s.ID) || used[k] || strings.TrimSpace(s.Title) == "" || strings.TrimSpace(s.Text) == "" {
			return fail(400, "bad_source", "Each source needs a unique short ID, title and text.")
		}
		used[k] = true
	}
	for _, c := range in.Checks {
		valid := false
		switch c.Kind {
		case "contains", "excludes":
			valid = c.Value != ""
		case "words_at_most", "slides":
			n, err := strconv.Atoi(c.Value)
			valid = err == nil && n > 0
		case "quote", "citation":
			valid = c.Source != "" && (c.Kind == "citation" || c.Value != "")
		case "calculation":
			valid = len(c.Expression) <= 512 && c.Expression != "" && c.Value != ""
		case "csv_total", "figure":
			f, err := CleanPath(c.Path)
			valid = err == nil && f == c.Path && (c.Kind == "figure" || c.Value != "" && c.Column != "")
		case "judgment":
			valid = strings.TrimSpace(c.Label) != ""
		}
		if !valid {
			return fail(400, "bad_check", "Provide the required fields for each check (%s).", clip(c.Kind, 40))
		}
	}
	return nil
}

// CreateProject starts a project around documents the caller may already edit. It grants nobody access.
// With a collection it gives that one its brief; otherwise the project gets a collection of its own.
func (s *Store) CreateProject(p *Principal, in ProjectInput, collection, key string) (out *Project, replayed bool, err error) {
	type res struct{ ID string }
	err = s.Write(func(t *Tx) error {
		if err := mailboxAccess(t, p); err != nil {
			return err
		}
		if !Allows(p.Role, "edit") {
			return fail(403, "forbidden", "Creating a project needs edit access to its documents.")
		}
		// A retry is judged by what was sent, not by what the collection is called by then.
		asked, id, called := strings.TrimSpace(in.Name), NewID(), ""
		if collection != "" {
			c, _, err := openCollection(t, p, collection)
			if err != nil {
				return err
			}
			if id, called = c.ID, c.Name; asked == "" {
				in.Name = c.Name
			}
		}
		if err := in.validate(); err != nil {
			return err
		}
		if len(in.Documents) == 0 && p.Role != "owner" {
			return fail(400, "bad_project", "List at least one document. Only the author can open an empty project.")
		}
		for _, d := range in.Documents {
			if err := require(t, p, d, "edit"); err != nil {
				return err
			}
		}
		var body any = in
		if collection != "" {
			same := in
			same.Name = asked
			body = []any{collection, same}
		}
		made, again, err := Once(t, p, "project", key, body, func() (res, error) {
			if collection != "" {
				if brief, err := hasBrief(t, id); err != nil || brief {
					return res{}, either(err, fail(409, "has_brief", "This collection already has a brief. The author can change it."))
				}
				if in.Name != called && p.Role != "owner" {
					return res{}, fail(403, "forbidden", "Only the author can give the collection another name.")
				}
				if _, err := t.Exec(`UPDATE collections SET name=? WHERE id=?`, in.Name, id); err != nil {
					return res{}, err
				}
			} else if err := newCollection(t, id, in.Name, "", Now()); err != nil {
				return res{}, err
			}
			if err := sharesNothing(t, p, id, in.Documents); err != nil {
				return res{}, err
			}
			if err := fileLoose(t, id, in.Documents); err != nil {
				return res{}, err
			}
			by := p.Actor()
			v := Project{ProjectInput: in, ID: id, Revision: 1, Created: Now(), By: &by}
			v.Pin = Hash(js(v))
			_, err := t.Exec(`INSERT INTO projects VALUES(?,?,?)`, v.ID, v.Revision, js(v))
			return res{v.ID}, err
		})
		if err != nil {
			return err
		}
		replayed = again
		out, err = loadProject(t, p, made.ID, 0)
		return err
	})
	return
}

// ReviseProject replaces the brief. Only the author may, whoever began it.
func (s *Store) ReviseProject(p *Principal, id string, expected int, in ProjectInput) (*Project, error) {
	if p.Role != "owner" {
		return nil, errNotFound
	}
	if err := in.validate(); err != nil {
		return nil, err
	}
	v := Project{ProjectInput: in, ID: id, Revision: expected + 1, Created: Now()}
	err := s.Write(func(t *Tx) error {
		prev, err := loadProject(t, p, id, 0)
		if err != nil {
			return err
		}
		if prev.Revision != expected {
			return fail(409, "revision_conflict", "The brief has changed. Reopen the current version.")
		}
		for _, d := range in.Documents {
			if err := require(t, p, d, "comment"); err != nil {
				return err
			}
		}
		v.By = prev.By
		v.Pin = Hash(js(v))
		if _, err = t.Exec(`INSERT INTO projects VALUES(?,?,?)`, v.ID, v.Revision, js(v)); err != nil {
			return err
		}
		if _, err = t.Exec(`UPDATE collections SET name=? WHERE id=?`, in.Name, id); err != nil {
			return err
		}
		// Only what this revision adds. Something the author took out of the collection stays out.
		return fileLoose(t, id, slices.DeleteFunc(slices.Clone(in.Documents), func(d string) bool { return slices.Contains(prev.Documents, d) }))
	})
	return &v, err
}

func projectAccess(q querier, p *Principal, v *Project) error {
	if err := mailboxAccess(q, p); err != nil {
		return err
	}
	if len(v.Documents) == 0 && p.Role != "owner" {
		return errNotFound
	}
	for _, doc := range v.Documents {
		if err := require(q, p, doc, "comment"); err != nil {
			return err
		}
	}
	return nil
}
func loadProject(q querier, p *Principal, id string, rev int) (*Project, error) {
	if rev != 0 {
		if _, err := loadProject(q, p, id, 0); err != nil {
			return nil, err
		}
	}
	var raw string
	if err := q.QueryRow(`SELECT content FROM projects WHERE id=? AND (?=0 OR revision=?) ORDER BY revision DESC LIMIT 1`, id, rev, rev).Scan(&raw); err != nil {
		return nil, noRows(err)
	}
	var v Project
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return nil, err
	}
	if err := projectAccess(q, p, &v); err != nil {
		return nil, err
	}
	return &v, nil
}
func (s *Store) Project(p *Principal, id string, rev int) (*Project, error) {
	t, err := s.rd.Begin()
	if err != nil {
		return nil, err
	}
	defer t.Rollback()
	return loadProject(t, p, id, rev)
}
func (s *Store) Projects(p *Principal) ([]Project, error) {
	q, err := s.rd.Begin()
	if err != nil {
		return nil, err
	}
	defer q.Rollback()
	if err := mailboxAccess(q, p); err != nil {
		return nil, err
	}
	rows, err := q.Query(`SELECT content FROM projects WHERE (id,revision) IN (SELECT id,max(revision) FROM projects GROUP BY id) ORDER BY rowid DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Project{}
	for rows.Next() {
		var v Project
		var raw string
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(raw), &v); err != nil {
			return nil, err
		}
		if err = projectAccess(q, p, &v); err == nil {
			out = append(out, v)
		} else if !isMissing(err) {
			return nil, err
		}
	}
	return out, rows.Err()
}

func (s *Store) SaveReport(p *Principal, r *Report) error {
	return s.Write(func(t *Tx) error {
		v, err := loadProject(t, p, r.Project, 0)
		if err != nil {
			return err
		}
		if v.Pin != r.Pin || !slices.Contains(v.Documents, r.Doc) {
			return fail(409, "revision_conflict", "The project changed before the check finished.")
		}
		var version int
		if err = t.QueryRow(`SELECT version FROM docs WHERE id=?`, r.Doc).Scan(&version); err != nil {
			return err
		}
		if version != r.Version {
			return fail(409, "version_conflict", "Check the current revision before recording evidence.")
		}
		_, err = t.Exec(`INSERT INTO reports VALUES(?,?,?,?)`, r.ID, r.Project, r.Doc, js(r))
		return err
	})
}

func (s *Store) Reports(p *Principal, id string) ([]Report, error) {
	q, err := s.rd.Begin()
	if err != nil {
		return nil, err
	}
	defer q.Rollback()
	return reports(q, p, id)
}
func reports(q querier, p *Principal, id string) ([]Report, error) {
	if _, err := loadProject(q, p, id, 0); err != nil {
		return nil, err
	}
	rows, err := q.Query(`SELECT content FROM reports WHERE project=? ORDER BY rowid DESC`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Report{}
	for rows.Next() {
		var r Report
		var raw string
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(raw), &r); err != nil {
			return nil, err
		}
		if _, err = loadProject(q, p, id, r.Revision); err == nil && require(q, p, r.Doc, "comment") == nil {
			out = append(out, r)
		}
	}
	return out, rows.Err()
}

// Produce the private handoff separately from public website export.
type projectZip struct {
	z      *zip.Writer
	hashes map[string]string
	err    error
}

func (a *projectZip) put(name string, body []byte) {
	if a.err != nil {
		return
	}
	if !path.IsAbs(name) && path.Clean(name) == name && !strings.Contains(name, "\\") && !strings.HasPrefix(name, "../") {
		if _, ok := a.hashes[name]; !ok {
			f, err := a.z.Create(name)
			if err != nil {
				a.err = err
				return
			}
			h := sha256.New()
			_, a.err = io.MultiWriter(f, h).Write(body)
			a.hashes[name] = hex.EncodeToString(h.Sum(nil))
			return
		}
	}
	a.err = fmt.Errorf("unsafe or duplicate project path %q", name)
}
func (a *projectZip) json(name string, v any) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		a.err = err
		return
	}
	a.put(name, b)
}
func (s *Store) ExportProject(p *Principal, id string, w io.Writer) error {
	if p.Role != "owner" {
		return errNotFound
	}
	// The output writer is a local spool. Never hold a transaction across a network write.
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.Project(p, id, 0)
	if err != nil {
		return err
	}
	reports, err := s.Reports(p, id)
	if err != nil {
		return err
	}
	a := &projectZip{z: zip.NewWriter(w), hashes: map[string]string{}}
	a.json("project.json", v)
	a.put("brief.md", []byte(v.Brief))
	a.put("requirements.md", []byte(v.Requirements))
	a.json("reports.json", reports)
	talk, err := s.Discussions(p, id)
	if err != nil {
		return err
	}
	a.json("discussions.json", talk)
	attached := func(dir string, ts []Thread) error {
		for _, t := range ts {
			for _, c := range t.Comments {
				for _, x := range c.Attachments {
					data, err := s.Blob(x.SHA)
					if err != nil {
						return err
					}
					a.put(dir+"attachments/"+x.ID+"/"+x.Name, data)
				}
			}
		}
		return nil
	}
	if err := attached("", talk.Threads); err != nil {
		return err
	}
	orders, err := s.Orders(p, OrderFilter{Project: id})
	if err != nil {
		return err
	}
	a.json("orders.json", orders)
	for n := 1; n < v.Revision; n++ {
		x, err := s.Project(p, id, n)
		if err != nil {
			return err
		}
		a.json(fmt.Sprintf("history/project-%d.json", n), x)
	}
	for _, ref := range v.Sources {
		a.put("sources/"+ref.ID+".md", []byte(ref.Text))
	}
	for _, doc := range v.Documents {
		d, err := s.Get(p, doc, 0)
		if err != nil {
			return err
		}
		f, err := s.Feedback(p, doc)
		if err != nil {
			return err
		}
		dir := "documents/" + doc + "/"
		a.put(dir+"draft.md", []byte(d.Text))
		a.json(dir+"feedback.json", f)
		if err := attached(dir, f.Threads); err != nil {
			return err
		}
		a.json(dir+"metadata.json", d.DocMeta)
		for _, file := range d.Files {
			data, err := s.Blob(file.SHA)
			if err != nil {
				return err
			}
			a.put(dir+"files/"+file.Path, data)
		}
		for _, pr := range f.Proposals {
			for _, file := range pr.Files {
				if file.SHA != "" {
					data, err := s.Blob(file.SHA)
					if err != nil {
						return err
					}
					a.put(dir+"proposals/"+pr.ID+"/"+file.Path, data)
				}
			}
		}
	}
	a.json("manifest.json", map[string]any{"schema": "exemplar-project/v1", "created_at": Now(), "sha256": a.hashes})
	if a.err != nil {
		return a.err
	}
	return a.z.Close()
}
