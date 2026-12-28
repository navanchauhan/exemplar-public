package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/navanchauhan/exemplar-public/internal/assessment"
	"github.com/navanchauhan/exemplar-public/internal/porter"
	"github.com/navanchauhan/exemplar-public/internal/store"
)

type checkInput struct {
	Doc      string `json:"doc_id"`
	Proposal string `json:"proposal_id,omitempty"`
}

func (s *Server) checkProject(p *store.Principal, project string, in checkInput) (*store.Report, error) {
	v, err := s.st.Project(p, project, 0)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(v.Documents, in.Doc) {
		return nil, missing()
	}
	var d *store.Doc
	var over map[string][]byte
	if in.Proposal != "" {
		d, over, err = s.st.ProposedState(p, in.Doc, in.Proposal)
	} else {
		d, err = s.st.Get(p, in.Doc, 0)
	}
	if err != nil {
		return nil, err
	}
	src := stateSource{s, map[string]store.File{}, over}
	for _, f := range d.Files {
		src.files[f.Path] = f
	}
	rep := assessment.Check(v, d, src, in.Proposal, p.Actor())
	return rep, s.st.SaveReport(p, rep)
}
func (s *Server) projectRoutes() {
	m := s.mux
	const base = "/api/v1/projects"
	const one = base + "/{project}"
	m.HandleFunc("GET "+base, s.auth(func(w http.ResponseWriter, r *http.Request) error {
		projects, err := s.st.Projects(who(r))
		if err != nil {
			return err
		}
		return reply(w, 200, map[string]any{"projects": projects})
	}))
	type revision struct {
		store.ProjectInput
		Expected int `json:"expected_revision"`
	}
	m.HandleFunc("POST "+base, s.auth(func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			store.ProjectInput
			Collection string `json:"collection_id"`
		}
		if err := read(w, r, &in); err != nil {
			return err
		}
		v, replayed, err := s.st.CreateProject(who(r), in.ProjectInput, in.Collection, idem(r))
		if err != nil {
			return err
		}
		return again(w, replayed, struct {
			*store.Project
			Replayed bool `json:"replayed,omitempty"`
		}{v, replayed})
	}))
	m.HandleFunc("PUT "+one, s.owner(func(w http.ResponseWriter, r *http.Request) error {
		var in revision
		if err := read(w, r, &in); err != nil {
			return err
		}
		v, err := s.st.ReviseProject(who(r), r.PathValue("project"), in.Expected, in.ProjectInput)
		if err != nil {
			return err
		}
		return reply(w, 200, v)
	}))
	m.HandleFunc("GET "+one, s.auth(func(w http.ResponseWriter, r *http.Request) error {
		rev, err := qint(r, "revision")
		if err != nil {
			return err
		}
		v, err := s.st.Project(who(r), r.PathValue("project"), rev)
		if err != nil {
			return err
		}
		return reply(w, 200, v)
	}))
	m.HandleFunc("POST "+one+"/checks", s.auth(func(w http.ResponseWriter, r *http.Request) error {
		var in checkInput
		if err := read(w, r, &in); err != nil {
			return err
		}
		rep, err := s.checkProject(who(r), r.PathValue("project"), in)
		if err != nil {
			return err
		}
		return reply(w, 201, rep)
	}))
	m.HandleFunc("GET "+one+"/reports", s.auth(func(w http.ResponseWriter, r *http.Request) error {
		reps, err := s.st.Reports(who(r), r.PathValue("project"))
		if err != nil {
			return err
		}
		return reply(w, 200, map[string]any{"reports": reps})
	}))
	const talk = one + "/threads"
	m.HandleFunc("GET "+talk, s.auth(func(w http.ResponseWriter, r *http.Request) error {
		v, err := s.st.Discussions(who(r), r.PathValue("project"))
		if err != nil {
			return err
		}
		return reply(w, 200, v)
	}))
	m.HandleFunc("POST "+talk, s.auth(func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Body string `json:"body"`
			Kind string `json:"kind"`
		}
		files, err := s.posted(w, r, store.Place{Project: r.PathValue("project")}, &in)
		if err != nil {
			return err
		}
		t, replayed, err := s.st.Discuss(who(r), r.PathValue("project"), in.Kind, in.Body, idem(r), files)
		if err != nil {
			return err
		}
		return again(w, replayed, struct {
			*store.Thread
			Replayed bool `json:"replayed"`
		}{t, replayed})
	}))
	m.HandleFunc("GET "+talk+"/{thread}", s.auth(func(w http.ResponseWriter, r *http.Request) error {
		v, err := s.st.ProjectThread(who(r), r.PathValue("project"), r.PathValue("thread"))
		if err != nil {
			return err
		}
		return reply(w, 200, v)
	}))
	m.HandleFunc("POST "+talk+"/{thread}/replies", s.auth(func(w http.ResponseWriter, r *http.Request) error {
		return s.answer(w, r, store.Place{Project: r.PathValue("project")})
	}))
	m.HandleFunc("GET "+one+"/attachments/{attachment}", s.auth(func(w http.ResponseWriter, r *http.Request) error {
		return s.attachment(w, r, store.Place{Project: r.PathValue("project")})
	}))
	for action, done := range map[string]bool{"/resolve": true, "/reopen": false} {
		m.HandleFunc("POST "+talk+"/{thread}"+action, s.auth(func(w http.ResponseWriter, r *http.Request) error {
			t, err := s.st.Resolve(who(r), store.Place{Project: r.PathValue("project")}, r.PathValue("thread"), done)
			if err != nil {
				return err
			}
			return reply(w, 200, t)
		}))
	}
	m.HandleFunc("GET "+one+"/export", s.owner(func(w http.ResponseWriter, r *http.Request) error {
		id := r.PathValue("project")
		v, err := s.st.Project(who(r), id, 0)
		if err != nil {
			return err
		}
		spool, err := os.CreateTemp("", "project-*.zip")
		if err != nil {
			return err
		}
		defer os.Remove(spool.Name())
		defer spool.Close()
		if err = s.st.ExportProject(who(r), id, spool); err != nil {
			return err
		}
		if _, err = spool.Seek(0, io.SeekStart); err != nil {
			return err
		}
		w.Header().Set("Cache-Control", "no-store")
		download(w, porter.Slug(v.Name)+"-private.zip")
		_, err = io.Copy(w, spool)
		return ignore(err)
	}))
}

