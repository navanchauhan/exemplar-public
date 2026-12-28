package server

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/navanchauhan/exemplar-public/internal/change"
	"github.com/navanchauhan/exemplar-public/internal/porter"
	"github.com/navanchauhan/exemplar-public/internal/render"
	"github.com/navanchauhan/exemplar-public/internal/store"
)

func qint(r *http.Request, k string) (int, error) {
	v := r.URL.Query().Get(k)
	if v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, bad("%s must be a whole number.", k)
	}
	return n, nil
}

func status(created bool) int {
	if created {
		return 201
	}
	return 200
}

func idem(r *http.Request) string {
	k := r.Header.Get("Idempotency-Key")
	return k[:min(len(k), 200)]
}

func (s *Server) apiRoutes() {
	m, D := s.mux, "/api/v1/docs/{doc}"
	m.HandleFunc("GET /api/v1/me", s.auth(func(w http.ResponseWriter, r *http.Request) error {
		p := who(r)
		var doc *string
		if p.Doc != "" {
			if err := s.st.Require(p, p.Doc, "view"); err != nil {
				return err
			}
			doc = &p.Doc
		}
		return reply(w, 200, map[string]any{"kind": p.Kind, "name": p.Name, "role": p.Role, "doc_id": doc, "url": s.cfg.URL, "sample": s.cfg.AnthropicKey != ""})
	}))
	m.HandleFunc("GET /api/v1/docs", s.auth(func(w http.ResponseWriter, r *http.Request) error {
		q := r.URL.Query()
		ds, err := s.st.List(who(r), store.ListOpts{Q: q.Get("q"), Collection: q.Get("collection"), Trash: q.Get("trash") == "1"})
		if err != nil {
			return err
		}
		return reply(w, 200, map[string]any{"docs": ds})
	}))
	m.HandleFunc("POST /api/v1/docs", s.auth(func(w http.ResponseWriter, r *http.Request) error {
		var in store.NewDoc
		if err := read(w, r, &in); err != nil {
			return err
		}
		d, created, err := s.st.Create(who(r), in)
		if err != nil {
			return err
		}
		return reply(w, status(created), d)
	}))
	m.HandleFunc("GET "+D, s.auth(func(w http.ResponseWriter, r *http.Request) error {
		v, err := qint(r, "version")
		if err != nil {
			return err
		}
		d, err := s.st.Get(who(r), r.PathValue("doc"), v)
		if err != nil {
			return err
		}
		return reply(w, 200, d)
	}))
	m.HandleFunc("PUT "+D+"/content", s.auth(func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Text  *string `json:"text"`
			Base  int     `json:"base_version"`
			Merge bool    `json:"merge"`
			Note  string  `json:"note"`
		}
		if err := read(w, r, &in); err != nil {
			return err
		}
		if in.Text == nil || in.Base == 0 {
			if err := s.st.Require(who(r), r.PathValue("doc"), "edit"); err != nil {
				return err
			}
			return bad("Send text and the base_version you read.")
		}
		v, changed, merged, err := s.st.WriteText(who(r), r.PathValue("doc"), *in.Text, in.Base, in.Merge, in.Note)
		if err != nil {
			return err
		}
		return reply(w, 200, map[string]any{"version": v, "changed": changed, "merged": merged})
	}))
	m.HandleFunc("PATCH "+D, s.auth(func(w http.ResponseWriter, r *http.Request) error {
		var in store.Patch
		if err := read(w, r, &in); err != nil {
			return err
		}
		d, err := s.st.Patch(who(r), r.PathValue("doc"), in)
		if err != nil {
			return err
		}
		return reply(w, 200, d)
	}))
	trash := func(gone bool) http.HandlerFunc {
		return s.auth(func(w http.ResponseWriter, r *http.Request) error {
			d, err := s.st.SetDeleted(who(r), r.PathValue("doc"), gone)
			if err != nil {
				return err
			}
			return reply(w, 200, d)
		})
	}
	m.HandleFunc("DELETE "+D, trash(true))
	m.HandleFunc("POST "+D+"/recover", trash(false))
	m.HandleFunc("POST "+D+"/updates", s.auth(func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Version int               `json:"version"`
			Client  string            `json:"client_id"`
			Updates []json.RawMessage `json:"updates"`
		}
		if err := read(w, r, &in); err != nil {
			return err
		}
		if strings.ContainsRune(in.Client, '\uFFFD') {
			return bad("client_id holds half of a character.")
		}
		v, err := s.st.Push(who(r), r.PathValue("doc"), in.Version, in.Client, in.Updates)
		if err != nil {
			return err
		}
		return reply(w, 200, map[string]any{"version": v})
	}))
	m.HandleFunc("GET "+D+"/updates", s.auth(func(w http.ResponseWriter, r *http.Request) error {
		since, err := qint(r, "since")
		if err != nil {
			return err
		}
		u, v, err := s.st.Updates(who(r), r.PathValue("doc"), since)
		if err != nil {
			return err
		}
		return reply(w, 200, map[string]any{"version": v, "updates": u})
	}))
	m.HandleFunc("GET "+D+"/events", s.auth(s.events))
	m.HandleFunc("POST "+D+"/presence", s.auth(s.presence))
	m.HandleFunc("GET "+D+"/history", s.auth(func(w http.ResponseWriter, r *http.Request) error {
		v, h, err := s.st.History(who(r), r.PathValue("doc"))
		if err != nil {
			return err
		}
		return reply(w, 200, map[string]any{"version": v, "revisions": h})
	}))
	m.HandleFunc("GET "+D+"/diff", s.auth(func(w http.ResponseWriter, r *http.Request) error {
		p, id := who(r), r.PathValue("doc")
		from, e1 := qint(r, "from")
		to, e2 := qint(r, "to")
		if e1 != nil || e2 != nil {
			return bad("from and to must be versions.")
		}
		if err := s.st.Require(p, id, "view"); err != nil {
			return err
		}
		if to == 0 {
			_, to, _ = s.st.Updates(p, id, 1<<40)
		}
		if from == 0 {
			from = max(1, to-1)
		}
		seg, files, err := s.st.DiffVersions(p, id, from, to)
		if err != nil {
			return err
		}
		return reply(w, 200, map[string]any{"from": from, "to": to, "segments": seg, "files": files})
	}))
	m.HandleFunc("POST "+D+"/revert", s.auth(func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Version int `json:"version"`
		}
		if err := read(w, r, &in); err != nil {
			return err
		}
		v, err := s.st.Revert(who(r), r.PathValue("doc"), in.Version)
		if err != nil {
			return err
		}
		return reply(w, 200, map[string]any{"version": v})
	}))

	// Files.
	m.HandleFunc("GET "+D+"/files/{path...}", s.auth(func(w http.ResponseWriter, r *http.Request) error {
		v, err := qint(r, "version")
		if err != nil {
			return err
		}
		var d *store.Doc
		var over map[string][]byte
		if pr := r.URL.Query().Get("proposal"); pr != "" {
			d, over, err = s.st.ProposedState(who(r), r.PathValue("doc"), pr)
		} else {
			d, err = s.st.Get(who(r), r.PathValue("doc"), v)
		}
		if err != nil {
			return err
		}
		src := stateSource{s, map[string]store.File{}, over}
		for _, f := range d.Files {
			src.files[f.Path] = f
		}
		b, ok := src.File(r.PathValue("path"))
		if !ok {
			return missing()
		}
		h := w.Header()
		h.Set("Content-Type", "application/octet-stream")
		h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
		h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": r.PathValue("path")[strings.LastIndex(r.PathValue("path"), "/")+1:]}))
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-SHA256", store.SHA(b))
		w.Write(b)
		return nil
	}))
	m.HandleFunc("PUT "+D+"/files/{path...}", s.auth(func(w http.ResponseWriter, r *http.Request) error {
		if err := s.st.Require(who(r), r.PathValue("doc"), "edit"); err != nil {
			return err
		}
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, store.MaxFile))
		if err != nil {
			return err
		}
		str := string(b)
		_, files, err := s.st.SetFiles(who(r), r.PathValue("doc"), []store.FileChange{{Path: r.PathValue("path"), Content: &str, BaseSHA: r.URL.Query().Get("base_sha")}})
		if err != nil {
			return err
		}
		for _, f := range files {
			if f.Path == r.PathValue("path") {
				return reply(w, 200, f)
			}
		}
		return missing()
	}))
	m.HandleFunc("POST "+D+"/files", s.auth(func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Files []store.FileChange `json:"files"`
		}
		if err := s.st.Require(who(r), r.PathValue("doc"), "edit"); err != nil {
			return err
		}
		if err := read(w, r, &in); err != nil {
			return err
		}
		v, files, err := s.st.SetFiles(who(r), r.PathValue("doc"), in.Files)
		if err != nil {
			return err
		}
		return reply(w, 200, map[string]any{"version": v, "files": files})
	}))
	m.HandleFunc("GET "+D+"/build", s.auth(func(w http.ResponseWriter, r *http.Request) error {
		out, err := s.build(who(r), r.PathValue("doc"), r.URL.Query().Get("proposal"))
		if err != nil {
			return err
		}
		return reply(w, 200, out)
	}))

	// Feedback.
	m.HandleFunc("GET "+D+"/feedback", s.auth(func(w http.ResponseWriter, r *http.Request) error {
		f, err := s.st.Feedback(who(r), r.PathValue("doc"))
		if err != nil {
			return err
		}
		return reply(w, 200, f)
	}))
	m.HandleFunc("POST "+D+"/reviews", s.auth(func(w http.ResponseWriter, r *http.Request) error {
		var in store.ReviewIn
		if err := read(w, r, &in); err != nil {
			return err
		}
		id, replayed, err := s.st.SubmitReview(who(r), r.PathValue("doc"), in, idem(r))
		if err != nil {
			return err
		}
		return again(w, replayed, map[string]any{"review_id": id, "replayed": replayed})
	}))
	m.HandleFunc("POST "+D+"/threads", s.auth(func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			store.CommentIn
			Base int `json:"base_version"`
		}
		files, err := s.posted(w, r, store.Place{Doc: r.PathValue("doc")}, &in)
		if err != nil {
			return err
		}
		in.Files = files
		t, replayed, err := s.st.AddThread(who(r), r.PathValue("doc"), in.Base, in.CommentIn, idem(r))
		if err != nil {
			return err
		}
		return again(w, replayed, struct {
			*store.Thread
			Replayed bool `json:"replayed"`
		}{t, replayed})
	}))
	m.HandleFunc("POST "+D+"/threads/{thread}/replies", s.auth(func(w http.ResponseWriter, r *http.Request) error {
		return s.answer(w, r, store.Place{Doc: r.PathValue("doc")})
	}))
	m.HandleFunc("GET "+D+"/attachments/{attachment}", s.auth(func(w http.ResponseWriter, r *http.Request) error {
		return s.attachment(w, r, store.Place{Doc: r.PathValue("doc")})
	}))
	resolve := func(done bool) http.HandlerFunc {
		return s.auth(func(w http.ResponseWriter, r *http.Request) error {
			t, err := s.st.Resolve(who(r), store.Place{Doc: r.PathValue("doc")}, r.PathValue("thread"), done)
			if err != nil {
				return err
			}
			return reply(w, 200, t)
		})
	}
	m.HandleFunc("POST "+D+"/threads/{thread}/resolve", resolve(true))
	m.HandleFunc("POST "+D+"/threads/{thread}/reopen", resolve(false))
	m.HandleFunc("POST "+D+"/proposals/{proposal}/decision", s.auth(func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Decision   string   `json:"decision"`
			Resolution []string `json:"resolution"`
			Expected   int      `json:"expected_version"`
		}
		if err := read(w, r, &in); err != nil {
			return err
		}
		pr, v, replayed, err := s.st.Decide(who(r), r.PathValue("doc"), r.PathValue("proposal"), in.Decision, in.Resolution, in.Expected)
		if err != nil {
			return err
		}
		return reply(w, 200, map[string]any{"proposal": pr, "version": v, "replayed": replayed})
	}))
	ign := func(on bool) http.HandlerFunc {
		return s.auth(func(w http.ResponseWriter, r *http.Request) error {
			v, err := s.st.Ignore(who(r), r.PathValue("doc"), r.PathValue("review"), on)
			if err != nil {
				return err
			}
			return reply(w, 200, v)
		})
	}
	m.HandleFunc("POST "+D+"/reviews/{review}/ignore", ign(true))
	m.HandleFunc("POST "+D+"/reviews/{review}/unignore", ign(false))

	// Access.
	dress := func(l *store.Link) *store.Link {
		l.URL = s.cfg.URL + "/s/" + l.Token
		l.MCP = l.URL + "/mcp"
		return l
	}
	need := func(next func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
		return s.owner(func(w http.ResponseWriter, r *http.Request) error {
			if err := s.st.Require(who(r), r.PathValue("doc"), "owner"); err != nil {
				return err
			}
			return next(w, r)
		})
	}
	m.HandleFunc("GET "+D+"/links", need(func(w http.ResponseWriter, r *http.Request) error {
		ls, err := s.st.Links(r.PathValue("doc"))
		if err != nil {
			return err
		}
		for i := range ls {
			dress(&ls[i])
		}
		return reply(w, 200, map[string]any{"links": ls})
	}))
	m.HandleFunc("POST "+D+"/links", need(func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Role, Label string
			In          *int   `json:"expires_in"`
			At          string `json:"expires_at"`
		}
		if err := read(w, r, &in); err != nil {
			return err
		}
		l, err := s.st.CreateLink(r.PathValue("doc"), in.Role, in.Label, in.In, in.At)
		if err != nil {
			return err
		}
		return reply(w, 201, dress(l))
	}))
	m.HandleFunc("DELETE "+D+"/links/{link}", need(func(w http.ResponseWriter, r *http.Request) error {
		l, err := s.st.RevokeLink(r.PathValue("doc"), r.PathValue("link"))
		if err != nil {
			return err
		}
		return reply(w, 200, dress(l))
	}))
	m.HandleFunc("GET /api/v1/tokens", s.owner(func(w http.ResponseWriter, r *http.Request) error {
		t, err := s.st.Tokens()
		if err != nil {
			return err
		}
		return reply(w, 200, map[string]any{"tokens": t, "mcp_url": s.cfg.URL + "/mcp"})
	}))
	m.HandleFunc("POST /api/v1/tokens", s.owner(func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Name, Role string
			Agent      string  `json:"agent_id"`
			Collection *string `json:"collection_id"`
			In         *int    `json:"expires_in"`
			At         string  `json:"expires_at"`
		}
		if err := read(w, r, &in); err != nil {
			return err
		}
		t, err := s.st.CreateToken(in.Name, in.Role, in.Agent, in.Collection, in.In, in.At)
		if err != nil {
			return err
		}
		return reply(w, 201, t)
	}))
	m.HandleFunc("DELETE /api/v1/tokens/{token}", s.owner(func(w http.ResponseWriter, r *http.Request) error {
		t, err := s.st.RevokeToken(r.PathValue("token"))
		if err != nil {
			return err
		}
		return reply(w, 200, t)
	}))

	// Collections.
	m.HandleFunc("GET /api/v1/collections", s.auth(func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.st.Collections(who(r))
		if err != nil {
			return err
		}
		return reply(w, 200, map[string]any{"collections": c})
	}))
	m.HandleFunc("POST /api/v1/collections", s.auth(func(w http.ResponseWriter, r *http.Request) error {
		var in struct{ Name string }
		if err := read(w, r, &in); err != nil {
			return err
		}
		c, err := s.st.CreateCollection(who(r), in.Name)
		if err != nil {
			return err
		}
		return reply(w, 201, c)
	}))
	m.HandleFunc("GET /api/v1/collections/{id}", s.auth(func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.st.Collection(who(r), r.PathValue("id"))
		if err != nil {
			return err
		}
		return reply(w, 200, c)
	}))
	m.HandleFunc("GET /api/v1/collections/{id}/work", s.auth(func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.st.Work(who(r), r.PathValue("id"))
		if err != nil {
			return err
		}
		return reply(w, 200, c)
	}))
	m.HandleFunc("PATCH /api/v1/collections/{id}", s.auth(func(w http.ResponseWriter, r *http.Request) error {
		var in store.CollectionPatch
		if err := read(w, r, &in); err != nil {
			return err
		}
		c, err := s.st.EditCollection(who(r), r.PathValue("id"), in)
		if err != nil {
			return err
		}
		return reply(w, 200, c)
	}))
	m.HandleFunc("DELETE /api/v1/collections/{id}", s.owner(func(w http.ResponseWriter, r *http.Request) error {
		if err := s.st.DeleteCollection(who(r), r.PathValue("id")); err != nil {
			return err
		}
		return reply(w, 200, map[string]any{"id": r.PathValue("id")})
	}))

	// Previews and portability.
	m.HandleFunc("GET /r/{grant}/{path...}", s.handle(s.servePreview))
	m.HandleFunc("POST "+D+"/render", s.auth(func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Version  int
			Proposal string
			Live     bool
			Check    string
		}
		if err := read(w, r, &in); err != nil {
			return err
		}
		if in.Live && (in.Version != 0 || in.Proposal != "") {
			return bad("Live work is only for the draft as it is now.")
		}
		u, v, err := s.previewURL(who(r), r.PathValue("doc"), in.Version, in.Proposal, in.Live)
		if err == nil && in.Live {
			err = s.isolated(who(r), r.PathValue("doc"), in.Check, r.Header)
		}
		if err != nil {
			return err
		}
		return reply(w, 200, map[string]any{"url": u, "version": v})
	}))
	m.HandleFunc("GET "+D+"/export", s.auth(func(w http.ResponseWriter, r *http.Request) error {
		v, err := qint(r, "version")
		if err != nil {
			return err
		}
		st, err := s.state(who(r), r.PathValue("doc"), v, "")
		if err != nil {
			return err
		}
		name := porter.Slug(st.doc.Title)
		f := r.URL.Query().Get("format")
		if f != "site" && f != "markdown" && f != "" {
			return bad("format must be site or markdown.")
		}
		w.Header().Set("Cache-Control", "no-store")
		if f == "markdown" {
			download(w, name+"-markdown.zip")
			return ignore(porter.ExportMarkdown(w, st.doc, st.src))
		}
		b, warnings, err := porter.ExportSite(r.Context(), st.doc, st.src)
		if err != nil {
			return err
		}
		if len(warnings) > 0 {
			j, _ := json.Marshal(warnings)
			w.Header().Set("X-Exemplar-Warnings", asciiJSON(j))
		}
		download(w, name+"-site.zip")
		w.Write(b)
		return nil
	}))
	m.HandleFunc("POST /api/v1/import", s.owner(func(w http.ResponseWriter, r *http.Request) error {
		z, done, err := spool(w, r)
		if err != nil {
			return err
		}
		defer done()
		rep, err := porter.Import(s.st, who(r), z)
		if err != nil {
			return err
		}
		return reply(w, 200, rep)
	}))
	m.HandleFunc("GET /api/v1/archive", s.owner(func(w http.ResponseWriter, r *http.Request) error {
		download(w, "exemplar-archive.zip")
		if err := s.st.Archive(w); err != nil {
			panic(http.ErrAbortHandler) // a cut-off archive must look cut off
		}
		return nil
	}))
}

