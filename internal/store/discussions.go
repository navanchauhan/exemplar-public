package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/navanchauhan/exemplar-public/internal/change"
)

// Place is where people talk: a document or a project, never both.
type Place struct{ Doc, Project string }

// A colon cannot appear in a document's ID, so no document can stand in for a project.
const projectPlace = "project:"

// key names the place in the threads, activity and mail tables, which documents and projects share.
func (a Place) key() string {
	if a.Project != "" {
		return projectPlace + a.Project
	}
	return a.Doc
}
func placeOf(key string) Place {
	if id, ok := strings.CutPrefix(key, projectPlace); ok {
		return Place{Project: id}
	}
	return Place{Doc: key}
}

// enter refuses anyone who may not take part in the discussions there.
func enter(q querier, p *Principal, at Place) error {
	if at.Doc != "" && at.Project != "" {
		return fail(400, "bad_request", "Name a document or a project, not both.")
	}
	if at.Project != "" {
		_, err := loadProject(q, p, at.Project, 0)
		return err
	}
	return require(q, p, at.Doc, "comment")
}
func (s *Store) Enter(p *Principal, at Place) error { return enter(s.db, p, at) }

// placeOfThread finds where a thread, proposal or review is held, for someone who may take part there.
// Anyone else hears what they would hear about an ID that does not exist.
func placeOfThread(q querier, p *Principal, id string) (Place, error) {
	if p.Role != "" && !Allows(p.Role, "comment") {
		return Place{}, fail(403, "forbidden", "This access can %s, but this needs comment.", p.Role)
	}
	var n int
	var key sql.NullString
	if err := q.QueryRow(`SELECT count(*),min(doc_id) FROM (SELECT doc_id FROM threads WHERE id=?1 UNION SELECT doc_id FROM proposals WHERE id=?1 UNION SELECT doc_id FROM reviews WHERE id=?1)`, id).Scan(&n, &key); err != nil {
		return Place{}, err
	}
	if n != 1 {
		return Place{}, errNotFound
	}
	at := placeOf(key.String)
	err := enter(q, p, at)
	if e := (*Err)(nil); errors.As(err, &e) && e.Status == 403 {
		err = errNotFound
	}
	return at, err
}

// ThreadAt reads one discussion. Without a place, its ID has to be enough.
func (s *Store) ThreadAt(p *Principal, at Place, id string) (*Detail, error) {
	if at == (Place{}) {
		var err error
		if at, err = placeOfThread(s.rd, p, id); err != nil {
			return nil, err
		}
	}
	if at.Project != "" {
		return s.ProjectThread(p, at.Project, id)
	}
	return s.Discussion(p, at.Doc, id)
}

// membersOf lists the documents someone must be able to review to be told about a place. It checks no access.
func membersOf(q querier, key string) ([]string, error) {
	at := placeOf(key)
	if at.Project == "" {
		return []string{at.Doc}, nil
	}
	var raw string
	if err := q.QueryRow(`SELECT content FROM projects WHERE id=? ORDER BY revision DESC LIMIT 1`, at.Project).Scan(&raw); err != nil {
		return nil, noRows(err)
	}
	var v Project
	err := json.Unmarshal([]byte(raw), &v)
	return v.Documents, err
}

type ProjectThreads struct {
	Project  string   `json:"project_id"`
	Revision int      `json:"revision"`
	Threads  []Thread `json:"threads"`
}

func (s *Store) Discussions(p *Principal, project string) (*ProjectThreads, error) {
	q, err := s.rd.Begin()
	if err != nil {
		return nil, err
	}
	defer q.Rollback()
	v, err := loadProject(q, p, project, 0)
	if err != nil {
		return nil, err
	}
	ts, err := threadsOf(q, Place{Project: v.ID}.key(), nil)
	return &ProjectThreads{v.ID, v.Revision, ts}, err
}

func (s *Store) ProjectThread(p *Principal, project, id string) (*Detail, error) {
	all, err := s.Discussions(p, project)
	if err != nil {
		return nil, err
	}
	for i := range all.Threads {
		if t := &all.Threads[i]; t.ID == id {
			return &Detail{Project: project, Version: all.Revision, Latest: t.Comments[len(t.Comments)-1].ID, Thread: t}, nil
		}
	}
	return nil, errNotFound
}

// Discuss starts a discussion in a project. The revision it was started on is kept with it.
func (s *Store) Discuss(p *Principal, project, kind, body, key string, files []Upload) (*Thread, bool, error) {
	if kind == "" {
		kind = "comment"
	}
	if kind != "comment" && kind != "question" {
		return nil, false, fail(400, "bad_request", "kind must be comment or question.")
	}
	files, refused := checkUploads(files)
	body = strings.TrimSpace(change.Clean(body))
	if body == "" && len(files) == 0 && refused == nil || len(body) > 100000 {
		return nil, false, fail(400, "bad_request", "A message needs a body.")
	}
	type res struct{ ID string }
	var out res
	var replayed bool
	place := Place{Project: project}.key()
	err := s.Write(func(t *Tx) error {
		v, err := loadProject(t, p, project, 0)
		if err != nil {
			return err
		}
		if refused != nil {
			return refused
		}
		out, replayed, err = Once(t, p, "thread:"+place, key, withFiles([]string{kind, body}, files), func() (res, error) {
			id := NewID()
			if _, err := t.Exec(`INSERT INTO threads VALUES(?,?,NULL,?,NULL,?,?,?,NULL,NULL,?)`, id, place, kind, v.Revision, js(p.Actor()), p.Key(), Now()); err != nil {
				return res{}, err
			}
			c, err := say(t, p, place, id, body, files)
			if err == nil {
				t.activity(p, place, id, kind, told(body, files), c.ID)
			}
			return res{id}, err
		})
		return err
	})
	if err != nil {
		return nil, false, err
	}
	th, err := s.thread(place, out.ID)
	return th, replayed, err
}
