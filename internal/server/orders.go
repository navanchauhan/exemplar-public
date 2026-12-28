package server

import (
	"context"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/navanchauhan/exemplar-public/internal/store"
)

type orderArg struct {
	ID string `json:"order_id"`
}
type durationArg struct {
	Seconds int `json:"seconds,omitempty"`
}

func (s *Server) orderRoutes() {
	const list = "/api/v1/orders"
	const one = list + "/{order}"
	s.mux.HandleFunc("GET "+list, s.auth(func(w http.ResponseWriter, r *http.Request) error {
		q := r.URL.Query()
		out, err := s.st.Orders(who(r), store.OrderFilter{Doc: q.Get("doc_id"), Project: q.Get("project_id"), Thread: q.Get("thread_id")})
		if err != nil {
			return err
		}
		return reply(w, 200, map[string]any{"orders": out})
	}))
	s.mux.HandleFunc("POST "+list, s.owner(func(w http.ResponseWriter, r *http.Request) error {
		var in store.OrderInput
		if err := read(w, r, &in); err != nil {
			return err
		}
		out, err := s.st.IssueOrder(who(r), in)
		if err != nil {
			return err
		}
		return reply(w, 201, out)
	}))
	s.mux.HandleFunc("GET "+one, s.auth(func(w http.ResponseWriter, r *http.Request) error {
		out, err := s.st.Order(who(r), r.PathValue("order"))
		if err != nil {
			return err
		}
		return reply(w, 200, out)
	}))
	s.mux.HandleFunc("POST "+one+"/claim", s.auth(func(w http.ResponseWriter, r *http.Request) error {
		var in durationArg
		if err := read(w, r, &in); err != nil {
			return err
		}
		out, err := s.st.ClaimOrder(who(r), r.PathValue("order"), in.Seconds)
		if err != nil {
			return err
		}
		w.Header().Set("Cache-Control", "no-store")
		return reply(w, 200, out)
	}))
	s.mux.HandleFunc("POST "+one+"/actions", s.auth(func(w http.ResponseWriter, r *http.Request) error {
		var in store.OrderAction
		if err := read(w, r, &in); err != nil {
			return err
		}
		out, err := s.st.UpdateOrder(who(r), r.PathValue("order"), in)
		if err != nil {
			return err
		}
		return reply(w, 200, out)
	}))
}
func (s *Server) orderTools(srv *mcp.Server) {
	tool(s, srv, readTool("list_orders", "List work assigned to this profile. Check the target session and dependencies before claiming."), func(_ context.Context, p *store.Principal, in store.OrderFilter) (string, error) {
		out, err := s.st.Orders(p, in)
		return compact(map[string]any{"orders": out}), err
	})
	tool(s, srv, readTool("get_order", "Read the instructions, pins, allowed proposals, decisions, progress and verification receipt for an assignment. state says where it is now: waiting, ready, claimed, blocked, review, stale or verified. The author's answer to a question, or reason for returning work, is the note of the latest reissue in history."), func(_ context.Context, p *store.Principal, in orderArg) (string, error) {
		out, err := s.st.Order(p, in.ID)
		return compact(out), err
	})
	tool(s, srv, changeTool("claim_order", "Exclusively claim an assigned, ready order for up to 300 seconds. Keep the returned lease private. Renew before expiry. After a block, a release or a reissue, claim it again. A mention alone is not an assignment."), func(_ context.Context, p *store.Principal, in struct {
		orderArg
		durationArg
	}) (string, error) {
		out, err := s.st.ClaimOrder(p, in.ID, in.Seconds)
		return compact(out), err
	})
	tool(s, srv, changeTool("update_order", "Act on an order you claimed. renew keeps the claim, progress adds a note. block asks the author a question in note and ends your claim: when get_order says ready again, read the answer in its history and claim it again. release hands it back. submit sends it for review and ends your claim: propose first with submit_review if anything should change, run check_project on that proposal for a project order, then give proposal_id and report_id. A receipt from another tool goes in the proposal as a file, byte for byte, if the scope lists its path. Read it back with read_file and proposal_id. Only the author can reissue or verify."), func(_ context.Context, p *store.Principal, in struct {
		orderArg
		store.OrderAction
	}) (string, error) {
		out, err := s.st.UpdateOrder(p, in.ID, in.OrderAction)
		return compact(out), err
	})
}
