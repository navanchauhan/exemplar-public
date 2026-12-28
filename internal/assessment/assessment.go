// Package assessment checks a specific draft or proposed state. No check may
// execute submitted code, dereference a source URL, or claim editorial authority.
package assessment

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/navanchauhan/exemplar-public/internal/render"
	"github.com/navanchauhan/exemplar-public/internal/store"
)

var (
	decimal   = regexp.MustCompile(`^[+-]?(?:[0-9]+(?:\.[0-9]+)?|\.[0-9]+)$`)
	digits    = regexp.MustCompile(`[+-]?(?:[0-9]+(?:\.[0-9]+)?|\.[0-9]+)`)
	mathChars = regexp.MustCompile(`^[0-9. \t()+*/-]+$`)
	divider   = regexp.MustCompile(`(?m)^---[ \t]*\r?$`)
)

func number(s string) *big.Rat {
	s = strings.TrimSpace(s)
	if len(s) > 128 || !decimal.MatchString(s) {
		return nil
	}
	v, ok := new(big.Rat).SetString(s)
	if !ok {
		return nil
	}
	return v
}
func evaluate(n ast.Expr) *big.Rat {
	switch x := n.(type) {
	case *ast.BasicLit:
		return number(x.Value)
	case *ast.ParenExpr:
		return evaluate(x.X)
	case *ast.UnaryExpr:
		a := evaluate(x.X)
		if a == nil {
			return nil
		}
		if x.Op == token.SUB {
			return a.Neg(a)
		}
		if x.Op == token.ADD {
			return a
		}
	case *ast.BinaryExpr:
		a, b := evaluate(x.X), evaluate(x.Y)
		if a == nil || b == nil {
			return nil
		}
		switch x.Op {
		case token.ADD:
			return a.Add(a, b)
		case token.SUB:
			return a.Sub(a, b)
		case token.MUL:
			return a.Mul(a, b)
		case token.QUO:
			if b.Sign() != 0 {
				return a.Quo(a, b)
			}
		}
	}
	return nil
}
func calculate(expr string) *big.Rat {
	if len(expr) > 512 || !mathChars.MatchString(expr) || strings.Contains(expr, "/*") || strings.Contains(expr, "//") {
		return nil
	}
	tree, err := parser.ParseExpr(expr)
	if err != nil {
		return nil
	}
	return evaluate(tree)
}

func sumCSV(data []byte, column string) *big.Rat {
	reader := csv.NewReader(bytes.NewReader(data))
	header, err := reader.Read()
	if err != nil {
		return nil
	}
	index := -1
	for i, v := range header {
		if v == column {
			if index >= 0 {
				return nil
			}
			index = i
		}
	}
	if index < 0 {
		return nil
	}
	total := new(big.Rat)
	for n := 0; ; n++ {
		row, err := reader.Read()
		if err == io.EOF && n > 0 {
			return total
		}
		if err != nil {
			return nil
		}
		x := number(row[index])
		if x == nil {
			return nil
		}
		total.Add(total, x)
	}
}

func arithmetic(v *big.Rat, expected, text string) (bool, string) {
	want := number(expected)
	if v == nil || want == nil {
		return false, "The expression or column cannot be evaluated as decimal numbers."
	}
	if v.Cmp(want) != 0 {
		return false, fmt.Sprintf("Calculated %s. Expected %s.", v.RatString(), expected)
	}
	for pos := 0; pos < len(text); {
		i := digits.FindStringIndex(text[pos:])
		if i == nil {
			break
		}
		lit := text[pos+i[0] : pos+i[1]]
		if n := number(lit); n != nil && n.Cmp(want) == 0 && whole(text, pos+i[0], lit) {
			return true, "Reproduced " + expected + " and found it in the draft."
		}
		pos += i[1]
	}
	return false, "The result " + expected + " is absent from the draft."
}

// Do not match a fragment of a word, a signed quantity or a decimal.
func whole(text string, at int, phrase string) bool {
	left, _ := utf8.DecodeRuneInString(phrase)
	right, _ := utf8.DecodeLastRuneInString(phrase)
	before, _ := utf8.DecodeLastRuneInString(text[:at])
	tail := text[at+len(phrase):]
	after, width := utf8.DecodeRuneInString(tail)
	word := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	if word(left) && word(before) || word(right) && word(after) {
		return false
	}
	if unicode.IsDigit(left) && (before == '-' || before == '.' || before == '+') {
		return false
	}
	if unicode.IsDigit(right) && after == '.' {
		next, _ := utf8.DecodeRuneInString(tail[width:])
		if unicode.IsDigit(next) {
			return false
		}
	}
	return true
}

