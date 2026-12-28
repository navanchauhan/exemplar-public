package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

type Actor struct {
	Agent  string `json:"agent_id,omitempty"`
	Handle string `json:"handle,omitempty"`
	Run    string `json:"session_id,omitempty"`
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	ID     string `json:"id,omitempty"`
	Via    string `json:"via,omitempty"`
}

// Principal is who a request acts as. Doc or Collection narrow its reach.
type Principal struct {
	Agent, Handle, ProfileName, Run string
	OAuth                           string // current MCP access digest, never an actor field
	Kind                            string // owner, user, guest, agent
	ID                              string // stable key: owner, user:…, link:…, token:…
	Name                            string
	Role                            string // view, comment, edit, owner, or "" for signed-in strangers
	Doc                             string
	Collection                      string
	Via                             string
	Sess                            string // which sign-in, for the author's own browser
}

func (p *Principal) Actor() Actor {
	return Actor{Kind: p.Kind, Name: p.Name, ID: p.ID, Via: p.Via, Agent: p.Agent, Handle: p.Handle, Run: p.Run}
}

// Key separates two people behind one link by their chosen name, for retry bookkeeping.
func (p *Principal) Key() string { return p.ID + "|" + p.Name }

var rank = map[string]int{"view": 1, "comment": 2, "edit": 3, "owner": 4}

func Allows(have, need string) bool { return rank[have] >= rank[need] && rank[have] > 0 }

func OwnerPrincipal(name string) *Principal {
	return &Principal{Kind: "owner", ID: "owner", Name: name, Role: "owner"}
}

var errAuth = fail(401, "unauthorized", "This access is missing, expired or revoked.")

// Authenticate resolves a bearer secret. Link secrets reach one document; tokens reach all or one collection.
func (s *Store) Authenticate(secret, name, kind string) (*Principal, error) {
	if kind != "human" {
		kind = "agent"
	} else {
		kind = "guest"
	}
	now := Now()
	switch {
	case strings.HasPrefix(secret, "exl_"):
		var id, doc, role, label string
		var exp, rev, used sql.NullString
		err := s.db.QueryRow(`SELECT id,doc_id,role,label,expires,revoked,used FROM links WHERE token=?`, secret).Scan(&id, &doc, &role, &label, &exp, &rev, &used)
		if err != nil || rev.Valid || exp.Valid && exp.String <= now {
			return nil, errAuth
		}
		if !used.Valid || used.String < stamp(time.Now().Add(-time.Minute)) {
			s.Write(func(t *Tx) error { _, e := t.Exec(`UPDATE links SET used=? WHERE id=?`, now, id); return e })
		}
		if name == "" {
			name = map[string]string{"agent": "Agent", "guest": "Guest"}[kind]
		}
		return &Principal{Kind: kind, ID: "link:" + id, Name: clip(name, 60), Role: role, Doc: doc, Via: label}, nil
	case strings.HasPrefix(secret, "exp_"):
		var id, tn, role, agent, handle, profileName string
		var col, exp, rev, used sql.NullString
		err := s.db.QueryRow(`SELECT t.id,t.name,t.role,t.collection_id,t.expires,t.revoked,t.used,a.id,a.handle,a.name FROM tokens t JOIN agent_keys k ON k.token=t.id JOIN agents a ON a.id=k.agent WHERE t.hash=? AND a.disabled=0`, Hash(secret)).Scan(&id, &tn, &role, &col, &exp, &rev, &used, &agent, &handle, &profileName)
		if err != nil || rev.Valid || exp.Valid && exp.String <= now {
			return nil, errAuth
		}
		if !used.Valid || used.String < stamp(time.Now().Add(-time.Minute)) {
			s.Write(func(t *Tx) error { _, e := t.Exec(`UPDATE tokens SET used=? WHERE id=?`, now, id); return e })
		}
		if name == "" {
			name = tn
		}
		return &Principal{Kind: "agent", ID: "token:" + id, Name: clip(name, 60), Role: role, Collection: col.String, Via: tn, Agent: agent, Handle: handle, ProfileName: profileName}, nil
	}
	return nil, errAuth
}

// Alive re-checks, inside the caller's transaction, that the grant behind p still stands.
func alive(q querier, p *Principal) error {
	if p.OAuth != "" {
		var ok int
		if err := q.QueryRow(`SELECT 1 FROM oauth_grants WHERE token=? AND access=? AND access_until>?`, strings.TrimPrefix(p.ID, "token:"), p.OAuth, Now()).Scan(&ok); err != nil {
			return errAuth
		}
	}
	var table string
	switch {
	case strings.HasPrefix(p.ID, "link:"):
		table = "links"
	case strings.HasPrefix(p.ID, "token:"):
		table = "tokens"
	default:
		return nil
	}
	var n int
	q.QueryRow(`SELECT count(*) FROM `+table+` WHERE id=? AND revoked IS NULL AND (expires IS NULL OR expires>?)`, p.ID[strings.Index(p.ID, ":")+1:], Now()).Scan(&n)
	if n == 0 {
		return errAuth
	}
	return nil
}

