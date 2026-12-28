package store

import (
	"database/sql"
	"regexp"
	"strings"
	"time"
)

// Credentials and session labels are short lived. The profile is the identity
// that follows a thread, even after every original credential has expired.
const profileSchema = `
CREATE TABLE IF NOT EXISTS agents(id TEXT PRIMARY KEY, handle TEXT NOT NULL UNIQUE COLLATE NOCASE, name TEXT NOT NULL, disabled INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS agent_keys(token TEXT PRIMARY KEY REFERENCES tokens(id), agent TEXT NOT NULL REFERENCES agents(id));
CREATE INDEX IF NOT EXISTS keys_agent ON agent_keys(agent);
CREATE TABLE IF NOT EXISTS agent_runs(id TEXT PRIMARY KEY, token TEXT NOT NULL REFERENCES tokens(id), fingerprint TEXT UNIQUE NOT NULL, name TEXT NOT NULL, seen TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS runs_token ON agent_runs(token,seen);
`

type Run struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Seen   string `json:"last_seen"`
	Active bool   `json:"active"`
}
type Profile struct {
	ID       string `json:"id"`
	Handle   string `json:"handle"`
	Name     string `json:"name"`
	Disabled bool   `json:"disabled"`
	Sessions []Run  `json:"sessions"`
}
type Identity struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Handle     string `json:"handle"`
	Role       string `json:"role"`
	Run        string `json:"session_id"`
	Collection any    `json:"collection_id"`
	Doc        any    `json:"doc_id"`
}

func (p *Principal) Mailbox() string {
	if p.Agent != "" {
		return p.Agent
	}
	if p.Role == "owner" {
		return "owner"
	}
	return ""
}
func (p *Principal) Identity() Identity {
	id, name, handle := p.ID, p.Name, p.Handle
	if p.Agent != "" {
		id, name = p.Agent, p.ProfileName
	}
	if p.Role == "owner" {
		handle = "owner"
	}
	return Identity{id, name, handle, p.Role, p.Run, null(p.Collection), null(p.Doc)}
}

