package change

import (
	"sort"
	"strings"

	"github.com/sergi/go-diff/diffmatchpatch"
)

// A rewritten text arrives without saying which words moved where. The shortest diff happily matches a sentence in one
// paragraph with the same sentence in another, and feedback would follow it. So the text is matched the way a reader
// would: first by what is unique, then inside lines, and never across two lines when each has a better counterpart.

// align pairs equal items of a and b in order. Items that occur once on both sides are matched first.
func align[T comparable](a, b []T) [][2]int {
	var out [][2]int
	var walk func(a0, a1, b0, b1 int)
	walk = func(a0, a1, b0, b1 int) {
		if a0 >= a1 || b0 >= b1 {
			return
		}
		type seen struct{ na, nb, j int }
		m := map[T]*seen{}
		for i := a0; i < a1; i++ {
			if m[a[i]] == nil {
				m[a[i]] = &seen{}
			}
			m[a[i]].na++
		}
		for j := b0; j < b1; j++ {
			if s := m[b[j]]; s != nil {
				s.nb++
				s.j = j
			}
		}
		var once [][2]int
		for i := a0; i < a1; i++ {
			if s := m[a[i]]; s.na == 1 && s.nb == 1 {
				once = append(once, [2]int{i, s.j})
			}
		}
		if len(once) > 0 {
			i, j := a0, b0
			for _, p := range rising(once) {
				walk(i, p[0], j, p[1])
				out = append(out, p)
				i, j = p[0]+1, p[1]+1
			}
			walk(i, a1, j, b1)
			return
		}
		// Nothing here is unique. What touches a certain match on either side continues it.
		for a0 < a1 && b0 < b1 && a[a0] == b[b0] {
			out = append(out, [2]int{a0, b0})
			a0, b0 = a0+1, b0+1
		}
		var tail [][2]int
		for a0 < a1 && b0 < b1 && a[a1-1] == b[b1-1] {
			a1, b1 = a1-1, b1-1
			tail = append(tail, [2]int{a1, b1})
		}
		if a0 < a1 && b0 < b1 {
			for _, p := range shortest(a[a0:a1], b[b0:b1]) {
				out = append(out, [2]int{a0 + p[0], b0 + p[1]})
			}
		}
		for i := len(tail) - 1; i >= 0; i-- {
			out = append(out, tail[i])
		}
	}
	walk(0, len(a), 0, len(b))
	return out
}

// rising keeps the longest run of pairs whose second halves increase.
func rising(ps [][2]int) [][2]int {
	ends, prev := []int{}, make([]int, len(ps))
	for k, p := range ps {
		at := sort.Search(len(ends), func(x int) bool { return ps[ends[x]][1] >= p[1] })
		prev[k] = -1
		if at > 0 {
			prev[k] = ends[at-1]
		}
		if at == len(ends) {
			ends = append(ends, k)
		} else {
			ends[at] = k
		}
	}
	out := make([][2]int, len(ends))
	for i, k := len(ends)-1, ends[len(ends)-1]; i >= 0; i, k = i-1, prev[k] {
		out[i] = ps[k]
	}
	return out
}

func shortest[T comparable](a, b []T) [][2]int {
	index := map[T]rune{}
	enc := func(s []T) []rune {
		out := make([]rune, len(s))
		for i, t := range s {
			r, ok := index[t]
			if !ok {
				if r = rune(len(index) + 1); r >= 0xD800 {
					r += 0x800
				}
				index[t] = r
			}
			out[i] = r
		}
		return out
	}
	d := diffmatchpatch.New()
	d.DiffTimeout = 0
	var out [][2]int
	i, j := 0, 0
	for _, x := range d.DiffMainRunes(enc(a), enc(b), false) {
		n := len([]rune(x.Text))
		switch x.Type {
		case diffmatchpatch.DiffEqual:
			for k := range n {
				out = append(out, [2]int{i + k, j + k})
			}
			i, j = i+n, j+n
		case diffmatchpatch.DiffDelete:
			i += n
		default:
			j += n
		}
	}
	return out
}

