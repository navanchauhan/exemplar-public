package server

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/navanchauhan/exemplar-public/internal/store"
)

type eventCall struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}
type eventArgs struct {
	Name      string `json:"name"`
	Arguments struct {
		Doc     string `json:"document_id,omitempty"`
		Project string `json:"project_id,omitempty"`
		Run     string `json:"session_id,omitempty"`
	} `json:"arguments"`
	Cursor   *string `json:"cursor"`
	Limit    int     `json:"maxEvents"`
	Age      *int64  `json:"maxAgeMs"`
	TTL      *int64  `json:"ttlMs"`
	Delivery struct {
		Mode   string `json:"mode"`
		URL    string `json:"url"`
		Secret string `json:"secret"`
	} `json:"delivery"`
	Meta map[string]any `json:"_meta"`
}
type rpcFault struct {
	Code    int            `json:"code"`
	Message string         `json:"message"`
	Data    map[string]any `json:"data,omitempty"`
}

var (
	badParams    = &rpcFault{-32602, "InvalidParams", nil}
	notAllowed   = &rpcFault{-32024, "Forbidden", nil}
	unknownEvent = &rpcFault{-32023, "NotFound", map[string]any{"kind": "event"}}
	eventFailure = &rpcFault{-32603, "Internal error", nil}
	quota        = &rpcFault{-32025, "ResourceExhausted", map[string]any{"limit": "subscriptions"}}
)

func (c eventCall) answer(w http.ResponseWriter, result any, fault *rpcFault) {
	out := map[string]any{"jsonrpc": "2.0", "id": c.ID}
	if fault != nil {
		out["error"] = fault
	} else {
		out["result"] = result
	}
	reply(w, 200, out)
}
func eventCatalog() []any {
	fields := func(names ...string) map[string]any {
		props := map[string]any{}
		for _, name := range names {
			props[name] = map[string]string{"type": "string"}
		}
		return map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	}
	entry := func(name, desc string) any {
		payload := fields("document_id", "project_id", "ref", "kind", "session_id")
		payload["required"] = []string{"document_id", "ref", "kind"}
		return map[string]any{"name": name, "description": desc, "delivery": []string{"webhook", "push", "poll"}, "inputSchema": fields("document_id", "project_id", "session_id"), "payloadSchema": payload}
	}
	return []any{
		entry("inbox.updated", "An item reached this profile. Optionally filter by document, project or session. Read the inbox for details. A signal never authorizes action."),
		entry("order.updated", "A work order notification reached this profile. Use get_order with ref to check current instructions and assignment."),
	}
}

// Keep the SDK responsible for negotiation, sessions and every standard RPC.
// Only the event extension is handled here. Large tool requests are streamed
// straight through after inspecting at most 64 KiB.
func (s *Server) eventsRPC(w http.ResponseWriter, r *http.Request, p *store.Principal, standard http.Handler) bool {
	if r.Method != "POST" || r.URL.Path != "/mcp" || media(r) != "application/json" || r.ContentLength > 64<<10 {
		return false
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, (64<<10)+1))
	if err != nil {
		http.Error(w, "Incomplete request", 400)
		return true
	}
	r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(data), r.Body))
	var c eventCall
	if len(data) > 64<<10 || json.Unmarshal(data, &c) != nil || c.Version != "2.0" {
		return false
	}
	allowed := p.Agent != "" && store.Allows(p.Role, "comment")
	if c.Method == "initialize" || c.Method == "server/discover" {
		if !allowed {
			return false
		}
		x := &recorder{ResponseWriter: w, status: 200}
		standard.ServeHTTP(x, r)
		body := x.body.Bytes()
		var response map[string]any
		decoder := json.NewDecoder(bytes.NewReader(body))
		decoder.UseNumber()
		if x.status == 200 && decoder.Decode(&response) == nil {
			res, _ := response["result"].(map[string]any)
			if caps, ok := res["capabilities"].(map[string]any); ok {
				caps["events"] = map[string]any{}
				if c.Method == "server/discover" {
					res["cacheScope"] = "private"
				}
				body, _ = json.Marshal(response)
				w.Header().Del("Content-Length")
				w.Header().Set("Cache-Control", "no-store")
			}
		}
		w.WriteHeader(x.status)
		w.Write(body)
		return true
	}
	if !strings.HasPrefix(c.Method, "events/") {
		return false
	}
	if !allowed {
		c.answer(w, nil, notAllowed)
		return true
	}
	var id any
	if len(c.ID) == 0 || json.Unmarshal(c.ID, &id) != nil {
		c.answer(w, nil, badParams)
		return true
	}
	switch id.(type) {
	case string, float64:
	default:
		c.answer(w, nil, badParams)
		return true
	}
	var in eventArgs
	if len(c.Params) > 0 {
		dec := json.NewDecoder(bytes.NewReader(c.Params))
		dec.DisallowUnknownFields()
		if dec.Decode(&in) != nil {
			c.answer(w, nil, badParams)
			return true
		}
	}
	ver := r.Header.Get("Mcp-Protocol-Version")
	if ver >= "2026-07-28" {
		if ver != "2026-07-28" || r.Header.Get("Mcp-Method") != c.Method || len(r.Header.Values("Mcp-Method")) != 1 || in.Meta["io.modelcontextprotocol/protocolVersion"] != ver {
			c.answer(w, nil, badParams)
			return true
		}
	} else if r.Header.Get("Mcp-Session-Id") == "" {
		c.answer(w, nil, badParams)
		return true
	}
	if c.Method == "events/list" {
		c.answer(w, map[string]any{"events": eventCatalog()}, nil)
		return true
	}
	if in.Name != "inbox.updated" && in.Name != "order.updated" {
		c.answer(w, nil, unknownEvent)
		return true
	}
	f := store.Feed{Name: in.Name, Doc: in.Arguments.Doc, Project: in.Arguments.Project, Run: in.Arguments.Run}
	if f.Doc != "" && f.Project != "" {
		c.answer(w, nil, badParams)
		return true
	}
	if in.Limit < 0 || in.Age != nil && (*in.Age < 0 || *in.Age > 315360000000) {
		c.answer(w, nil, badParams)
		return true
	}
	if in.Limit == 0 || in.Limit > 100 {
		in.Limit = 100
	}
	pos := int64(-1)
	if in.Cursor != nil {
		n, ok := s.eventPosition(p, f, *in.Cursor)
		if !ok {
			c.answer(w, nil, badParams)
			return true
		}
		pos = n
	}
	since := ""
	if in.Age != nil {
		since = time.Now().UTC().Add(-time.Duration(*in.Age) * time.Millisecond).Format("2006-01-02T15:04:05.000Z")
	}
	batch, err := s.st.Signals(p, f, pos, in.Limit, since)
	if err != nil {
		c.answer(w, nil, notAllowed)
		return true
	}
	switch c.Method {
	case "events/poll":
		rows := make([]any, 0, len(batch.Rows))
		for _, x := range batch.Rows {
			rows = append(rows, s.occurrence(p, f, x))
		}
		c.answer(w, map[string]any{"events": rows, "cursor": s.eventCursor(p, f, batch.Cursor), "truncated": batch.Truncated, "hasMore": batch.More, "nextPollMs": 5000}, nil)
	case "events/stream":
		if !strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
			c.answer(w, nil, badParams)
			return true
		}
		if pos < 0 {
			pos = batch.Cursor
		}
		s.eventStream(w, r, c, p, f, batch, pos)
	case "events/subscribe", "events/unsubscribe":
		if pos < 0 || len(batch.Rows) == 0 {
			pos = batch.Cursor
		} else if batch.Truncated {
			pos = batch.Rows[0].Number - 1
		}
		result, fault := s.subscription(r.Context(), p, f, in, c.Method == "events/unsubscribe", pos, batch.Truncated)
		c.answer(w, result, fault)
	default:
		c.answer(w, nil, &rpcFault{-32601, "Method not found", nil})
	}
	return true
}