func asciiJSON(b []byte) string {
	var o strings.Builder
	for _, r := range string(b) {
		if r < 127 && r >= 32 {
			o.WriteRune(r)
		} else {
			for _, u := range change.FromString(string(r)) {
				fmt.Fprintf(&o, `\u%04x`, u)
			}
		}
	}
	return o.String()
}

func download(w http.ResponseWriter, name string) {
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
}

// spool puts an uploaded zip on disk so that large imports do not live in memory.
func spool(w http.ResponseWriter, r *http.Request) (*zip.Reader, func(), error) {
	f, err := os.CreateTemp("", "exemplar-import-*")
	if err != nil {
		return nil, nil, err
	}
	done := func() { f.Close(); os.Remove(f.Name()) }
	n, err := io.Copy(f, http.MaxBytesReader(w, r.Body, 1<<30))
	if err != nil {
		done()
		return nil, nil, err
	}
	z, err := zip.NewReader(f, n)
	if err != nil {
		done()
		return nil, nil, bad("That is not a zip file.")
	}
	return z, done, nil
}

// again answers a request that remembers its own retries.
func again(w http.ResponseWriter, replayed bool, v any) error {
	if replayed {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	return reply(w, status(!replayed), v)
}

func (s *Server) previewURL(p *store.Principal, doc string, version int, proposal string, live bool) (string, int, error) {
	pin := ""
	if live {
		var err error
		if pin, err = s.livePin(p, doc); err != nil {
			return "", 0, err
		}
	}
	need := "view"
	if proposal != "" {
		need = "comment"
	}
	if err := s.st.Require(p, doc, need); err != nil {
		return "", 0, err
	}
	st, err := s.state(p, doc, version, proposal)
	if err != nil {
		return "", 0, err
	}
	if live && store.FilesPin(st.doc.Files) != pin { // changed while this was being made
		return "", 0, store.ErrNotLive
	}
	g := grant{Doc: doc, Version: st.doc.Version, Proposal: proposal, By: p.ID, Live: pin}
	if p.Sess != "" {
		g.By = "session:" + p.Sess
	}
	return s.cfg.URL + "/r/" + s.sign(g) + "/", st.doc.Version, nil
}

type buildReport struct {
	OK      bool            `json:"ok"`
	Figures []*render.Built `json:"figures"`
	Remote  []string        `json:"remote,omitempty"`
}

// build reports on every figure the page uses, plus any proposed code that is not yet placed in it.
func (s *Server) build(p *store.Principal, doc, proposal string) (*buildReport, error) {
	st, err := s.state(p, doc, 0, proposal)
	if err != nil {
		return nil, err
	}
	out := &buildReport{OK: true, Figures: []*render.Built{}, Remote: st.page.Remote}
	seen := map[string]bool{}
	for _, f := range st.page.Figures {
		seen[f.Path] = true
		out.Figures = append(out.Figures, f)
		out.OK = out.OK && f.OK
	}
	for path := range st.src.over {
		if b, ok := st.src.File(path); ok && !seen[path] && strings.HasPrefix(store.Mime(path), "text/") {
			f := render.Check(st.src, path, b)
			if f != nil {
				out.Figures = append(out.Figures, f)
				out.OK = out.OK && f.OK
			}
		}
	}
	return out, nil
}