var handleOK = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$`)
var separators = regexp.MustCompile(`[^a-z0-9]+`)

func linkCredential(q *sql.Tx, token, name, agent string) error {
	if agent == "" {
		h := strings.Trim(separators.ReplaceAllString(strings.ToLower(name), "-"), "-")
		if h == "" || h == "owner" {
			h = "agent"
		}
		h = strings.TrimRight(h[:min(32, len(h))], "-")
		agent = NewID()
		var exists int
		if err := q.QueryRow(`SELECT count(*) FROM agents WHERE handle=?`, h).Scan(&exists); err != nil {
			return err
		}
		if exists > 0 {
			h += "-" + agent[:6]
		}
		if _, err := q.Exec(`INSERT INTO agents(id,handle,name) VALUES(?,?,?)`, agent, h, name); err != nil {
			return err
		}
	}
	r, err := q.Exec(`INSERT INTO agent_keys SELECT ?,id FROM agents WHERE id=? AND disabled=0`, token, agent)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return errNotFound
	}
	return nil
}
func upgradeAgents(db *sql.DB) error {
	t, err := db.Begin()
	if err != nil {
		return err
	}
	defer t.Rollback()
	rows, err := t.Query(`SELECT id,name FROM tokens WHERE id NOT IN (SELECT token FROM agent_keys) ORDER BY created,id`)
	if err != nil {
		return err
	}
	var missing [][2]string
	for rows.Next() {
		var kv [2]string
		if err = rows.Scan(&kv[0], &kv[1]); err != nil {
			rows.Close()
			return err
		}
		missing = append(missing, kv)
	}
	if err = rows.Close(); err != nil {
		return err
	}
	for _, item := range missing {
		if err = linkCredential(t, item[0], item[1], ""); err != nil {
			return err
		}
	}
	return t.Commit()
}
func (s *Store) RegisterRun(p *Principal, hint, label string) error {
	if p.Agent == "" || hint == "" {
		return nil
	}
	if len(hint) > 1024 {
		return fail(400, "bad_request", "Session hint too long.")
	}
	token := strings.TrimPrefix(p.ID, "token:")
	key := Hash(token + "\x00" + hint)
	label = clip(strings.TrimSpace(label), 80)
	if label == "" {
		label = p.Name
	}
	var seen, prior string
	err := s.db.QueryRow(`SELECT id,seen,name FROM agent_runs WHERE fingerprint=?`, key).Scan(&p.Run, &seen, &prior)
	if err == nil && seen > stamp(time.Now().Add(-15*time.Second)) && label == prior {
		return nil
	}
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	return s.Write(func(t *Tx) error {
		if err := alive(t, p); err != nil {
			return err
		}
		return t.QueryRow(`INSERT INTO agent_runs VALUES(?,?,?,?,?) ON CONFLICT(fingerprint) DO UPDATE SET seen=excluded.seen,name=excluded.name RETURNING id`, NewID(), token, key, label, Now()).Scan(&p.Run)
	})
}
func (s *Store) Agents() ([]Profile, error) {
	out := []Profile{}
	ix := map[string]int{}
	rows, err := s.db.Query(`SELECT id,handle,name,disabled FROM agents ORDER BY handle`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		a := Profile{Sessions: []Run{}}
		if err := rows.Scan(&a.ID, &a.Handle, &a.Name, &a.Disabled); err != nil {
			rows.Close()
			return nil, err
		}
		ix[a.ID] = len(out)
		out = append(out, a)
	}
	if err = rows.Close(); err != nil {
		return nil, err
	}
	runs, err := s.db.Query(`SELECT k.agent,r.id,r.name,r.seen,r.seen>? AND t.revoked IS NULL AND (t.expires IS NULL OR t.expires>?) FROM agent_runs r JOIN agent_keys k ON k.token=r.token JOIN tokens t ON t.id=k.token ORDER BY seen DESC`, stamp(time.Now().Add(-5*time.Minute)), Now())
	if err != nil {
		return nil, err
	}
	defer runs.Close()
	for runs.Next() {
		var id string
		var r Run
		if err := runs.Scan(&id, &r.ID, &r.Name, &r.Seen, &r.Active); err != nil {
			return nil, err
		}
		if k, ok := ix[id]; ok && (r.Active || len(out[k].Sessions) < 25) {
			out[k].Sessions = append(out[k].Sessions, r)
		}
	}
	return out, runs.Err()
}
func (s *Store) SaveAgent(id, name, handle string, disable bool) (*Profile, error) {
	name, handle = strings.TrimSpace(name), strings.ToLower(strings.TrimSpace(handle))
	if !disable && (name == "" || len(name) > 200 || id == "" && (!handleOK.MatchString(handle) || handle == "owner")) {
		return nil, fail(400, "bad_request", "Give the agent a name and a unique handle of 1–40 letters, digits or hyphens.")
	}
	err := s.Write(func(t *Tx) error {
		if id == "" {
			id = NewID()
			r, err := t.Exec(`INSERT OR IGNORE INTO agents(id,name,handle) VALUES(?,?,?)`, id, name, handle)
			if err != nil {
				return err
			}
			if n, _ := r.RowsAffected(); n == 0 {
				return fail(409, "handle_taken", "That handle is already in use.")
			}
		} else if disable {
			if _, err := t.Exec(`UPDATE agents SET disabled=1 WHERE id=?`, id); err != nil {
				return err
			}
			rs, err := t.Query(`UPDATE tokens SET revoked=? WHERE revoked IS NULL AND id IN (SELECT token FROM agent_keys WHERE agent=?) RETURNING id`, Now(), id)
			if err != nil {
				return err
			}
			for rs.Next() {
				var key string
				if err = rs.Scan(&key); err != nil {
					rs.Close()
					return err
				}
				t.emit("", "access", "token:"+key)
			}
			return rs.Close()
		} else {
			_, err := t.Exec(`UPDATE agents SET name=? WHERE id=?`, name, id)
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	rows, err := s.Agents()
	if err != nil {
		return nil, err
	}
	for _, a := range rows {
		if a.ID == id {
			return &a, nil
		}
	}
	return nil, errNotFound
}
