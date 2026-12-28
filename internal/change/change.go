// Package change applies and maps CodeMirror-compatible change sets over UTF-16 text.
package change

import (
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Text is a document in UTF-16 code units, the unit every position in the system uses.
type Text []uint16

func FromString(s string) Text { return utf16.Encode([]rune(s)) }
func (t Text) String() string  { return string(utf16.Decode(t)) }
func Len(s string) int         { return len(FromString(s)) }

// Splits reports whether a position falls between the two halves of one character.
func (t Text) Splits(i int) bool {
	return i > 0 && i < len(t) && t[i]&0xFC00 == 0xDC00 && t[i-1]&0xFC00 == 0xD800
}
func (t Text) Slice(a, b int) string {
	if a < 0 || b > len(t) || a > b {
		return ""
	}
	return t[a:b].String()
}

// Edit replaces [From,To) of the old text with Ins. Lists of edits are ascending and disjoint.
type Edit struct {
	From, To int
	Ins      string
}

var ErrInvalid = errors.New("invalid change set")

// Parse reads a CodeMirror ChangeSet JSON value for a document of length n.
func Parse(raw json.RawMessage, n int) ([]Edit, error) {
	var parts []json.RawMessage
	if json.Unmarshal(raw, &parts) != nil {
		return nil, ErrInvalid
	}
	var out []Edit
	pos := 0
	for _, p := range parts {
		var keep int
		if json.Unmarshal(p, &keep) == nil {
			if keep < 0 || keep > n-pos {
				return nil, ErrInvalid
			}
			pos += keep
			continue
		}
		var sec []json.RawMessage
		if json.Unmarshal(p, &sec) != nil || len(sec) == 0 {
			return nil, ErrInvalid
		}
		var del int
		if json.Unmarshal(sec[0], &del) != nil || del < 0 || del > n-pos {
			return nil, ErrInvalid
		}
		lines := make([]string, 0, len(sec))
		for _, l := range sec[1:] {
			var s string
			if json.Unmarshal(l, &s) != nil || strings.ContainsAny(s, "\r\n") {
				return nil, ErrInvalid
			}
			lines = append(lines, s)
		}
		e := Edit{pos, pos + del, strings.Join(lines, "\n")}
		if k := len(out); k > 0 && out[k-1].To == e.From {
			out[k-1].To, out[k-1].Ins = e.To, out[k-1].Ins+e.Ins
		} else {
			out = append(out, e)
		}
		pos += del
	}
	if pos != n {
		return nil, ErrInvalid
	}
	return out, nil
}

// ParseOver reads a change set for a given text and keeps characters whole. A change that swaps half of a surrogate pair
// for the matching half of another becomes a change of the whole character; one that would leave a half behind is invalid.
func ParseOver(raw json.RawMessage, t Text) ([]Edit, error) {
	edits, err := Parse(raw, len(t))
	if err != nil {
		return nil, err
	}
	split := t.Splits
	whole := !lone.MatchString(string(raw))
	for _, e := range edits {
		whole = whole && !split(e.From) && !split(e.To)
	}
	if whole {
		return edits, nil
	}
	var parts []json.RawMessage
	json.Unmarshal(raw, &parts)
	var out []Edit
	pos := 0
	for _, p := range parts {
		var sec []json.RawMessage
		if json.Unmarshal(p, &sec) != nil {
			n, _ := strconv.Atoi(strings.TrimSpace(string(p)))
			pos += n
			continue
		}
		var del int
		json.Unmarshal(sec[0], &del)
		var ins Text
		for k, l := range sec[1:] {
			if k > 0 {
				ins = append(ins, '\n')
			}
			ins = append(ins, units(l)...)
		}
		from, to := pos, pos+del
		pos = to
		if k := len(out); k > 0 && out[k-1].To >= from { // touches or already swallowed by the one before
			return nil, ErrInvalid
		}
		if split(from) {
			from--
			ins = append(Text{t[from]}, ins...)
		}
		if split(to) {
			ins = append(ins, t[to])
			to++
		}
		s := ins.String()
		if strings.ContainsRune(s, utf8.RuneError) && !slices.Equal(FromString(s), ins) {
			return nil, ErrInvalid
		}
		out = append(out, Edit{from, to, s})
	}
	return Normalize(out, len(t))
}

var lone = regexp.MustCompile(`(?i)\\u(d[89a-f][0-9a-f]{2})`)

// units decodes a JSON string without repairing it.
func units(raw json.RawMessage) Text {
	var out Text
	s := strings.Trim(strings.TrimSpace(string(raw)), `"`)
	for len(s) > 0 {
		if m := lone.FindStringSubmatchIndex(s); m != nil && m[0] == 0 {
			n, _ := strconv.ParseUint(s[2:6], 16, 16)
			out, s = append(out, uint16(n)), s[6:]
			continue
		}
		n := 1
		if s[0] == '\\' && len(s) > 1 {
			if n = 2; s[1] == 'u' && len(s) >= 6 {
				n = 6
			}
		} else {
			_, n = utf8.DecodeRuneInString(s)
		}
		var one string
		json.Unmarshal([]byte(`"`+s[:n]+`"`), &one)
		out, s = append(out, FromString(one)...), s[n:]
	}
	return out
}

// Encode writes edits over a document of length n as ChangeSet JSON.
func Encode(edits []Edit, n int) json.RawMessage {
	parts := []any{}
	pos := 0
	for _, e := range edits {
		if e.From > pos {
			parts = append(parts, e.From-pos)
		}
		sec := []any{e.To - e.From}
		if e.Ins != "" {
			for _, l := range strings.Split(e.Ins, "\n") {
				sec = append(sec, l)
			}
		}
		parts = append(parts, sec)
		pos = e.To
	}
	if n > pos {
		parts = append(parts, n-pos)
	}
	b, _ := json.Marshal(parts)
	return b
}

// Normalize sorts edits and rejects overlaps or out-of-range positions.
func Normalize(edits []Edit, n int) ([]Edit, error) {
	out := append([]Edit(nil), edits...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].From < out[j].From })
	last := 0
	for _, e := range out {
		if e.From < last || e.To < e.From || e.To > n {
			return nil, ErrInvalid
		}
		last = e.To
	}
	return out, nil
}

