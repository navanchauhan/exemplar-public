package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/navanchauhan/exemplar-public/internal/render"
	"github.com/navanchauhan/exemplar-public/internal/store"
	"github.com/navanchauhan/exemplar-public/internal/web"
)

// visitor is one reader of one page. ID is derived, so knowing it does not let anyone act as them.
type visitor struct {
	ID   string           `json:"id"`
	Name string           `json:"name"`
	Kind string           `json:"kind"` // guest, user, owner
	p    *store.Principal // nil when not signed in
}

type pageReq struct {
	*store.Page
	who visitor
}

func (q *pageReq) can(name string) bool { _, ok := q.Caps[name]; return ok }

func (s *Server) pageFor(r *http.Request, slug string) (*pageReq, error) {
	pg, err := s.st.PageBySlug(slug)
	if err != nil {
		return nil, err
	}
	tok := bearer(r)
	p, err := s.identify(r.Header, tok, s.cookie(r))
	if err != nil && tok != "" {
		return nil, err
	}
	if err != nil {
		p = nil
	}
	if tok == "" && p != nil && r.Method != "GET" && r.Method != "HEAD" && !s.sameOrigin(r) {
		return nil, &store.Err{Status: 403, Code: "cross_origin", Message: "This request came from another site."}
	}
	if p != nil && p.Kind != "owner" && p.Kind != "user" {
		p = nil // share links and agent tokens are not a sign-in
	}
	if pg.Audience == "owner" && (p == nil || p.Role != "owner") || pg.Audience == "signed-in" && p == nil {
		return nil, missing()
	}
	q := &pageReq{Page: pg}
	name, _ := url.PathUnescape(r.Header.Get("X-Exemplar-Name"))
	secret := r.Header.Get("X-Exemplar-Visitor")
	q.who = visitor{Kind: "guest", Name: name, p: p}
	if p != nil {
		q.who.Kind, q.who.Name, secret = p.Kind, p.Name, "\x00"+p.ID
	}
	if q.who.Name = strings.TrimSpace(q.who.Name); q.who.Name == "" {
		q.who.Name = "Guest"
	}
	if r := []rune(q.who.Name); len(r) > 60 {
		q.who.Name = string(r[:60])
	}
	if secret != "" {
		m := hmac.New(sha256.New, s.key)
		io.WriteString(m, pg.Doc+"|"+secret)
		q.who.ID = "v" + strings.ToLower(base32.HexEncoding.WithPadding(base32.NoPadding).EncodeToString(m.Sum(nil)[:10]))
	}
	return q, nil
}

// --- live rooms ---

type seat struct {
	page, visitor, client, name string
	state                       any
	ch                          chan message
	done                        chan struct{}
	once                        sync.Once
}

type rooms struct {
	sync.Mutex
	seats map[*seat]bool
	hits  map[string]int
	reset time.Time
}

func newRooms() *rooms { return &rooms{seats: map[*seat]bool{}, hits: map[string]int{}} }

// allow is a per-minute budget, so one page cannot spend the author's accounts without limit.
func (r *rooms) allow(key string, perMinute int) error {
	r.Lock()
	defer r.Unlock()
	if time.Now().After(r.reset) {
		r.hits, r.reset = map[string]int{}, time.Now().Add(time.Minute)
	}
	if r.hits[key]++; r.hits[key] > perMinute {
		return &store.Err{Status: 429, Code: "slow_down", Message: "Too many requests. Try again in a minute."}
	}
	return nil
}

func (r *rooms) send(page string, m message, only func(*seat) bool) {
	r.Lock()
	defer r.Unlock()
	for x := range r.seats {
		if x.page != page || only != nil && !only(x) {
			continue
		}
		select {
		case x.ch <- m:
		default:
			delete(r.seats, x)
			x.once.Do(func() { close(x.done) })
		}
	}
}

func (r *rooms) peers(page string) {
	r.Lock()
	list := []map[string]any{}
	for x := range r.seats {
		if x.page == page && x.state != nil {
			list = append(list, map[string]any{"id": x.visitor, "client": x.client, "name": x.name, "state": x.state})
		}
	}
	r.Unlock()
	r.send(page, message{"peers", list}, nil)
}

var privateRow = regexp.MustCompile(`^users/([^/]+)(?:/|$)`)

