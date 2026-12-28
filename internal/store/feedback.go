package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/navanchauhan/exemplar-public/internal/change"
)

// --- anchors ---

type Anchor struct {
	Status     string `json:"status"`
	Quote      string `json:"quote"`
	Prefix     string `json:"prefix"`
	Suffix     string `json:"suffix"`
	From       *int   `json:"from"`
	To         *int   `json:"to"`
	Current    string `json:"current"`
	Candidates int    `json:"candidates,omitempty"`
	id         string
	base       int
	lost       int // the version that no longer held it, and where it stood before that
	la, lb     int
	path       string // places it was cut from before, as version:position,
	a0, b0     int    // where it sat in the base revision
}

const context = 32

func addAnchor(t *Tx, doc string, version int, text change.Text, a, b int) (string, error) {
	id := NewID()
	_, err := t.Exec(`INSERT INTO anchors(id,doc_id,base,quote,prefix,suffix,a,b,status,last,a0,b0) VALUES(?,?,?,?,?,?,?,?,'attached',?,?,?)`,
		id, doc, version, text.Slice(a, b), text.Slice(max(0, a-context), a), text.Slice(b, min(len(text), b+context)), a, b, text.Slice(a, b), a, b)
	return id, err
}

func readAnchors(q querier, doc, only string) (map[string]*Anchor, error) {
	rows, err := q.Query(`SELECT id,base,quote,prefix,suffix,a,b,status,last,candidates,lost,la,lb,a0,b0,path FROM anchors WHERE doc_id=? AND (?='' OR id=?)`, doc, only, only)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]*Anchor{}
	for rows.Next() {
		a := &Anchor{}
		var f, t sql.NullInt64
		if err := rows.Scan(&a.id, &a.base, &a.Quote, &a.Prefix, &a.Suffix, &f, &t, &a.Status, &a.Current, &a.Candidates, &a.lost, &a.la, &a.lb, &a.a0, &a.b0, &a.path); err != nil {
			return nil, err
		}
		if f.Valid && t.Valid {
			x, y := int(f.Int64), int(t.Int64)
			a.From, a.To = &x, &y
		}
		out[a.id] = a
	}
	return out, rows.Err()
}

// moveAnchors carries every anchor over one committed change and says honestly what became of it. An editor says exactly
// what it did. A whole rewritten text does not, so there look-alikes are told apart by their surroundings.
func (s *Store) moveAnchors(t *Tx, doc string, v int, old, text change.Text, edits []change.Edit, kind string) (changed bool, err error) {
	if len(edits) == 0 {
		return false, nil
	}
	as, err := readAnchors(t, doc, "")
	if err != nil || len(as) == 0 {
		return false, err
	}
	var fresh []span // what this change inserted
	shift := 0
	for _, e := range edits {
		n := change.Len(e.Ins)
		if n > 0 {
			fresh = append(fresh, span{e.From + shift, e.From + shift + n})
		}
		shift += n - (e.To - e.From)
	}
	var was, now *lines
	whole := kind == "api" || kind == "revert" || kind == "import"
	full := text.String()
	for _, a := range as {
		before := *a
		placed := a.From != nil
		if placed {
			f, to, touched, ok := change.MapRange(*a.From, *a.To, edits)
			here := old.Slice(*a.From, *a.To)
			key := change.FromString(here)
			judged := false
			if whole && strings.TrimSpace(here) != "" {
				if was == nil {
					was, now = cutLines(old), cutLines(text)
				}
				o, n := was.find(key, *a.From), now.find(key, -1)
				if len(n) > 0 && (len(o) > 1 || len(n) > 1) {
					at := -1
					if ok && !touched {
						n = now.find(key, f)
						at = slices.Index(n, f)
					}
					i, left := pair(was.arounds(o, len(key)), now.arounds(n, len(key)), slices.Index(o, *a.From), at)
					edited := ok && touched && text.Slice(f, to) != here && kin(a.Quote, text.Slice(f, to))
					switch judged = true; {
					case i >= 0:
						if i != at {
							a.step(v)
							a.Status = "moved"
							if here != a.Quote {
								a.Status = "edited"
							}
						}
						f, to, ok, touched = n[i], n[i]+len(key), true, false
					case edited: // every look-alike is someone else's; the words at this place changed
						judged = false
					default:
						a.lose(v)
						if ok = false; left > 0 {
							a.Status, a.Candidates = "ambiguous", left
						}
					}
				}
			}
			if ok && touched {
				words := text.Slice(f, to)
				if ok = kin(a.Quote, words); ok {
					a.Current = words
					if words != a.Quote {
						a.Status = "edited"
					} else if a.Status == "edited" {
						a.Status = "attached"
					}
				}
			}
			if ok {
				a.From, a.To = &f, &to
			} else if !judged {
				a.lose(v)
			}
			placed = ok || judged
		}
		if !placed && (len(fresh) > 0 || a.Status == "ambiguous") {
			if err := s.relocate(t, doc, v, a, text, full, fresh, whole); err != nil {
				return false, err
			}
		}
		if a.Status == before.Status && a.Current == before.Current && a.Candidates == before.Candidates && eq(a.From, before.From) && eq(a.To, before.To) {
			continue
		}
		changed = true
		if _, err := t.Exec(`UPDATE anchors SET a=?,b=?,status=?,last=?,candidates=?,lost=?,la=?,lb=?,path=? WHERE id=?`, a.From, a.To, a.Status, a.Current, a.Candidates, a.lost, a.la, a.lb, a.path, a.id); err != nil {
			return false, err
		}
	}
	return changed, nil
}

// step remembers that version v moved the passage in a way the edit alone does not show, so its own old place is not
// later taken for a look-alike's.
func (a *Anchor) step(v int) { a.path += fmt.Sprintf("%d:%d,", v, *a.From) }

// lose records that version v no longer holds the passage, and where it stood just before.
func (a *Anchor) lose(v int) {
	a.lost, a.la, a.lb = v, *a.From, *a.To
	a.step(v)
	a.From, a.To, a.Status, a.Candidates = nil, nil, "detached", 0
}

func eq(a, b *int) bool { return a == b || a != nil && b != nil && *a == *b }

