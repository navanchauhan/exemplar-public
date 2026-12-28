// Package store holds every document, revision, file, review and grant in one SQLite database.
package store

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE IF NOT EXISTS meta(k TEXT PRIMARY KEY, v TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS users(id TEXT PRIMARY KEY, sub TEXT UNIQUE NOT NULL, email TEXT NOT NULL, name TEXT NOT NULL, owner INTEGER NOT NULL, created TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS sessions(hash TEXT PRIMARY KEY, user_id TEXT NOT NULL, created TEXT NOT NULL, expires TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS collections(id TEXT PRIMARY KEY, name TEXT NOT NULL, source TEXT, created TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS docs(id TEXT PRIMARY KEY, collection_id TEXT, parent_id TEXT, title TEXT NOT NULL, text TEXT NOT NULL, version INTEGER NOT NULL,
  created TEXT NOT NULL, updated TEXT NOT NULL, deleted TEXT, source TEXT UNIQUE, source_hash TEXT);
CREATE TABLE IF NOT EXISTS updates(doc_id TEXT NOT NULL, version INTEGER NOT NULL, changes TEXT NOT NULL, files TEXT, author TEXT NOT NULL, author_key TEXT NOT NULL,
  client_id TEXT NOT NULL, kind TEXT NOT NULL, note TEXT NOT NULL, created TEXT NOT NULL, PRIMARY KEY(doc_id, version)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS snapshots(doc_id TEXT NOT NULL, version INTEGER NOT NULL, text TEXT NOT NULL, PRIMARY KEY(doc_id, version)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS blobs(sha TEXT PRIMARY KEY, data BLOB NOT NULL);
CREATE TABLE IF NOT EXISTS file_versions(doc_id TEXT NOT NULL, path TEXT NOT NULL, version INTEGER NOT NULL, sha TEXT, size INTEGER NOT NULL, mime TEXT NOT NULL, PRIMARY KEY(doc_id, path, version)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS anchors(id TEXT PRIMARY KEY, doc_id TEXT NOT NULL, base INTEGER NOT NULL, quote TEXT NOT NULL, prefix TEXT NOT NULL, suffix TEXT NOT NULL,
  a INTEGER, b INTEGER, status TEXT NOT NULL, last TEXT NOT NULL, a0 INTEGER NOT NULL, b0 INTEGER NOT NULL, candidates INTEGER NOT NULL DEFAULT 0,
  lost INTEGER NOT NULL DEFAULT 0, la INTEGER NOT NULL DEFAULT 0, lb INTEGER NOT NULL DEFAULT 0, path TEXT NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS anchors_doc ON anchors(doc_id);
CREATE TABLE IF NOT EXISTS reviews(id TEXT PRIMARY KEY, doc_id TEXT NOT NULL, author TEXT NOT NULL, author_key TEXT NOT NULL, base INTEGER NOT NULL, summary TEXT NOT NULL, ignored TEXT, created TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS threads(id TEXT PRIMARY KEY, doc_id TEXT NOT NULL, review_id TEXT, kind TEXT NOT NULL, anchor_id TEXT, base INTEGER NOT NULL, author TEXT NOT NULL, author_key TEXT NOT NULL,
  resolved TEXT, resolved_by TEXT, created TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS comments(id TEXT PRIMARY KEY, thread_id TEXT NOT NULL, author TEXT NOT NULL, author_key TEXT NOT NULL, body TEXT NOT NULL, created TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS attachments(id TEXT PRIMARY KEY, comment_id TEXT NOT NULL, pos INTEGER NOT NULL, name TEXT NOT NULL, mime TEXT NOT NULL, size INTEGER NOT NULL, sha TEXT NOT NULL, guest INTEGER NOT NULL, UNIQUE(comment_id,pos));
CREATE TABLE IF NOT EXISTS proposals(id TEXT PRIMARY KEY, doc_id TEXT NOT NULL, review_id TEXT, base INTEGER NOT NULL, summary TEXT NOT NULL, edits TEXT NOT NULL, files TEXT NOT NULL,
  status TEXT NOT NULL, author TEXT NOT NULL, author_key TEXT NOT NULL, created TEXT NOT NULL, decided_by TEXT, applied INTEGER);
CREATE TABLE IF NOT EXISTS decisions(n INTEGER PRIMARY KEY AUTOINCREMENT, doc_id TEXT NOT NULL, type TEXT NOT NULL, ref TEXT NOT NULL, actor TEXT NOT NULL, created TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS links(id TEXT PRIMARY KEY, doc_id TEXT NOT NULL, token TEXT UNIQUE NOT NULL, role TEXT NOT NULL, label TEXT NOT NULL, created TEXT NOT NULL, expires TEXT, revoked TEXT, used TEXT);
CREATE TABLE IF NOT EXISTS tokens(id TEXT PRIMARY KEY, hash TEXT UNIQUE NOT NULL, name TEXT NOT NULL, role TEXT NOT NULL, collection_id TEXT, created TEXT NOT NULL, expires TEXT, revoked TEXT, used TEXT);
CREATE TABLE IF NOT EXISTS idem(who TEXT NOT NULL, route TEXT NOT NULL, key TEXT NOT NULL, body TEXT NOT NULL, response TEXT NOT NULL, created TEXT NOT NULL, PRIMARY KEY(who, route, key)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS requests(who TEXT NOT NULL, route TEXT NOT NULL, key TEXT NOT NULL, body TEXT NOT NULL, answer BLOB, created TEXT NOT NULL, PRIMARY KEY(who, route, key)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS pages(doc_id TEXT PRIMARY KEY, slug TEXT UNIQUE NOT NULL, audience TEXT NOT NULL, version INTEGER, caps TEXT NOT NULL, created TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS page_views(doc_id TEXT NOT NULL, day TEXT NOT NULL, visitor TEXT NOT NULL, n INTEGER NOT NULL, PRIMARY KEY(doc_id, day, visitor)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS page_data(doc_id TEXT NOT NULL, path TEXT NOT NULL, data TEXT NOT NULL, writer TEXT NOT NULL, updated TEXT NOT NULL, PRIMARY KEY(doc_id, path)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS page_assets(id TEXT PRIMARY KEY, doc_id TEXT NOT NULL, sha TEXT NOT NULL, size INTEGER NOT NULL, mime TEXT NOT NULL, name TEXT NOT NULL, created TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS connectors(id TEXT PRIMARY KEY, name TEXT UNIQUE NOT NULL, url TEXT NOT NULL, headers TEXT NOT NULL, tools TEXT NOT NULL, created TEXT NOT NULL);
CREATE VIRTUAL TABLE IF NOT EXISTS fts USING fts5(id UNINDEXED, title, body, tokenize='unicode61 remove_diacritics 2');
`

type Store struct {
	db    *sql.DB
	rd    *sql.DB    // deferred transactions, for consistent multi-query reads
	mu    sync.Mutex // one writer at a time; readers use WAL snapshots
	dirty map[string]bool
	dmu   sync.Mutex
	// Notify is called after commit with everything a listener may care about.
	Notify func(Event)
}

type Event struct {
	Doc  string
	Kind string // update, feedback, access
	Data any
}

// Err is a refusal with a stable code.
type Err struct {
	Status  int
	Code    string
	Message string
	Details map[string]any
}

func (e *Err) Error() string { return e.Message }

func fail(status int, code, format string, a ...any) *Err {
	return &Err{status, code, fmt.Sprintf(format, a...), nil}
}
func (e *Err) with(k string, v any) *Err {
	if e.Details == nil {
		e.Details = map[string]any{}
	}
	e.Details[k] = v
	return e
}

var (
	errNotFound = fail(404, "not_found", "Not found, or this access does not reach it.")
)

func dsn(path, lock string) string {
	q := url.Values{"_pragma": {"journal_mode(WAL)", "synchronous(FULL)", "busy_timeout(10000)", "foreign_keys(ON)"}, "_txlock": {lock}}
	return "file:" + (&url.URL{Path: path}).EscapedPath() + "?" + q.Encode()
}

// Older releases did not keep where a lost passage stood. Where it was first is the nearest thing known.
const oldAnchors = `UPDATE anchors SET lost=base+1,la=a0,lb=b0 WHERE a IS NULL AND lost=0`

// migrate brings a database written by an earlier release up to date.
func migrate(db *sql.DB) error {
	have := func(col string) (n int) {
		db.QueryRow(`SELECT count(*) FROM pragma_table_info('anchors') WHERE name=?`, col).Scan(&n)
		return n
	}
	if have("path") == 0 {
		if _, err := db.Exec(`ALTER TABLE anchors ADD COLUMN path TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	if have("lost") > 0 {
		return nil
	}
	t, err := db.Begin()
	if err != nil {
		return err
	}
	defer t.Rollback()
	for _, q := range []string{
		`ALTER TABLE anchors ADD COLUMN lost INTEGER NOT NULL DEFAULT 0`, `ALTER TABLE anchors ADD COLUMN la INTEGER NOT NULL DEFAULT 0`, `ALTER TABLE anchors ADD COLUMN lb INTEGER NOT NULL DEFAULT 0`,
		oldAnchors,
	} {
		if _, err := t.Exec(q); err != nil {
			return err
		}
	}
	return t.Commit()
}

func within(db *sql.DB, fn func(*sql.Tx) error) error {
	t, err := db.Begin()
	if err != nil {
		return err
	}
	defer t.Rollback()
	if err := fn(t); err != nil {
		return err
	}
	return t.Commit()
}

func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", dsn(filepath.Join(dir, "exemplar.db"), "immediate"))
	if err != nil {
		return nil, err
	}
	rd, err := sql.Open("sqlite", dsn(filepath.Join(dir, "exemplar.db"), "deferred"))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(8)
	if _, err = db.Exec(schema + profileSchema + activitySchema + projectSchema + collectionSchema + liveSchema + orderSchema + oauthSchema + deliverySchema); err != nil {
		return nil, err
	}
	if err = upgradeAgents(db); err != nil {
		return nil, err
	}
	if err = migrate(db); err != nil {
		return nil, err
	}
	if err = within(db, unify); err != nil {
		return nil, err
	}
	if _, err = db.Exec(`INSERT OR IGNORE INTO meta VALUES('schema','1')`); err != nil {
		return nil, err
	}
	s := &Store{db: db, rd: rd, dirty: map[string]bool{}, Notify: func(Event) {}}
	// Anything edited since the last index write is re-indexed on the next search.
	rows, err := db.Query(`SELECT id FROM docs`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		rows.Scan(&id)
		s.dirty[id] = true
	}
	return s, rows.Err()
}

func (s *Store) Close() error {
	s.rd.Close()
	s.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	return s.db.Close()
}

// Empty reports whether the store has never held a document, link or token.
func (s *Store) Empty() (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT (SELECT count(*) FROM docs)+(SELECT count(*) FROM collections)+(SELECT count(*) FROM tokens)+(SELECT count(*) FROM users)+(SELECT count(*) FROM projects)+(SELECT count(*) FROM agents)`).Scan(&n)
	return n == 0, err
}

// Tx is a write transaction that announces its events only once committed.
type Tx struct {
	*sql.Tx
	s      *Store
	events []Event
	fault  error
}

func (t *Tx) emit(doc, kind string, data any) { t.events = append(t.events, Event{doc, kind, data}) }

// Write runs fn in the single write transaction. Nothing is visible unless it returns nil.
func (s *Store) Write(fn func(*Tx) error) error {
	s.mu.Lock()
	raw, err := s.db.Begin()
	if err != nil {
		s.mu.Unlock()
		return err
	}
	tx := &Tx{Tx: raw, s: s}
	if err = fn(tx); err == nil {
		err = tx.fault
	}
	if err != nil {
		raw.Rollback()
		s.mu.Unlock()
		return err
	}
	if err = raw.Commit(); err != nil {
		s.mu.Unlock()
		return err
	}
	// Notify before releasing the lock so listeners see versions in order.
	for _, e := range tx.events {
		s.Notify(e)
	}
	s.mu.Unlock()
	return nil
}

type querier interface {
	Query(string, ...any) (*sql.Rows, error)
	QueryRow(string, ...any) *sql.Row
}

func Now() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000Z") }

func stamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

var b32 = base32.NewEncoding("abcdefghjkmnpqrstuvwxyz023456789").WithPadding(base32.NoPadding)

func NewID() string {
	b := make([]byte, 10)
	rand.Read(b)
	return b32.EncodeToString(b)
}

func NewSecret(prefix string) string {
	b := make([]byte, 25)
	rand.Read(b)
	return prefix + b32.EncodeToString(b)
}

func Hash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func SHA(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func null(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func ptr(n sql.NullString) *string {
	if !n.Valid {
		return nil
	}
	return &n.String
}

func js(v any) string { b, _ := json.Marshal(v); return string(b) }

func noRows(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return errNotFound
	}
	return err
}

// Meta reads or creates a persistent secret or setting.
func (s *Store) Meta(k string, create func() string) (string, error) {
	var v string
	err := s.db.QueryRow(`SELECT v FROM meta WHERE k=?`, k).Scan(&v)
	if err == nil || create == nil {
		return v, noRows(err)
	}
	v = create()
	return v, s.Write(func(t *Tx) error { _, e := t.Exec(`INSERT INTO meta VALUES(?,?)`, k, v); return e })
}

func clip(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > n {
		return strings.TrimSpace(string(r[:n-1])) + "…"
	}
	return string(r)
}