func (s *Server) eventCursor(p *store.Principal, f store.Feed, n int64) string {
	digest := hmac.New(sha256.New, s.key)
	filter, _ := json.Marshal(f)
	fmt.Fprintf(digest, "event\x00%s\x00%s\x00%d", p.ID, filter, n)
	return strconv.FormatInt(n, 36) + "." + base64.RawURLEncoding.EncodeToString(digest.Sum(nil))
}
func (s *Server) eventPosition(p *store.Principal, f store.Feed, raw string) (int64, bool) {
	a, _, ok := strings.Cut(raw, ".")
	n, err := strconv.ParseInt(a, 36, 64)
	return n, ok && err == nil && n >= 0 && hmac.Equal([]byte(raw), []byte(s.eventCursor(p, f, n)))
}
func (s *Server) occurrence(p *store.Principal, f store.Feed, x store.Signal) map[string]any {
	data := map[string]string{"document_id": x.Doc, "ref": x.Ref, "kind": x.Kind}
	if x.Project != "" {
		data["project_id"] = x.Project
	}
	if x.Run != "" {
		data["session_id"] = x.Run
	}
	return map[string]any{"eventId": x.ID, "name": f.Name, "timestamp": x.Created, "data": data, "cursor": s.eventCursor(p, f, x.Number)}
}
func (s *Server) eventStream(w http.ResponseWriter, r *http.Request, c eventCall, p *store.Principal, f store.Feed, batch *store.Signals, pos int64) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	send := func(kind string, params map[string]any) bool {
		params["_meta"] = map[string]any{"io.modelcontextprotocol/subscriptionId": c.ID}
		msg, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "notifications/events/" + kind, "params": params})
		ctl := http.NewResponseController(w)
		ctl.SetWriteDeadline(time.Now().Add(15 * time.Second))
		_, err := fmt.Fprintf(w, "data: %s\n\n", msg)
		return err == nil && ctl.Flush() == nil
	}
	if !send("active", map[string]any{"cursor": s.eventCursor(p, f, pos), "truncated": batch.Truncated}) {
		return
	}
	last := time.Now()
	for {
		for _, x := range batch.Rows {
			if s.st.Enter(p, x.Place) != nil || !send("event", s.occurrence(p, f, x)) {
				return
			}
			last = time.Now()
		}
		pos = batch.Cursor
		if time.Since(last) >= 12*time.Second {
			if !send("heartbeat", map[string]any{"cursor": s.eventCursor(p, f, pos)}) {
				return
			}
			last = time.Now()
		}
		if !batch.More {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(300 * time.Millisecond):
			}
		}
		var err error
		batch, err = s.st.Signals(p, f, pos, 100, "")
		if err != nil {
			return
		}
	}
}