// kin reports whether what is left is still recognisably the quoted passage.
func kin(quote, now string) bool {
	if now == quote {
		return true
	}
	if strings.TrimSpace(now) == "" {
		return false
	}
	q, n := []rune(quote), []rune(now)
	i, j := 0, 0
	for i < len(q) && i < len(n) && q[i] == n[i] {
		i++
	}
	for j < len(q)-i && j < len(n)-i && q[len(q)-1-j] == n[len(n)-1-j] {
		j++
	}
	if 2*(i+j) >= len(q) {
		return true
	}
	have := map[string]int{}
	for _, w := range strings.Fields(strings.ToLower(now)) {
		have[w]++
	}
	words, hit := strings.Fields(strings.ToLower(quote)), 0
	for _, w := range words {
		if have[w] > 0 {
			have[w]--
			hit++
		}
	}
	return len(words) > 0 && 3*hit >= len(words)
}

type span struct{ a, b int }

// insertedSince replays history to find which characters of the current text are newer than base.
func insertedSince(q querier, doc string, base, v int) ([]span, error) {
	was, err := textAt(q, doc, base)
	if err != nil {
		return nil, err
	}
	n := change.Len(was)
	ups, err := updatesBetween(q, doc, base, v)
	if err != nil {
		return nil, err
	}
	var spans []span
	for _, u := range ups {
		edits, err := change.Parse(u.Changes, n)
		if err != nil {
			return nil, err
		}
		var next []span
		for _, s := range spans {
			// Text typed inside a new span keeps it in two halves plus the new insertion.
			a := s.a
			for _, e := range edits {
				if e.From >= s.b || e.To < a {
					continue
				}
				if e.From > a {
					next = append(next, span{change.MapPos(a, edits, true), change.MapPos(e.From, edits, false)})
				}
				a = max(a, e.To)
			}
			if a < s.b {
				next = append(next, span{change.MapPos(a, edits, true), change.MapPos(s.b, edits, false)})
			}
		}
		shift := 0
		for _, e := range edits {
			k := change.Len(e.Ins)
			if k > 0 {
				next = append(next, span{e.From + shift, e.From + shift + k})
			}
			shift += k - (e.To - e.From)
		}
		n += shift
		spans = next
	}
	return spans, nil
}

// relocate looks for a lost passage among text inserted in the version that lost it or later. It is only asked when a
// change brings such text, or takes some of it away, so editing near a look-alike never turns it into a candidate.
func (s *Store) relocate(t *Tx, doc string, v int, a *Anchor, text change.Text, full string, fresh []span, whole bool) error {
	words := a.Quote
	if !strings.Contains(full, words) {
		words = a.Current
	}
	was := a.Status
	a.Status, a.Candidates = "detached", 0
	if words == "" || !strings.Contains(full, words) {
		return nil
	}
	key := change.FromString(words)
	now := cutLines(text)
	at := now.find(key, -1)
	covered := func(p int, in []span) bool {
		n := 0
		for _, s := range in {
			n += max(0, min(s.b, p+len(key))-max(s.a, p))
		}
		return 2*n >= len(key)
	}
	if was != "ambiguous" && !slices.ContainsFunc(at, func(p int) bool {
		return slices.ContainsFunc(fresh, func(s span) bool { return s.a < p+len(key) && s.b > p })
	}) {
		return nil
	}
	born, err := insertedSince(t, doc, a.lost-1, v)
	if err != nil {
		return err
	}
	at = slices.DeleteFunc(at, func(p int) bool { return !covered(p, born) })
	if len(at) == 0 {
		return nil
	}
	mine, cut, kept, err := twins(t, doc, a, key, v)
	if err != nil {
		return err
	}
	there := now.arounds(at, len(key))
	i := 0
	if len(at) > 1 {
		if i = mine.best(there, nil); i < 0 {
			a.Status, a.Candidates = "ambiguous", len(at)
			return nil
		}
	}
	q := there[i]
	up, down := mine.beside(q, false)
	if whole && len(cut)+len(kept) > 0 && (mine.kinship(q) < 6 || mine.pre+mine.post+mine.parent == "" && up+down == 0) {
		return nil // a rewritten text with look-alikes about: only the same words in the same surroundings will do
	}
	for _, x := range cut { // it may be the pasted look-alike instead
		if !q.beats(mine, x) {
			return nil
		}
	}
	for _, x := range kept { // or a copy of one that never left
		if q.beats(x, mine) {
			return nil
		}
	}
	if len(key) < 8 || len(strings.Fields(words)) < 2 { // too short to know by its words alone
		if !(mine.pre != "" && mine.pre == q.pre || mine.post != "" && mine.post == q.post) && !(mine.line(q) == 2 && up+down > 0) {
			return nil
		}
	}
	f, to := at[i], at[i]+len(key)
	a.From, a.To, a.Status, a.Current = &f, &to, "moved", words
	if words != a.Quote {
		a.Status = "edited"
	}
	return nil
}

// twins describes the surroundings of the lost passage itself, of every look-alike that was cut since the feedback was
// made, and of those still standing when it was lost.
func twins(q querier, doc string, a *Anchor, key change.Text, v int) (mine setting, cut, kept []setting, err error) {
	from := min(a.base, a.lost-1)
	str, err := textAt(q, doc, from)
	if err != nil {
		return mine, nil, nil, err
	}
	ups, err := updatesBetween(q, doc, from, v)
	if err != nil {
		return mine, nil, nil, err
	}
	text := change.FromString(str)
	for _, u := range ups {
		edits, err := change.Parse(u.Changes, len(text))
		if err != nil {
			return mine, nil, nil, err
		}
		own := -1
		if u.Version == a.lost {
			own = a.la
		}
		var l *lines
		if own >= 0 {
			l = cutLines(text)
			mine = l.around(a.la, a.lb)
		}
		var at []int
		if own >= 0 {
			at = l.find(key, -1)
		} else { // only what this change touches can be cut by it
			for _, e := range edits {
				if e.To > e.From {
					lo, hi := max(0, e.From-len(key)), min(len(text), e.To+len(key))
					for _, p := range (&lines{text: text[lo:hi]}).find(key, -1) {
						at = append(at, lo+p)
					}
				}
			}
		}
		for _, p := range at {
			if own >= 0 && p < a.lb && p+len(key) > a.la || strings.Contains(","+a.path, fmt.Sprintf(",%d:%d,", u.Version, p)) {
				continue
			}
			if l == nil {
				l = cutLines(text)
			}
			if _, _, touched, ok := change.MapRange(p, p+len(key), edits); !ok || touched {
				cut = append(cut, l.around(p, p+len(key)))
			} else if own >= 0 {
				kept = append(kept, l.around(p, p+len(key)))
			}
		}
		text = change.Apply(text, edits)
	}
	return mine, cut, kept, nil
}

