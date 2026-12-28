package store

import (
	"database/sql"
)

// A live view lets the figures of one document read the work of the collection it is in. The author allows it for
// exactly the files attached at that moment, because those files are what will be reading.
const liveSchema = `
CREATE TABLE IF NOT EXISTS live(doc TEXT PRIMARY KEY, collection TEXT NOT NULL, pin TEXT NOT NULL, created TEXT NOT NULL);
`

type Live struct {
	State      string  `json:"state"` // off, on, or changed since it was allowed
	Collection *string `json:"collection_id"`
	Pin        string  `json:"files_pin"`
}

// FilesPin names one exact set of attached files.
func FilesPin(files []File) string {
	names := [][2]string{}
	for _, f := range files {
		names = append(names, [2]string{f.Path, f.SHA})
	}
	return Hash(js(names))
}

var ErrNotLive = fail(409, "not_live", "The author has not allowed live work for this document as it is now.")

func liveOf(q querier, p *Principal, doc string) (*Live, error) {
	if p.Role != "owner" {
		return nil, fail(403, "forbidden", "Only the author can do this.")
	}
	if err := require(q, p, doc, "owner"); err != nil {
		return nil, err
	}
	var version int
	var col, gone, at, pin sql.NullString
	if err := q.QueryRow(`SELECT d.version,d.collection_id,d.deleted,l.collection,l.pin FROM docs d LEFT JOIN live l ON l.doc=d.id WHERE d.id=?`, doc).Scan(&version, &col, &gone, &at, &pin); err != nil {
		return nil, noRows(err)
	}
	files, err := filesAt(q, doc, version)
	if err != nil {
		return nil, err
	}
	v := &Live{State: "off", Collection: ptr(col), Pin: FilesPin(files)}
	if pin.Valid {
		v.State = "changed"
		if !gone.Valid && col.Valid && col.String == at.String && pin.String == v.Pin {
			v.State = "on"
		}
	}
	return v, nil
}

func (s *Store) Live(p *Principal, doc string) (*Live, error) {
	q, err := s.rd.Begin()
	if err != nil {
		return nil, err
	}
	defer q.Rollback()
	return liveOf(q, p, doc)
}

// AllowLive takes the collection and files the author was shown, and refuses if either has changed since.
func (s *Store) AllowLive(p *Principal, doc, collection, pin string) (v *Live, err error) {
	err = s.Write(func(t *Tx) error {
		if v, err = liveOf(t, p, doc); err != nil {
			return err
		}
		if v.Collection == nil {
			return fail(400, "no_collection", "File this document in a collection first.")
		}
		if v.Pin != pin || *v.Collection != collection {
			return fail(409, "stale_live", "The files or the collection changed. Look again before allowing this.")
		}
		if _, err := t.Exec(`INSERT OR REPLACE INTO live VALUES(?,?,?,?)`, doc, collection, pin, Now()); err != nil {
			return err
		}
		v, err = liveOf(t, p, doc)
		return err
	})
	return
}

func (s *Store) EndLive(p *Principal, doc string) (v *Live, err error) {
	err = s.Write(func(t *Tx) error {
		if v, err = liveOf(t, p, doc); err != nil {
			return err
		}
		v.State = "off"
		_, err = t.Exec(`DELETE FROM live WHERE doc=?`, doc)
		return err
	})
	return
}

// LiveWork is what an allowed figure may be given: the author's own view of that one collection.
func (s *Store) LiveWork(p *Principal, doc string) (*CollectionWork, error) {
	q, err := s.rd.Begin()
	if err != nil {
		return nil, err
	}
	defer q.Rollback()
	v, err := liveOf(q, p, doc)
	if err != nil {
		return nil, err
	}
	if v.State != "on" {
		return nil, ErrNotLive
	}
	return s.work(q, p, *v.Collection)
}
