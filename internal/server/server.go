// Package server is the HTTP surface: API, event streams, MCP, previews, shared pages and the app shell.
package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/navanchauhan/exemplar-public/internal/render"
	"github.com/navanchauhan/exemplar-public/internal/store"
	"github.com/navanchauhan/exemplar-public/internal/web"
	"golang.org/x/time/rate"
)

type Config struct {
	Addr, URL, Data           string
	EventTwin                 string
	OwnerToken, OwnerEmail    string
	Issuer, ClientID, Secret  string
	AnthropicKey, SampleModel string
	AnthropicURL              string
	LiveClients               string // browsers that may show live work
	Version                   string
}

type Server struct {
	cfg         Config
	st          *store.Store
	hub         *hub
	rooms       *rooms
	key         []byte // signs preview addresses
	mux         *http.ServeMux
	pages       sync.Map // rendered pages by immutable identity
	pageN       int
	pageMu      sync.Mutex
	oidc        *signin
	login       sync.Map // one-time sign-in codes
	verifyLimit *rate.Limiter
	keys        locks // one run at a time per retry key
	isolation   isolation
}

func New(cfg Config, st *store.Store) (*Server, error) {
	key, err := st.Meta("render_key", func() string { return store.NewSecret("") })
	if err != nil {
		return nil, err
	}
	s := &Server{cfg: cfg, st: st, key: []byte(key), hub: newHub(), rooms: newRooms(), mux: http.NewServeMux()}
	st.Notify = s.hub.notify
	s.oidc = &signin{cfg: cfg}
	s.verifyLimit = rate.NewLimiter(rate.Every(time.Second), 20)
	s.routes()
	return s, nil
}

type ctxKey struct{}

func who(r *http.Request) *store.Principal {
	p, _ := r.Context().Value(ctxKey{}).(*store.Principal)
	return p
}

func bearer(r *http.Request) string {
	t, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return strings.TrimSpace(t)
}

// identify works out who is calling. A nil principal with a nil error means nobody.
func (s *Server) identify(h http.Header, token string, cookie string) (*store.Principal, error) {
	name, err := url.PathUnescape(h.Get("X-Exemplar-Name"))
	if err != nil {
		name = ""
	}
	if token != "" {
		if s.cfg.OwnerToken != "" && subtle.ConstantTimeCompare([]byte(token), []byte(s.cfg.OwnerToken)) == 1 {
			if name == "" {
				name = "Author"
			}
			return store.OwnerPrincipal(name), nil
		}
		p, err := s.st.Authenticate(token, name, h.Get("X-Exemplar-Kind"))
		if err == nil && h.Get("X-Exemplar-Run") != "" {
			label, _ := url.PathUnescape(h.Get("X-Exemplar-Session-Name"))
			err = s.st.RegisterRun(p, h.Get("X-Exemplar-Run"), label)
		}
		return p, err
	}
	if cookie != "" {
		return s.st.Session(cookie)
	}
	return nil, nil
}

func (s *Server) cookieName() string {
	if strings.HasPrefix(s.cfg.URL, "https://") {
		return "__Host-exemplar"
	}
	return "exemplar_session"
}

func (s *Server) cookie(r *http.Request) string {
	if c, err := r.Cookie(s.cookieName()); err == nil {
		return c.Value
	}
	return ""
}

// sameOrigin guards cookie-authenticated writes against other sites, including sandboxed figure code (Origin: null).
func (s *Server) sameOrigin(r *http.Request) bool {
	// Browsers set this themselves and pages cannot forge it. A sandboxed frame counts as another site.
	if f := r.Header.Get("Sec-Fetch-Site"); f != "" {
		return f == "same-origin"
	}
	return r.Header.Get("Origin") == s.cfg.URL
}