// place checks a storage path and resolves the caller's own secret to their public id.
func (q *pageReq) place(r *http.Request, write bool) (string, bool, error) {
	p := strings.Trim(r.PathValue("path"), "/")
	parts := strings.Split(p, "/")
	if p == "" || len(p) > 400 || len(parts) > 12 {
		return "", false, bad("That is not a usable path.")
	}
	for _, x := range parts {
		if x == "" || x == "." || x == ".." || strings.HasPrefix(x, "__") {
			return "", false, bad("That is not a usable path.")
		}
	}
	doc := len(parts)%2 == 0
	refuse := &store.Err{Status: 403, Code: "forbidden", Message: "That part of the page's storage belongs to someone else."}
	if parts[0] == "users" && len(parts) > 1 {
		if q.who.ID == "" || parts[1] != q.who.ID && parts[1] != r.Header.Get("X-Exemplar-Visitor") {
			return "", false, refuse
		}
		parts[1] = q.who.ID
	}
	if parts[0] == "author" && write && q.who.Kind != "owner" {
		return "", false, refuse
	}
	if write && q.who.ID == "" {
		return "", false, bad("X-Exemplar-Visitor is required.")
	}
	return strings.Join(parts, "/"), doc, nil
}

func (s *Server) pageRoutes() {
	m, P := s.mux, "/api/v1/pages/{slug}"
	m.HandleFunc("GET /api/v1/docs/{doc}/page", s.owner(func(w http.ResponseWriter, r *http.Request) error {
		if err := s.st.Require(who(r), r.PathValue("doc"), "owner"); err != nil {
			return err
		}
		pg, err := s.st.Page(r.PathValue("doc"))
		var e *store.Err
		if errors.As(err, &e) && e.Status == 404 {
			return reply(w, 200, map[string]any{"slug": nil})
		}
		if err != nil {
			return err
		}
		pg.URL = s.cfg.URL + "/p/" + pg.Slug
		return reply(w, 200, pg)
	}))
	m.HandleFunc("PUT /api/v1/docs/{doc}/page", s.owner(func(w http.ResponseWriter, r *http.Request) error {
		var in store.PageIn
		if err := s.st.Require(who(r), r.PathValue("doc"), "owner"); err != nil {
			return err
		}
		if err := read(w, r, &in); err != nil {
			return err
		}
		pg, err := s.st.PutPage(r.PathValue("doc"), in)
		if err != nil {
			return err
		}
		pg.URL = s.cfg.URL + "/p/" + pg.Slug
		return reply(w, 200, pg)
	}))
	m.HandleFunc("DELETE /api/v1/docs/{doc}/page", s.owner(func(w http.ResponseWriter, r *http.Request) error {
		if err := s.st.Require(who(r), r.PathValue("doc"), "owner"); err != nil {
			return err
		}
		if err := s.st.DeletePage(r.PathValue("doc")); err != nil {
			return err
		}
		return reply(w, 200, map[string]any{"slug": nil})
	}))
	m.HandleFunc("GET /p/{slug}", s.sharedPage)
	m.HandleFunc("GET /p/{slug}/{$}", s.sharedPage)

	page := func(cap string, next func(http.ResponseWriter, *http.Request, *pageReq) error) http.HandlerFunc {
		return s.handle(func(w http.ResponseWriter, r *http.Request) error {
			q, err := s.pageFor(r, r.PathValue("slug"))
			if err != nil {
				return err
			}
			if cap != "" && !q.can(cap) {
				status := 403
				if cap == "sample" {
					status = 404
				}
				return &store.Err{Status: status, Code: "not_granted", Message: "This page was not given " + cap + "."}
			}
			if k := idem(r); k != "" && r.Method != "GET" {
				return s.once(w, r, "page|"+q.Doc+"|"+q.who.ID, k, func(w http.ResponseWriter, r *http.Request) error { return next(w, r, q) })
			}
			return next(w, r, q)
		})
	}
	m.HandleFunc("POST "+P+"/session", page("", func(w http.ResponseWriter, r *http.Request, q *pageReq) error {
		v := 0
		if q.Version != nil {
			v = *q.Version
		}
		as := &store.Principal{Kind: "guest", ID: "page", Role: "view", Doc: q.Doc}
		d, err := s.st.Get(as, q.Doc, v)
		if err != nil {
			return err
		}
		if q.who.ID != "" && q.who.Kind != "owner" {
			s.st.View(q.Doc, q.who.ID)
		}
		caps := map[string]any{}
		for k, v := range q.Caps {
			if k != "sample" || s.cfg.AnthropicKey != "" {
				caps[k] = v
			}
		}
		u := s.cfg.URL + "/r/" + s.sign(grant{Doc: q.Doc, Version: d.Version, By: "page", Page: q.Stamp()}) + "/"
		return reply(w, 200, map[string]any{"render_url": u, "title": d.Title, "visitor": q.who, "capabilities": caps, "version": d.Version, "sign_in": s.cfg.Issuer != "" && q.who.p == nil})
	}))
	m.HandleFunc("GET "+P+"/events", page("", func(w http.ResponseWriter, r *http.Request, q *pageReq) error {
		x := &seat{page: q.Doc, visitor: q.who.ID, name: q.who.Name, client: r.URL.Query().Get("client"), ch: make(chan message, 256), done: make(chan struct{})}
		s.rooms.Lock()
		s.rooms.seats[x] = true
		s.rooms.Unlock()
		defer func() {
			s.rooms.Lock()
			delete(s.rooms.seats, x)
			s.rooms.Unlock()
			if x.state != nil {
				s.rooms.peers(q.Doc)
			}
		}()
		x.ch <- message{"hello", map[string]any{"visitor": q.who}}
		stream(w, r, x.ch, x.done, func() error { _, err := s.pageFor(r, q.Slug); return err })
		return nil
	}))

	// Storage.
	m.HandleFunc("GET "+P+"/db/{path...}", page("db", func(w http.ResponseWriter, r *http.Request, q *pageReq) error {
		path, isDoc, err := q.place(r, false)
		if err != nil {
			return err
		}
		if isDoc {
			row, err := s.st.PageRow(q.Doc, path)
			if err != nil {
				return err
			}
			return reply(w, 200, row)
		}
		var f store.RowQuery
		v := r.URL.Query()
		if x := v.Get("where"); x != "" && json.Unmarshal([]byte(x), &f.Where) != nil {
			return bad("where must be [[field, op, value], …].")
		}
		if x := v.Get("order"); x != "" && json.Unmarshal([]byte(x), &f.Order) != nil {
			return bad(`order must be [field, "asc" or "desc"].`)
		}
		f.Limit, _ = strconv.Atoi(v.Get("limit"))
		rows, err := s.st.PageRows(q.Doc, path, f)
		if err != nil {
			return err
		}
		return reply(w, 200, map[string]any{"docs": rows})
	}))
	changed := func(q *pageReq, path string) {
		only := func(*seat) bool { return true }
		if m := privateRow.FindStringSubmatch(path); m != nil {
			only = func(x *seat) bool { return x.visitor == m[1] }
		}
		s.rooms.send(q.Doc, message{"db", map[string]any{"path": path}}, only)
	}
	m.HandleFunc("PUT "+P+"/db/{path...}", page("db", func(w http.ResponseWriter, r *http.Request, q *pageReq) error {
		path, isDoc, err := q.place(r, true)
		if err != nil {
			return err
		}
		if !isDoc {
			return bad("Data is saved at collection/item paths.")
		}
		if err := s.rooms.allow("db|"+q.Doc+"|"+q.who.ID, 600); err != nil {
			return err
		}
		var data json.RawMessage
		if err := read(w, r, &data); err != nil {
			return err
		}
		row, err := s.st.SetPageRow(q.Doc, path, q.who.ID, data, r.URL.Query().Get("merge") == "1")
		if err != nil {
			return err
		}
		changed(q, path)
		return reply(w, 200, row)
	}))
	m.HandleFunc("DELETE "+P+"/db/{path...}", page("db", func(w http.ResponseWriter, r *http.Request, q *pageReq) error {
		path, _, err := q.place(r, true)
		if err != nil {
			return err
		}
		if err := s.st.DeletePageRow(q.Doc, path); err != nil {
			return err
		}
		changed(q, path)
		return reply(w, 200, map[string]any{"path": path})
	}))

	// Uploads.
	m.HandleFunc("POST "+P+"/assets", page("assets", func(w http.ResponseWriter, r *http.Request, q *pageReq) error {
		if err := s.rooms.allow("assets|"+q.Doc, 60); err != nil {
			return err
		}
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, store.MaxAsset))
		if err != nil {
			return err
		}
		a, err := s.st.AddPageAsset(q.Doc, r.URL.Query().Get("name"), b)
		if err != nil {
			return err
		}
		return reply(w, 201, a)
	}))
	m.HandleFunc("GET "+P+"/assets", page("assets", func(w http.ResponseWriter, r *http.Request, q *pageReq) error {
		a, err := s.st.PageAssets(q.Doc, "")
		if err != nil {
			return err
		}
		return reply(w, 200, map[string]any{"assets": a})
	}))
	m.HandleFunc("GET "+P+"/assets/{id}", page("assets", func(w http.ResponseWriter, r *http.Request, q *pageReq) error {
		a, err := s.st.PageAssets(q.Doc, r.PathValue("id"))
		if err != nil {
			return err
		}
		if len(a) != 1 {
			return missing()
		}
		b, err := s.st.Blob(a[0].SHA)
		if err != nil {
			return err
		}
		h := w.Header()
		h.Set("Content-Type", "application/octet-stream")
		h.Set("X-Asset-Type", a[0].Mime)
		h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
		h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": a[0].Name}))
		w.Write(b)
		return nil
	}))

	m.HandleFunc("POST "+P+"/room", page("room", func(w http.ResponseWriter, r *http.Request, q *pageReq) error {
		var in struct {
			Client string `json:"client_id"`
			State  any    `json:"state"`
			Emit   *struct {
				Topic string `json:"topic"`
				Data  any    `json:"data"`
			} `json:"emit"`
		}
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		if err := read(w, r, &in); err != nil {
			return err
		}
		if err := s.rooms.allow("room|"+q.Doc+"|"+q.who.ID, 3000); err != nil {
			return err
		}
		if in.State != nil {
			s.rooms.Lock()
			for x := range s.rooms.seats {
				if x.page == q.Doc && x.client == in.Client && x.visitor == q.who.ID {
					x.state = in.State
				}
			}
			s.rooms.Unlock()
			s.rooms.peers(q.Doc)
		}
		if in.Emit != nil {
			s.rooms.send(q.Doc, message{"room", map[string]any{"topic": in.Emit.Topic, "data": in.Emit.Data, "from": map[string]any{"id": q.who.ID, "name": q.who.Name, "client": in.Client}}}, nil)
		}
		return reply(w, 200, map[string]any{"ok": true})
	}))

	m.HandleFunc("POST "+P+"/comments", page("comments", func(w http.ResponseWriter, r *http.Request, q *pageReq) error {
		var in struct{ Body, Quote string }
		if err := s.rooms.allow("comments|"+q.Doc, 30); err != nil {
			return err
		}
		if err := read(w, r, &in); err != nil {
			return err
		}
		v := 0
		if q.Version != nil {
			v = *q.Version
		}
		p := &store.Principal{Kind: "guest", ID: "page:" + q.who.ID, Name: q.who.Name, Role: "comment", Doc: q.Doc, Via: "shared page"}
		c := store.CommentIn{Body: in.Body}
		c.Quote.Quote = in.Quote
		_, _, err := s.st.AddThread(p, q.Doc, v, c, idem(r))
		var e *store.Err
		if in.Quote != "" && errors.As(err, &e) && e.Status == 422 {
			// Readers quote the finished page, which can differ from its source. Keep their words rather than guess.
			c = store.CommentIn{Body: "> " + strings.ReplaceAll(in.Quote, "\n", "\n> ") + "\n\n" + in.Body}
			_, _, err = s.st.AddThread(p, q.Doc, v, c, idem(r))
		}
		if err != nil {
			return err
		}
		return reply(w, 201, map[string]any{"ok": true})
	}))

	m.HandleFunc("POST "+P+"/connectors/call", page("connectors", func(w http.ResponseWriter, r *http.Request, q *pageReq) error {
		var in struct {
			Connector, Tool string
			Input           map[string]any
		}
		if err := read(w, r, &in); err != nil {
			return err
		}
		if !granted(q.Caps["connectors"], in.Connector, in.Tool) {
			return &store.Err{Status: 403, Code: "not_granted", Message: "This page may not use " + in.Tool + " on " + in.Connector + "."}
		}
		if err := s.rooms.allow("connectors|"+q.Doc, 120); err != nil {
			return err
		}
		cs, err := s.st.Connectors()
		if err != nil {
			return err
		}
		for i := range cs {
			if cs[i].Name == in.Connector {
				out, err := callTool(r.Context(), &cs[i], in.Tool, in.Input)
				if err != nil {
					slog.Warn("connector call failed", "connector", in.Connector, "tool", in.Tool, "err", err)
					return &store.Err{Status: 502, Code: "connector_failed", Message: in.Connector + " did not answer."}
				}
				return reply(w, 200, out)
			}
		}
		return missing()
	}))

	m.HandleFunc("POST "+P+"/sample", page("sample", func(w http.ResponseWriter, r *http.Request, q *pageReq) error {
		if s.cfg.AnthropicKey == "" {
			return missing()
		}
		if err := s.rooms.allow("sample|"+q.Doc, 20); err != nil {
			return err
		}
		var in struct {
			Prompt, System string
			Max            int64 `json:"max_tokens"`
		}
		if err := read(w, r, &in); err != nil {
			return err
		}
		if strings.TrimSpace(in.Prompt) == "" || len(in.Prompt)+len(in.System) > 200<<10 {
			return bad("A prompt of up to 200 KB is required.")
		}
		if in.Max <= 0 || in.Max > 16000 {
			in.Max = 16000
		}
		text, err := s.sample(r.Context(), in.System, in.Prompt, in.Max)
		if err != nil {
			return err
		}
		return reply(w, 200, map[string]any{"text": text})
	}))
}

