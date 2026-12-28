package store

import (
	"database/sql"
	"encoding/json"
	"strings"
)

// There is one hierarchy. A project is a collection that has a brief, and both go by one ID.
// The front page is kept beside the collection, so the release before this can still open the database.
const collectionSchema = `
CREATE TABLE IF NOT EXISTS homes(collection TEXT PRIMARY KEY, doc TEXT NOT NULL);
`

type BriefPin struct {
	Revision int    `json:"revision"`
	Pin      string `json:"pin"`
}

type Collection struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Count   int       `json:"count"`
	Home    *string   `json:"home_doc_id"`
	Project *BriefPin `json:"project"`
}

// CollectionPage is a collection with the documents filed in it.
type CollectionPage struct {
	Collection
	Documents []DocMeta `json:"documents"`
}

// CollectionWork is everything one caller may read about a collection, each part as they could read it alone.
type CollectionWork struct {
	Collection Collection `json:"collection"`
	Project    *Project   `json:"project"`
	Documents  []DocMeta  `json:"documents"`
	Orders     []Order    `json:"orders"`
	Reports    []Report   `json:"reports"`
	Threads    []Thread   `json:"threads"`
}

// The front page counts only while it is still filed here and not trashed.
const collectionCols = `c.id,c.name,(SELECT count(*) FROM docs d WHERE d.collection_id=c.id AND d.deleted IS NULL),
 (SELECT h.doc FROM homes h JOIN docs d ON d.id=h.doc WHERE h.collection=c.id AND d.collection_id=c.id AND d.deleted IS NULL)`

func hasBrief(q querier, id string) (yes bool, err error) {
	err = q.QueryRow(`SELECT EXISTS(SELECT 1 FROM projects WHERE id=?)`, id).Scan(&yes)
	return
}

var errBrief = fail(409, "has_brief", "This collection has a brief. Change its name there; it cannot be removed.")

