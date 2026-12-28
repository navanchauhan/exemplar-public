package porter

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/navanchauhan/exemplar-public/internal/render"
	"github.com/navanchauhan/exemplar-public/internal/store"
)

type mem map[string][]byte

func (m mem) File(p string) ([]byte, bool) { b, ok := m[p]; return b, ok }

func unpack(t *testing.T, b []byte) map[string]string {
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, f := range z.File {
		r, _ := f.Open()
		x, _ := io.ReadAll(r)
		out[f.Name] = string(x)
	}
	return out
}

// A post whose script loads a second script, which the post never mentions, has to survive import and export.
func TestScriptsBringWhatTheyLoad(t *testing.T) {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for n, s := range map[string]string{
		"Content/posts/a.md":           "# A\n\n<script type=\"module\" src=\"/assets/a/ui.js\"></script>\n",
		"Resources/assets/a/ui.js":     "import {x} from '/assets/a/engine.js';\nimport './near.js';\n",
		"Resources/assets/a/engine.js": "export const x = 1\n", "Resources/assets/a/near.js": "1\n", "Resources/assets/a/unused.js": "2\n",
	} {
		w, _ := z.Create(n)
		io.WriteString(w, s)
	}
	z.Close()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	owner := &store.Principal{Kind: "owner", ID: "owner", Role: "owner"}
	r, _ := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	rep, err := Import(st, owner, r)
	if err != nil || rep.Assets != 3 {
		t.Fatalf("%+v %v", rep, err)
	}
	ds, err := st.List(owner, store.ListOpts{})
	if err != nil || len(ds) != 1 {
		t.Fatal(len(ds), err)
	}
	d, err := st.Get(owner, ds[0].ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	src := mem{}
	for _, f := range d.Files {
		src[f.Path], _ = st.Blob(f.SHA)
	}
	out, _, err := ExportSite(context.Background(), d, render.Source(src))
	if err != nil {
		t.Fatal(err)
	}
	got := unpack(t, out)
	if !strings.Contains(got["assets/a/ui.js"], "'./../../assets/a/engine.js'") || got["assets/a/engine.js"] == "" || got["assets/a/near.js"] == "" {
		t.Errorf("%q %d files", got["assets/a/ui.js"], len(got))
	}
}
