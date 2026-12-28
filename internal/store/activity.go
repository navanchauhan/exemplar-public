package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
)

const activitySchema = `
CREATE TABLE IF NOT EXISTS activity(n INTEGER PRIMARY KEY AUTOINCREMENT, id TEXT NOT NULL UNIQUE, doc TEXT NOT NULL, ref TEXT NOT NULL, kind TEXT NOT NULL, actor TEXT NOT NULL, summary TEXT NOT NULL, created TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS activity_doc ON activity(doc,n);
CREATE INDEX IF NOT EXISTS activity_ref ON activity(ref,n);
CREATE TABLE IF NOT EXISTS mail(who TEXT NOT NULL, doc TEXT NOT NULL, ref TEXT NOT NULL, last INTEGER NOT NULL, seen INTEGER NOT NULL, following INTEGER NOT NULL, snooze TEXT NOT NULL, reason TEXT NOT NULL, dest TEXT NOT NULL, PRIMARY KEY(who,doc,ref));
CREATE INDEX IF NOT EXISTS mail_threads ON mail(doc,ref,following);
`

type Activity struct {
	ID      string `json:"id"`
	Cursor  string `json:"cursor"`
	Doc     string `json:"doc_id"`
	Project string `json:"project_id,omitempty"`
	Title   string `json:"title"`
	Ref     string `json:"ref"`
	Kind    string `json:"kind"`
	Actor   Actor  `json:"actor"`
	Summary string `json:"summary"`
	Created string `json:"created_at"`
	Target  string `json:"session_id,omitempty"`
	Thread  string `json:"thread_id,omitempty"`
}
type Mail struct {
	Event     Activity `json:"event"`
	Unread    bool     `json:"unread"`
	Following bool     `json:"following"`
	Snoozed   string   `json:"snoozed_until,omitempty"`
	Reason    string   `json:"reason"`
}
type MailList struct {
	Items  []Mail `json:"items"`
	Cursor string `json:"cursor"`
}
type MailAction struct {
	Action string `json:"action"`
	Cursor string `json:"cursor,omitempty"`
	Until  string `json:"until,omitempty"`
}
type ChangeList struct {
	Events []Activity `json:"events"`
	Cursor string     `json:"cursor"`
	More   bool       `json:"more"`
}

var address = regexp.MustCompile(`(?i)(?:^|[^\pL\pN_@.])@([a-z0-9][a-z0-9-]*)(?:/([a-z0-9-]+))?`)

// Save the signal with the change. A failed delivery to the inbox aborts
// the transaction, so a successful retry cannot leave two notifications.
func (t *Tx) activity(p *Principal, doc, ref, kind, summary, messageID string) {
	if t.fault != nil {
		return
	}
	t.fault = t.publish(p, doc, ref, kind, summary, messageID)
}
func (t *Tx) publish(p *Principal, doc, ref, kind, summary, messageID string) error {
	if messageID == "" {
		messageID = NewID()
	}
	r, err := t.Exec(`INSERT INTO activity(id,doc,ref,kind,actor,summary,created) VALUES(?,?,?,?,?,?,?)`, messageID, doc, ref, kind, js(p.Actor()), clip(summary, 280), Now())
	if err != nil {
		return err
	}
	n, err := r.LastInsertId()
	if err != nil || kind == "revision" {
		return err
	}
	self := p.Mailbox()
	if self != "" {
		_, err = t.Exec(`INSERT INTO mail VALUES(?,?,?,0,?,1,'','participating','')
    ON CONFLICT(who,doc,ref) DO UPDATE SET following=1,seen=excluded.seen`, self, doc, ref, n)
		if err != nil {
			return err
		}
	}
	_, err = t.Exec(`UPDATE mail SET last=?,reason='following',dest='' WHERE doc=? AND ref=? AND following=1 AND who<>?`, n, doc, ref, self)
	if err != nil {
		return err
	}
	put := func(who, reason, run string) error {
		if who == self {
			return nil
		}
		_, err := t.Exec(`INSERT INTO mail VALUES(?,?,?,?,0,1,'',?,?)
   ON CONFLICT(who,doc,ref) DO UPDATE SET last=excluded.last,reason=excluded.reason,dest=excluded.dest,following=1`, who, doc, ref, n, reason, run)
		return err
	}
	if self != "owner" {
		var follow int
		err = t.QueryRow(`SELECT following FROM mail WHERE who='owner' AND doc=? AND ref=?`, doc, ref).Scan(&follow)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		if err == sql.ErrNoRows || follow != 0 {
			if err = put("owner", "feedback", ""); err != nil {
				return err
			}
		}
	}
	named := address.FindAllStringSubmatch(summary, -1)
	var members []string
	if len(named) > 0 {
		if members, err = membersOf(t, doc); err != nil {
			return err
		}
	}
	for _, m := range named {
		var who string
		if strings.EqualFold(m[1], "owner") {
			who = "owner"
		} else {
			// Only deliver to profiles already allowed to read this discussion.
			err := t.QueryRow(`SELECT a.id FROM agents a JOIN agent_keys k ON k.agent=a.id JOIN tokens g ON g.id=k.token
      WHERE json_array_length(?1)>0 AND a.handle=?2 AND a.disabled=0 AND g.revoked IS NULL AND (g.expires IS NULL OR g.expires>?3) AND g.role IN ('edit','comment')
      AND NOT EXISTS (SELECT 1 FROM json_each(?1) j LEFT JOIN docs d ON d.id=j.value WHERE d.id IS NULL OR g.collection_id IS NOT NULL AND g.collection_id IS NOT d.collection_id)
      AND (?4='' OR EXISTS (SELECT 1 FROM agent_runs r WHERE r.token=g.id AND r.id=?4)) LIMIT 1`, js(members), m[1], Now(), m[2]).Scan(&who)
			if err == sql.ErrNoRows {
				continue
			}
			if err != nil {
				return err
			}
		}
		if err = put(who, "mention", m[2]); err != nil {
			return err
		}
	}
	_, err = t.Exec(`INSERT INTO event_targets SELECT ?,who,dest FROM mail WHERE doc=? AND ref=? AND last=? AND who<>? AND who<>'owner' AND snooze<=?`, n, doc, ref, n, self, Now())
	return err
}

