package server

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/navanchauhan/exemplar-public/internal/store"
)

// posted reads what someone wants to say into v: the JSON alone, or a form holding it and its files.
func (s *Server) posted(w http.ResponseWriter, r *http.Request, at store.Place, v any) ([]store.Upload, error) {
	kind, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if kind != "multipart/form-data" {
		return nil, read(w, r, v)
	}
	// Nobody without access gets to send the files.
	if err := s.st.Enter(who(r), at); err != nil {
		return nil, err
	}
	body := http.MaxBytesReader(w, r.Body, 256<<20)
	files, err := form(multipart.NewReader(body, params["boundary"]), v)
	if err != nil {
		// Someone still sending would not hear the answer, so take in the rest first.
		io.Copy(io.Discard, body)
	}
	return files, err
}

func form(parts *multipart.Reader, v any) (files []store.Upload, err error) {
	var said bool
	total := 0
	for {
		part, err := parts.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, partial(err)
		}
		limit := store.MaxFile
		if part.FormName() == "message" {
			limit = 1 << 20
		}
		b, err := io.ReadAll(io.LimitReader(part, int64(limit)+1))
		if err != nil {
			return nil, partial(err)
		}
		switch name := part.FormName(); {
		case name == "message" && !said:
			if len(b) == 0 || len(b) > limit {
				return nil, bad("The message part has to hold the message as JSON.")
			}
			if err := decode(b, v, false); err != nil {
				return nil, err
			}
			said = true
		case name == "file":
			if total += len(b); len(b) > limit {
				return nil, &store.Err{Status: 413, Code: "too_large", Message: "One file can be at most 64 MB."}
			} else if total > store.MaxMessage {
				return nil, &store.Err{Status: 413, Code: "too_large", Message: "The files in one message can total 100 MB."}
			}
			if files = append(files, store.Upload{Name: part.FileName(), Data: b}); len(files) > store.MaxAttachments {
				return nil, bad("A message can carry at most %d files.", store.MaxAttachments)
			}
		default:
			return nil, bad("A message form holds one message part and file parts.")
		}
	}
	if !said {
		return nil, bad("The message part is missing.")
	}
	return files, nil
}

func partial(err error) error {
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		return err
	}
	return bad("The message did not arrive completely.")
}

// attachment sends one file of a discussion. Its type was decided from its content when it arrived, and is one of a
// few that hold no code. The policy keeps even a mistake there from running anything.
func (s *Server) attachment(w http.ResponseWriter, r *http.Request, at store.Place) error {
	a, data, err := s.st.Attachment(who(r), at, r.PathValue("attachment"))
	if err != nil {
		return err
	}
	how := "inline"
	if r.URL.Query().Get("download") == "1" {
		how = "attachment"
	}
	h := w.Header()
	h.Set("Content-Type", a.Type)
	h.Set("Content-Disposition", mime.FormatMediaType(how, map[string]string{"filename": a.Name}))
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'; img-src 'self'; media-src 'self'; style-src 'unsafe-inline'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
	return nil
}

type attachArg struct {
	Files []struct {
		Name   string `json:"name"`
		Base64 string `json:"content_base64"`
	} `json:"attachments,omitempty" jsonschema:"Up to 10 pictures, videos or recordings to show with the message. body may then be empty."`
}

func (a attachArg) uploads() (out []store.Upload, err error) {
	for _, f := range a.Files {
		b, err := base64.StdEncoding.DecodeString(f.Base64)
		if err != nil {
			return nil, bad("An attachment's content_base64 is not base64.")
		}
		out = append(out, store.Upload{Name: f.Name, Data: b})
	}
	return
}

// with adds the files to what a retry is recognized by, and leaves a message without files as it was.
func (a attachArg) with(v any) any {
	if len(a.Files) == 0 {
		return v
	}
	return []any{v, a.Files}
}

const maxShown = 8 << 20

// shown puts a file in the form an agent's client can look at or listen to.
func shown(a store.Attachment, data []byte) ([]mcp.Content, error) {
	if len(data) > maxShown {
		return nil, &store.Err{Code: "too_large", Message: "This file is over 8 MB, too large to read here. The author can open it in the discussion."}
	}
	switch a.Type[:6] {
	case "image/":
		return []mcp.Content{&mcp.ImageContent{Data: data, MIMEType: a.Type}}, nil
	case "audio/":
		return []mcp.Content{&mcp.AudioContent{Data: data, MIMEType: a.Type}}, nil
	}
	return []mcp.Content{&mcp.EmbeddedResource{Resource: &mcp.ResourceContents{URI: "exemplar://attachments/" + a.ID, MIMEType: a.Type, Blob: data}}}, nil
}
