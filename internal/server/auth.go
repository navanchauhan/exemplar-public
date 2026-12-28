package server

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/navanchauhan/exemplar-public/internal/store"
	"golang.org/x/oauth2"
)

// signin speaks OpenID Connect to Pocket ID.
type signin struct {
	cfg  Config
	mu   sync.Mutex
	prov *oidc.Provider
	open map[string]attempt
}

type attempt struct {
	nonce, verifier, next string
	at                    time.Time
}

func (x *signin) client(ctx context.Context) (*oauth2.Config, *oidc.Provider, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.cfg.Issuer == "" || x.cfg.ClientID == "" {
		return nil, nil, &store.Err{Status: 503, Code: "no_sign_in", Message: "Sign-in is not configured on this server."}
	}
	if x.prov == nil {
		p, err := oidc.NewProvider(context.WithoutCancel(ctx), x.cfg.Issuer)
		if err != nil {
			return nil, nil, &store.Err{Status: 502, Code: "sign_in_unavailable", Message: "The sign-in service did not answer. Try again in a moment."}
		}
		x.prov = p
	}
	return &oauth2.Config{ClientID: x.cfg.ClientID, ClientSecret: x.cfg.Secret, Endpoint: x.prov.Endpoint(), RedirectURL: x.cfg.URL + "/auth/callback", Scopes: []string{"openid", "email", "profile"}}, x.prov, nil
}

// inside keeps post-sign-in redirects on this site.
func inside(next string) string {
	u, err := url.Parse(next)
	if err != nil || u.Host != "" || u.Scheme != "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.ContainsAny(next, "\\\r\n") {
		return "/"
	}
	return next
}

func (s *Server) setCookie(w http.ResponseWriter, name, value string, age int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", MaxAge: age, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: strings.HasPrefix(s.cfg.URL, "https://")})
}

const loginCookie = "exemplar_login"

func (s *Server) message(w http.ResponseWriter, status int, title, body, action string) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	fmt.Fprintf(w, `<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>%s</title><link rel="icon" href="/icon.svg"><style>:root{color-scheme:light dark}body{font:16px/1.6 system-ui,sans-serif;color:light-dark(#1d1b26,#e5e3ec);background:light-dark(#fdfdfe,#15141a);display:grid;place-items:center;min-height:90vh;margin:0;padding:24px}main{max-width:26rem}h1{font-size:1.35rem;line-height:1.3;margin:0 0 .4rem}p{margin:0 0 1.4rem;color:light-dark(#5e5b6d,#a5a2b3)}a,button{font:inherit;font-weight:600;color:#fff;background:#6431d1;border:0;border-radius:8px;padding:.6rem 1.1rem;text-decoration:none;cursor:pointer;display:inline-block}</style><main><h1>%s</h1><p>%s</p>%s</main></html>`, html.EscapeString(title), html.EscapeString(title), html.EscapeString(body), action)
}