// seesCollection reports whether p may know the collection exists. One with a brief is as private as the brief.
func seesCollection(q querier, p *Principal, id string) (bool, error) {
	if p.Role == "" || p.Collection != "" && p.Collection != id {
		return false, nil
	}
	var there bool
	if err := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM collections WHERE id=?)`, id).Scan(&there); err != nil || !there {
		return false, err
	}
	if p.Role == "owner" || p.Collection != "" {
		return true, nil
	}
	brief, err := hasBrief(q, id)
	if err != nil || !brief {
		return !brief && err == nil, err
	}
	v, err := briefFor(q, p, id)
	return v != nil, err
}

// briefFor is the collection's brief, or nil when there is none or p may not open it.
func briefFor(q querier, p *Principal, id string) (*Project, error) {
	if p.Doc != "" || !Allows(p.Role, "comment") {
		return nil, nil
	}
	v, err := loadProject(q, p, id, 0)
	if e, ok := err.(*Err); ok && (e.Status == 404 || e.Status == 403) {
		return nil, nil
	}
	return v, err
}

// openCollection reads one collection as p, with its brief when p may open that.
func openCollection(q querier, p *Principal, id string) (*Collection, *Project, error) {
	if err := alive(q, p); err != nil {
		return nil, nil, err
	}
	sees, err := seesCollection(q, p, id)
	if err != nil {
		return nil, nil, err
	}
	if !sees || p.Doc != "" { // a link reaches one document and nothing around it
		return nil, nil, errNotFound
	}
	var c Collection
	var home sql.NullString
	if err := q.QueryRow(`SELECT `+collectionCols+` FROM collections c WHERE c.id=?`, id).Scan(&c.ID, &c.Name, &c.Count, &home); err != nil {
		return nil, nil, noRows(err)
	}
	c.Home = ptr(home)
	v, err := briefFor(q, p, id)
	if v != nil {
		c.Project = &BriefPin{v.Revision, v.Pin}
	}
	return &c, v, err
}

func (s *Store) Collections(p *Principal) ([]Collection, error) {
	q, err := s.rd.Begin()
	if err != nil {
		return nil, err
	}
	defer q.Rollback()
	if err := alive(q, p); err != nil {
		return nil, err
	}
	rows, err := q.Query(`SELECT id FROM collections WHERE ?='' OR id=? ORDER BY name COLLATE NOCASE`, p.Collection, p.Collection)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Collection{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		c, _, err := openCollection(q, p, id)
		if err == nil {
			out = append(out, *c)
		} else if !isMissing(err) {
			return nil, err
		}
	}
	return out, rows.Err()
}

// filed lists the documents a collection holds, as p may see them.
func filed(q querier, p *Principal, id string) ([]DocMeta, error) {
	rows, err := q.Query(`SELECT `+metaCols+` FROM docs d WHERE d.collection_id=? AND d.deleted IS NULL ORDER BY d.updated DESC`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out, seen := []DocMeta{}, shelves{}
	for rows.Next() {
		m, _, err := scanMeta(rows)
		if err != nil {
			return nil, err
		}
		if err := m.show(q, p, seen); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) Collection(p *Principal, id string) (*CollectionPage, error) {
	q, err := s.rd.Begin()
	if err != nil {
		return nil, err
	}
	defer q.Rollback()
	c, _, err := openCollection(q, p, id)
	if err != nil {
		return nil, err
	}
	docs, err := filed(q, p, id)
	return &CollectionPage{*c, docs}, err
}

// Work gathers what is happening in a collection. It adds no reach: every part is read as p.
func (s *Store) Work(p *Principal, id string) (*CollectionWork, error) {
	q, err := s.rd.Begin()
	if err != nil {
		return nil, err
	}
	defer q.Rollback()
	return s.work(q, p, id)
}
func (s *Store) work(q querier, p *Principal, id string) (*CollectionWork, error) {
	if err := mailboxAccess(q, p); err != nil {
		return nil, err
	}
	c, v, err := openCollection(q, p, id)
	if err != nil {
		return nil, err
	}
	w := &CollectionWork{Collection: *c, Project: v, Reports: []Report{}, Threads: []Thread{}}
	if w.Documents, err = filed(q, p, id); err != nil {
		return nil, err
	}
	if v != nil {
		here, seen := map[string]bool{}, shelves{}
		for _, d := range w.Documents {
			here[d.ID] = true
		}
		for _, d := range v.Documents {
			if here[d] {
				continue
			}
			m, _, err := s.meta(q, d)
			if err != nil {
				return nil, err
			}
			if m.Deleted == nil {
				if err := m.show(q, p, seen); err != nil {
					return nil, err
				}
				w.Documents = append(w.Documents, m)
			}
		}
		if w.Reports, err = reports(q, p, id); err != nil {
			return nil, err
		}
		if w.Threads, err = threadsOf(q, Place{Project: id}.key(), nil); err != nil {
			return nil, err
		}
	}
	w.Orders, err = orders(q, p, OrderFilter{In: id})
	return w, err
}

func (s *Store) CreateCollection(p *Principal, name string) (*Collection, error) {
	name = clip(name, 100)
	if name == "" {
		return nil, fail(400, "bad_request", "A collection needs a name.")
	}
	c := &Collection{ID: NewID(), Name: name}
	return c, s.Write(func(t *Tx) error {
		if err := alive(t, p); err != nil {
			return err
		}
		if p.Doc != "" || p.Collection != "" || !Allows(p.Role, "edit") {
			return fail(403, "forbidden", "This access cannot create collections.")
		}
		return newCollection(t, c.ID, name, "", Now())
	})
}

// NamedCollection is the one collection of that name p can see, or a new one.
func (s *Store) NamedCollection(p *Principal, name string) (c *Collection, created bool, err error) {
	if name = clip(name, 100); name == "" {
		return nil, false, fail(400, "bad_request", "A collection needs a name.")
	}
	err = s.Write(func(t *Tx) error {
		if err := arranges(t, p); err != nil {
			return err
		}
		var raw string
		var ids []string
		if err := t.QueryRow(`SELECT json_group_array(id) FROM collections WHERE name=?`, name).Scan(&raw); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(raw), &ids); err != nil {
			return err
		}
		for _, id := range ids {
			x, _, err := openCollection(t, p, id)
			if isMissing(err) {
				continue
			}
			if err != nil {
				return err
			}
			if c != nil {
				return fail(409, "ambiguous_name", "Several collections have that name. Choose one by its ID from list_collections.")
			}
			c = x
		}
		if c != nil {
			return nil
		}
		id := NewID()
		if err := newCollection(t, id, name, "", Now()); err != nil {
			return err
		}
		created = true
		c, _, err = openCollection(t, p, id)
		return err
	})
	return
}

// arranges says whether p may make collections and file documents in them.
func arranges(q querier, p *Principal) error {
	if err := alive(q, p); err != nil {
		return err
	}
	if p.Doc != "" || p.Collection != "" || !Allows(p.Role, "edit") {
		return fail(403, "forbidden", "This needs edit access that is not limited to one collection or document.")
	}
	return nil
}

// File puts a loose document, with those under it, in a collection. It never moves one that has a place.
func (s *Store) File(p *Principal, doc, id string) (changed bool, err error) {
	err = s.Write(func(t *Tx) error {
		if err := arranges(t, p); err != nil {
			return err
		}
		if err := require(t, p, doc, "edit"); err != nil {
			return err
		}
		if _, _, err := openCollection(t, p, id); err != nil {
			return err
		}
		m, _, err := s.meta(t, doc)
		if err != nil {
			return err
		}
		if m.Deleted != nil {
			return errNotFound
		}
		if m.Collection != nil && *m.Collection == id {
			return nil
		}
		if m.Collection != nil || m.Parent != nil {
			return fail(409, "already_filed", "This document already has a place. Only a person should move it.")
		}
		if err := sharesNothing(t, p, id, []string{doc}); err != nil {
			return err
		}
		changed = true
		return fileLoose(t, id, []string{doc})
	})
	return changed && err == nil, err
}

// sharesNothing refuses a profile that would file a loose document where a limited credential could then read it.
func sharesNothing(q querier, p *Principal, id string, docs []string) error {
	if p.Role == "owner" {
		return nil
	}
	return unseen(q, id, `SELECT 1 FROM docs WHERE id IN (SELECT value FROM json_each(?)) AND collection_id IS NULL AND parent_id IS NULL AND deleted IS NULL`, js(docs))
}

// movesUnseen refuses a profile that would move a document, or one under it, to where a limited credential could then read it.
func movesUnseen(q querier, p *Principal, doc string, to *string) error {
	if p.Role == "owner" || to == nil {
		return nil
	}
	return unseen(q, *to, `WITH RECURSIVE kids(id) AS (VALUES(?) UNION SELECT d.id FROM docs d JOIN kids k ON d.parent_id=k.id) SELECT 1 FROM docs WHERE id IN kids AND collection_id IS NOT ?`, doc, *to)
}

// unseen fails when a working credential is limited to the collection and arriving finds a document new to it.
func unseen(q querier, id, arriving string, args ...any) error {
	var gains bool
	if err := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM tokens WHERE collection_id=? AND revoked IS NULL AND (expires IS NULL OR expires>?)) AND EXISTS(`+arriving+`)`,
		append([]any{id, Now()}, args...)...).Scan(&gains); err != nil {
		return err
	}
	if gains {
		return fail(403, "would_share", "Someone else's access is limited to this collection, so filing the document here would show it to them. The author can file it.")
	}
	return nil
}