// --- submissions ---

type Quote struct {
	Quote      string `json:"quote"`
	Prefix     string `json:"prefix"`
	Suffix     string `json:"suffix"`
	Occurrence int    `json:"occurrence"`
	From       *int   `json:"from"`
	To         *int   `json:"to"`
}

// find resolves a quote in the revision its author read. More than one match is refused, never guessed.
// dangling says a passage was described without being quoted.
func (q Quote) dangling() bool {
	return q.Quote == "" && q.From == nil && (q.Prefix != "" || q.Suffix != "" || q.Occurrence > 0)
}

func (q Quote) find(text change.Text, where string) (int, int, error) {
	if q.From != nil && q.To != nil {
		if *q.From < 0 || *q.To > len(text) || *q.From >= *q.To {
			return 0, 0, fail(422, "bad_range", "%s: the range is outside the document.", where)
		}
		if text.Splits(*q.From) || text.Splits(*q.To) {
			return 0, 0, fail(422, "bad_range", "%s: the range splits a character.", where)
		}
		if q.Quote != "" && text.Slice(*q.From, *q.To) != q.Quote {
			return 0, 0, fail(422, "quote_mismatch", "%s: the range does not contain the quoted text.", where)
		}
		return *q.From, *q.To, nil
	}
	if q.Quote == "" {
		return 0, 0, fail(422, "quote_not_found", "%s: prefix, suffix and occurrence need a quote to go with.", where).with("where", where)
	}
	quote, full := change.Clean(q.Quote), text.String()
	var hits []int
	for off := 0; quote != ""; {
		i := strings.Index(full[off:], quote)
		if i < 0 {
			break
		}
		at := off + i
		if strings.HasSuffix(full[:at], q.Prefix) && strings.HasPrefix(full[at+len(quote):], q.Suffix) {
			hits = append(hits, at)
		}
		off = at + 1
		for off < len(full) && full[off]&0xC0 == 0x80 {
			off++
		}
	}
	if len(hits) == 0 {
		return 0, 0, fail(422, "quote_not_found", "%s: %q is not in the version you named. Quote the Markdown exactly.", where, clip(q.Quote, 80)).with("where", where)
	}
	k := 0
	if q.Occurrence > 0 {
		k = q.Occurrence - 1
	} else if len(hits) > 1 {
		return 0, 0, fail(422, "ambiguous_quote", "%s: %q appears %d times. Add prefix, suffix or occurrence.", where, clip(q.Quote, 80), len(hits)).with("where", where).with("matches", len(hits))
	}
	if k >= len(hits) {
		return 0, 0, fail(422, "quote_not_found", "%s: there are only %d occurrences.", where, len(hits))
	}
	a := change.Len(full[:hits[k]])
	return a, a + change.Len(quote), nil
}

type EditIn struct {
	Quote
	Replace string `json:"replace"`
}

type ProposalIn struct {
	Summary     string       `json:"summary"`
	Edits       []EditIn     `json:"edits"`
	InsertAfter string       `json:"insert_after"`
	Files       []FileChange `json:"files"`
}

type CommentIn struct {
	Quote
	Body  string   `json:"body"`
	Kind  string   `json:"kind"`
	Files []Upload `json:"-"`
}

type ReviewIn struct {
	Base      int          `json:"base_version"`
	Summary   string       `json:"summary"`
	Comments  []CommentIn  `json:"comments"`
	Proposals []ProposalIn `json:"proposals"`
}

// storedEdit is one text change of a proposal. After marks an insertion behind the anchor.
type storedEdit struct {
	Anchor string `json:"anchor"` // empty: append to the end
	Before string `json:"before"`
	After  string `json:"after"`
	Insert string `json:"insert,omitempty"` // "after", "before" the anchor
}

type storedFile struct {
	FileChange
	SHA  string `json:"sha,omitempty"`
	Size int    `json:"size,omitempty"`
	Base string `json:"base"` // sha at base version, "" when absent
}

func isMissing(err error) bool { e, ok := err.(*Err); return ok && e.Status == 404 }

func (s *Store) SubmitReview(p *Principal, doc string, in ReviewIn, key string) (string, bool, error) {
	type res struct{ ID string }
	var out res
	var replayed bool
	err := s.Write(func(t *Tx) (err error) {
		if err = require(t, p, doc, "comment"); err != nil {
			return
		}
		out, replayed, err = Once(t, p, "review:"+doc, key, in, func() (res, error) {
			if strings.TrimSpace(in.Summary) == "" && len(in.Comments)+len(in.Proposals) == 0 {
				return res{}, fail(400, "bad_request", "A review needs a summary, a comment or a proposal.")
			}
			if len(in.Comments)+len(in.Proposals) > 500 {
				return res{}, fail(400, "bad_request", "A review can hold up to 500 items.")
			}
			id := NewID()
			if _, err := t.Exec(`INSERT INTO reviews VALUES(?,?,?,?,?,?,NULL,?)`, id, doc, js(p.Actor()), p.Key(), in.Base, change.Clean(in.Summary), Now()); err != nil {
				return res{}, err
			}
			base, err := s.baseText(t, doc, in.Base)
			if err != nil {
				return res{}, err
			}
			for i, c := range in.Comments {
				if _, err := s.addThread(t, p, doc, id, in.Base, base, c, fmt.Sprintf("comments[%d]", i)); err != nil {
					return res{}, err
				}
			}
			for i, c := range in.Proposals {
				if err := s.addProposal(t, p, doc, id, in.Base, base, c, fmt.Sprintf("proposals[%d]", i)); err != nil {
					return res{}, err
				}
			}
			if err := s.catchUp(t, doc, in.Base); err != nil {
				return res{}, err
			}
			if in.Summary != "" {
				t.activity(p, doc, id, "review.created", in.Summary, "")
			}
			t.emit(doc, "feedback", map[string]any{"review": id})
			return res{id}, nil
		})
		return
	})
	return out.ID, replayed, err
}