func (s *Store) Alive(p *Principal) error { return alive(s.db, p) }

// require checks that p may act on doc with at least the needed role, as of this transaction.
func require(q querier, p *Principal, doc, need string) error {
	if err := alive(q, p); err != nil {
		return err
	}
	if p.Doc != "" && p.Doc != doc {
		return errNotFound
	}
	var col, del sql.NullString
	if err := q.QueryRow(`SELECT collection_id,deleted FROM docs WHERE id=?`, doc).Scan(&col, &del); err != nil {
		return noRows(err)
	}
	if p.Role == "" || p.Collection != "" && p.Collection != col.String || del.Valid && p.Role != "owner" {
		return errNotFound
	}
	if !Allows(p.Role, need) {
		return fail(403, "forbidden", "This access can %s, but this needs %s.", p.Role, need)
	}
	return nil
}

func (s *Store) Require(p *Principal, doc, need string) error { return require(s.db, p, doc, need) }

type Link struct {
	ID      string  `json:"id"`
	Doc     string  `json:"-"`
	Token   string  `json:"-"`
	Role    string  `json:"role"`
	Label   string  `json:"label"`
	URL     string  `json:"url"`
	MCP     string  `json:"mcp_url"`
	Expires *string `json:"expires_at"`
	Revoked *string `json:"revoked_at"`
	Used    *string `json:"last_used_at"`
	Created string  `json:"created_at"`
}

func (s *Store) Links(doc string) ([]Link, error) {
	rows, err := s.db.Query(`SELECT id,doc_id,token,role,label,created,expires,revoked,used FROM links WHERE doc_id=? ORDER BY created DESC`, doc)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Link{}
	for rows.Next() {
		var l Link
		var e, r, u sql.NullString
		if err := rows.Scan(&l.ID, &l.Doc, &l.Token, &l.Role, &l.Label, &l.Created, &e, &r, &u); err != nil {
			return nil, err
		}
		l.Expires, l.Revoked, l.Used = ptr(e), ptr(r), ptr(u)
		out = append(out, l)
	}
	return out, rows.Err()
}

const longest = 10 * 365 * 24 * 3600 // seconds

func expiry(in *int, at string) (any, error) {
	if at != "" {
		t, err := time.Parse(time.RFC3339, at)
		if err != nil || t.Before(time.Now()) || t.After(time.Now().Add(longest*time.Second+time.Minute)) {
			return nil, fail(400, "bad_request", "expires_at must be a future RFC 3339 time, at most ten years away.")
		}
		return stamp(t), nil
	}
	if in == nil {
		return nil, nil
	}
	if *in <= 0 || *in > longest {
		return nil, fail(400, "bad_request", "expires_in must be a number of seconds, at most ten years.")
	}
	return stamp(time.Now().Add(time.Duration(*in) * time.Second)), nil
}

func (s *Store) CreateLink(doc, role, label string, in *int, at string) (*Link, error) {
	if rank[role] == 0 || role == "owner" {
		return nil, fail(400, "bad_request", "role must be view, comment or edit.")
	}
	exp, err := expiry(in, at)
	if err != nil {
		return nil, err
	}
	id := NewID()
	err = s.Write(func(t *Tx) error {
		_, e := t.Exec(`INSERT INTO links(id,doc_id,token,role,label,created,expires) VALUES(?,?,?,?,?,?,?)`, id, doc, NewSecret("exl_"), role, clip(label, 80), Now(), exp)
		return e
	})
	if err != nil {
		return nil, err
	}
	return s.link(doc, id)
}

func (s *Store) link(doc, id string) (*Link, error) {
	ls, err := s.Links(doc)
	for i := range ls {
		if ls[i].ID == id {
			return &ls[i], nil
		}
	}
	if err == nil {
		err = errNotFound
	}
	return nil, err
}