type execer interface {
	Exec(string, ...any) (sql.Result, error)
}

func newCollection(t execer, id, name, source, created string) error {
	_, err := t.Exec(`INSERT INTO collections VALUES(?,?,?,?)`, id, name, null(source), created)
	return err
}

type CollectionPatch struct {
	Name *string         `json:"name"`
	Home json.RawMessage `json:"home_doc_id"`
}

// EditCollection renames a collection or chooses its front page, both or neither.
func (s *Store) EditCollection(p *Principal, id string, in CollectionPatch) (c *Collection, err error) {
	err = s.Write(func(t *Tx) error {
		if err := alive(t, p); err != nil {
			return err
		}
		if p.Doc != "" || !Allows(p.Role, "edit") || in.Name != nil && p.Role != "owner" {
			return fail(403, "forbidden", "This access cannot change the collection.")
		}
		if in.Name == nil && in.Home == nil {
			return fail(400, "bad_request", "Send a name or home_doc_id.")
		}
		if _, _, err := openCollection(t, p, id); err != nil {
			return err
		}
		if in.Name != nil {
			name := clip(*in.Name, 100)
			if name == "" {
				return fail(400, "bad_request", "A collection needs a name.")
			}
			if brief, err := hasBrief(t, id); err != nil || brief {
				return either(err, errBrief)
			}
			if _, err := t.Exec(`UPDATE collections SET name=? WHERE id=?`, name, id); err != nil {
				return err
			}
		}
		if in.Home != nil {
			if err := setHome(t, p, id, in.Home); err != nil {
				return err
			}
		}
		var err error
		c, _, err = openCollection(t, p, id)
		return err
	})
	return
}