func splitLines(s string) []string {
	out := strings.SplitAfter(s, "\n")
	if out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

// bare compares lines without their ending, so the last line of a text is the same line anywhere else.
func bare(ls []string) []string {
	out := make([]string, len(ls))
	for i, l := range ls {
		out[i] = strings.TrimSuffix(l, "\n")
	}
	return out
}

type tok struct {
	text string
	line int
}

// Segments is a readable diff: line level first, then words inside replaced blocks.
func Segments(a, b string) []Seg {
	la, lb := splitLines(a), splitLines(b)
	ba, bb := bare(la), bare(lb)
	pairs := align(ba, bb)
	inA, inB := make([]bool, len(la)), make([]bool, len(lb))
	for _, p := range pairs {
		inA[p[0]], inB[p[1]] = true, true
	}
	// A line that left one place and arrived in another was moved. Its words are not up for matching.
	left := map[string]bool{}
	for i, l := range ba {
		if !inA[i] && strings.TrimSpace(l) != "" {
			left[l] = true
		}
	}
	moved := map[string]bool{}
	for j, l := range bb {
		if !inB[j] && left[l] {
			moved[l] = true
		}
	}
	best := counterparts(ba, bb, func(i int) bool { return !inA[i] && !moved[ba[i]] }, func(j int) bool { return !inB[j] && !moved[bb[j]] })

	var out []Seg
	add := func(op, t string) { out = append(out, Seg{op, t}) }
	i, j := 0, 0
	gap := func(i1, j1 int) {
		if i < i1 && j < j1 {
			for _, s := range words(la[i:i1], lb[j:j1], i, j, moved, best) {
				add(s.Op, s.Text)
			}
		} else {
			add("delete", strings.Join(la[i:i1], ""))
			add("insert", strings.Join(lb[j:j1], ""))
		}
		i, j = i1, j1
	}
	for _, p := range pairs {
		gap(p[0], p[1])
		add("equal", ba[p[0]])
		switch x, y := la[p[0]] != ba[p[0]], lb[p[1]] != bb[p[1]]; {
		case x && y:
			add("equal", "\n")
		case x:
			add("delete", "\n")
		case y:
			add("insert", "\n")
		}
		i, j = p[0]+1, p[1]+1
	}
	gap(len(la), len(lb))
	return tidy(out)
}

// tidy orders each change as removal then arrival, and joins neighbours.
func tidy(in []Seg) []Seg {
	var out []Seg
	var del, ins, same strings.Builder
	put := func(op string, b *strings.Builder) {
		if b.Len() > 0 {
			out = append(out, Seg{op, b.String()})
			b.Reset()
		}
	}
	for _, s := range in {
		switch {
		case s.Text == "":
		case s.Op == "equal":
			put("delete", &del)
			put("insert", &ins)
			same.WriteString(s.Text)
		default:
			put("equal", &same)
			if s.Op == "delete" {
				del.WriteString(s.Text)
			} else {
				ins.WriteString(s.Text)
			}
		}
	}
	put("equal", &same)
	put("delete", &del)
	put("insert", &ins)
	return out
}

// counterparts finds, for every changed line, the line on the other side it shares most words with.
func counterparts(a, b []string, useA, useB func(int) bool) func(i, j int) bool {
	where, na, nb := map[string][]int{}, map[int]int{}, map[int]int{}
	for j, l := range b {
		if useB(j) {
			ws := strings.Fields(strings.ToLower(l))
			nb[j] = len(ws)
			for _, w := range ws {
				if k := where[w]; len(k) < 400 {
					where[w] = append(k, j)
				}
			}
		}
	}
	bestA, bestB := map[int]float64{}, map[int]float64{}
	score := map[[2]int]float64{}
	for i, l := range a {
		if !useA(i) {
			continue
		}
		ws, hits, used := strings.Fields(strings.ToLower(l)), map[int]int{}, map[string]int{}
		na[i] = len(ws)
		for _, w := range ws {
			// The nth use of a word matches a line only if that line uses it n times as well.
			used[w]++
			run := map[int]int{}
			for _, j := range where[w] {
				if run[j]++; run[j] == used[w] {
					hits[j]++
				}
			}
		}
		for j, n := range hits {
			s := float64(n*n) / float64(na[i]*nb[j])
			score[[2]int{i, j}] = s
			bestA[i], bestB[j] = max(bestA[i], s), max(bestB[j], s)
		}
	}
	return func(i, j int) bool {
		s := score[[2]int{i, j}]
		return s > 0 && (s >= bestA[i] || s >= bestB[j]) || bestA[i] == 0 && bestB[j] == 0
	}
}

// words compares two blocks of changed lines word by word.
func words(a, b []string, i0, j0 int, moved map[string]bool, kept func(i, j int) bool) []Seg {
	cut := func(ls []string, at int) (all []tok, free []int) {
		for n, l := range ls {
			skip := moved[strings.TrimSuffix(l, "\n")]
			for _, t := range tokens(l) {
				if !skip {
					free = append(free, len(all))
				}
				all = append(all, tok{t, at + n})
			}
		}
		return
	}
	ta, fa := cut(a, i0)
	tb, fb := cut(b, j0)
	pick := func(all []tok, free []int) []string {
		out := make([]string, len(free))
		for k, f := range free {
			out[k] = all[f].text
		}
		return out
	}
	var out []Seg
	i, j := 0, 0
	text := func(ts []tok) string {
		var sb strings.Builder
		for _, t := range ts {
			sb.WriteString(t.text)
		}
		return sb.String()
	}
	for _, p := range align(pick(ta, fa), pick(tb, fb)) {
		x, y := fa[p[0]], fb[p[1]]
		if ta[x].text != "\n" && !kept(ta[x].line, tb[y].line) {
			continue
		}
		if x > i || y > j {
			out = append(out, Seg{"delete", text(ta[i:x])}, Seg{"insert", text(tb[j:y])})
		}
		out = append(out, Seg{"equal", ta[x].text})
		i, j = x+1, y+1
	}
	return settle(tidy(append(out, Seg{"delete", text(ta[i:])}, Seg{"insert", text(tb[j:])})))
}

// settle drops matches that are smaller than the changes on both sides of them: a shared "the" is not a kept word.
func settle(in []Seg) []Seg {
	type run struct {
		del, ins []string
		nd, ni   int
		same     string // what follows the change
	}
	runs := []run{{}}
	for _, s := range in {
		r := &runs[len(runs)-1]
		if s.Op == "equal" {
			r.same = s.Text
			runs = append(runs, run{})
		} else if s.Op == "delete" {
			r.del, r.nd = append(r.del, s.Text), r.nd+len(s.Text)
		} else {
			r.ins, r.ni = append(r.ins, s.Text), r.ni+len(s.Text)
		}
	}
	kept := runs[:1:1]
	for _, r := range runs[1:] {
		for {
			p := &kept[len(kept)-1]
			n, before, after := len(p.same), max(p.nd, p.ni), max(r.nd, r.ni)
			if n == 0 || before == 0 || after == 0 || n > before || n > after {
				kept = append(kept, r)
				break
			}
			r = run{append(append(p.del, p.same), r.del...), append(append(p.ins, p.same), r.ins...), p.nd + n + r.nd, p.ni + n + r.ni, r.same}
			if kept = kept[:len(kept)-1]; len(kept) == 0 {
				kept = append(kept, r)
				break
			}
		}
	}
	var out []Seg
	for _, r := range kept {
		out = append(out, Seg{"delete", strings.Join(r.del, "")}, Seg{"insert", strings.Join(r.ins, "")}, Seg{"equal", r.same})
	}
	return tidy(out)
}