func Apply(t Text, edits []Edit) Text {
	out := make(Text, 0, len(t)+64)
	pos := 0
	for _, e := range edits {
		out = append(out, t[pos:e.From]...)
		out = append(out, FromString(e.Ins)...)
		pos = e.To
	}
	return append(out, t[pos:]...)
}

// MapRange carries [from,to) through edits, shrinking inward: replaced text is not claimed.
// ok is false when none of the original characters survive.
func MapRange(from, to int, edits []Edit) (a, b int, touched, ok bool) {
	shift, a, b := 0, -1, -1
	for _, e := range edits {
		ins := Len(e.Ins)
		if a < 0 && from < e.From {
			a = from + shift
		}
		if b < 0 && to <= e.From {
			b = to + shift
		}
		if e.From < to && e.To > from || (e.From == e.To && e.From > from && e.From < to) {
			touched = true
		}
		if a < 0 && from < e.To {
			from = e.To // characters up to here are gone; keep looking after them
		}
		if b < 0 && to > e.From && to <= e.To {
			b = e.From + shift
		}
		shift += ins - (e.To - e.From)
	}
	if a < 0 {
		a = from + shift
	}
	if b < 0 {
		b = to + shift
	}
	return a, b, touched, a < b
}

// MapPos carries a point through edits. after places it behind text inserted at the point.
func MapPos(p int, edits []Edit, after bool) int {
	shift := 0
	for _, e := range edits {
		if p < e.From || (p == e.From && !after) {
			break
		}
		if p < e.To {
			if after {
				return e.From + shift + Len(e.Ins)
			}
			return e.From + shift
		}
		shift += Len(e.Ins) - (e.To - e.From)
	}
	return p + shift
}

type Seg struct {
	Op   string `json:"op"`
	Text string `json:"text"`
}

func tokens(s string) []string {
	var out []string
	class := func(r rune) int {
		switch {
		case r == ' ' || r == '\t':
			return 1
		case r == '\n':
			return 0
		case r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r > 127:
			return 2
		}
		return 0 // punctuation stands alone
	}
	start, prev := 0, -1
	for i, r := range s {
		c := class(r)
		if i > start && (c != prev || c == 0) {
			out = append(out, s[start:i])
			start = i
		}
		prev = c
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

// Diff turns a rewritten text into the smallest sensible list of edits.
func Diff(a, b string) []Edit {
	var out []Edit
	pos := 0
	for _, s := range Segments(a, b) {
		n := Len(s.Text)
		switch s.Op {
		case "equal":
			pos += n
		case "delete":
			if k := len(out); k > 0 && out[k-1].To == pos {
				out[k-1].To += n
			} else {
				out = append(out, Edit{pos, pos + n, ""})
			}
			pos += n
		case "insert":
			if k := len(out); k > 0 && out[k-1].To == pos {
				out[k-1].Ins += s.Text
			} else {
				out = append(out, Edit{pos, pos, s.Text})
			}
		}
	}
	return out
}

// Clean normalizes line endings and invalid UTF-8 so that every party counts the same positions.
func Clean(s string) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "\uFFFD")
	}
	return s
}
