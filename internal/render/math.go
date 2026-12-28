package render

import (
	"html"
	"sync"

	"github.com/dop251/goja"
	"github.com/navanchauhan/exemplar-public/internal/libs"
)

var tex struct {
	sync.Mutex
	vm    *goja.Runtime
	fn    goja.Callable
	cache map[string]string
	err   error
}

// TeX converts LaTeX to MathML. Bad input comes back visibly marked, never as an exception.
func TeX(src string, display bool) string {
	tex.Lock()
	defer tex.Unlock()
	if tex.vm == nil {
		tex.vm, tex.cache = goja.New(), map[string]string{}
		b, _ := libs.Read("temml.js")
		if _, tex.err = tex.vm.RunString(string(b) + `;function render(s,d){var t=temml.default||temml;return t.renderToString(s,{displayMode:d,throwOnError:true,trust:false,xml:true})}`); tex.err == nil {
			tex.fn, _ = goja.AssertFunction(tex.vm.Get("render"))
		}
	}
	key := src
	if display {
		key = "$$" + src
	}
	if v, ok := tex.cache[key]; ok {
		return v
	}
	bad := func(why string) string {
		return `<code class="math-error" title="` + html.EscapeString(why) + `">` + html.EscapeString(src) + `</code>`
	}
	if tex.err != nil {
		return bad(tex.err.Error())
	}
	v, err := tex.fn(goja.Undefined(), tex.vm.ToValue(src), tex.vm.ToValue(display))
	out := ""
	if err != nil {
		out = bad(err.Error())
	} else {
		out = v.String()
	}
	if len(tex.cache) > 5000 {
		tex.cache = map[string]string{}
	}
	tex.cache[key] = out
	return out
}