func (s *Server) auth(next func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
	return s.handle(func(w http.ResponseWriter, r *http.Request) error {
		tok := bearer(r)
		p, err := s.identify(r.Header, tok, s.cookie(r))
		if err != nil {
			return err
		}
		if p == nil {
			return &store.Err{Status: 401, Code: "unauthorized", Message: "Sign in, or send Authorization: Bearer <token>."}
		}
		if tok == "" && r.Method != "GET" && r.Method != "HEAD" && !s.sameOrigin(r) {
			return &store.Err{Status: 403, Code: "cross_origin", Message: "This request came from another site."}
		}
		r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, p))
		if k := idem(r); k != "" && (r.Method == "POST" || r.Method == "PUT") && !ownRetries.MatchString(r.Pattern) {
			if doc := r.PathValue("doc"); doc != "" { // a first answer is not repeated to someone who lost access
				if err := s.st.Require(p, doc, "view"); err != nil {
					return err
				}
			}
			if project := r.PathValue("project"); project != "" {
				if _, err := s.st.Project(p, project, 0); err != nil {
					return err
				}
			}
			if ref := r.PathValue("ref"); ref != "" {
				if err := s.st.CheckMailRef(p, ref); err != nil {
					return err
				}
			}
			retryKey := p.Key()
			if id := r.PathValue("order"); id != "" {
				if _, err := s.st.Order(p, id); err != nil {
					return err
				}
				retryKey += "|" + p.Run
			}
			return s.once(w, r, retryKey, k, next)
		}
		return next(w, r)
	})
}

// These remember their keys inside the change itself. An import can be repeated as it is.
var ownRetries = regexp.MustCompile(`/(reviews|threads|replies|import|claim|projects)$`)

type recorder struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer
}

func (x *recorder) WriteHeader(c int)           { x.status = c }
func (x *recorder) Write(b []byte) (int, error) { return x.body.Write(b) }

// once runs a request a single time per caller, address and key, and gives the first answer to every retry.
func (s *Server) once(w http.ResponseWriter, r *http.Request, who, key string, next func(http.ResponseWriter, *http.Request) error) error {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 100<<20))
	if err != nil {
		return err
	}
	r.Body = io.NopCloser(bytes.NewReader(b))
	route := r.Method + " " + r.URL.RequestURI()
	defer s.keys.lock(who + "\x00" + route + "\x00" + key)()
	was, err := s.st.Begin(who, route, key, store.SHA(b))
	if err != nil {
		return err
	}
	if was != nil {
		w.Header().Set("Content-Type", was.Type)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Idempotency-Replayed", "true")
		w.WriteHeader(was.Status)
		w.Write(was.Body)
		return nil
	}
	x := &recorder{ResponseWriter: w, status: 200}
	if err = next(x, r); err != nil || x.status >= 300 {
		s.st.End(who, route, key, nil)
	} else if e := s.st.End(who, route, key, &store.Replay{Status: x.status, Type: w.Header().Get("Content-Type"), Body: x.body.Bytes()}); e != nil {
		slog.Error("keeping an answer", "err", e) // a retry will be told the outcome is unknown
	}
	if err != nil {
		return err
	}
	w.WriteHeader(x.status)
	w.Write(x.body.Bytes())
	return nil
}

// locks hands out one lock per name and forgets names nobody holds.
type locks struct {
	sync.Mutex
	m map[string]*struct {
		sync.Mutex
		n int
	}
}

func (l *locks) lock(name string) func() {
	l.Lock()
	if l.m == nil {
		l.m = map[string]*struct {
			sync.Mutex
			n int
		}{}
	}
	x := l.m[name]
	if x == nil {
		x = &struct {
			sync.Mutex
			n int
		}{}
		l.m[name] = x
	}
	x.n++
	l.Unlock()
	x.Lock()
	return func() {
		x.Unlock()
		l.Lock()
		if x.n--; x.n == 0 {
			delete(l.m, name)
		}
		l.Unlock()
	}
}

