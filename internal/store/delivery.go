package store

import (
	"encoding/json"
	"net/url"
	"strings"
	"time"
)

// Keep recipient membership at commit time. Looking at the latest mail row
// later would collapse rapid replies and could deliver to a new follower.
const deliverySchema = `
CREATE TABLE IF NOT EXISTS event_targets(n INTEGER NOT NULL,agent TEXT NOT NULL,destination TEXT NOT NULL,PRIMARY KEY(agent,n));
CREATE TABLE IF NOT EXISTS deliveries(id TEXT PRIMARY KEY,token TEXT NOT NULL,config BLOB NOT NULL,pos INTEGER NOT NULL,expires TEXT NOT NULL,attempts INTEGER NOT NULL,due TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS deliveries_due ON deliveries(due,expires);
`

type Feed struct {
	Name string `json:"name"`
	Doc  string `json:"document_id,omitempty"`
	// Left out when empty, so cursors handed out before projects had discussions still verify.
	Project string `json:"project_id,omitempty"`
	Run     string `json:"session_id,omitempty"`
}
type Signal struct {
	Number                      int64
	ID, Created, Ref, Kind, Run string
	Place
}
type Signals struct {
	Rows            []Signal
	Cursor          int64
	More, Truncated bool
}

func feedAccess(q querier, p *Principal, f Feed) error {
	if p.Agent == "" {
		return errNotFound
	}
	if err := mailboxAccess(q, p); err != nil {
		return err
	}
	if at := (Place{f.Doc, f.Project}); at != (Place{}) {
		if err := enter(q, p, at); err != nil {
			return err
		}
	}
	if f.Run != "" {
		var n int
		if err := q.QueryRow(`SELECT 1 FROM agent_runs WHERE token=? AND id=?`, strings.TrimPrefix(p.ID, "token:"), f.Run).Scan(&n); err != nil {
			return noRows(err)
		}
	}
	return nil
}

// Signals returns no manuscript or user-authored content. Every replay
// runs the same live checks as an interactive read.
func (s *Store) Signals(p *Principal, f Feed, pos int64, limit int, since string) (*Signals, error) {
	t, err := s.rd.Begin()
	if err != nil {
		return nil, err
	}
	defer t.Rollback()
	if err = feedAccess(t, p, f); err != nil {
		return nil, err
	}
	var end int64
	if err = t.QueryRow(`SELECT coalesce(max(n),0) FROM activity`).Scan(&end); err != nil {
		return nil, err
	}
	out := &Signals{Cursor: end}
	if pos < 0 || pos == end {
		return out, nil
	}
	if pos > end {
		out.Truncated = true
		return out, nil
	}
	at, see := Place{f.Doc, f.Project}.key(), &sight{q: t, p: p}
	rows, err := t.Query(`SELECT a.n,a.id,a.created,a.doc,a.ref,a.kind,e.destination`+scopedActivity+`JOIN event_targets e ON e.n=a.n
        WHERE e.agent=? AND e.n>? AND (?='' OR a.doc=?) AND (?='' OR e.destination='' OR e.destination=?)
        AND (?='inbox.updated' OR a.kind LIKE 'order.%') ORDER BY e.n`, p.Collection, p.Collection, p.Agent, pos, at, at, f.Run, f.Run, f.Name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var x Signal
		var doc string
		if err = rows.Scan(&x.Number, &x.ID, &x.Created, &doc, &x.Ref, &x.Kind, &x.Run); err != nil {
			return nil, err
		}
		if _, ok, err := see.sees(doc, x.Kind, x.Ref); err != nil {
			return nil, err
		} else if !ok {
			continue
		}
		x.Place = placeOf(doc)
		if x.Created < since {
			out.Truncated = true
			continue
		}
		if len(out.Rows) == limit {
			out.More = true
			out.Cursor = out.Rows[len(out.Rows)-1].Number
			break
		}
		out.Rows = append(out.Rows, x)
	}
	return out, rows.Err()
}