func granted(v any, connector, tool string) bool {
	l, _ := v.([]any)
	for _, x := range l {
		c, _ := x.(map[string]any)
		if c["connector"] != connector {
			continue
		}
		ts, _ := c["tools"].([]any)
		for _, t := range ts {
			if t == tool {
				return true
			}
		}
	}
	return false
}

func (s *Server) sample(ctx context.Context, system, prompt string, max int64) (string, error) {
	opts := []option.RequestOption{option.WithAPIKey(s.cfg.AnthropicKey), option.WithRequestTimeout(3 * time.Minute)}
	if s.cfg.AnthropicURL != "" {
		opts = append(opts, option.WithBaseURL(s.cfg.AnthropicURL))
	}
	c := anthropic.NewClient(opts...)
	p := anthropic.BetaMessageNewParams{
		Model: s.cfg.SampleModel, MaxTokens: max,
		Betas:        []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01},
		Fallbacks:    anthropic.BetaFallbacksParamOfDefault(),
		OutputConfig: anthropic.BetaOutputConfigParam{Effort: anthropic.BetaOutputConfigEffortLow},
		Messages:     []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(prompt))},
	}
	if system != "" {
		p.System = []anthropic.BetaTextBlockParam{{Text: system}}
	}
	res, err := c.Beta.Messages.New(ctx, p)
	if err != nil {
		var api *anthropic.Error
		if errors.As(err, &api) && api.StatusCode == 429 {
			return "", &store.Err{Status: 429, Code: "slow_down", Message: "The model is busy. Try again shortly."}
		}
		slog.Warn("model call failed", "err", err)
		return "", &store.Err{Status: 502, Code: "model_failed", Message: "The model did not answer."}
	}
	if res.StopReason == anthropic.BetaStopReasonRefusal {
		return "", &store.Err{Status: 422, Code: "refused", Message: "The model declined this request."}
	}
	var b strings.Builder
	for _, x := range res.Content {
		if t, ok := x.AsAny().(anthropic.BetaTextBlock); ok {
			b.WriteString(t.Text)
		}
	}
	return b.String(), nil
}

