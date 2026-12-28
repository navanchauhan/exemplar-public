package server

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"html"
	"net/http"
	"net/url"

	"github.com/navanchauhan/exemplar-public/internal/store"
)

func (s *Server) liveRoutes() {
	const at = "/api/v1/docs/{doc}/live"
	answer := func(w http.ResponseWriter, v any, err error) error {
		if err != nil {
			return err
		}
		return reply(w, 200, v)
	}
	s.mux.HandleFunc("GET "+at, s.owner(func(w http.ResponseWriter, r *http.Request) error {
		v, err := s.st.Live(who(r), r.PathValue("doc"))
		return answer(w, v, err)
	}))
	s.mux.HandleFunc("PUT "+at, s.owner(func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Pin        string `json:"files_pin"`
			Collection string `json:"collection_id"`
		}
		if err := read(w, r, &in); err != nil {
			return err
		}
		v, err := s.st.AllowLive(who(r), r.PathValue("doc"), in.Collection, in.Pin)
		return answer(w, v, err)
	}))
	s.mux.HandleFunc("DELETE "+at, s.owner(func(w http.ResponseWriter, r *http.Request) error {
		v, err := s.st.EndLive(who(r), r.PathValue("doc"))
		return answer(w, v, err)
	}))
	s.mux.HandleFunc("GET "+at+"/work", s.owner(func(w http.ResponseWriter, r *http.Request) error {
		v, err := s.st.LiveWork(who(r), r.PathValue("doc"))
		if err == nil {
			err = s.isolated(who(r), r.PathValue("doc"), r.URL.Query().Get("check"), r.Header)
		}
		if err == nil {
			w.Header().Set("Cache-Control", "no-store")
		}
		return answer(w, v, err)
	}))
	s.mux.HandleFunc("POST "+at+"/check", s.owner(func(w http.ResponseWriter, r *http.Request) error {
		if _, err := s.st.Live(who(r), r.PathValue("doc")); err != nil {
			return err
		}
		id, u, err := s.beginCheck(who(r), r.PathValue("doc"), r.Header)
		return answer(w, map[string]string{"id": id, "url": u}, err)
	}))
	s.mux.HandleFunc("GET /live-check/{secret}/{path...}", s.handle(s.serveCheck))
	s.mux.HandleFunc("POST /live-check/{secret}/{path...}", s.handle(s.serveCheck))
}

// livePin is the set of files a live address was made for, or an error when the author has not allowed it as it stands.
func (s *Server) livePin(p *store.Principal, doc string) (string, error) {
	v, err := s.st.Live(p, doc)
	if err != nil {
		return "", err
	}
	if v.State != "on" {
		return "", store.ErrNotLive
	}
	return v.Pin, nil
}

// A live figure has work to read, so it gets less than other previews: no popups, forms, downloads or other sites.
const (
	liveSandbox = "sandbox allow-scripts allow-pointer-lock"
	holderStyle = `html,body{margin:0;height:100%}iframe{border:0;display:block;width:100%;height:100%}`
	// The holder exists for its policy: a frame's navigation is judged by the page around it, and the application's own
	// policy has to allow other sites for embeds. It passes messages through and keeps the colours in step.
	holderScript = `addEventListener("message",e=>{const f=document.querySelector("iframe");if(e.source===parent){if(e.data&&e.data.t==="theme")document.documentElement.style.colorScheme=e.data.theme==="dark"?"dark":"light";f.contentWindow.postMessage(e.data,"*")}else if(f&&e.source===f.contentWindow)parent.postMessage(e.data,"*")})`
)

func inlineHash(s string) string {
	h := sha256.Sum256([]byte(s))
	return "'sha256-" + base64.StdEncoding.EncodeToString(h[:]) + "'"
}

// liveHead locks down everything served from a live address.
func (s *Server) liveHead(h http.Header, base string) {
	h.Set("Content-Security-Policy", liveSandbox+"; default-src "+base+" data: blob: 'unsafe-inline' 'unsafe-eval'; frame-src 'none'; object-src 'none'; form-action 'none'; base-uri 'none'")
	// This also covers what a content policy cannot: WebRTC, preconnects and name lookups.
	h.Set("Connection-Allowlist", onlyTo(base))
	h.Set("X-DNS-Prefetch-Control", "off")
	h.Set("Referrer-Policy", "no-referrer")
}

func (s *Server) holdLive(w http.ResponseWriter, base string, q url.Values) error {
	q.Set("inside", "1")
	h := w.Header()
	h.Set("Content-Security-Policy", liveSandbox+"; default-src 'none'; script-src "+inlineHash(holderScript)+"; style-src "+inlineHash(holderStyle)+"; frame-src "+base+"; form-action 'none'; base-uri 'none'; frame-ancestors "+s.cfg.URL)
	h.Set("Content-Type", "text/html; charset=utf-8")
	_, err := fmt.Fprintf(w, `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Live figure</title><style>%s</style><script>%s</script></head><body><iframe title="Live figure" sandbox="allow-scripts allow-pointer-lock" src="%s"></iframe></body></html>`, holderStyle, holderScript, html.EscapeString(base+"?"+q.Encode()))
	return err
}