func (s *Server) authRoutes() {
	m := s.mux
	m.HandleFunc("GET /auth/login", func(w http.ResponseWriter, r *http.Request) {
		c, _, err := s.oidc.client(r.Context())
		if err != nil {
			e := err.(*store.Err)
			s.message(w, e.Status, "Sign-in is unavailable", e.Message, `<a href="">Try again</a>`)
			return
		}
		state, a := store.NewSecret(""), attempt{store.NewSecret(""), oauth2.GenerateVerifier(), inside(r.URL.Query().Get("next")), time.Now()}
		x := s.oidc
		x.mu.Lock()
		if x.open == nil {
			x.open = map[string]attempt{}
		}
		for k, v := range x.open {
			if time.Since(v.at) > 15*time.Minute || len(x.open) > 5000 {
				delete(x.open, k)
			}
		}
		x.open[state] = a
		x.mu.Unlock()
		s.setCookie(w, loginCookie, state, 900)
		http.Redirect(w, r, c.AuthCodeURL(state, oidc.Nonce(a.nonce), oauth2.S256ChallengeOption(a.verifier)), http.StatusFound)
	})
	m.HandleFunc("GET /auth/callback", func(w http.ResponseWriter, r *http.Request) {
		again := `<a href="/auth/login">Sign in again</a>`
		q, x := r.URL.Query(), s.oidc
		ck, _ := r.Cookie(loginCookie)
		x.mu.Lock()
		a, ok := x.open[q.Get("state")]
		delete(x.open, q.Get("state"))
		x.mu.Unlock()
		if !ok || ck == nil || ck.Value != q.Get("state") || time.Since(a.at) > 15*time.Minute {
			s.message(w, 400, "That sign-in expired", "It was started too long ago, or in another browser.", again)
			return
		}
		s.setCookie(w, loginCookie, "", -1)
		if q.Get("error") != "" {
			s.message(w, 403, "Sign-in was cancelled", "Pocket ID did not confirm who you are.", again)
			return
		}
		c, prov, err := x.client(r.Context())
		if err != nil {
			s.message(w, 502, "Sign-in is unavailable", err.Error(), again)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		tok, err := c.Exchange(ctx, q.Get("code"), oauth2.VerifierOption(a.verifier))
		if err != nil {
			s.message(w, 502, "Sign-in did not finish", "Pocket ID refused the exchange. Try once more.", again)
			return
		}
		raw, _ := tok.Extra("id_token").(string)
		id, err := prov.Verifier(&oidc.Config{ClientID: s.cfg.ClientID}).Verify(ctx, raw)
		if err != nil || id.Nonce != a.nonce {
			s.message(w, 403, "Sign-in did not finish", "The answer from Pocket ID could not be verified.", again)
			return
		}
		var cl struct {
			Email    string `json:"email"`
			Verified any    `json:"email_verified"`
			Name     string `json:"name"`
			User     string `json:"preferred_username"`
		}
		id.Claims(&cl)
		verified := cl.Verified == true || cl.Verified == "true"
		if cl.Name == "" {
			cl.Name = cl.User
		}
		if cl.Name == "" {
			cl.Name = "Someone"
		}
		owner := verified && s.cfg.OwnerEmail != "" && strings.EqualFold(cl.Email, s.cfg.OwnerEmail)
		secret, err := s.st.SignIn(id.Issuer+"|"+id.Subject, cl.Email, cl.Name, owner)
		if err != nil {
			writeErr(w, err)
			return
		}
		s.setCookie(w, s.cookieName(), secret, 30*24*3600)
		http.Redirect(w, r, a.next, http.StatusFound)
	})
	m.HandleFunc("POST /auth/logout", s.handle(func(w http.ResponseWriter, r *http.Request) error {
		if !s.sameOrigin(r) {
			return &store.Err{Status: 403, Code: "cross_origin", Message: "This request came from another site."}
		}
		if c := s.cookie(r); c != "" {
			if err := s.st.SignOut(c); err != nil {
				return err
			}
		}
		s.setCookie(w, s.cookieName(), "", -1)
		return reply(w, 200, map[string]any{"ok": true})
	}))
	// One-time links made on the server itself, for the day the sign-in service is broken.
	m.HandleFunc("GET /auth/once/{code}", func(w http.ResponseWriter, r *http.Request) {
		s.message(w, 200, "Open your writing", "This link signs this browser in as the author. It works once.", `<form method="post"><button>Sign in</button></form>`)
	})
	m.HandleFunc("POST /auth/once/{code}", func(w http.ResponseWriter, r *http.Request) {
		if !s.sameOrigin(r) || !s.st.UseCode(r.PathValue("code")) {
			s.message(w, 403, "That link no longer works", "Each link works once, for ten minutes. Make another with: exemplar login-link", "")
			return
		}
		secret, err := s.st.SignIn("recovery|owner", s.cfg.OwnerEmail, "Author", true)
		if err != nil {
			writeErr(w, err)
			return
		}
		s.setCookie(w, s.cookieName(), secret, 30*24*3600)
		http.Redirect(w, r, "/", http.StatusFound)
	})
}