func (s *Server) sharedPage(w http.ResponseWriter, r *http.Request) {
	q, err := s.pageFor(r, r.PathValue("slug"))
	if err != nil {
		action := ""
		if s.cfg.Issuer != "" {
			action = `<a href="/auth/login?next=` + html.EscapeString(url.QueryEscape(r.URL.Path)) + `">Sign in</a>`
		}
		s.message(w, 404, "There is no page here", "It may have been taken down, or it may only be open to people who sign in.", action)
		return
	}
	v := 0
	if q.Version != nil {
		v = *q.Version
	}
	d, err := s.st.Get(&store.Principal{Kind: "guest", ID: "page", Role: "view", Doc: q.Doc}, q.Doc, v)
	if err != nil {
		writeErr(w, err)
		return
	}
	front, _ := render.Front(d.Text)
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	csp := shellCSP
	if q.Audience != "anyone" {
		csp += "; frame-ancestors 'none'"
	}
	h.Set("Content-Security-Policy", csp)
	js := web.Host()
	_, css := web.Entry()
	t := html.EscapeString(d.Title)
	fmt.Fprintf(w, `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>%s</title><meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover"><meta property="og:title" content="%s"><meta property="og:type" content="article"><meta name="description" content="%s"><meta name="robots" content="noindex"><link rel="icon" href="/icon.svg"><link rel="stylesheet" href="/app/%s"></head><body class="shared" data-slug="%s"><noscript>This page needs JavaScript to open.</noscript><script type="module" src="/app/%s"></script></body></html>`, t, t, html.EscapeString(strings.TrimSpace(store.Bare(front["description"]))), css, html.EscapeString(q.Slug), js)
}