func (s *Server) owner(next func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
	return s.auth(func(w http.ResponseWriter, r *http.Request) error {
		if who(r).Role != "owner" {
			return &store.Err{Status: 403, Code: "forbidden", Message: "Only the author can do this."}
		}
		return next(w, r)
	})
}

func (s *Server) handle(next func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := next(w, r); err != nil {
			writeErr(w, err)
		}
	}
}

func writeErr(w http.ResponseWriter, err error) {
	var e *store.Err
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &e):
	case errors.As(err, &tooBig):
		e = &store.Err{Status: 413, Code: "too_large", Message: "The request is too large."}
	case errors.Is(err, context.Canceled):
		return
	default:
		slog.Error("request failed", "err", err)
		e = &store.Err{Status: 500, Code: "internal", Message: "Something went wrong on the server. Nothing was changed."}
	}
	body := map[string]any{"code": e.Code, "message": e.Message}
	if e.Details != nil {
		body["details"] = e.Details
	}
	reply(w, e.Status, map[string]any{"error": body})
}

func reply(w http.ResponseWriter, status int, v any) error {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return ignore(enc.Encode(v))
}

func ignore(error) error { return nil } // a client that hung up mid-response is not a server error

func bad(format string, a ...any) error {
	return &store.Err{Status: 400, Code: "bad_request", Message: fmt.Sprintf(format, a...)}
}

func missing() error {
	return &store.Err{Status: 404, Code: "not_found", Message: "Not found, or this access does not reach it."}
}

func read(w http.ResponseWriter, r *http.Request, v any) error {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 100<<20))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return err
		}
		return bad("The request body did not arrive completely.")
	}
	return decode(b, v, strings.HasSuffix(r.Pattern, "/updates"))
}

func decode(b []byte, v any, pushed bool) error {
	if len(b) == 0 {
		return nil
	}
	if !utf8.Valid(b) {
		return bad("The text is not UTF-8.")
	}
	if halved(b) && !pushed {
		return bad("The text holds half of a character.")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	err := d.Decode(v)
	var kind *json.UnmarshalTypeError
	switch {
	case errors.As(err, &kind) && kind.Field != "":
		return bad("%s cannot be %s.", kind.Field, kind.Value)
	case errors.As(err, &kind):
		return bad("The request body cannot be %s.", kind.Value)
	case err != nil:
		return bad("The request body is not the expected JSON: %s.", strings.TrimPrefix(err.Error(), "json: "))
	}
	if _, err := d.Token(); err != io.EOF {
		return bad("The request body holds more than one JSON value.")
	}
	return nil
}

// halved reports whether an escape in JSON names one half of a character without the other.
func halved(b []byte) bool {
	unit := func(i int) int {
		if i+6 > len(b) || b[i] != '\\' || b[i+1] != 'u' {
			return 0
		}
		n, _ := strconv.ParseUint(string(b[i+2:i+6]), 16, 16)
		return int(n)
	}
	for i := 0; i < len(b); i++ {
		if b[i] != '\\' {
			continue
		}
		switch u := unit(i); {
		case u >= 0xDC00 && u < 0xE000:
			return true
		case u >= 0xD800 && u < 0xDC00:
			if n := unit(i + 6); n < 0xDC00 || n >= 0xE000 {
				return true
			}
			i += 11
		default:
			i++
		}
	}
	return false
}

// ServeHTTP adds the protections every response carries.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	defer func() {
		if e := recover(); e != nil && e != http.ErrAbortHandler {
			slog.Error("panic", "err", e, "stack", string(debug.Stack()))
			writeErr(w, errors.New("panic"))
		}
	}()
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "same-origin")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	if strings.HasPrefix(s.cfg.URL, "https://") {
		h.Set("Strict-Transport-Security", "max-age=31536000")
	}
	s.mux.ServeHTTP(w, r)
}

var cssSize = regexp.MustCompile(`^\d{1,5}(\.\d+)?(px|r?em|vh|%)?$`)

const shellCSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob: https:; media-src 'self' blob: https:; font-src 'self'; connect-src 'self'; frame-src 'self' https:; object-src 'none'; base-uri 'none'; form-action 'self'"

func (s *Server) routes() {
	m := s.mux
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, map[string]any{"ok": true, "version": s.cfg.Version})
	})
	// Anything under /api/ that no route takes is refused in the same shape as every other refusal.
	m.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		var may []string
		for _, k := range []string{"GET", "POST", "PUT", "PATCH", "DELETE"} {
			x := r.Clone(r.Context())
			x.Method = k
			if _, pat := m.Handler(x); pat != "/api/" && pat != "" {
				may = append(may, k)
			}
		}
		if len(may) == 0 {
			writeErr(w, &store.Err{Status: 404, Code: "not_found", Message: "There is no such address."})
			return
		}
		w.Header().Set("Allow", strings.Join(may, ", "))
		writeErr(w, &store.Err{Status: 405, Code: "method_not_allowed", Message: r.Method + " is not possible here. Use " + strings.Join(may, " or ") + "."})
	})
	s.apiRoutes()
	s.coordinationRoutes()
	s.projectRoutes()
	s.liveRoutes()
	s.orderRoutes()
	s.mcpRoutes()
	s.pageRoutes()
	s.connectorRoutes()
	s.authRoutes()
	s.oauthRoutes()
	s.deliveryRoutes()

	app := http.FileServerFS(web.FS())
	m.HandleFunc("GET /app/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		app.ServeHTTP(w, r)
	})
	for _, f := range []string{"/icon.svg", "/sw.js"} {
		m.HandleFunc("GET "+f, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-cache")
			app.ServeHTTP(w, r)
		})
	}
	m.HandleFunc("GET /manifest.webmanifest", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/manifest+json")
		io.WriteString(w, `{"name":"Exemplar","short_name":"Exemplar","start_url":"/","display":"standalone","background_color":"#fdfdfe","theme_color":"#fdfdfe","icons":[{"src":"/icon.svg","sizes":"any","type":"image/svg+xml"}]}`)
	})
	for _, p := range []string{"GET /{$}", "GET /d/{id}", "GET /settings", "GET /inbox", "GET /orders", "GET /orders/{id}", "GET /collections", "GET /collections/{id}", "GET /projects", "GET /projects/{id}"} {
		m.HandleFunc(p, func(w http.ResponseWriter, r *http.Request) { s.shell(w, "", "") })
	}
	m.HandleFunc("GET /s/{token}", s.handle(s.openLink))
	m.HandleFunc("GET /s/{token}/{$}", s.handle(s.openLink))
	m.HandleFunc("GET /_x/{path...}", func(w http.ResponseWriter, r *http.Request) {
		_, name, _ := strings.Cut(r.PathValue("path"), "/") // first part is a version, for caching
		b, t, ok := render.Asset(nil, name)
		if !ok || strings.HasPrefix(name, "fig/") {
			http.NotFound(w, r)
			return
		}
		h := w.Header()
		h.Set("Content-Type", t)
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Cross-Origin-Resource-Policy", "cross-origin")
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
		w.Write(b)
	})
}

func (s *Server) shell(w http.ResponseWriter, head, body string) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", shellCSP+"; frame-ancestors 'none'")
	h.Set("Cache-Control", "no-cache")
	js, css := web.Entry()
	fmt.Fprintf(w, `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Exemplar</title><meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover, interactive-widget=resizes-content"><meta name="theme-color" content="#fdfdfe" media="(prefers-color-scheme: light)"><meta name="theme-color" content="#15141a" media="(prefers-color-scheme: dark)"><link rel="icon" href="/icon.svg"><link rel="manifest" href="/manifest.webmanifest"><link rel="stylesheet" href="/app/%s"><script type="module" src="/app/%s"></script>%s</head><body><div id="app"></div>%s</body></html>`, css, js, head, body)
}