func mailboxAccess(q querier, p *Principal) error {
	if p.Mailbox() == "" || !Allows(p.Role, "comment") || p.Doc != "" {
		return fail(403, "forbidden", "Use a personal agent with review access, or sign in as author.")
	}
	if p.Sess != "" {
		var n int
		if err := q.QueryRow(`SELECT count(*) FROM sessions WHERE hash=? AND expires>?`, p.Sess, Now()).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return errAuth
		}
	}
	return alive(q, p)
}

const activityFields = `a.id,a.doc,coalesce((SELECT title FROM docs WHERE id=a.doc),''),a.ref,a.kind,a.actor,a.summary,a.created`

// Rows of a project pass here and are judged one by one by sight.
const scopedActivity = ` FROM activity a JOIN (SELECT 1) ON (a.doc GLOB 'project:*' OR EXISTS (SELECT 1 FROM docs d WHERE d.id=a.doc AND d.deleted IS NULL AND (?='' OR d.collection_id=?))) `

type activityActor Actor

func (a *activityActor) Scan(v any) error { return json.Unmarshal([]byte(fmt.Sprint(v)), a) }
func (a *Activity) fields() []any {
	return []any{&a.ID, &a.Doc, &a.Title, &a.Ref, &a.Kind, (*activityActor)(&a.Actor), &a.Summary, &a.Created}
}
func (a *Activity) finish() {
	a.Cursor = a.ID
	if a.Kind != "revision" && !strings.HasPrefix(a.Kind, "review.") && !strings.HasPrefix(a.Kind, "order.") {
		a.Thread = a.Ref
	}
}

// sight decides which activity the caller may see. It remembers projects for one read, since a brief can be long.
type sight struct {
	q     querier
	p     *Principal
	names map[string]*string
}

func (v *sight) sees(doc, kind, ref string) (title string, ok bool, err error) {
	if id, in := strings.CutPrefix(doc, projectPlace); in {
		name, known := v.names[id]
		if !known {
			x, err := loadProject(v.q, v.p, id, 0)
			if err != nil && !isMissing(err) {
				return "", false, err
			}
			if err == nil {
				name = &x.Name
			}
			if v.names == nil {
				v.names = map[string]*string{}
			}
			v.names[id] = name
		}
		if name == nil {
			return "", false, nil
		}
		return *name, true, nil
	}
	if !strings.HasPrefix(kind, "order.") || v.p.Role == "owner" {
		return "", true, nil
	}
	_, err = loadOrder(v.q, v.p, ref)
	if isMissing(err) {
		return "", false, nil
	}
	return "", err == nil, err
}