func (s *Store) baseText(t *Tx, doc string, v int) (change.Text, error) {
	str, err := textAt(t, doc, v)
	if isMissing(err) {
		return nil, fail(400, "bad_request", "base_version %d does not exist. Name the version you read.", v)
	}
	return change.FromString(str), err
}

// catchUp carries anchors made against an older revision forward to the current one.
func (s *Store) catchUp(t *Tx, doc string, base int) error {
	var cur int
	t.QueryRow(`SELECT version FROM docs WHERE id=?`, doc).Scan(&cur)
	if cur == base {
		return nil
	}
	// Only the anchors just added sit at the old revision; park the rest while replaying.
	if _, err := t.Exec(`UPDATE anchors SET doc_id=doc_id||'~' WHERE doc_id=? AND id NOT IN (SELECT id FROM anchors WHERE doc_id=? AND candidates=-1)`, doc, doc); err != nil {
		return err
	}
	t.Exec(`UPDATE anchors SET candidates=0 WHERE doc_id=?`, doc)
	str, err := textAt(t, doc, base)
	if err != nil {
		return err
	}
	text := change.FromString(str)
	ups, err := updatesBetween(t, doc, base, cur)
	if err != nil {
		return err
	}
	for _, u := range ups {
		e, err := change.Parse(u.Changes, len(text))
		if err != nil {
			return err
		}
		next := change.Apply(text, e)
		if _, err := s.moveAnchors(t, doc, u.Version, text, next, e, u.Kind); err != nil {
			return err
		}
		text = next
	}
	_, err = t.Exec(`UPDATE anchors SET doc_id=? WHERE doc_id=?`, doc, doc+"~")
	return err
}

func (s *Store) anchor(t *Tx, doc string, base int, text change.Text, a, b int) (string, error) {
	id, err := addAnchor(t, doc, base, text, a, b)
	if err == nil {
		var cur int
		t.QueryRow(`SELECT version FROM docs WHERE id=?`, doc).Scan(&cur)
		if cur != base {
			_, err = t.Exec(`UPDATE anchors SET candidates=-1 WHERE id=?`, id) // marks it for catchUp
		}
	}
	return id, err
}

func (s *Store) addThread(t *Tx, p *Principal, doc, review string, base int, text change.Text, c CommentIn, where string) (string, error) {
	body := strings.TrimSpace(change.Clean(c.Body))
	if body == "" && len(c.Files) == 0 || len(body) > 100000 {
		return "", fail(400, "bad_request", "%s: a comment needs a body.", where)
	}
	kind := c.Kind
	anchored := c.Quote.Quote != "" || c.From != nil || c.dangling()
	switch {
	case kind == "" && anchored:
		kind = "comment"
	case kind == "" || kind == "comment" && !anchored:
		kind = "document"
	case kind != "comment" && kind != "question" && kind != "document":
		return "", fail(400, "bad_request", "%s: kind must be comment, question or document.", where)
	}
	var aid any
	if anchored && kind != "document" {
		a, b, err := c.find(text, where)
		if err != nil {
			return "", err
		}
		id, err := s.anchor(t, doc, base, text, a, b)
		if err != nil {
			return "", err
		}
		aid = id
	}
	id, now := NewID(), Now()
	if _, err := t.Exec(`INSERT INTO threads VALUES(?,?,?,?,?,?,?,?,NULL,NULL,?)`, id, doc, null(review), kind, aid, base, js(p.Actor()), p.Key(), now); err != nil {
		return "", err
	}
	m, err := say(t, p, doc, id, body, c.Files)
	if err == nil {
		t.activity(p, doc, id, kind, told(body, c.Files), m.ID)
	}
	return id, err
}

func (s *Store) addProposal(t *Tx, p *Principal, doc, review string, base int, text change.Text, c ProposalIn, where string) error {
	if len(c.Edits)+len(c.Files) == 0 {
		return fail(400, "bad_request", "%s: a proposal needs edits or files.", where)
	}
	var edits []storedEdit
	var spans []change.Edit
	for i, e := range c.Edits {
		w := fmt.Sprintf("%s.edits[%d]", where, i)
		rep := change.Clean(e.Replace)
		q, mode := e.Quote, ""
		if q.dangling() && c.InsertAfter == "" {
			_, _, err := q.find(text, w)
			return err
		} else if q.Quote == "" && q.From == nil {
			q, mode = Quote{Quote: c.InsertAfter}, "after"
		} else if q.From != nil && q.To != nil && *q.From == *q.To {
			// A bare caret: hold on to the words beside it.
			at := *q.From
			if at < 0 || at > len(text) {
				return fail(422, "bad_range", "%s: the position is outside the document.", w)
			}
			a, b := caretContext(text, at)
			mode = "after"
			if a == at {
				mode = "before"
			}
			q = Quote{From: &a, To: &b}
			if a == b {
				q = Quote{}
			}
		}
		if q.Quote == "" && q.From == nil {
			edits = append(edits, storedEdit{After: rep, Insert: "after"})
			spans = append(spans, change.Edit{From: len(text), To: len(text)})
			continue
		}
		a, b, err := q.find(text, w)
		if err != nil {
			return err
		}
		id, err := s.anchor(t, doc, base, text, a, b)
		if err != nil {
			return err
		}
		se := storedEdit{Anchor: id, Before: text.Slice(a, b), After: rep, Insert: mode}
		switch mode {
		case "after":
			se.Before = ""
			spans = append(spans, change.Edit{From: b, To: b})
		case "before":
			se.Before = ""
			spans = append(spans, change.Edit{From: a, To: a})
		default:
			spans = append(spans, change.Edit{From: a, To: b})
		}
		if se.Before == se.After {
			return fail(422, "no_change", "%s: the replacement is the same as the original.", w)
		}
		edits = append(edits, se)
	}
	if _, err := change.Normalize(spans, len(text)); err != nil {
		return fail(422, "overlapping_edits", "%s: two edits touch the same words.", where)
	}
	files := []storedFile{}
	at, err := filesAt(t, doc, base)
	if err != nil {
		return err
	}
	have := map[string]string{}
	for _, f := range at {
		have[f.Path] = f.SHA
	}
	seen := map[string]bool{}
	for _, f := range c.Files {
		pth, err := CleanPath(f.Path)
		if err != nil {
			return err
		}
		if seen[pth] {
			return fail(400, "bad_request", "%s: %s appears twice.", where, pth)
		}
		seen[pth] = true
		sf := storedFile{FileChange: FileChange{Path: pth, Delete: f.Delete}, Base: have[pth]}
		if f.BaseSHA != "" && f.BaseSHA != have[pth] {
			return fail(409, "stale_file", "%s: %s is not the file you read.", where, pth)
		}
		if !f.Delete {
			b, err := f.bytes()
			if err != nil {
				return err
			}
			if len(b) > MaxFile {
				return fail(413, "too_large", "%s is larger than %d MB.", pth, MaxFile>>20)
			}
			sf.SHA, sf.Size = SHA(b), len(b)
			if err := putBlob(t, sf.SHA, b); err != nil {
				return err
			}
		} else if have[pth] == "" {
			return fail(422, "no_change", "%s: %s does not exist.", where, pth)
		}
		files = append(files, sf)
	}
	if edits == nil {
		edits = []storedEdit{}
	}
	proposalID := NewID()
	_, err = t.Exec(`INSERT INTO proposals VALUES(?,?,?,?,?,?,?,'pending',?,?,?,NULL,NULL)`, proposalID, doc, null(review), base, change.Clean(c.Summary), js(edits), js(files), js(p.Actor()), p.Key(), Now())
	if err == nil {
		t.activity(p, doc, proposalID, "proposal", c.Summary, proposalID)
	}
	return err
}