// --- preview addresses ---

// grant is what a preview address allows: one document state, for one person, for a while.
type grant struct {
	Doc      string `json:"d"`
	Version  int    `json:"v"`
	Proposal string `json:"p,omitempty"`
	By       string `json:"b"`           // principal id, "session:" and a sign-in, or "page"
	Page     string `json:"g,omitempty"` // audience and version the page had when issued
	Live     string `json:"l,omitempty"` // the files the author allowed to read live work
	Exp      int64  `json:"e"`
}

func (s *Server) sign(g grant) string {
	g.Exp = time.Now().Add(12 * time.Hour).Unix()
	b, _ := json.Marshal(g)
	m := hmac.New(sha256.New, s.key)
	m.Write(b)
	e := base64.RawURLEncoding
	return e.EncodeToString(b) + "." + e.EncodeToString(m.Sum(nil)[:18])
}

func (s *Server) verify(t string) (*grant, error) {
	a, b, _ := strings.Cut(t, ".")
	e := base64.RawURLEncoding
	raw, err1 := e.DecodeString(a)
	mac, err2 := e.DecodeString(b)
	m := hmac.New(sha256.New, s.key)
	m.Write(raw)
	var g grant
	if err1 != nil || err2 != nil || !hmac.Equal(mac, m.Sum(nil)[:18]) || json.Unmarshal(raw, &g) != nil || g.Exp < time.Now().Unix() {
		return nil, missing()
	}
	return &g, nil
}

// principalFor re-checks the access a preview was issued under.
func (s *Server) principalFor(g *grant) (*store.Principal, error) {
	if g.By == "owner" {
		return store.OwnerPrincipal("Author"), nil
	}
	if h, ok := strings.CutPrefix(g.By, "session:"); ok {
		return s.st.SessionByHash(h)
	}
	if g.By == "page" {
		pg, err := s.st.Page(g.Doc)
		if err != nil || pg.Stamp() != g.Page {
			return nil, missing()
		}
		return &store.Principal{Kind: "guest", ID: "page", Role: "view", Doc: g.Doc}, nil
	}
	return s.st.Reach(g.By, g.Doc)
}

type stateSource struct {
	s     *Server
	files map[string]store.File
	over  map[string][]byte
}

func (x stateSource) File(p string) ([]byte, bool) {
	if b, ok := x.over[p]; ok {
		return b, b != nil
	}
	f, ok := x.files[p]
	if !ok {
		return nil, false
	}
	b, err := x.s.st.Blob(f.SHA)
	return b, err == nil
}

type rendered struct {
	page *render.Page
	src  stateSource
	doc  *store.Doc
}

// state renders one document state. Versions never change, so results are kept.
func (s *Server) state(p *store.Principal, doc string, version int, proposal string) (*rendered, error) {
	var d *store.Doc
	var over map[string][]byte
	var err error
	if proposal != "" {
		d, over, err = s.st.ProposedState(p, doc, proposal)
	} else {
		d, err = s.st.Get(p, doc, version)
	}
	if err != nil {
		return nil, err
	}
	public := p.ID == "page"
	key := fmt.Sprint(doc, "@", d.Version, "#", proposal, public)
	if v, ok := s.pages.Load(key); ok {
		return v.(*rendered), nil
	}
	src := stateSource{s, map[string]store.File{}, over}
	for _, f := range d.Files {
		src.files[f.Path] = f
	}
	if public { // readers get what the page uses, and no list of the rest
		d.Files = render.Used(d.Text, d.Files, src)
		src.files = map[string]store.File{}
		for _, f := range d.Files {
			src.files[f.Path] = f
		}
	}
	out := &rendered{render.Render(d.Text, render.Options{Files: d.Files, Source: src}), src, d}
	s.pageMu.Lock()
	if s.pageN++; s.pageN > 200 {
		s.pages.Clear()
		s.pageN = 0
	}
	s.pageMu.Unlock()
	s.pages.Store(key, out)
	return out, nil
}

