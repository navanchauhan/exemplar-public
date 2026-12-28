package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/navanchauhan/exemplar-public/internal/store"
)

type message struct {
	kind string
	data any
}

type sub struct {
	doc   string
	p     *store.Principal
	ch    chan message
	done  chan struct{}
	once  sync.Once
	state map[string]any // presence
	id    string
}

func (s *sub) close() { s.once.Do(func() { close(s.done) }) }

type hub struct {
	sync.Mutex
	subs map[*sub]bool
}

func newHub() *hub { return &hub{subs: map[*sub]bool{}} }

func (h *hub) add(s *sub)    { h.Lock(); h.subs[s] = true; h.Unlock() }
func (h *hub) remove(s *sub) { h.Lock(); delete(h.subs, s); h.Unlock(); s.close() }

// notify runs inside the store's write lock, so it must never block. A listener that cannot
// keep up is disconnected; it reconnects and pulls what it missed.
func (h *hub) notify(e store.Event) {
	h.Lock()
	defer h.Unlock()
	for s := range h.subs {
		if e.Kind == "access" {
			who, _ := e.Data.(string)
			if s.p.ID == who || who == "" && s.doc == e.Doc && s.p.Role != "owner" {
				delete(h.subs, s)
				s.close()
			}
			continue
		}
		if s.doc != e.Doc || e.Kind == "feedback" && s.p.Role == "view" {
			continue
		}
		if m, ok := e.Data.(map[string]any); ok && e.Kind == "update" && s.p.Role == "view" {
			us, _ := m["updates"].([]store.Update)
			h.push(s, message{e.Kind, map[string]any{"version": m["version"], "updates": store.Redact(s.p, us)}})
			continue
		}
		h.push(s, message{e.Kind, e.Data})
	}
}

func (h *hub) push(s *sub, m message) {
	select {
	case s.ch <- m:
	default:
		delete(h.subs, s)
		s.close()
	}
}

func (h *hub) peers(doc string) []map[string]any {
	out := []map[string]any{}
	for s := range h.subs {
		if s.doc == doc && s.state != nil {
			out = append(out, s.state)
		}
	}
	return out
}

func (h *hub) presence(doc, id string, p *store.Principal, state map[string]any) {
	h.Lock()
	defer h.Unlock()
	for s := range h.subs {
		if s.doc == doc && s.id == id && s.p.ID == p.ID {
			state["id"], state["name"], state["kind"] = id, p.Name, p.Kind
			s.state = state
		}
	}
	h.tellPeers(doc)
}

func (h *hub) tellPeers(doc string) {
	peers := h.peers(doc)
	for s := range h.subs {
		if s.doc == doc && s.p.Role != "view" {
			h.push(s, message{"presence", map[string]any{"peers": peers}})
		}
	}
}

// stream writes server-sent events until the client leaves or check fails.
func stream(w http.ResponseWriter, r *http.Request, ch <-chan message, done <-chan struct{}, check func() error) {
	rc := http.NewResponseController(w)
	rc.SetWriteDeadline(time.Time{})
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	write := func(m message) bool {
		b, _ := json.Marshal(m.data)
		_, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", m.kind, b)
		return err == nil && rc.Flush() == nil
	}
	tick, beat := time.NewTicker(time.Second), 0
	defer tick.Stop()
	for {
		select {
		case <-done:
			if check() != nil {
				write(message{"revoked", map[string]any{}})
			}
			return
		default:
		}
		select {
		case <-r.Context().Done():
			return
		case <-done:
			continue
		case m := <-ch:
			if check() != nil { // the access may have ended before this was written
				write(message{"revoked", map[string]any{}})
				return
			}
			if !write(m) {
				return
			}
		case <-tick.C:
			if check() != nil { // expiry has no event of its own
				write(message{"revoked", map[string]any{}})
				return
			}
			if beat++; beat%20 == 0 {
				if _, err := fmt.Fprint(w, ": \n\n"); err != nil || rc.Flush() != nil {
					return
				}
			}
		}
	}
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) error {
	doc, p := r.PathValue("doc"), who(r)
	x := &sub{doc: doc, p: p, ch: make(chan message, 256), done: make(chan struct{}), id: r.URL.Query().Get("client")}
	s.hub.add(x)
	defer func() {
		s.hub.remove(x)
		s.hub.Lock()
		if x.state != nil {
			s.hub.tellPeers(doc)
		}
		s.hub.Unlock()
	}()
	// Checked after subscribing, so a revocation in between is seen either here or by the hub.
	check := func() error {
		if c := s.cookie(r); bearer(r) == "" && c != "" {
			if _, err := s.st.Session(c); err != nil {
				return err
			}
		}
		return s.st.Require(p, doc, "view")
	}
	if err := check(); err != nil {
		return err
	}
	_, v, err := s.st.Updates(p, doc, 1<<40)
	if err != nil {
		return err
	}
	s.hub.Lock()
	peers := s.hub.peers(doc)
	s.hub.Unlock()
	if p.Role == "view" {
		peers = []map[string]any{}
	}
	x.ch <- message{"hello", map[string]any{"version": v, "peers": peers}}
	stream(w, r, x.ch, x.done, check)
	return nil
}

func (s *Server) presence(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Client string `json:"client_id"`
		Anchor *int   `json:"anchor"`
		Head   *int   `json:"head"`
	}
	if err := read(w, r, &in); err != nil {
		return err
	}
	if err := s.st.Require(who(r), r.PathValue("doc"), "view"); err != nil {
		return err
	}
	if len(in.Client) > 64 || strings.TrimSpace(in.Client) == "" {
		return bad("client_id is required.")
	}
	s.hub.presence(r.PathValue("doc"), in.Client, who(r), map[string]any{"anchor": in.Anchor, "head": in.Head})
	return reply(w, 200, map[string]any{"ok": true})
}