func caretContext(t change.Text, at int) (int, int) {
	a := at
	for a > 0 && at-a < context && t[a-1] != '\n' {
		a--
	}
	if strings.TrimSpace(t.Slice(a, at)) != "" {
		return a, at
	}
	b := at
	for b < len(t) && b-at < context && t[b] != '\n' {
		b++
	}
	if b > at {
		return at, b
	}
	// An empty line: hold on to the previous line that has words.
	for a = at; a > 0 && strings.TrimSpace(t.Slice(a-1, a)) == ""; {
		a--
	}
	return max(0, a-context), at
}

func (s *Store) AddThread(p *Principal, doc string, base int, c CommentIn, key string) (*Thread, bool, error) {
	type res struct{ ID string }
	var out res
	var replayed bool
	files, refused := checkUploads(c.Files)
	c.Files = files
	err := s.Write(func(t *Tx) (err error) {
		if err = require(t, p, doc, "comment"); err != nil {
			return
		}
		if refused != nil {
			return refused
		}
		out, replayed, err = Once(t, p, "thread:"+doc, key, withFiles([]any{base, c}, files), func() (res, error) {
			if base == 0 {
				t.QueryRow(`SELECT version FROM docs WHERE id=?`, doc).Scan(&base)
			}
			text, err := s.baseText(t, doc, base)
			if err != nil {
				return res{}, err
			}
			id, err := s.addThread(t, p, doc, "", base, text, c, "comment")
			if err == nil {
				err = s.catchUp(t, doc, base)
			}
			t.emit(doc, "feedback", map[string]any{"thread": id})
			return res{id}, err
		})
		return
	})
	if err != nil {
		return nil, false, err
	}
	th, err := s.thread(doc, out.ID)
	return th, replayed, err
}

// Reply answers a thread. Without a place, the thread's ID has to be enough.
func (s *Store) Reply(p *Principal, at Place, thread, body, key, after string, files []Upload) (*Comment, bool, error) {
	var out Comment
	var replayed bool
	files, refused := checkUploads(files)
	err := s.Write(func(t *Tx) (err error) {
		if at == (Place{}) {
			at, err = placeOfThread(t, p, thread)
		} else {
			err = enter(t, p, at)
		}
		if err != nil {
			return
		}
		doc := at.key()
		var n int
		if t.QueryRow(`SELECT count(*) FROM threads WHERE id=? AND doc_id=?`, thread, doc).Scan(&n); n == 0 {
			// The first reply to a proposal opens its thread, which shares its id.
			r, err := t.Exec(`INSERT INTO threads(id,doc_id,review_id,kind,base,author,author_key,created) SELECT id,doc_id,review_id,'proposal',base,author,author_key,? FROM proposals WHERE id=? AND doc_id=?`, Now(), thread, doc)
			if err != nil {
				return err
			}
			if k, _ := r.RowsAffected(); k == 0 {
				return errNotFound
			}
		}
		if refused != nil {
			return refused
		}
		body = strings.TrimSpace(change.Clean(body))
		if body == "" && len(files) == 0 || len(body) > 100000 {
			return fail(400, "bad_request", "A reply needs a body.")
		}
		var fingerprint any = body
		if after != "" {
			fingerprint = []string{body, after}
		}
		out, replayed, err = Once(t, p, "reply:"+thread, key, withFiles(fingerprint, files), func() (Comment, error) {
			if after != "" {
				latest := thread
				e := t.QueryRow(`SELECT id FROM comments WHERE thread_id=? ORDER BY rowid DESC LIMIT 1`, thread).Scan(&latest)
				if e != nil && e != sql.ErrNoRows {
					return Comment{}, e
				}
				if latest != after {
					return Comment{}, fail(409, "newer_message", "Someone replied while you were writing. Read the thread again.")
				}
			}
			c, err := say(t, p, doc, thread, body, files)
			if err == nil {
				t.activity(p, doc, thread, "reply", told(body, files), c.ID)
			}
			if at.Doc != "" {
				t.emit(doc, "feedback", map[string]any{"thread": thread})
			}
			return c, err
		})
		return
	})
	return &out, replayed, err
}

func record(t *Tx, doc, typ, ref string, p *Principal) {
	t.Exec(`INSERT INTO decisions(doc_id,type,ref,actor,created) VALUES(?,?,?,?,?)`, doc, typ, ref, js(p.Actor()), Now())
	t.activity(p, doc, ref, typ, strings.ReplaceAll(typ, ".", " "), "")
	if placeOf(doc).Doc != "" {
		t.emit(doc, "feedback", map[string]any{"ref": ref})
	}
}

