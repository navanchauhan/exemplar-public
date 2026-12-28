package store

import (
	"sort"
	"strings"

	"github.com/navanchauhan/exemplar-public/internal/change"
)

// Passages that read alike are told apart by what stands around them: the rest of their line, the heading or parent
// line above, then the neighbouring lines.

type line struct {
	a, b   int
	row    int
	s      string // trimmed
	indent int
	head   int // heading level, 0 for anything else
}

// lines is a text cut into its non-blank lines.
type lines struct {
	text change.Text
	all  []line
}

func cutLines(t change.Text) *lines {
	l := &lines{text: t}
	for a, row := 0, 0; a <= len(t); row++ {
		b := a
		for b < len(t) && t[b] != '\n' {
			b++
		}
		s := t.Slice(a, b)
		if x := strings.TrimSpace(s); x != "" {
			n := line{a: a, b: b, row: row, s: x, indent: len(s) - len(strings.TrimLeft(s, " \t"))}
			if h := len(x) - len(strings.TrimLeft(x, "#")); h > 0 && h < 7 && (h == len(x) || x[h] == ' ') {
				n.head = h
			}
			l.all = append(l.all, n)
		}
		a = b + 1
	}
	return l
}

// find returns where the words of key occur, without overlaps. A passage known to be at own is always one of them.
func (l *lines) find(key change.Text, own int) []int {
	var out []int
	for i := 0; len(key) > 0 && i+len(key) <= len(l.text); i++ {
		if own >= 0 && i > own-len(key) && i < own {
			i = own
			if i+len(key) > len(l.text) {
				break
			}
		}
		j := 0
		for j < len(key) && l.text[i+j] == key[j] {
			j++
		}
		if j == len(key) {
			out = append(out, i)
			i += j - 1
		}
	}
	return out
}

type setting struct {
	pre, post string
	up, down  [3]string
	parent    string // the heading, parent line or question that names it
	block     string // the lines touching it, without a blank between
	head      bool
}

func (l *lines) around(a, b int) setting {
	// The first line that ends at or after a, and the last that starts at or before b.
	i := sort.Search(len(l.all), func(i int) bool { return l.all[i].b >= a })
	j := sort.Search(len(l.all), func(j int) bool { return l.all[j].a > b }) - 1
	if i == len(l.all) || j < i {
		return setting{}
	}
	x, y := l.all[i], l.all[j]
	r := setting{head: x.head > 0}
	if a > x.a {
		r.pre = strings.TrimSpace(l.text.Slice(x.a, a))
	}
	if y.b > b {
		r.post = strings.TrimSpace(l.text.Slice(b, y.b))
	}
	for k := range r.up {
		if i-1-k >= 0 {
			r.up[k] = l.all[i-1-k].s
		}
		if j+1+k < len(l.all) {
			r.down[k] = l.all[j+1+k].s
		}
	}
	for k, n := i-1, 0; k >= 0 && l.all[k].row == l.all[k+1].row-1 && n < 5; k, n = k-1, n+1 {
		r.block = l.all[k].s + "\n" + r.block
	}
	r.block += "\x00"
	for k, n := j+1, 0; k < len(l.all) && l.all[k].row == l.all[k-1].row+1 && n < 5; k, n = k+1, n+1 {
		r.block += "\n" + l.all[k].s
	}
	if !r.head && r.up[0] != "" && names(r.up[0]) {
		r.parent = r.up[0]
		return r
	}
	for k := i - 1; k >= 0 && k > i-2000; k-- {
		p := l.all[k]
		if p.head > 0 && (x.head == 0 || p.head < x.head) || x.head == 0 && p.indent < x.indent {
			r.parent = p.s
			break
		}
	}
	return r
}

func (l *lines) arounds(at []int, n int) []setting {
	out := make([]setting, len(at))
	for i, p := range at {
		out[i] = l.around(p, p+n)
	}
	return out
}

// names reports whether a line is the kind that introduces what follows: a question, a lead-in or a line all in bold.
func names(s string) bool {
	x := strings.TrimRight(s, "*_ ")
	return strings.HasSuffix(x, "?") || strings.HasSuffix(x, ":") || strings.HasPrefix(s, "**") && strings.HasSuffix(s, "**") && strings.Count(s, "**") == 2
}

// same is 1 for equal lines and at most 0.7 for lines that only share words.
func same(a, b string) float64 {
	if a == b {
		return 1
	}
	if a == "" || b == "" {
		return 0
	}
	w := map[string]int{}
	x, y := strings.Fields(a), strings.Fields(b)
	for _, s := range x {
		w[s]++
	}
	n := 0
	for _, s := range y {
		if w[s] > 0 {
			w[s]--
			n++
		}
	}
	return .7 * 2 * float64(n) / float64(len(x)+len(y))
}

// line is how much the rest of the line agrees.
func (r setting) line(q setting) float64 { return same(r.pre, q.pre) + same(r.post, q.post) }