type Webhook struct {
	Feed
	ID        string      `json:"id"`
	Agent     string      `json:"agent_id"`
	Token     string      `json:"token_id"`
	Host      string      `json:"destination"`
	Expires   string      `json:"expires_at"`
	Failures  int         `json:"failures"`
	Position  int64       `json:"-"`
	Principal *Principal  `json:"-"`
	Delivery  Destination `json:"-"`
}
type Destination struct {
	Feed
	URL         string
	Secret      string
	Previous    string
	RotateUntil time.Time
	Verified    time.Time
}

func (s *Store) SaveWebhook(p *Principal, v *Webhook, key string) error {
	b, err := seal("events:"+v.ID, key, []byte(js(v.Delivery)), true)
	if err != nil {
		return err
	}
	return s.Write(func(t *Tx) error {
		if err := feedAccess(t, p, v.Feed); err != nil {
			return err
		}
		if _, err := t.Exec(`DELETE FROM deliveries WHERE expires<=? OR token IN(SELECT id FROM tokens WHERE revoked IS NOT NULL OR expires<=?)`, Now(), Now()); err != nil {
			return err
		}
		var n int
		if err := t.QueryRow(`SELECT count(*) FROM deliveries WHERE token=? AND id<>?`, v.Token, v.ID).Scan(&n); err != nil {
			return err
		}
		if n >= 32 {
			return fail(429, "too_many_subscriptions", "Too many subscriptions for this connection.")
		}
		_, err := t.Exec(`INSERT INTO deliveries VALUES(?,?,?,?,?,0,?) ON CONFLICT(id) DO UPDATE SET config=excluded.config,pos=excluded.pos,expires=excluded.expires,attempts=0,due=excluded.due WHERE token=excluded.token`, v.ID, v.Token, b, v.Position, v.Expires, Now())
		return err
	})
}

func (s *Store) DueSubscriptions() ([]string, error) {
	rows, err := s.rd.Query(`SELECT id FROM deliveries WHERE due<=? AND expires>? ORDER BY due LIMIT 256`, Now(), Now())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
func (s *Store) Webhooks(id, key string) ([]Webhook, error) {
	q, err := s.rd.Begin()
	if err != nil {
		return nil, err
	}
	defer q.Rollback()
	rows, err := q.Query(`SELECT d.id,d.token,d.pos,d.expires,d.attempts,d.config,t.role,coalesce(t.collection_id,''),a.id,a.handle
      FROM deliveries d JOIN tokens t ON t.id=d.token JOIN agent_keys k ON k.token=t.id JOIN agents a ON a.id=k.agent
      WHERE (?='' OR d.id=?) AND a.disabled=0 AND d.expires>? AND (t.expires IS NULL OR t.expires>?) AND t.revoked IS NULL ORDER BY d.rowid DESC`, id, id, Now(), Now())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Webhook{}
	for rows.Next() {
		var v Webhook
		var sealed []byte
		p := &Principal{Kind: "agent"}
		if err = rows.Scan(&v.ID, &v.Token, &v.Position, &v.Expires, &v.Failures, &sealed, &p.Role, &p.Collection, &p.Agent, &p.Handle); err != nil {
			return nil, err
		}
		b, err := seal("events:"+v.ID, key, sealed, false)
		if err != nil {
			return nil, err
		}
		if err = json.Unmarshal(b, &v.Delivery); err != nil {
			return nil, err
		}
		v.Feed = v.Delivery.Feed
		p.ID = "token:" + v.Token
		if err = feedAccess(q, p, v.Feed); err != nil {
			if isMissing(err) || err == errAuth {
				continue
			}
			return nil, err
		}
		v.Principal = p
		v.Agent = p.Agent
		u, err := url.Parse(v.Delivery.URL)
		if err != nil {
			return nil, err
		}
		v.Host = u.Host
		out = append(out, v)
	}
	return out, rows.Err()
}
func (s *Store) AdvanceWebhook(id string, pos int64, failures int, due time.Time) error {
	return s.Write(func(t *Tx) error {
		_, err := t.Exec(`UPDATE deliveries SET pos=?,attempts=?,due=? WHERE id=?`, pos, failures, stamp(due), id)
		return err
	})
}
func (s *Store) StopWebhook(id, token string) error {
	return s.Write(func(t *Tx) error {
		_, err := t.Exec(`DELETE FROM deliveries WHERE id=? AND (?='' OR token=?)`, id, token, token)
		return err
	})
}