func (s *Store) Resolve(p *Principal, at Place, thread string, done bool) (*Thread, error) {
	doc := at.key()
	err := s.Write(func(t *Tx) error {
		if err := enter(t, p, at); err != nil {
			return err
		}
		var settled sql.NullString
		if err := t.QueryRow(`SELECT resolved FROM threads WHERE id=? AND doc_id=?`, thread, doc).Scan(&settled); err != nil {
			return noRows(err)
		}
		if settled.Valid == done {
			return nil
		}
		if done {
			t.Exec(`UPDATE threads SET resolved=?,resolved_by=? WHERE id=?`, Now(), js(p.Actor()), thread)
			record(t, doc, "thread.resolved", thread, p)
		} else {
			t.Exec(`UPDATE threads SET resolved=NULL,resolved_by=NULL WHERE id=?`, thread)
			record(t, doc, "thread.reopened", thread, p)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.thread(doc, thread)
}

func (s *Store) Ignore(p *Principal, doc, review string, on bool) (*Review, error) {
	err := s.Write(func(t *Tx) error {
		if err := require(t, p, doc, "edit"); err != nil {
			return err
		}
		var at sql.NullString
		if err := t.QueryRow(`SELECT ignored FROM reviews WHERE id=? AND doc_id=?`, review, doc).Scan(&at); err != nil {
			return noRows(err)
		}
		if at.Valid == on {
			return nil
		}
		if on {
			t.Exec(`UPDATE reviews SET ignored=? WHERE id=?`, Now(), review)
			record(t, doc, "review.ignored", review, p)
		} else {
			t.Exec(`UPDATE reviews SET ignored=NULL WHERE id=?`, review)
			record(t, doc, "review.restored", review, p)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	rs, err := s.reviews(doc)
	for i := range rs {
		if rs[i].ID == review {
			return &rs[i], nil
		}
	}
	return nil, err
}

// --- reading ---

type Comment struct {
	ID          string          `json:"id"`
	Author      json.RawMessage `json:"author"`
	Body        string          `json:"body"`
	Created     string          `json:"created_at"`
	Attachments []Attachment    `json:"attachments,omitempty"`
}

type Thread struct {
	ID       string          `json:"id"`
	Kind     string          `json:"kind"`
	Anchor   *Anchor         `json:"anchor"`
	Base     int             `json:"base_version"`
	Resolved bool            `json:"resolved"`
	By       json.RawMessage `json:"resolved_by,omitempty"`
	Comments []Comment       `json:"comments"`
	Author   json.RawMessage `json:"author"`
	Created  string          `json:"created_at"`
	Review   *string         `json:"review_id"`
}

type Review struct {
	ID      string          `json:"id"`
	Summary string          `json:"summary"`
	Author  json.RawMessage `json:"author"`
	Base    int             `json:"base_version"`
	Ignored bool            `json:"ignored"`
	Created string          `json:"created_at"`
}

type ProposalEdit struct {
	Before string  `json:"before"`
	After  string  `json:"after"`
	Insert string  `json:"insert,omitempty"`
	Anchor *Anchor `json:"anchor"`
}

type ProposalFile struct {
	Path  string `json:"path"`
	Op    string `json:"op"`
	Stale bool   `json:"stale"`
	SHA   string `json:"sha256,omitempty"`
	Base  string `json:"base_sha,omitempty"`
}

type Proposal struct {
	ID       string          `json:"id"`
	Status   string          `json:"status"`
	State    string          `json:"state"`
	Base     int             `json:"base_version"`
	Summary  string          `json:"summary"`
	Edits    []ProposalEdit  `json:"edits"`
	Files    []ProposalFile  `json:"files"`
	Overlaps []string        `json:"overlaps"`
	Author   json.RawMessage `json:"author"`
	Created  string          `json:"created_at"`
	Review   *string         `json:"review_id"`
	Applied  *int            `json:"applied_version"`
	By       json.RawMessage `json:"decided_by"`
	raw      []storedEdit
	rawFiles []storedFile
}

type Decision struct {
	Type    string          `json:"type"`
	Ref     string          `json:"ref"`
	Actor   json.RawMessage `json:"actor"`
	Created string          `json:"created_at"`
}

type Feedback struct {
	Version   int        `json:"version"`
	Reviews   []Review   `json:"reviews"`
	Threads   []Thread   `json:"threads"`
	Proposals []Proposal `json:"proposals"`
	Decisions []Decision `json:"decisions"`
}

func (s *Store) Feedback(p *Principal, doc string) (*Feedback, error) {
	if err := s.Require(p, doc, "view"); err != nil {
		return nil, err
	}
	if p.Role == "view" {
		return nil, fail(403, "forbidden", "This access can read the draft but not its feedback.")
	}
	tx, err := s.rd.Begin() // one consistent view of text, anchors and decisions
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	f := &Feedback{}
	if err := tx.QueryRow(`SELECT version FROM docs WHERE id=?`, doc).Scan(&f.Version); err != nil {
		return nil, noRows(err)
	}
	if f.Reviews, err = reviewsOf(tx, doc); err != nil {
		return nil, err
	}
	as, err := readAnchors(tx, doc, "")
	if err != nil {
		return nil, err
	}
	if f.Threads, err = threadsOf(tx, doc, as); err != nil {
		return nil, err
	}
	if f.Proposals, err = proposalsOf(tx, doc, as); err != nil {
		return nil, err
	}
	rows, err := tx.Query(`SELECT type,ref,actor,created FROM decisions WHERE doc_id=? ORDER BY n`, doc)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	f.Decisions = []Decision{}
	for rows.Next() {
		var d Decision
		var a string
		rows.Scan(&d.Type, &d.Ref, &a, &d.Created)
		d.Actor = json.RawMessage(a)
		f.Decisions = append(f.Decisions, d)
	}
	return f, rows.Err()
}

func (s *Store) reviews(doc string) ([]Review, error) { return reviewsOf(s.db, doc) }

func reviewsOf(q querier, doc string) ([]Review, error) {
	rows, err := q.Query(`SELECT id,summary,author,base,ignored IS NOT NULL,created FROM reviews WHERE doc_id=? ORDER BY created`, doc)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Review{}
	for rows.Next() {
		var r Review
		var a string
		if err := rows.Scan(&r.ID, &r.Summary, &a, &r.Base, &r.Ignored, &r.Created); err != nil {
			return nil, err
		}
		r.Author = json.RawMessage(a)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) thread(doc, id string) (*Thread, error) {
	as, err := readAnchors(s.db, doc, "")
	if err != nil {
		return nil, err
	}
	ts, err := threadsOf(s.db, doc, as)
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

func threadsOf(q querier, doc string, as map[string]*Anchor) ([]Thread, error) {
	rows, err := q.Query(`SELECT id,kind,anchor_id,base,resolved IS NOT NULL,resolved_by,author,created,review_id FROM threads WHERE doc_id=? ORDER BY created,rowid`, doc)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out, at := []Thread{}, map[string]int{}
	for rows.Next() {
		var t Thread
		var anchor, by, rev sql.NullString
		var a string
		if err := rows.Scan(&t.ID, &t.Kind, &anchor, &t.Base, &t.Resolved, &by, &a, &t.Created, &rev); err != nil {
			return nil, err
		}
		t.Author, t.Review, t.Comments = json.RawMessage(a), ptr(rev), []Comment{}
		if by.Valid {
			t.By = json.RawMessage(by.String)
		}
		if anchor.Valid {
			t.Anchor = as[anchor.String]
		}
		at[t.ID] = len(out)
		out = append(out, t)
	}
	rows.Close()
	files, err := attachmentsOf(q, doc)
	if err != nil {
		return nil, err
	}
	cr, err := q.Query(`SELECT c.thread_id,c.id,c.author,c.body,c.created FROM comments c JOIN threads t ON t.id=c.thread_id WHERE t.doc_id=? ORDER BY c.created,c.rowid`, doc)
	if err != nil {
		return nil, err
	}
	defer cr.Close()
	for cr.Next() {
		var tid, a string
		var c Comment
		if err := cr.Scan(&tid, &c.ID, &a, &c.Body, &c.Created); err != nil {
			return nil, err
		}
		c.Author, c.Attachments = json.RawMessage(a), files[c.ID]
		out[at[tid]].Comments = append(out[at[tid]].Comments, c)
	}
	return out, cr.Err()
}

func proposalsOf(q querier, doc string, as map[string]*Anchor) ([]Proposal, error) {
	rows, err := q.Query(`SELECT id,review_id,base,summary,edits,files,status,author,created,decided_by,applied FROM proposals WHERE doc_id=? ORDER BY created,rowid`, doc)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Proposal{}
	for rows.Next() {
		var p Proposal
		var rev, by sql.NullString
		var ap sql.NullInt64
		var e, f, a string
		if err := rows.Scan(&p.ID, &rev, &p.Base, &p.Summary, &e, &f, &p.Status, &a, &p.Created, &by, &ap); err != nil {
			return nil, err
		}
		p.Author, p.Review, p.Overlaps = json.RawMessage(a), ptr(rev), []string{}
		p.By = json.RawMessage("null")
		if by.Valid {
			p.By = json.RawMessage(by.String)
		}
		if ap.Valid {
			n := int(ap.Int64)
			p.Applied = &n
		}
		json.Unmarshal([]byte(e), &p.raw)
		json.Unmarshal([]byte(f), &p.rawFiles)
		out = append(out, p)
	}
	rows.Close()
	var version int
	q.QueryRow(`SELECT version FROM docs WHERE id=?`, doc).Scan(&version)
	now, err := filesAt(q, doc, version)
	if err != nil {
		return nil, err
	}
	sha := map[string]string{}
	for _, f := range now {
		sha[f.Path] = f.SHA
	}
	for i := range out {
		p := &out[i]
		p.State, p.Edits, p.Files = "clean", []ProposalEdit{}, []ProposalFile{}
		for _, e := range p.raw {
			an := as[e.Anchor]
			if an == nil {
				an = &Anchor{Status: "attached"}
			}
			p.Edits = append(p.Edits, ProposalEdit{e.Before, e.After, e.Insert, an})
			if e.Anchor != "" && an.From == nil {
				p.State = "conflict"
			} else if (e.Insert == "" && an.Current != e.Before || e.Insert != "" && an.Current != an.Quote) && p.State == "clean" {
				p.State = "stale"
			}
		}
		for _, f := range p.rawFiles {
			pf := ProposalFile{Path: f.Path, Op: "modify", SHA: f.SHA, Base: f.Base, Stale: sha[f.Path] != f.Base}
			if f.Delete {
				pf.Op = "delete"
			} else if f.Base == "" {
				pf.Op = "add"
			}
			if pf.Stale {
				p.State = "conflict"
			}
			p.Files = append(p.Files, pf)
		}
		if p.Status != "pending" {
			p.State = "decided"
			for k := range p.Files {
				p.Files[k].Stale = false
			}
		}
	}
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[i].Status == "pending" && out[j].Status == "pending" && overlap(&out[i], &out[j]) {
				out[i].Overlaps = append(out[i].Overlaps, out[j].ID)
				out[j].Overlaps = append(out[j].Overlaps, out[i].ID)
			}
		}
	}
	return out, nil
}

func (e ProposalEdit) target() (int, int, bool) {
	if e.Anchor.From == nil {
		return 0, 0, false
	}
	switch e.Insert {
	case "after":
		return *e.Anchor.To, *e.Anchor.To, true
	case "before":
		return *e.Anchor.From, *e.Anchor.From, true
	}
	return *e.Anchor.From, *e.Anchor.To, true
}

func overlap(a, b *Proposal) bool {
	for _, x := range a.Edits {
		for _, y := range b.Edits {
			f1, t1, ok1 := x.target()
			f2, t2, ok2 := y.target()
			if ok1 && ok2 && (f1 < t2 && f2 < t1 || f1 == f2 && t1 == t2) {
				return true
			}
		}
	}
	for _, x := range a.Files {
		for _, y := range b.Files {
			if x.Path == y.Path {
				return true
			}
		}
	}
	return false
}

func (s *Store) proposal(q querier, doc, id string) (*Proposal, error) {
	as, err := readAnchors(q, doc, "")
	if err != nil {
		return nil, err
	}
	ps, err := proposalsOf(q, doc, as)
	for i := range ps {
		if ps[i].ID == id {
			return &ps[i], nil
		}
	}
	if err == nil {
		err = errNotFound
	}
	return nil, err
}

// Decide accepts, rejects or reopens one proposal. A repeat of the same decision changes nothing.
func (s *Store) Decide(p *Principal, doc, id, decision string, resolution []string, expected int) (out *Proposal, v int, replayed bool, err error) {
	err = s.Write(func(t *Tx) error {
		if err := require(t, p, doc, "edit"); err != nil {
			return err
		}
		pr, err := s.proposal(t, doc, id)
		if err != nil {
			return err
		}
		var text string
		t.QueryRow(`SELECT version,text FROM docs WHERE id=?`, doc).Scan(&v, &text)
		done := map[string]string{"accept": "accepted", "reject": "rejected", "reopen": "pending"}[decision]
		if done == "" {
			return fail(400, "bad_request", "decision must be accept, reject or reopen.")
		}
		if pr.Status == done {
			replayed = true
			if pr.Applied != nil {
				v = *pr.Applied
			}
			return nil
		}
		if pr.Status == "accepted" || pr.Status == "rejected" && decision != "reopen" {
			return fail(409, "already_decided", "This proposal was already %s.", pr.Status).with("status", pr.Status)
		}
		switch decision {
		case "reopen", "reject":
			t.Exec(`UPDATE proposals SET status=?,decided_by=? WHERE id=?`, done, js(p.Actor()), id)
			record(t, doc, map[string]string{"reject": "proposal.rejected", "reopen": "proposal.reopened"}[decision], id, p)
			return nil
		}
		if pr.State != "clean" && resolution == nil {
			return fail(409, "needs_reconciliation", "The passage changed after this was proposed. Compare the versions and confirm the final wording.").with("state", pr.State).with("version", v)
		}
		if resolution != nil {
			if len(resolution) != len(pr.Edits) {
				return fail(400, "bad_request", "resolution needs one final text for each of the %d edits.", len(pr.Edits))
			}
			if expected != v {
				return fail(409, "version_conflict", "The document moved to version %d while you were deciding.", v).with("version", v)
			}
		}
		n := change.Len(text)
		var edits []change.Edit
		for i, e := range pr.Edits {
			after := e.After
			if resolution != nil {
				after = change.Clean(resolution[i])
			}
			f, to, ok := e.target()
			if pr.raw[i].Anchor == "" {
				f, to, ok = n, n, true
				if text != "" && !strings.HasSuffix(text, "\n") && !strings.HasPrefix(after, "\n") {
					after = "\n\n" + after
				}
			}
			if !ok {
				return fail(409, "target_gone", "The passage this changes is no longer in the draft. Reject it, or ask for a new proposal.").with("version", v)
			}
			edits = append(edits, change.Edit{From: f, To: to, Ins: after})
		}
		if edits, err = change.Normalize(edits, n); err != nil {
			return fail(409, "needs_reconciliation", "Edits in this proposal now touch each other.").with("version", v)
		}
		var files []FileChange
		for i, f := range pr.rawFiles {
			if pr.Files[i].Stale {
				return fail(409, "stale_file", "%s changed after this was proposed. Ask for a new proposal against the current file.", f.Path).with("path", f.Path).with("version", v)
			}
			fc := FileChange{Path: f.Path, Delete: f.Delete}
			if !f.Delete {
				var b []byte
				if err := t.QueryRow(`SELECT data FROM blobs WHERE sha=?`, f.SHA).Scan(&b); err != nil {
					return err
				}
				str := string(b)
				fc.Content = &str
			}
			files = append(files, fc)
		}
		var by Actor
		json.Unmarshal(pr.Author, &by)
		if v, err = s.apply(t, Commit{Doc: doc, By: p, Edits: edits, Files: files, Kind: "accept", Note: clip("Accepted from "+by.Name+": "+pr.Summary, 200)}); err != nil {
			return err
		}
		if _, err := t.Exec(`UPDATE proposals SET status='accepted',decided_by=?,applied=? WHERE id=?`, js(p.Actor()), v, id); err != nil {
			return err
		}
		record(t, doc, "proposal.accepted", id, p)
		return nil
	})
	if err != nil {
		return nil, 0, false, err
	}
	out, err = s.proposal(s.db, doc, id)
	return
}

// ProposedState is the document as it would look with one proposal applied, for previews and builds.
func (s *Store) ProposedState(p *Principal, doc, id string) (*Doc, map[string][]byte, error) {
	if err := s.Require(p, doc, "comment"); err != nil {
		return nil, nil, err
	}
	pr, err := s.proposal(s.db, doc, id)
	if err != nil {
		return nil, nil, err
	}
	// Show it on today's draft when it still fits, otherwise on the revision the proposer read.
	base := pr.Base
	if pr.State == "clean" {
		base = 0
	}
	d, err := s.get(doc, base, p.Role)
	if err != nil {
		return nil, nil, err
	}
	t := change.FromString(d.Text)
	var edits []change.Edit
	for _, e := range pr.Edits {
		if e.Anchor.id == "" {
			edits = append(edits, change.Edit{From: len(t), To: len(t), Ins: "\n\n" + e.After})
			continue
		}
		if base != 0 {
			a, b := e.Anchor.a0, e.Anchor.b0
			e.Anchor.From, e.Anchor.To = &a, &b
		}
		f, to, _ := e.target()
		edits = append(edits, change.Edit{From: f, To: to, Ins: e.After})
	}
	if edits, err = change.Normalize(edits, len(t)); err != nil {
		return nil, nil, err
	}
	d.Text = change.Apply(t, edits).String()
	over := map[string][]byte{}
	for _, f := range pr.rawFiles {
		if f.Delete {
			over[f.Path] = nil
		} else if over[f.Path], err = s.Blob(f.SHA); err != nil {
			return nil, nil, err
		}
	}
	var files []File
	for _, f := range d.Files {
		if _, ok := over[f.Path]; !ok {
			files = append(files, f)
		}
	}
	for k, b := range over {
		if b != nil {
			files = append(files, File{Path: k, Size: len(b), SHA: SHA(b), Mime: Mime(k)})
		}
	}
	d.Files = files
	return d, over, nil
}