type collectionArg struct {
	Collection string `json:"collection_id"`
}

type projectArg struct {
	Project string `json:"project_id"`
}

func (s *Server) projectTools(srv *mcp.Server) {
	tool(s, srv, readTool("list_projects", "List the projects whose complete membership is visible to this profile."), func(_ context.Context, p *store.Principal, in struct{}) (string, error) {
		vs, err := s.st.Projects(p)
		return compact(map[string]any{"projects": vs}), err
	})
	tool(s, srv, changeTool("create_project", "Start a project around documents you may edit: a collection with a brief. Pass collection_id to give an existing collection its brief. List at least one document, new or existing: loose ones are filed in it, and one filed elsewhere stays there. create_document first if there is none. It is private: only the author, and profiles that can already read every document in it, can open it. Only the author, the person who owns this app, can change the project afterwards, so check the brief before sending it."), func(_ context.Context, p *store.Principal, in struct {
		Name         string            `json:"name,omitempty" jsonschema:"Needed unless collection_id is given"`
		Collection   string            `json:"collection_id,omitempty" jsonschema:"An existing collection without a brief"`
		Brief        string            `json:"brief,omitempty" jsonschema:"What it is for, in plain words"`
		Requirements string            `json:"requirements,omitempty" jsonschema:"What the work must meet"`
		Documents    []string          `json:"documents" jsonschema:"IDs of the documents in the project"`
		Sources      []store.Source    `json:"sources,omitempty"`
		Checks       []store.Criterion `json:"checks,omitempty"`
		Request      string            `json:"request_id,omitempty" jsonschema:"Set your own key to make retries safe: repeating the same call returns the same project"`
	}) (string, error) {
		pi := store.ProjectInput{Name: in.Name, Brief: in.Brief, Requirements: in.Requirements, Documents: in.Documents, Sources: in.Sources, Checks: in.Checks}
		var sent any = pi
		if in.Collection != "" {
			sent = []any{in.Collection, pi}
		}
		v, _, err := s.st.CreateProject(p, pi, in.Collection, retryKey(in.Request, sent))
		return compact(v), err
	})
	tool(s, srv, readTool("list_collections", "List collections of documents. One with a project has a brief, under the same ID."), func(_ context.Context, p *store.Principal, in struct{}) (string, error) {
		vs, err := s.st.Collections(p)
		return compact(map[string]any{"collections": vs}), err
	})
	tool(s, srv, readTool("read_collection", "Read a collection's documents and homepage, with the brief, orders, reports and discussions you may read."), func(_ context.Context, p *store.Principal, in collectionArg) (string, error) {
		v, err := s.st.Work(p, in.Collection)
		return compact(v), err
	})
	tool(s, srv, changeTool("create_collection", "Find the collection of exactly this name, or make an empty one. Safe to repeat. It gives nobody access to any document. A project needs create_project instead, which makes its own collection. Needs edit access that is not limited to one collection."), func(_ context.Context, p *store.Principal, in struct {
		Name string `json:"name"`
	}) (string, error) {
		c, created, err := s.st.NamedCollection(p, in.Name)
		return compact(map[string]any{"collection": c, "created": created}), err
	})
	tool(s, srv, changeTool("file_document", "File a loose document, with those under it, in a collection. Safe to repeat. It changes no words, versions, briefs or links, and never moves a document that already has a place. Refused if it would show the document to someone new."), func(_ context.Context, p *store.Principal, in struct {
		Doc string `json:"document_id"`
		collectionArg
	}) (string, error) {
		changed, err := s.st.File(p, in.Doc, in.Collection)
		return compact(map[string]any{"document_id": in.Doc, "collection_id": in.Collection, "changed": changed}), err
	})
	tool(s, srv, changeTool("set_collection_home", "Make a document in the collection its homepage, when it has none. Only the author can replace or clear one."), func(_ context.Context, p *store.Principal, in struct {
		collectionArg
		Doc string `json:"document_id"`
	}) (string, error) {
		v, err := s.st.EditCollection(p, in.Collection, store.CollectionPatch{Home: json.RawMessage(compact(in.Doc))})
		return compact(v), err
	})
	tool(s, srv, readTool("read_project", "Read a project's pinned brief, documents, evidence snapshots, and checks."), func(_ context.Context, p *store.Principal, in struct {
		projectArg
		Revision int `json:"revision,omitempty"`
	}) (string, error) {
		v, err := s.st.Project(p, in.Project, in.Revision)
		return compact(v), err
	})
	tool(s, srv, changeTool("check_project", "Check a document or proposal and record a durable report. REVIEW needs judgment. No edits are applied."), func(_ context.Context, p *store.Principal, in struct {
		projectArg
		checkInput
	}) (string, error) {
		v, err := s.checkProject(p, in.Project, in.checkInput)
		return compact(v), err
	})
	tool(s, srv, readTool("verification_history", "Read evidence for checks run against specific project and draft revisions."), func(_ context.Context, p *store.Principal, in projectArg) (string, error) {
		vs, err := s.st.Reports(p, in.Project)
		return compact(map[string]any{"reports": vs}), err
	})
}