func (s *Store) RevokeLink(doc, id string) (*Link, error) {
	err := s.Write(func(t *Tx) error {
		t.Exec(`UPDATE links SET revoked=? WHERE id=? AND doc_id=? AND revoked IS NULL`, Now(), id, doc)
		t.emit(doc, "access", "link:"+id)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.link(doc, id)
}

type Token struct {
	Agent      string  `json:"agent_id"`
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	Role       string  `json:"role"`
	Collection *string `json:"collection_id"`
	Secret     string  `json:"token,omitempty"`
	Created    string  `json:"created_at"`
	Expires    *string `json:"expires_at"`
	Revoked    *string `json:"revoked_at"`
	Used       *string `json:"last_used_at"`
}

func (s *Store) Tokens() ([]Token, error) {
	rows, err := s.db.Query(`SELECT id,name,role,collection_id,created,expires,revoked,used,agent FROM tokens JOIN agent_keys ON token=id ORDER BY created DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Token{}
	for rows.Next() {
		var k Token
		var c, e, r, u sql.NullString
		if err := rows.Scan(&k.ID, &k.Name, &k.Role, &c, &k.Created, &e, &r, &u, &k.Agent); err != nil {
			return nil, err
		}
		k.Collection, k.Expires, k.Revoked, k.Used = ptr(c), ptr(e), ptr(r), ptr(u)
		out = append(out, k)
	}
	return out, rows.Err()
}

func (s *Store) CreateToken(name, role, agent string, collection *string, in *int, at string) (*Token, error) {
	if rank[role] == 0 || role == "owner" || strings.TrimSpace(name) == "" {
		return nil, fail(400, "bad_request", "A token needs a name and a role of view, comment or edit.")
	}
	exp, err := expiry(in, at)
	if err != nil {
		return nil, err
	}
	id, secret := NewID(), NewSecret("exp_")
	var col any
	if collection != nil {
		col = null(*collection)
	}
	err = s.Write(func(t *Tx) error {
		var n int
		if t.QueryRow(`SELECT count(*) FROM collections WHERE id=?`, col).Scan(&n); col != nil && n == 0 {
			return fail(400, "bad_request", "That collection does not exist.")
		}
		_, e := t.Exec(`INSERT INTO tokens(id,hash,name,role,collection_id,created,expires) VALUES(?,?,?,?,?,?,?)`, id, Hash(secret), clip(name, 60), role, col, Now(), exp)
		if e != nil {
			return e
		}
		return linkCredential(t.Tx, id, clip(name, 60), agent)
	})
	if err != nil {
		return nil, err
	}
	k, err := s.token(id)
	if err == nil {
		k.Secret = secret
	}
	return k, err
}

func (s *Store) token(id string) (*Token, error) {
	ts, err := s.Tokens()
	for i := range ts {
		if ts[i].ID == id {
			return &ts[i], nil
		}
	}
	if err == nil {
		err = errNotFound
	}
	return nil, err
}

func (s *Store) RevokeToken(id string) (*Token, error) {
	err := s.Write(func(t *Tx) error {
		t.Exec(`UPDATE tokens SET revoked=? WHERE id=? AND revoked IS NULL`, Now(), id)
		t.emit("", "access", "token:"+id)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.token(id)
}

// --- people ---

const sessionLife = 30 * 24 * time.Hour

func (s *Store) SignIn(sub, email, name string, owner bool) (string, error) {
	secret := NewSecret("exs_")
	return secret, s.Write(func(t *Tx) error {
		if _, err := t.Exec(`INSERT INTO users VALUES(?,?,?,?,?,?) ON CONFLICT(sub) DO UPDATE SET email=excluded.email,name=excluded.name,owner=excluded.owner`, NewID(), sub, email, name, owner, Now()); err != nil {
			return err
		}
		t.Exec(`DELETE FROM sessions WHERE expires<?`, Now())
		_, err := t.Exec(`INSERT INTO sessions SELECT ?,id,?,? FROM users WHERE sub=?`, Hash(secret), Now(), stamp(time.Now().Add(sessionLife)), sub)
		return err
	})
}

func (s *Store) Session(secret string) (*Principal, error) { return s.SessionByHash(Hash(secret)) }

func (s *Store) SessionByHash(hash string) (*Principal, error) {
	var id, name string
	var owner bool
	err := s.db.QueryRow(`SELECT u.id,u.name,u.owner FROM sessions s JOIN users u ON u.id=s.user_id WHERE s.hash=? AND s.expires>?`, hash, Now()).Scan(&id, &name, &owner)
	if err != nil {
		return nil, errAuth
	}
	if owner {
		p := OwnerPrincipal(name)
		p.Sess = hash
		return p, nil
	}
	return &Principal{Kind: "user", ID: "user:" + id, Name: name}, nil
}

func (s *Store) SignOut(secret string) error {
	return s.Write(func(t *Tx) error { _, e := t.Exec(`DELETE FROM sessions WHERE hash=?`, Hash(secret)); return e })
}

// Reach rebuilds the principal behind a stored grant with the limits it has now.
func (s *Store) Reach(id, doc string) (*Principal, error) {
	p := &Principal{ID: id, Role: "comment", Doc: doc}
	if k, ok := strings.CutPrefix(id, "token:"); ok {
		var col sql.NullString
		if err := s.db.QueryRow(`SELECT collection_id FROM tokens WHERE id=?`, k).Scan(&col); err != nil {
			return nil, errAuth
		}
		p.Collection = col.String
	}
	return p, s.Require(p, doc, "view")
}

// --- retries of whole requests ---

// Replay is what a request answered the first time.
type Replay struct {
	Status int
	Type   string
	Body   []byte
}

const remember = 7 * 24 * time.Hour

// Begin notes that a request is about to run. It returns the first answer when the request already ran.
func (s *Store) Begin(who, route, key, body string) (out *Replay, err error) {
	err = s.Write(func(t *Tx) error {
		t.Exec(`DELETE FROM requests WHERE created<?`, stamp(time.Now().Add(-remember)))
		var was string
		var sealed []byte
		switch e := t.QueryRow(`SELECT body,answer FROM requests WHERE who=? AND route=? AND key=?`, who, route, Hash(key)).Scan(&was, &sealed); {
		case errors.Is(e, sql.ErrNoRows):
			_, e = t.Exec(`INSERT INTO requests VALUES(?,?,?,?,NULL,?)`, who, route, Hash(key), body, Now())
			return e
		case e != nil:
			return e
		case was != body:
			return fail(409, "idempotency_mismatch", "This Idempotency-Key was already used for a different request.")
		case sealed == nil:
			return fail(409, "outcome_unknown", "The server stopped while handling this request, so it may or may not have been carried out. Look at the current state, then send it again with a new key if it is still needed.")
		}
		b, e := seal(who, key, sealed, false)
		if e == nil {
			out = &Replay{}
			e = json.Unmarshal(b, out)
		}
		return e
	})
	return
}

// End keeps the answer, or forgets the request when it changed nothing. Answers can hold new secrets, so they are
// encrypted with the caller's key, of which only a hash is stored.
func (s *Store) End(who, route, key string, r *Replay) error {
	return s.Write(func(t *Tx) error {
		if r == nil {
			_, err := t.Exec(`DELETE FROM requests WHERE who=? AND route=? AND key=?`, who, route, Hash(key))
			return err
		}
		b, err := seal(who, key, []byte(js(r)), true)
		if err == nil {
			_, err = t.Exec(`UPDATE requests SET answer=? WHERE who=? AND route=? AND key=?`, b, who, route, Hash(key))
		}
		return err
	})
}

func seal(who, key string, b []byte, lock bool) ([]byte, error) {
	k := sha256.Sum256([]byte("exemplar answer\x00" + who + "\x00" + key))
	c, err := aes.NewCipher(k[:])
	if err != nil {
		return nil, err
	}
	g, err := cipher.NewGCM(c)
	if err != nil {
		return nil, err
	}
	if lock {
		n := make([]byte, g.NonceSize())
		rand.Read(n)
		return g.Seal(n, n, b, nil), nil
	}
	if len(b) < g.NonceSize() {
		return nil, errors.New("short answer")
	}
	return g.Open(nil, b[:g.NonceSize()], b[g.NonceSize():], nil)
}

// Once runs fn at most once per caller, route and key, and replays the stored result after that.
func Once[T any](t *Tx, p *Principal, route, key string, body any, fn func() (T, error)) (out T, replayed bool, err error) {
	if key == "" {
		out, err = fn()
		return
	}
	h := Hash(js(body))
	var prev, resp string
	switch e := t.QueryRow(`SELECT body,response FROM idem WHERE who=? AND route=? AND key=?`, p.Key(), route, key).Scan(&prev, &resp); e {
	case nil:
		if prev != h {
			err = fail(409, "idempotency_mismatch", "This Idempotency-Key was already used for a different request.")
			return
		}
		return out, true, json.Unmarshal([]byte(resp), &out)
	case sql.ErrNoRows:
	default:
		err = e
		return
	}
	if out, err = fn(); err != nil {
		return
	}
	_, err = t.Exec(`INSERT INTO idem VALUES(?,?,?,?,?,?)`, p.Key(), route, key, h, js(out), Now())
	return
}

// NewCode makes a one-time sign-in code that lasts ten minutes.
func (s *Store) NewCode() (string, error) {
	c := NewSecret("")
	return c, s.Write(func(t *Tx) error {
		_, err := t.Exec(`INSERT INTO meta VALUES(?,?)`, "code:"+Hash(c), stamp(time.Now().Add(10*time.Minute)))
		return err
	})
}

func (s *Store) UseCode(c string) (ok bool) {
	s.Write(func(t *Tx) error {
		var exp string
		ok = t.QueryRow(`SELECT v FROM meta WHERE k=?`, "code:"+Hash(c)).Scan(&exp) == nil && exp > Now()
		_, err := t.Exec(`DELETE FROM meta WHERE k=? OR k LIKE 'code:%' AND v<?`, "code:"+Hash(c), Now())
		return err
	})
	return
}
