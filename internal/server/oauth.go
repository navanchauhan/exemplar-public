package server

import (
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"html/template"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/navanchauhan/exemplar-public/internal/store"
	"golang.org/x/time/rate"
)

type pendingConsent struct {
	Session, State string
	Expires        time.Time
	Request        store.OAuthRequest
}
type authServer struct {
	*Server
	mu            sync.Mutex
	pending       map[string]pendingConsent
	registrations *rate.Limiter
}

var clientMethods = []string{"none", "client_secret_basic", "client_secret_post"}
var grantTypes = []string{"authorization_code", "refresh_token"}

func (s *Server) oauthRoutes() {
	m := s.mux
	base := s.cfg.URL
	a := &authServer{Server: s, pending: make(map[string]pendingConsent), registrations: rate.NewLimiter(rate.Every(5*time.Second), 30)}
	resource := func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, map[string]any{"resource": base + "/mcp", "authorization_servers": []string{base}, "scopes_supported": []string{"mcp"}, "bearer_methods_supported": []string{"header"}})
	}
	m.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", resource)
	m.HandleFunc("GET /.well-known/oauth-protected-resource", resource)
	m.HandleFunc("GET /.well-known/oauth-authorization-server", func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, map[string]any{
			"issuer": base, "authorization_endpoint": base + "/oauth/authorize", "token_endpoint": base + "/oauth/token",
			"registration_endpoint": base + "/oauth/register", "revocation_endpoint": base + "/oauth/revoke",
			"grant_types_supported": grantTypes, "response_types_supported": []string{"code"},
			"code_challenge_methods_supported": []string{"S256"}, "authorization_response_iss_parameter_supported": true,
			"scopes_supported": []string{"mcp", "offline_access"}, "token_endpoint_auth_methods_supported": clientMethods,
			"revocation_endpoint_auth_methods_supported": clientMethods,
		})
	})
	m.HandleFunc("POST /oauth/register", a.register)
	m.HandleFunc("GET /oauth/authorize", a.authorize)
	m.HandleFunc("POST /oauth/authorize", a.consent)
	m.HandleFunc("POST /oauth/token", a.token)
	m.HandleFunc("POST /oauth/revoke", a.token)
}

func oauthError(w http.ResponseWriter, status int, code string) {
	if status == 401 {
		w.Header().Set("WWW-Authenticate", `Basic realm="Exemplar"`)
	}
	reply(w, status, map[string]string{"error": code})
}

var hostPart = regexp.MustCompile(`^[a-zA-Z0-9.-]+$`)