const sandbox = "sandbox allow-scripts allow-forms allow-popups allow-popups-to-escape-sandbox allow-modals allow-downloads allow-pointer-lock allow-presentation"

func (s *Server) servePreview(w http.ResponseWriter, r *http.Request) error {
	g, err := s.verify(r.PathValue("grant"))
	if err != nil {
		return err
	}
	p, err := s.principalFor(g)
	if err != nil {
		return err
	}
	h := w.Header()
	csp := sandbox
	if g.Proposal != "" { // code nobody accepted yet may draw, but not phone home
		o := s.cfg.URL
		csp += "; default-src " + o + "/r/" + r.PathValue("grant") + "/ " + o + "/_x/ data: blob: 'unsafe-inline' 'unsafe-eval'"
	}
	h.Set("Content-Security-Policy", csp)
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Cross-Origin-Resource-Policy", "cross-origin")
	h.Set("Cache-Control", "private, no-cache")
	name := r.PathValue("path")
	if g.Live != "" {
		if pin, err := s.livePin(p, g.Doc); err != nil || pin != g.Live {
			return missing()
		}
		base, q := s.cfg.URL+"/r/"+r.PathValue("grant")+"/", r.URL.Query()
		s.liveHead(h, base)
		if name == "" || name == "index.html" {
			if q.Get("figure") == "" {
				return missing()
			}
			if q.Get("inside") == "" {
				return s.holdLive(w, base, q)
			}
		}
	}
	if a, ok := strings.CutPrefix(name, "_x/"); ok && !strings.HasPrefix(a, "fig/") {
		if err := s.st.Require(p, g.Doc, "view"); err != nil {
			return err
		}
		if g.Live != "" { // no redirects out of a live address, not even to ourselves
			b, t, ok := render.Asset(nil, a)
			if !ok {
				return missing()
			}
			h.Set("Content-Type", t)
			w.Write(b)
			return nil
		}
		http.Redirect(w, r, "/_x/"+web.Version()+"/"+a, http.StatusFound)
		return nil
	}
	st, err := s.state(p, g.Doc, g.Version, g.Proposal)
	if err != nil {
		return err
	}
	switch {
	case name == "" || name == "index.html":
		h.Set("Content-Type", "text/html; charset=utf-8")
		if f := r.URL.Query().Get("figure"); f != "" {
			size := ""
			if n := r.URL.Query().Get("height"); cssSize.MatchString(n) {
				size = "{height=" + n + "}"
			}
			one := render.Render("![]("+(&url.URL{Path: f}).EscapedPath()+")"+size, render.Options{Files: st.doc.Files, Source: st.src})
			w.Write(bytes.Replace(one.HTML, []byte("<body>"), []byte(`<body class="solo">`), 1))
			return nil
		}
		w.Write(st.page.HTML)
		return nil
	case strings.HasPrefix(name, "_x/"):
		b, t, ok := render.Asset(func() *render.Page { return st.page }, name[3:])
		for _, f := range st.doc.Files { // a figure shown alone may not be placed in the text yet
			if ok {
				break
			}
			if render.IsCode(f.Path) {
				one := &render.Page{Figures: []*render.Built{render.Build(st.src, f.Path, "")}}
				b, t, ok = render.Asset(func() *render.Page { return one }, name[3:])
			}
		}
		if !ok {
			return missing()
		}
		h.Set("Content-Type", t)
		w.Write(b)
		return nil
	}
	b, ok := st.src.File(name)
	if !ok {
		return missing()
	}
	h.Set("Content-Type", store.Mime(name))
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(render.Rebase(name, b, func(f string) bool { _, ok := st.src.File(f); return ok })))
	return nil
}