// admit finishes a row for its reader, or reports that it is not theirs to see.
func (v *sight) admit(a *Activity) (bool, error) {
	title, ok, err := v.sees(a.Doc, a.Kind, a.Ref)
	if !ok || err != nil {
		return false, err
	}
	if id, in := strings.CutPrefix(a.Doc, projectPlace); in {
		a.Doc, a.Project, a.Title = "", id, title
	}
	a.finish()
	return true, nil
}
func seek(q querier, p *Principal, id string) (int64, error) {
	if id == "" || id == "start" {
		return 0, nil
	}
	var n int64
	var doc, kind, ref string
	if err := q.QueryRow(`SELECT a.n,a.doc,a.kind,a.ref`+scopedActivity+` WHERE a.id=?`, p.Collection, p.Collection, id).Scan(&n, &doc, &kind, &ref); err != nil {
		if err != sql.ErrNoRows {
			return 0, err
		}
		return 0, fail(400, "invalid_cursor", "This cursor is unavailable. Read the inbox again.")
	}
	_, ok, err := (&sight{q: q, p: p}).sees(doc, kind, ref)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, fail(400, "invalid_cursor", "Read the inbox again.")
	}
	return n, nil
}

func (s *Store) Changes(p *Principal, after string, at Place, thread string) (*ChangeList, error) {
	q, err := s.rd.Begin()
	if err != nil {
		return nil, err
	}
	defer q.Rollback()
	if err = mailboxAccess(q, p); err != nil {
		return nil, err
	}
	if at != (Place{}) {
		if err = enter(q, p, at); err != nil {
			return nil, err
		}
	}
	doc, see := at.key(), &sight{q: q, p: p}
	n, err := seek(q, p, after)
	if err != nil {
		return nil, err
	}
	if after == "" {
		after = "start"
	}
	out := &ChangeList{Events: []Activity{}, Cursor: after}
	rows, err := q.Query(`SELECT `+activityFields+scopedActivity+`WHERE a.n>? AND (?='' OR a.doc=?) AND (?='' OR a.ref=?) ORDER BY a.n`, p.Collection, p.Collection, n, doc, doc, thread, thread)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a Activity
		if err = rows.Scan(a.fields()...); err != nil {
			return nil, err
		}
		if ok, err := see.admit(&a); err != nil {
			return nil, err
		} else if !ok {
			continue
		}
		if len(out.Events) == 100 {
			out.More = true
			break
		}
		out.Events = append(out.Events, a)
		out.Cursor = a.Cursor
	}
	return out, rows.Err()
}

func listMail(q querier, p *Principal, unread, snoozed bool, ref string) (*MailList, error) {
	if err := mailboxAccess(q, p); err != nil {
		return nil, err
	}
	out := &MailList{Items: []Mail{}, Cursor: "start"}
	see := &sight{q: q, p: p}
	cursors, err := q.Query(`SELECT a.id,a.doc,a.kind,a.ref`+scopedActivity+` ORDER BY a.n DESC`, p.Collection, p.Collection)
	if err != nil {
		return nil, err
	}
	defer cursors.Close()
	for cursors.Next() {
		var id, doc, kind, ref string
		if err := cursors.Scan(&id, &doc, &kind, &ref); err != nil {
			return nil, err
		}
		if _, ok, err := see.sees(doc, kind, ref); err != nil {
			return nil, err
		} else if ok {
			out.Cursor = id
			break
		}
	}
	if err := cursors.Err(); err != nil {
		return nil, err
	}
	cursors.Close()
	rows, err := q.Query(`SELECT `+activityFields+`,m.last>m.seen,m.following,m.snooze,m.reason,m.dest`+scopedActivity+`JOIN mail m ON m.last=a.n AND a.ref=m.ref AND m.doc=a.doc
 WHERE m.who=? AND (?='' OR m.ref=?) AND (?=0 OR m.last>m.seen) AND (?<>'' OR (m.snooze>?)=?) ORDER BY m.last DESC`, p.Collection, p.Collection, p.Mailbox(), ref, ref, unread, ref, Now(), snoozed)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var m Mail
		if err = rows.Scan(append(m.Event.fields(), &m.Unread, &m.Following, &m.Snoozed, &m.Reason, &m.Event.Target)...); err != nil {
			return nil, err
		}
		if ok, err := see.admit(&m.Event); err != nil {
			return nil, err
		} else if !ok {
			continue
		}
		if m.Snoozed < Now() {
			m.Snoozed = ""
		}
		out.Items = append(out.Items, m)
	}
	return out, rows.Err()
}
func (s *Store) Inbox(p *Principal, unread, snoozed bool) (*MailList, error) {
	q, err := s.rd.Begin()
	if err != nil {
		return nil, err
	}
	defer q.Rollback()
	return listMail(q, p, unread, snoozed, "")
}