func either(err error, or *Err) error {
	if err != nil {
		return err
	}
	return or
}

func setHome(t *Tx, p *Principal, id string, raw json.RawMessage) error {
	var doc *string
	if json.Unmarshal(raw, &doc) != nil {
		return fail(400, "bad_request", "home_doc_id must be a string or null.")
	}
	var now string
	if err := t.QueryRow(`SELECT coalesce((SELECT doc FROM homes WHERE collection=?),'')`, id).Scan(&now); err != nil {
		return err
	}
	if doc != nil {
		if err := require(t, p, *doc, "view"); err != nil {
			return err
		}
	}
	// Someone's choice stands, even while that document is away.
	if p.Role != "owner" && (doc == nil || now != "" && now != *doc) {
		return fail(403, "forbidden", "Only the author can replace or clear a homepage.")
	}
	if doc == nil {
		_, err := t.Exec(`DELETE FROM homes WHERE collection=?`, id)
		return err
	}
	var here bool
	if err := t.QueryRow(`SELECT EXISTS(SELECT 1 FROM docs WHERE id=? AND collection_id=? AND deleted IS NULL)`, *doc, id).Scan(&here); err != nil {
		return err
	}
	if !here {
		return fail(400, "bad_request", "File the document in this collection before making it the homepage.")
	}
	_, err := t.Exec(`INSERT OR REPLACE INTO homes VALUES(?,?)`, id, *doc)
	return err
}

// DeleteCollection removes a collection that has no brief and leaves its documents loose.
func (s *Store) DeleteCollection(p *Principal, id string) error {
	return s.Write(func(t *Tx) error {
		if p.Role != "owner" {
			return errNotFound
		}
		if brief, err := hasBrief(t, id); err != nil || brief {
			return either(err, errBrief)
		}
		for _, q := range []string{`UPDATE docs SET collection_id=NULL WHERE collection_id=?`, `DELETE FROM homes WHERE collection=?`, `DELETE FROM collections WHERE id=?`} {
			if _, err := t.Exec(q, id); err != nil {
				return err
			}
		}
		_, err := t.Exec(`UPDATE tokens SET revoked=? WHERE collection_id=? AND revoked IS NULL`, Now(), id)
		return err
	})
}

// fileLoose puts each listed document that lies nowhere into the collection, with what is under it.
func fileLoose(t execer, id string, docs []string) error {
	for _, d := range docs {
		if _, err := t.Exec(`WITH RECURSIVE kids(id) AS (SELECT id FROM docs WHERE id=? AND collection_id IS NULL AND parent_id IS NULL AND deleted IS NULL
 UNION SELECT d.id FROM docs d JOIN kids k ON d.parent_id=k.id) UPDATE docs SET collection_id=? WHERE collection_id IS NULL AND id IN kids`, d, id); err != nil {
			return err
		}
	}
	return nil
}

// unify gives each project from an earlier release its collection. A project that has one is left alone.
func unify(t *sql.Tx) error {
	rows, err := t.Query(`SELECT p.content,(SELECT f.content FROM projects f WHERE f.id=p.id ORDER BY f.revision LIMIT 1),EXISTS(SELECT 1 FROM collections c WHERE c.id=p.id)
 FROM projects p WHERE (p.id,p.revision) IN (SELECT id,max(revision) FROM projects GROUP BY id)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type old struct {
		Project
		created string
	}
	var todo []old
	in := map[string]int{}
	for rows.Next() {
		var now, first string
		var done bool
		var v, f Project
		if err := rows.Scan(&now, &first, &done); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(now), &v); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(first), &f); err != nil {
			return err
		}
		for _, d := range v.Documents {
			in[d]++
		}
		if !done {
			todo = append(todo, old{v, f.Created})
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	for _, v := range todo {
		if err := newCollection(t, v.ID, strings.TrimSpace(v.Name), "", v.created); err != nil {
			return err
		}
		var alone []string
		for _, d := range v.Documents { // one that two projects share belongs to neither
			if in[d] == 1 {
				alone = append(alone, d)
			}
		}
		if err := fileLoose(t, v.ID, alone); err != nil {
			return err
		}
	}
	return nil
}