func validCallback(raw string) bool {
	if len(raw) > 2048 || strings.ContainsAny(raw, "#*\\\r\n\t ") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Opaque != "" {
		return false
	}
	if q, err := url.ParseQuery(u.RawQuery); err != nil || q.Has("code") || q.Has("state") || q.Has("iss") || q.Has("error") {
		return false
	}
	if u.Port() != "" {
		n, err := strconv.ParseUint(u.Port(), 10, 16)
		if err != nil || n == 0 {
			return false
		}
	}
	host := u.Hostname()
	ip := net.ParseIP(host)
	if (!hostPart.MatchString(host) || strings.Contains(host, "..") || strings.HasPrefix(host, ".")) && ip == nil {
		return false
	}
	return u.Scheme == "https" || (u.Scheme == "http" && u.Port() != "" && (host == "localhost" || ip.IsLoopback()))
}
func validScope(value string) bool {
	for _, f := range strings.Fields(value) {
		if f != "mcp" && f != "offline_access" {
			return false
		}
	}
	return value == "" || slices.Contains(strings.Fields(value), "mcp")
}
func media(r *http.Request) string {
	v, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return v
}
func (a *authServer) register(w http.ResponseWriter, r *http.Request) {
	if !a.registrations.Allow() {
		oauthError(w, 429, "temporarily_unavailable")
		return
	}
	var c store.OAuthClient
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16384))
	if err != nil || media(r) != "application/json" || json.Unmarshal(data, &c) != nil || len(c.Redirects) == 0 || len(c.Redirects) > 12 {
		oauthError(w, 400, "invalid_client_metadata")
		return
	}
	for _, d := range c.Redirects {
		if !validCallback(d) {
			oauthError(w, 400, "invalid_redirect_uri")
			return
		}
	}
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" {
		u, _ := url.Parse(c.Redirects[0])
		c.Name = u.Host
	}
	if c.Method == "" {
		c.Method = "client_secret_basic"
	}
	if len(c.Grants) == 0 {
		c.Grants = grantTypes
	}
	if len(c.Responses) == 0 {
		c.Responses = []string{"code"}
	}
	if len(c.Name) > 120 || strings.ContainsAny(c.Name, "\r\n\t") || !validScope(c.Scope) || !slices.Contains(clientMethods, c.Method) || !slices.Equal(c.Responses, []string{"code"}) || !slices.Contains(c.Grants, "authorization_code") {
		oauthError(w, 400, "invalid_client_metadata")
		return
	}
	for _, g := range c.Grants {
		if !slices.Contains(grantTypes, g) {
			oauthError(w, 400, "invalid_client_metadata")
			return
		}
	}
	if err := a.st.RegisterOAuthClient(&c); err != nil {
		if e, ok := err.(*store.Err); ok && e.Status == 429 {
			oauthError(w, 429, "temporarily_unavailable")
		} else {
			oauthError(w, 500, "server_error")
		}
		return
	}
	reply(w, 201, c)
}
func params(raw string) (url.Values, bool) {
	if len(raw) > 16384 {
		return nil, false
	}
	v, err := url.ParseQuery(raw)
	if err != nil {
		return nil, false
	}
	for _, field := range v {
		if len(field) != 1 {
			return nil, false
		}
	}
	return v, true
}
func postParams(w http.ResponseWriter, r *http.Request) (url.Values, bool) {
	if media(r) != "application/x-www-form-urlencoded" || r.URL.RawQuery != "" {
		return nil, false
	}
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16384))
	if err != nil {
		return nil, false
	}
	return params(string(b))
}
func privatePage(w http.ResponseWriter) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
}
func (a *authServer) authorize(w http.ResponseWriter, r *http.Request) {
	privatePage(w)
	q, ok := params(r.URL.RawQuery)
	if !ok || q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || len(q.Get("state")) > 2048 || q.Has("request_uri") || q.Has("request") {
		oauthError(w, 400, "invalid_request")
		return
	}
	req := store.OAuthRequest{Client: q.Get("client_id"), Redirect: q.Get("redirect_uri"), Resource: q.Get("resource"), Scope: q.Get("scope"), Challenge: q.Get("code_challenge")}
	c, err := a.st.OAuthClient(req.Client)
	digest, decodeErr := base64.RawURLEncoding.DecodeString(req.Challenge)
	if err != nil || !slices.Contains(c.Redirects, req.Redirect) || decodeErr != nil || len(digest) != 32 || len(req.Challenge) != 43 {
		oauthError(w, 400, "invalid_request")
		return
	}
	if req.Resource != a.cfg.URL+"/mcp" {
		oauthError(w, 400, "invalid_target")
		return
	}
	if !validScope(req.Scope) {
		oauthError(w, 400, "invalid_scope")
		return
	}
	if req.Scope == "" {
		req.Scope = "mcp"
	}
	p, err := a.st.Session(a.cookie(r))
	if err != nil {
		http.Redirect(w, r, "/auth/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusFound)
		return
	}
	if !a.st.OIDCOwner(p, a.cfg.Issuer) {
		oauthError(w, 403, "access_denied")
		return
	}
	agents, err := a.st.Agents()
	if err != nil {
		oauthError(w, 500, "server_error")
		return
	}
	cols, err := a.st.Collections(p)
	if err != nil {
		oauthError(w, 500, "server_error")
		return
	}
	nonce := store.NewSecret("")
	a.mu.Lock()
	for k, x := range a.pending {
		if time.Now().After(x.Expires) {
			delete(a.pending, k)
		}
	}
	if len(a.pending) >= 200 {
		a.mu.Unlock()
		oauthError(w, 429, "temporarily_unavailable")
		return
	}
	a.pending[nonce] = pendingConsent{p.Sess, q.Get("state"), time.Now().Add(10 * time.Minute), req}
	a.mu.Unlock()
	u, _ := url.Parse(req.Redirect)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'self' "+u.Scheme+"://"+u.Host)
	consentForm.Execute(w, map[string]any{"Nonce": nonce, "Name": c.Name, "Destination": u.Host, "Redirect": req.Redirect, "Agents": agents, "Collections": cols})
}
func (a *authServer) consent(w http.ResponseWriter, r *http.Request) {
	privatePage(w)
	v, ok := postParams(w, r)
	p, err := a.st.Session(a.cookie(r))
	if !ok || !a.sameOrigin(r) || err != nil || !a.st.OIDCOwner(p, a.cfg.Issuer) {
		oauthError(w, 403, "access_denied")
		return
	}
	a.mu.Lock()
	x, ok := a.pending[v.Get("consent")]
	if ok && x.Session == p.Sess {
		delete(a.pending, v.Get("consent"))
	}
	a.mu.Unlock()
	if !ok || p.Sess != x.Session || time.Now().After(x.Expires) {
		oauthError(w, 403, "access_denied")
		return
	}
	dest, _ := url.Parse(x.Request.Redirect)
	q := dest.Query()
	q.Set("iss", a.cfg.URL)
	if x.State != "" {
		q.Set("state", x.State)
	}
	switch v.Get("decision") {
	case "deny":
		q.Set("error", "access_denied")
	case "allow":
		d := store.Delegation{Agent: v.Get("agent_id"), Collection: v.Get("collection_id"), Role: v.Get("role"), Handle: v.Get("handle"), Name: v.Get("name")}
		code, err := a.st.Authorize(r.Context(), p, a.cfg.Issuer, x.Request, d)
		if err != nil {
			oauthError(w, 400, "invalid_request")
			return
		}
		q.Set("code", code)
	default:
		oauthError(w, 400, "invalid_request")
		return
	}
	dest.RawQuery = q.Encode()
	http.Redirect(w, r, dest.String(), http.StatusSeeOther)
}

var validVerifier = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)