// --- connectors ---

type withHeaders struct {
	h    map[string]string
	host string
}

func (t withHeaders) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host == t.host { // secrets never follow a redirect elsewhere
		r = r.Clone(r.Context())
		for k, v := range t.h {
			r.Header.Set(k, v)
		}
	}
	return http.DefaultTransport.RoundTrip(r)
}

func dial(ctx context.Context, c *store.Connector) (*mcp.ClientSession, error) {
	u, err := url.Parse(c.URL)
	if err != nil {
		return nil, err
	}
	cl := mcp.NewClient(&mcp.Implementation{Name: "exemplar", Version: "1"}, nil)
	return cl.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: c.URL, HTTPClient: &http.Client{Transport: withHeaders{c.Headers, u.Host}}, DisableStandaloneSSE: true, MaxRetries: -1}, nil)
}

func callTool(ctx context.Context, c *store.Connector, tool string, input map[string]any) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cs, err := dial(ctx, c)
	if err != nil {
		return nil, err
	}
	defer cs.Close()
	if input == nil {
		input = map[string]any{}
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: input})
	if err != nil {
		return nil, err
	}
	payload := res.StructuredContent
	if payload == nil {
		var b strings.Builder
		for _, x := range res.Content {
			if t, ok := x.(*mcp.TextContent); ok {
				b.WriteString(t.Text)
			}
		}
		if json.Unmarshal([]byte(b.String()), &payload) != nil {
			payload = b.String()
		}
	}
	return map[string]any{"content": res.Content, "structuredContent": res.StructuredContent, "isError": res.IsError, "payload": payload}, nil
}

