package store

import (
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// The durable order never contains the lease. Dropping the separate leases
// table during a restore preserves the story without reviving a worker.
const orderSchema = `
CREATE TABLE IF NOT EXISTS orders(id TEXT PRIMARY KEY,doc TEXT NOT NULL,project TEXT NOT NULL,assignee TEXT NOT NULL,content TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS orders_project ON orders(project,doc);
CREATE INDEX IF NOT EXISTS orders_profile ON orders(assignee);
CREATE TABLE IF NOT EXISTS leases(id TEXT PRIMARY KEY REFERENCES orders(id),secret TEXT NOT NULL,actor TEXT NOT NULL,until_at TEXT NOT NULL,session TEXT NOT NULL);
`

type OrderInput struct {
	Doc          string   `json:"doc_id"`
	Project      string   `json:"project_id,omitempty"`
	Pin          string   `json:"project_pin,omitempty"`
	Thread       string   `json:"thread_id,omitempty"`
	Base         int      `json:"base_version"`
	Goal         string   `json:"goal"`
	Acceptance   string   `json:"acceptance"`
	Assignee     string   `json:"assignee"`
	Run          string   `json:"session_id,omitempty"`
	Scope        []string `json:"scope"`
	Dependencies []string `json:"dependencies"`
}
type OrderEvent struct {
	Action   string `json:"action"`
	Actor    Actor  `json:"actor"`
	At       string `json:"at"`
	Note     string `json:"note"`
	Base     int    `json:"base_version"`
	Pin      string `json:"project_pin,omitempty"`
	Assignee string `json:"assignee"`
	Run      string `json:"session_id,omitempty"`
	Report   string `json:"report_id,omitempty"`
	Proposal string `json:"proposal_id,omitempty"`
}
type OrderReceipt struct {
	ID       string `json:"id"`
	At       string `json:"at"`
	Author   Actor  `json:"author"`
	Note     string `json:"note"`
	Base     int    `json:"base_version"`
	Pin      string `json:"project_pin,omitempty"`
	Report   string `json:"report_id,omitempty"`
	Proposal string `json:"proposal_id,omitempty"`
	Verdict  string `json:"verdict"`
}
type Order struct {
	OrderInput
	ID       string        `json:"id"`
	Created  string        `json:"created_at"`
	Sequence int           `json:"sequence"`
	History  []OrderEvent  `json:"history"`
	Status   string        `json:"status"`
	State    string        `json:"state"`
	Report   string        `json:"report_id,omitempty"`
	Proposal string        `json:"proposal_id,omitempty"`
	Receipt  *OrderReceipt `json:"receipt,omitempty"`
	Holder   *Actor        `json:"holder,omitempty"`
	Until    string        `json:"lease_until,omitempty"`
	secret   string
	session  string
}
type Claim struct {
	Order *Order `json:"order"`
	Lease string `json:"lease"`
}
type OrderAction struct {
	Action   string `json:"action" jsonschema:"With your claim: renew, progress, block, release or submit. The author only: reissue or verify."`
	Lease    string `json:"lease,omitempty" jsonschema:"The private lease claim_order gave you. Needed for every action with your claim."`
	Note     string `json:"note,omitempty" jsonschema:"Needed except for renew. For block, your question. For submit, what you did and how you checked it. For reissue, the author's answer or reason."`
	Seconds  int    `json:"seconds,omitempty" jsonschema:"For renew: 1 to 300, or 300 when left out"`
	Report   string `json:"report_id,omitempty" jsonschema:"For submit on a project order: the id check_project returned for this exact draft or proposal"`
	Proposal string `json:"proposal_id,omitempty" jsonschema:"For submit: your own pending proposal, made on the order's version and only within its scope"`
	Assignee string `json:"assignee,omitempty"`
	Run      string `json:"session_id,omitempty"`
	Base     int    `json:"base_version,omitempty" jsonschema:"For reissue: the document's current version"`
	Pin      string `json:"project_pin,omitempty" jsonschema:"For reissue: the project's current pin"`
	Sequence int    `json:"expected_sequence,omitempty" jsonschema:"For reissue and verify: the order's sequence as last read"`
}
type OrderFilter struct {
	Doc     string `json:"doc_id,omitempty"`
	Project string `json:"project_id,omitempty"`
	Thread  string `json:"thread_id,omitempty"`
	In      string `json:"-"` // a collection: its own orders and those of documents filed there
}

func conflictOrder(msg string) error { return fail(409, "order_conflict", "%s", msg) }
func badOrder(msg string) error      { return fail(400, "bad_order", "%s", msg) }
func (o *Order) readAccess(q querier, p *Principal) error {
	if err := mailboxAccess(q, p); err != nil {
		return err
	}
	if p.Role != "owner" && p.Handle != o.Assignee {
		return errNotFound
	}
	if err := require(q, p, o.Doc, "comment"); err != nil {
		return err
	}
	if o.Project == "" || p.Role == "owner" {
		return nil
	}
	current, err := loadProject(q, p, o.Project, 0)
	if err != nil {
		return err
	}
	if !slices.Contains(current.Documents, o.Doc) {
		return errNotFound
	}
	seen := map[string]bool{current.Pin: true}
	for _, ev := range o.History {
		if seen[ev.Pin] {
			continue
		}
		var rev int
		if err := q.QueryRow(`SELECT revision FROM projects WHERE id=? AND json_extract(content,'$.pin')=?`, o.Project, ev.Pin).Scan(&rev); err != nil {
			return noRows(err)
		}
		if _, err := loadProject(q, p, o.Project, rev); err != nil {
			return err
		}
		seen[ev.Pin] = true
	}
	return nil
}

func (o *Order) pinsMatch(q querier) (bool, error) {
	var version int
	err := q.QueryRow(`SELECT version FROM docs WHERE id=? AND deleted IS NULL`, o.Doc).Scan(&version)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil || version != o.Base {
		return false, err
	}
	if o.Project == "" {
		return o.Pin == "", nil
	}
	var raw string
	if err := q.QueryRow(`SELECT content FROM projects WHERE id=? ORDER BY revision DESC LIMIT 1`, o.Project).Scan(&raw); err != nil {
		return false, noRows(err)
	}
	var v Project
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return false, err
	}
	return v.Pin == o.Pin && slices.Contains(v.Documents, o.Doc), nil
}
func (o *Order) validateTarget(q querier) error {
	o.Assignee = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(o.Assignee), "@"))
	matches, err := o.pinsMatch(q)
	if err != nil {
		return err
	}
	if !matches {
		return conflictOrder("The document or brief changed. Review the current version first.")
	}
	if o.Assignee == "owner" && o.Run == "" {
		return nil
	}
	if !handleOK.MatchString(o.Assignee) {
		return badOrder("Choose a connected agent or the author.")
	}
	// Require one live credential that can read the complete assignment.
	rows, err := q.Query(`SELECT t.id,a.id,t.role,coalesce(t.collection_id,'') FROM agents a JOIN agent_keys k ON k.agent=a.id JOIN tokens t ON t.id=k.token
     WHERE a.handle=? AND a.disabled=0 AND t.revoked IS NULL AND (t.expires IS NULL OR t.expires>?) AND t.role IN ('comment','edit')
       AND (?='' OR EXISTS(SELECT 1 FROM agent_runs r WHERE r.id=? AND r.token=t.id))`, o.Assignee, Now(), o.Run, o.Run)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		p := Principal{Handle: o.Assignee}
		if err := rows.Scan(&p.ID, &p.Agent, &p.Role, &p.Collection); err != nil {
			return err
		}
		p.ID = "token:" + p.ID
		if err := o.readAccess(q, &p); err == nil {
			return nil
		} else if !isMissing(err) {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return badOrder("The assignee needs an active credential with review access to this work.")
}
func (o *Order) dependenciesReady(q querier) (bool, error) {
	ready := true
	seen := map[string]bool{}
	for _, id := range o.Dependencies {
		if seen[id] {
			return false, badOrder("Duplicate dependency.")
		}
		seen[id] = true
		var status string
		err := q.QueryRow(`SELECT json_extract(content,'$.status') FROM orders WHERE id=? AND doc=? AND project=?`, id, o.Doc, o.Project).Scan(&status)
		if err == sql.ErrNoRows {
			return false, badOrder("Choose earlier orders on this document in this project.")
		}
		if err != nil {
			return false, err
		}
		if status != "VERIFIED" {
			ready = false
		}
	}
	return ready, nil
}
func (o *Order) refresh(q querier) error {
	o.Holder, o.Until, o.secret, o.session = nil, "", "", ""
	if o.Receipt != nil {
		o.State, o.Status = "verified", "VERIFIED"
		return nil
	}
	ok, err := o.pinsMatch(q)
	if err != nil {
		return err
	}
	if !ok {
		o.Status, o.State = "STALE", "stale"
		return nil
	}
	if o.Status == "BLOCKED" || o.State == "review" {
		return nil
	}
	o.Status, o.State = "OPEN", "ready"
	ready, err := o.dependenciesReady(q)
	if err != nil {
		return err
	}
	if !ready {
		o.State = "waiting"
		return nil
	}
	var secret, raw, until, sess string
	err = q.QueryRow(`SELECT secret,actor,until_at,session FROM leases WHERE id=? AND until_at>?`, o.ID, Now()).Scan(&secret, &raw, &until, &sess)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	var a Actor
	if err := json.Unmarshal([]byte(raw), &a); err != nil {
		return err
	}
	p := Principal{ID: a.ID, Agent: a.Agent, Handle: a.Handle, Sess: sess, Role: "owner"}
	if a.ID != "owner" {
		if !strings.HasPrefix(a.ID, "token:") {
			return nil
		}
		err = q.QueryRow(`SELECT role,coalesce(collection_id,'') FROM tokens WHERE id=? AND revoked IS NULL AND (expires IS NULL OR expires>?)`, strings.TrimPrefix(a.ID, "token:"), Now()).Scan(&p.Role, &p.Collection)
		if err == sql.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
	}
	if err := o.readAccess(q, &p); err != nil {
		if e, ok := err.(*Err); ok && (e.Status == 401 || e.Status == 403 || e.Status == 404) {
			return nil
		}
		return err
	}
	o.Holder, o.Until, o.secret, o.session = &a, until, secret, sess
	o.State = "claimed"
	return nil
}
func loadOrder(q querier, p *Principal, id string) (*Order, error) {
	var raw string
	if err := q.QueryRow(`SELECT content FROM orders WHERE id=?`, id).Scan(&raw); err != nil {
		return nil, noRows(err)
	}
	var o Order
	if err := json.Unmarshal([]byte(raw), &o); err != nil {
		return nil, err
	}
	if err := o.readAccess(q, p); err != nil {
		return nil, err
	}
	if err := o.refresh(q); err != nil {
		return nil, err
	}
	return &o, nil
}
func (s *Store) Order(p *Principal, id string) (*Order, error) {
	t, err := s.rd.Begin()
	if err != nil {
		return nil, err
	}
	defer t.Rollback()
	return loadOrder(t, p, id)
}
func (s *Store) Orders(p *Principal, f OrderFilter) ([]Order, error) {
	q, err := s.rd.Begin()
	if err != nil {
		return nil, err
	}
	defer q.Rollback()
	return orders(q, p, f)
}
func orders(q querier, p *Principal, f OrderFilter) ([]Order, error) {
	if err := mailboxAccess(q, p); err != nil {
		return nil, err
	}
	rows, err := q.Query(`SELECT id FROM orders WHERE (? OR assignee=?) AND (?='' OR doc=?) AND (?='' OR project=?)
 AND (?='' OR project=? OR doc IN (SELECT id FROM docs WHERE collection_id=?)) ORDER BY rowid DESC`, p.Role == "owner", p.Handle, f.Doc, f.Doc, f.Project, f.Project, f.In, f.In, f.In)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Order{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		o, err := loadOrder(q, p, id)
		if isMissing(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if f.Thread == "" || o.Thread == f.Thread {
			out = append(out, *o)
		}
	}
	return out, rows.Err()
}
func (o *Order) save(t *Tx, p *Principal, action, note string) error {
	o.History = append(o.History, OrderEvent{action, p.Actor(), Now(), note, o.Base, o.Pin, o.Assignee, o.Run, o.Report, o.Proposal})
	o.Sequence = len(o.History)
	// Keep the activity body generic. Discussion notes are private to the assignment.
	target := "@" + o.Assignee
	if o.Run != "" {
		target += "/" + o.Run
	}
	if action != "renew" {
		t.activity(p, o.Doc, o.ID, "order."+action, "Work order · "+action+" "+target, "")
	}
	saved := *o
	saved.Holder, saved.Until = nil, ""
	_, err := t.Exec(`INSERT INTO orders VALUES(?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET assignee=excluded.assignee, content=excluded.content`, o.ID, o.Doc, o.Project, o.Assignee, js(saved))
	return err
}
func (s *Store) IssueOrder(p *Principal, in OrderInput) (*Order, error) {
	if p.Role != "owner" {
		return nil, errNotFound
	}
	o := &Order{OrderInput: in, ID: NewID(), Created: Now(), Status: "OPEN", State: "ready"}
	o.Goal, o.Acceptance = strings.TrimSpace(o.Goal), strings.TrimSpace(o.Acceptance)
	if o.Goal == "" || o.Acceptance == "" || o.Scope == nil || o.Doc == "" || o.Base < 1 || len(o.Scope) > 100 || len(o.Dependencies) > 100 || len(js(in)) > 65536 {
		return nil, badOrder("Provide a document, version, goal, acceptance instructions and allowed targets.")
	}
	if o.Dependencies == nil {
		o.Dependencies = []string{}
	}
	for i, name := range o.Scope {
		clean, err := CleanPath(name)
		if (name != "draft" && (err != nil || clean != name)) || slices.Contains(o.Scope[:i], name) {
			return nil, badOrder("Use draft or unique attachment paths as targets.")
		}
	}
	err := s.Write(func(t *Tx) error {
		if err := mailboxAccess(t, p); err != nil {
			return err
		}
		if err := o.validateTarget(t); err != nil {
			return err
		}
		if o.Thread != "" {
			var n int
			if err := t.QueryRow(`SELECT count(*) FROM threads WHERE doc_id=? AND id=?`, o.Doc, o.Thread).Scan(&n); err != nil {
				return err
			}
			if n != 1 {
				return errNotFound
			}
		}
		if err := o.refresh(t); err != nil {
			return err
		}
		return o.save(t, p, "issue", "")
	})
	return o, err
}

func duration(seconds int) (time.Duration, error) {
	if seconds == 0 {
		seconds = 300
	}
	if seconds < 1 || seconds > 300 {
		return 0, badOrder("Claim for 1 to 300 seconds.")
	}
	return time.Duration(seconds) * time.Second, nil
}
func (s *Store) ClaimOrder(p *Principal, id string, seconds int) (*Claim, error) {
	d, err := duration(seconds)
	if err != nil {
		return nil, err
	}
	out := &Claim{Lease: NewSecret("lease_")}
	err = s.Write(func(t *Tx) error {
		o, err := loadOrder(t, p, id)
		if err != nil {
			return err
		}
		if o.State != "ready" {
			return conflictOrder("Only ready work can be claimed. Read the current order.")
		}
		if o.Assignee != p.Identity().Handle || (o.Run != "" && p.Run != o.Run) {
			return fail(403, "forbidden", "This order is assigned to another agent or session.")
		}
		a := p.Actor()
		o.Holder, o.Until, o.State = &a, stamp(time.Now().Add(d)), "claimed"
		if _, err = t.Exec(`INSERT OR REPLACE INTO leases VALUES(?,?,?,?,?)`, id, Hash(out.Lease), js(a), o.Until, p.Sess); err != nil {
			return err
		}
		out.Order = o
		return o.save(t, p, "claim", "")
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
func (o *Order) checkResult(t *Tx) (string, error) {
	if o.Proposal != "" {
		pr, err := t.s.proposal(t, o.Doc, o.Proposal)
		if err != nil {
			return "", err
		}
		var actor Actor
		if err := json.Unmarshal(pr.Author, &actor); err != nil {
			return "", err
		}
		match := actor.Handle == o.Assignee && actor.Agent != "" || actor.ID == "owner" && o.Assignee == "owner"
		if !match || pr.Status != "pending" || pr.Base != o.Base || (len(pr.Edits) > 0 && !slices.Contains(o.Scope, "draft")) {
			return "", conflictOrder("Choose the assignee's pending proposal within the order's version and scope.")
		}
		for _, f := range pr.Files {
			if !slices.Contains(o.Scope, f.Path) || f.Stale {
				return "", conflictOrder("This proposal changes an outdated or unassigned file.")
			}
		}
	}
	if o.Project == "" {
		if o.Report != "" {
			return "", badOrder("Reports belong to a project.")
		}
		return "REVIEW", nil
	}
	var raw string
	err := t.QueryRow(`SELECT content FROM reports WHERE id=? AND project=? AND doc=?`, o.Report, o.Project, o.Doc).Scan(&raw)
	if err == sql.ErrNoRows {
		return "", conflictOrder("Run the project checks on this result first.")
	}
	if err != nil {
		return "", err
	}
	var r Report
	if err = json.Unmarshal([]byte(raw), &r); err != nil {
		return "", err
	}
	if r.Pin != o.Pin || r.Proposal != o.Proposal || r.Version != o.Base || (r.Verdict != "PASS" && r.Verdict != "REVIEW") {
		return "", conflictOrder("The check report failed or doesn't cover this exact result.")
	}
	return r.Verdict, nil
}
func (o *Order) authorUpdate(t *Tx, p *Principal, in OrderAction) error {
	if p.Role != "owner" {
		return fail(403, "forbidden", "Only the author can make this decision.")
	}
	if in.Sequence != o.Sequence || o.Receipt != nil {
		return conflictOrder("Read the latest order before making this decision.")
	}
	if in.Action == "verify" {
		if o.State != "review" {
			return conflictOrder("Only a submitted, current result can be verified.")
		}
		verdict, err := o.checkResult(t)
		if err != nil {
			return err
		}
		o.Receipt = &OrderReceipt{NewID(), Now(), p.Actor(), in.Note, o.Base, o.Pin, o.Report, o.Proposal, verdict}
		o.State, o.Status = "verified", "VERIFIED"
		return nil
	}
	if in.Assignee != "" {
		o.Assignee, o.Run = in.Assignee, in.Run
	}
	o.Base, o.Pin = in.Base, in.Pin
	o.Report, o.Proposal, o.State, o.Status = "", "", "ready", "OPEN"
	if err := o.validateTarget(t); err != nil {
		return err
	}
	if _, err := t.Exec(`DELETE FROM leases WHERE id=?`, o.ID); err != nil {
		return err
	}
	return o.refresh(t)
}
func (o *Order) workerUpdate(t *Tx, p *Principal, in OrderAction) error {
	if o.State != "claimed" || o.Holder == nil || p.ID != o.Holder.ID || p.Run != o.Holder.Run || p.Sess != o.session || o.Until <= Now() || subtle.ConstantTimeCompare([]byte(Hash(in.Lease)), []byte(o.secret)) != 1 {
		return conflictOrder("This claim is no longer valid here. Read the current order.")
	}
	switch in.Action {
	case "renew":
		d, err := duration(in.Seconds)
		if err != nil {
			return err
		}
		o.Until = stamp(time.Now().Add(d))
		_, err = t.Exec(`UPDATE leases SET until_at=? WHERE id=?`, o.Until, o.ID)
		return err
	case "progress":
		return nil
	case "release":
		o.State = "ready"
	case "block":
		o.State, o.Status = "blocked", "BLOCKED"
	case "submit":
		o.Proposal, o.Report = in.Proposal, in.Report
		if _, err := o.checkResult(t); err != nil {
			return err
		}
		o.State = "review"
	default:
		return badOrder("Unknown action.")
	}
	if o.Until <= Now() {
		return conflictOrder("The claim expired before completion.")
	}
	o.Holder, o.Until = nil, ""
	_, err := t.Exec(`DELETE FROM leases WHERE id=?`, o.ID)
	return err
}
func (s *Store) UpdateOrder(p *Principal, id string, in OrderAction) (*Order, error) {
	in.Note = strings.TrimSpace(in.Note)
	if (in.Action != "renew" && in.Note == "") || len(in.Note) > 16384 {
		return nil, badOrder("Provide a concise note.")
	}
	if strings.Contains(in.Note, "lease_") {
		return nil, badOrder("Keep private claims out of notes.")
	}
	var o *Order
	err := s.Write(func(t *Tx) error {
		var err error
		if o, err = loadOrder(t, p, id); err != nil {
			return err
		}
		switch in.Action {
		case "verify", "reissue":
			err = o.authorUpdate(t, p, in)
		case "renew", "progress", "block", "submit", "release":
			err = o.workerUpdate(t, p, in)
		default:
			return badOrder("Unknown action.")
		}
		if err != nil {
			return err
		}
		return o.save(t, p, in.Action, in.Note)
	})
	return o, err
}