func (a *authServer) token(w http.ResponseWriter, r *http.Request) {
	privatePage(w)
	v, ok := postParams(w, r)
	if !ok {
		oauthError(w, 400, "invalid_request")
		return
	}
	id, secret, method := v.Get("client_id"), v.Get("client_secret"), "none"
	if r.Header.Get("Authorization") != "" {
		i, k, ok := r.BasicAuth()
		if !ok || v.Has("client_secret") || (id != "" && id != i) {
			oauthError(w, 401, "invalid_client")
			return
		}
		id, secret, method = i, k, "client_secret_basic"
	} else if secret != "" {
		method = "client_secret_post"
	}
	c, err := a.st.OAuthClient(id)
	if err != nil || c.Method != method || !c.VerifyPassword(secret) {
		oauthError(w, 401, "invalid_client")
		return
	}
	if r.URL.Path == "/oauth/revoke" {
		if v.Get("token") == "" {
			oauthError(w, 400, "invalid_request")
			return
		}
		if err := a.st.RevokeOAuth(c, a.cfg.URL+"/mcp", v.Get("token")); err != nil {
			oauthError(w, 500, "server_error")
			return
		}
		w.WriteHeader(200)
		return
	}
	if v.Get("resource") != a.cfg.URL+"/mcp" {
		oauthError(w, 400, "invalid_target")
		return
	}
	e := store.Exchange{Client: id, Secret: secret, Resource: v.Get("resource"), Scope: v.Get("scope")}
	if !validScope(e.Scope) {
		oauthError(w, 400, "invalid_scope")
		return
	}
	switch v.Get("grant_type") {
	case "authorization_code":
		e.Code, e.Verifier, e.Redirect = v.Get("code"), v.Get("code_verifier"), v.Get("redirect_uri")
		if e.Code == "" || !validVerifier.MatchString(e.Verifier) || !slices.Contains(c.Redirects, e.Redirect) {
			oauthError(w, 400, "invalid_grant")
			return
		}
	case "refresh_token":
		e.Refresh = v.Get("refresh_token")
		if e.Refresh == "" {
			oauthError(w, 400, "invalid_grant")
			return
		}
	default:
		oauthError(w, 400, "unsupported_grant_type")
		return
	}
	pair, err := a.st.Exchange(r.Context(), e)
	if err != nil {
		oauthError(w, 400, "invalid_grant")
		return
	}
	reply(w, 200, pair)
}

//go:embed consent.html
var consentMarkup string
var consentForm = template.Must(template.New("consent").Parse(consentMarkup))