// beside counts the neighbouring lines that agree exactly, above and below: the nearest one, or those further off.
func (r setting) beside(q setting, far bool) (up, down int) {
	lo, hi := 0, 1
	if far {
		lo, hi = 1, len(r.up)
	}
	for k := lo; k < hi; k++ {
		if r.up[k] != "" && r.up[k] == q.up[k] {
			up++
		}
		if r.down[k] != "" && r.down[k] == q.down[k] {
			down++
		}
	}
	return up, down
}

func (r setting) equal(q setting) bool {
	return r.pre == q.pre && r.post == q.post && r.parent == q.parent && r.up[0] == q.up[0] && r.down[0] == q.down[0]
}

func (r setting) named(q setting) bool {
	return r.head && r.down[0] == q.down[0] || !r.head && r.parent == q.parent
}

// kinship ranks exact agreement: first the rest of the line, then what names it, the heading or parent line above, or
// for a heading the words below, then the lines touching it.
func (r setting) kinship(q setting) (n int) {
	if r.pre == q.pre && r.post == q.post {
		n = 4
	}
	if r.named(q) {
		n += 2
	}
	if r.block == q.block {
		n++
	}
	return n
}

// proven says something of its own, not just an absence, ties q to r.
func (r setting) proven(q setting) bool {
	return r.pre+r.post != "" && r.pre == q.pre && r.post == q.post || r.head && r.down[0] != "" && r.down[0] == q.down[0] ||
		!r.head && r.parent != "" && r.parent == q.parent || len(r.block) > 1 && r.block == q.block
}

// beats reports whether r clearly agrees more with x than with y.
func (r setting) beats(x, y setting) bool {
	if e, f := r.equal(x), r.equal(y); e != f {
		return e
	}
	if e, f := r.kinship(x), r.kinship(y); e != f {
		return e > f
	}
	if d := r.line(x) - r.line(y); d >= .25 || d <= -.25 {
		return d > 0
	}
	// One neighbour above and another below, each pointing elsewhere, settle nothing.
	for _, far := range []bool{false, true} {
		ux, dx := r.beside(x, far)
		uy, dy := r.beside(y, far)
		if ux != uy || dx != dy {
			return ux >= uy && dx >= dy
		}
	}
	return false
}

// alike says r has as much in common with x as with y, line by line.
func (r setting) alike(x, y setting) bool {
	ux, dx := r.beside(x, false)
	uy, dy := r.beside(y, false)
	return r.kinship(x) == r.kinship(y) && ux == uy && dx == dy
}

// best returns the one of qs that r clearly prefers to all others, or -1.
func (r setting) best(qs []setting, gone []bool) int {
	b, left := -1, 0
	for i := range qs {
		if gone != nil && gone[i] {
			continue
		}
		left++
		if b < 0 || r.beats(qs[i], qs[b]) {
			b = i
		}
	}
	if left == 0 {
		return -1
	}
	for i := range qs {
		if i != b && (gone == nil || !gone[i]) && !r.beats(qs[b], qs[i]) {
			return -1
		}
	}
	return b
}

const tooMany = 40 // look-alikes beyond this are not weighed against each other

// pair finds which passage of a rewritten text is the one that stood at was[own]. at is where the edit itself puts it,
// or -1. It returns the index in now, or -1 and how many places it might be.
func pair(was, now []setting, own, at int) (int, int) {
	mutual := func(o int, goneO, goneN []bool) int {
		n := was[o].best(now, goneN)
		if n >= 0 && now[n].best(was, goneO) == o {
			return n
		}
		return -1
	}
	goneO, goneN := make([]bool, len(was)), make([]bool, len(now))
	if len(was) > tooMany || len(now) > tooMany {
		if at >= 0 && was[own].equal(now[at]) {
			return at, 1
		}
		return -1, len(now)
	}
	if n := mutual(own, goneO, goneN); n >= 0 && (len(now) > 1 || n == at || was[own].proven(now[n])) {
		return n, 1
	}
	// Set aside every look-alike whose new place is certain, then see what is left.
	left := len(now)
	for again := true; again; {
		again = false
		for o := range was {
			if o == own || goneO[o] {
				continue
			}
			if n := mutual(o, goneO, goneN); n >= 0 {
				goneO[o], goneN[n], again = true, true, true
				left--
			}
		}
		if n := mutual(own, goneO, goneN); n >= 0 && left > 1 {
			return n, 1
		}
	}
	others := 0
	for o := range was {
		if o != own && !goneO[o] {
			others++
		}
	}
	// Nothing tells the rest apart. If none came or went, and nothing speaks for another place, they kept their order.
	if at >= 0 && !goneN[at] && left == others+1 {
		for n := range now {
			if n != at && !goneN[n] && !was[own].alike(now[at], now[n]) {
				return -1, left
			}
		}
		return at, 1
	}
	return -1, left
}