func (s *Store) SetMail(p *Principal, ref string, in MailAction) (*Mail, error) {
	var m Mail
	err := s.Write(func(t *Tx) error {
		if ref == "" {
			return errNotFound
		}
		l, err := listMail(t, p, false, false, ref)
		if err != nil {
			return err
		}
		if len(l.Items) == 0 {
			if in.Action != "follow" {
				return errNotFound
			}
			var doc string
			var n int
			err = t.QueryRow(`SELECT a.doc,a.n`+scopedActivity+`WHERE a.ref=? AND a.kind<>'revision' ORDER BY a.n DESC LIMIT 1`, p.Collection, p.Collection, ref).Scan(&doc, &n)
			if err != nil {
				return noRows(err)
			}
			if err = enter(t, p, placeOf(doc)); err != nil {
				return err
			}
			_, err = t.Exec(`INSERT INTO mail VALUES(?,?,?,?,?,1,'','following','') ON CONFLICT(who,doc,ref) DO UPDATE SET last=excluded.last,following=1,seen=excluded.seen`, p.Mailbox(), doc, ref, n, n)
			if err != nil {
				return err
			}
		} else {
			old := l.Items[0]
			var expr string
			var value any
			switch in.Action {
			case "read":
				cur := in.Cursor
				if cur == "" {
					cur = old.Event.Cursor
				}
				n, err := seek(t, p, cur)
				if err != nil {
					return err
				}
				expr, value = "seen=max(seen,min(last,?))", n
			case "unread":
				expr, value = "seen=?", 0
			case "follow", "unfollow":
				expr, value = "following=?", in.Action == "follow"
			case "snooze":
				at, err := time.Parse(time.RFC3339, in.Until)
				if err != nil || !at.After(time.Now()) {
					return fail(400, "bad_request", "Choose a time in the future.")
				}
				expr, value = "snooze=?", stamp(at)
			case "unsnooze":
				expr, value = "snooze=?", ""
			default:
				return fail(400, "bad_request", "Unknown inbox action.")
			}
			_, err = t.Exec(`UPDATE mail SET `+expr+` WHERE who=? AND doc=? AND ref=?`, value, p.Mailbox(), Place{old.Event.Doc, old.Event.Project}.key(), ref)
			if err != nil {
				return err
			}
		}
		l, err = listMail(t, p, false, false, ref)
		if err != nil {
			return err
		}
		if len(l.Items) == 0 {
			return errNotFound
		}
		m = l.Items[0]
		return nil
	})
	return &m, err
}

type Detail struct {
	Doc      string    `json:"doc_id"`
	Project  string    `json:"project_id,omitempty"`
	Version  int       `json:"version"`
	Latest   string    `json:"latest"`
	Thread   *Thread   `json:"thread,omitempty"`
	Proposal *Proposal `json:"proposal,omitempty"`
	Review   *Review   `json:"review,omitempty"`
}

func (s *Store) Discussion(p *Principal, doc, id string) (*Detail, error) {
	if err := s.Require(p, doc, "comment"); err != nil {
		return nil, err
	}
	f, err := s.Feedback(p, doc)
	if err != nil {
		return nil, err
	}
	out := &Detail{Doc: doc, Version: f.Version, Latest: id}
	var review *string
	for _, v := range f.Threads {
		if v.ID == id {
			out.Thread = &v
			review = v.Review
			if n := len(v.Comments); n > 0 {
				out.Latest = v.Comments[n-1].ID
			}
		}
	}
	for _, v := range f.Proposals {
		if v.ID == id {
			out.Proposal = &v
			review = v.Review
		}
	}
	for _, v := range f.Reviews {
		if v.ID == id || review != nil && *review == v.ID {
			out.Review = &v
		}
	}
	if out.Thread == nil && out.Proposal == nil && out.Review == nil {
		return nil, errNotFound
	}
	return out, nil
}

// A cached PUT response can contain the text of a discussion.
func (s *Store) CheckMailRef(p *Principal, ref string) error {
	if err := mailboxAccess(s.db, p); err != nil {
		return err
	}
	var doc string
	if err := s.db.QueryRow(`SELECT a.doc`+scopedActivity+`WHERE a.ref=? AND a.kind<>'revision' LIMIT 1`, p.Collection, p.Collection, ref).Scan(&doc); err != nil {
		return noRows(err)
	}
	if at := placeOf(doc); at.Project != "" {
		return enter(s.db, p, at)
	}
	return nil
}