func (s *Server) connectorRoutes() {
	m := s.mux
	m.HandleFunc("GET /api/v1/connectors", s.owner(func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.st.Connectors()
		if err != nil {
			return err
		}
		return reply(w, 200, map[string]any{"connectors": c})
	}))
	m.HandleFunc("POST /api/v1/connectors", s.owner(func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Name, URL string
			Headers   map[string]string
		}
		if err := read(w, r, &in); err != nil {
			return err
		}
		u, err := url.Parse(in.URL)
		if in.Name = strings.TrimSpace(in.Name); in.Name == "" || len(in.Name) > 60 || err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" {
			return bad("A connector needs a name and the http(s) address of an MCP server.")
		}
		c := &store.Connector{Name: in.Name, URL: in.URL, Headers: in.Headers, Tools: []store.ConnTool{}}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		cs, err := dial(ctx, c)
		if err == nil {
			defer cs.Close()
			for t, e := range cs.Tools(ctx, nil) {
				if e != nil {
					err = e
					break
				}
				c.Tools = append(c.Tools, store.ConnTool{Name: t.Name, Description: t.Description, ReadOnly: t.Annotations != nil && t.Annotations.ReadOnlyHint})
			}
		}
		if err != nil {
			slog.Warn("connector refused", "url", in.URL, "err", err)
			return &store.Err{Status: 502, Code: "connector_failed", Message: "That server did not accept the connection. Check the address and its key."}
		}
		if err := s.st.AddConnector(c); err != nil {
			return err
		}
		return reply(w, 201, c)
	}))
	m.HandleFunc("DELETE /api/v1/connectors/{connector}", s.owner(func(w http.ResponseWriter, r *http.Request) error {
		if err := s.st.DeleteConnector(r.PathValue("connector")); err != nil {
			return err
		}
		return reply(w, 200, map[string]any{"id": r.PathValue("connector")})
	}))
}