func quoteOccurs(text, phrase string) bool {
	if phrase == "" {
		return false
	}
	for off := 0; off < len(text); {
		i := strings.Index(text[off:], phrase)
		if i < 0 {
			return false
		}
		i += off
		if whole(text, i, phrase) {
			return true
		}
		off = i + 1
	}
	return false
}

func assess(c store.Criterion, text string, sources map[string]store.Source, files render.Source) (bool, string) {
	src, found := sources[c.Source]
	switch c.Kind {
	case "contains", "excludes":
		has := strings.Contains(text, c.Value)
		return has == (c.Kind == "contains"), fmt.Sprintf("Exact phrase present: %t.", has)
	case "words_at_most":
		n := len(strings.Fields(text))
		max, _ := strconv.Atoi(c.Value)
		return n <= max, fmt.Sprintf("%d words with a limit of %d.", n, max)
	case "slides":
		parts := divider.Split(text, -1)
		count := 0
		for _, part := range parts {
			if strings.TrimSpace(part) != "" {
				count++
			}
		}
		n, _ := strconv.Atoi(c.Value)
		return count == n, fmt.Sprintf("Found %d slides. Expected %d.", count, n)
	case "quote", "citation":
		if !found {
			return false, "No saved source with ID " + c.Source + "."
		}
		if c.Kind == "quote" {
			match := quoteOccurs(src.Text, c.Value) && quoteOccurs(text, c.Value)
			if !match {
				return false, "The exact passage is missing from the draft or source " + src.Title + "."
			}
			return true, "Matched the saved text of " + src.Title + "."
		}
		match := strings.Contains(text, "[@"+src.ID+"]") || src.URL != "" && strings.Contains(text, src.URL)
		if match {
			return true, "Found a reference to the saved source " + src.Title + "."
		}
		return false, "No reference to " + src.Title + " in the draft."
	case "calculation":
		return arithmetic(calculate(c.Expression), c.Value, text)
	case "csv_total":
		b, ok := files.File(c.Path)
		if !ok {
			return false, "File missing: " + c.Path
		}
		return arithmetic(sumCSV(b, c.Column), c.Value, text)
	case "figure":
		if _, ok := files.File(c.Path); !ok {
			return false, "File missing: " + c.Path
		}
		if !strings.Contains(text, "]("+c.Path+")") {
			return false, "Figure is not embedded in the draft."
		}
		built := render.Build(files, c.Path, "")
		if built.OK {
			return true, c.Path + " builds. Interaction needs review."
		}
		if len(built.Problems) > 0 {
			return false, built.Problems[0].Text
		}
		return false, c.Path + " did not build."
	}
	return false, "Unknown check."
}
func Check(v *store.Project, d *store.Doc, files render.Source, proposal string, by store.Actor) *store.Report {
	r := &store.Report{ID: store.NewID(), Project: v.ID, Revision: v.Revision, Pin: v.Pin, Doc: d.ID, Version: d.Version, Proposal: proposal, Created: store.Now(), Checks: []store.Assessment{}, Verdict: "PASS", Actor: by}
	sources := map[string]store.Source{}
	for _, src := range v.Sources {
		sources[src.ID] = src
	}
	if len(v.Checks) == 0 {
		r.Verdict = "REVIEW"
	}
	for _, c := range v.Checks {
		a := store.Assessment{Kind: c.Kind, Label: c.Label, Status: "PASS", Enforcement: "mechanical"}
		if a.Label == "" {
			a.Label = strings.ReplaceAll(c.Kind, "_", " ")
		}
		if c.Kind == "judgment" {
			a.Status, a.Enforcement, a.Detail = "REVIEW", "advisory", "Needs an independent assessment."
			if r.Verdict != "FAIL" {
				r.Verdict = "REVIEW"
			}
		} else {
			ok, msg := assess(c, d.Text, sources, files)
			a.Detail = msg
			if !ok {
				a.Status, r.Verdict = "FAIL", "FAIL"
			}
		}
		r.Checks = append(r.Checks, a)
	}
	return r
}
