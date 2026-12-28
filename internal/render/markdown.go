// Package render turns a document into a complete web page.
package render

import (
	"bytes"
	"regexp"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	ghtml "github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// --- nodes ---

type mathNode struct {
	ast.BaseInline
	src     string
	display bool
}

var kindMath = ast.NewNodeKind("Math")

func (*mathNode) Kind() ast.NodeKind     { return kindMath }
func (n *mathNode) Dump(s []byte, l int) { ast.DumpHelper(n, s, l, nil, nil) }

type mathBlock struct{ ast.BaseBlock }

var kindMathBlock = ast.NewNodeKind("MathBlock")

func (*mathBlock) Kind() ast.NodeKind     { return kindMathBlock }
func (*mathBlock) IsRaw() bool            { return true }
func (n *mathBlock) Dump(s []byte, l int) { ast.DumpHelper(n, s, l, nil, nil) }

type markNode struct{ ast.BaseInline }

var kindMark = ast.NewNodeKind("Mark")

func (*markNode) Kind() ast.NodeKind     { return kindMark }
func (n *markNode) Dump(s []byte, l int) { ast.DumpHelper(n, s, l, nil, nil) }

type htmlIsland struct {
	ast.BaseBlock
	end int
}

var kindIsland = ast.NewNodeKind("HTMLIsland")

func (*htmlIsland) Kind() ast.NodeKind     { return kindIsland }
func (*htmlIsland) IsRaw() bool            { return true }
func (n *htmlIsland) Dump(s []byte, l int) { ast.DumpHelper(n, s, l, nil, nil) }

// fold is a <details> whose contents are Markdown.
type fold struct {
	ast.BaseBlock
	head      text.Segments // the opening tag and the summary, kept out of Lines, which would be read as words
	body, end int           // where the Markdown starts, and where </details> ends
	tail      []byte        // the closing line, when it stands alone
	inText    bool          // the last line of text closes it
}

var kindFold = ast.NewNodeKind("Fold")

func (*fold) Kind() ast.NodeKind     { return kindFold }
func (n *fold) Dump(s []byte, l int) { ast.DumpHelper(n, s, l, nil, nil) }

type callout struct {
	ast.BaseBlock
	tone string
}

var kindCallout = ast.NewNodeKind("Callout")

func (*callout) Kind() ast.NodeKind     { return kindCallout }
func (n *callout) Dump(s []byte, l int) { ast.DumpHelper(n, s, l, nil, nil) }

// --- inline math: $x$, $$x$$, \(x\), \[x\] ---

type mathInline struct{}

func (mathInline) Trigger() []byte { return []byte{'$', '\\'} }
func (mathInline) Parse(_ ast.Node, r text.Reader, _ parser.Context) ast.Node {
	line, _ := r.PeekLine()
	take := func(open, close string, display bool) ast.Node {
		if !bytes.HasPrefix(line, []byte(open)) {
			return nil
		}
		rest := line[len(open):]
		for i := 0; i < len(rest); i++ {
			if bytes.HasPrefix(rest[i:], []byte(close)) {
				src := string(rest[:i])
				if strings.TrimSpace(src) == "" {
					return nil
				}
				if open == "$" { // prices are not math: no space inside the dollars, no digit after them
					if src[0] == ' ' || src[i-1] == ' ' || i+1 < len(rest) && rest[i+1] >= '0' && rest[i+1] <= '9' {
						return nil
					}
				}
				r.Advance(len(open) + i + len(close))
				return &mathNode{src: src, display: display}
			}
			if rest[i] == '\\' {
				i++
			}
			if open == "$" && i < len(rest) && rest[i] == '`' {
				return nil
			}
		}
		return nil
	}
	if line[0] == '\\' {
		if n := take(`\(`, `\)`, false); n != nil {
			return n
		}
		return take(`\[`, `\]`, true)
	}
	if n := take("$$", "$$", true); n != nil {
		return n
	}
	if bytes.HasPrefix(line, []byte("$$")) {
		return nil
	}
	return take("$", "$", false)
}

type mathBlocks struct{}

func (mathBlocks) Trigger() []byte { return []byte{'$', '\\'} }
func (mathBlocks) Open(_ ast.Node, r text.Reader, pc parser.Context) (ast.Node, parser.State) {
	line, seg := r.PeekLine()
	t := bytes.TrimSpace(line)
	if string(t) != "$$" && string(t) != `\[` {
		return nil, parser.NoChildren
	}
	// Only a fence that closes is math; a stray $$ stays text.
	rest := r.Source()[min(seg.Stop, len(r.Source())):]
	if !regexp.MustCompile(`(?m)^[ \t]*(\$\$|\\\])[ \t]*$`).Match(rest) {
		return nil, parser.NoChildren
	}
	r.Advance(seg.Len() - 1)
	return &mathBlock{}, parser.NoChildren
}
func (mathBlocks) Continue(n ast.Node, r text.Reader, _ parser.Context) parser.State {
	line, seg := r.PeekLine()
	if t := string(bytes.TrimSpace(line)); t == "$$" || t == `\]` {
		r.Advance(seg.Len() - 1)
		return parser.Close
	}
	n.Lines().Append(seg)
	return parser.Continue | parser.NoChildren
}
func (mathBlocks) Close(ast.Node, text.Reader, parser.Context) {}
func (mathBlocks) CanInterruptParagraph() bool                 { return true }
func (mathBlocks) CanAcceptIndentedLine() bool                 { return false }

// --- ==mark== ---

type markParser struct{}
type markDelim struct{}

func (markDelim) IsDelimiter(b byte) bool                   { return b == '=' }
func (markDelim) CanOpenCloser(o, c *parser.Delimiter) bool { return o.Char == c.Char }
func (markDelim) OnMatch(int) ast.Node                      { return &markNode{} }
func (markParser) Trigger() []byte                          { return []byte{'='} }
func (markParser) Parse(_ ast.Node, r text.Reader, pc parser.Context) ast.Node {
	before := r.PrecendingCharacter()
	line, seg := r.PeekLine()
	n := parser.ScanDelimiter(line, before, 2, markDelim{})
	if n == nil || n.OriginalLength != 2 || before == '=' {
		return nil
	}
	n.Segment = seg.WithStop(seg.Start + n.OriginalLength)
	r.Advance(n.OriginalLength)
	pc.PushDelimiter(n)
	return n
}

// --- raw HTML that spans blank lines, the way the author's generator reads it ---

type islands struct{}

var (
	openTag   = regexp.MustCompile(`^<([a-zA-Z][a-zA-Z0-9-]*)(?:[\s>/]|$)`)
	blockTags = map[string]bool{"div": true, "p": true, "table": true, "figure": true, "section": true, "article": true, "aside": true, "header": true, "footer": true, "nav": true, "ul": true, "ol": true, "dl": true, "blockquote": true,
		"details": true, "form": true, "fieldset": true, "svg": true, "math": true, "video": true, "audio": true, "canvas": true, "iframe": true, "noscript": true, "center": true, "main": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true, "button": true, "select": true, "template": true}
	inert = regexp.MustCompile(`(?is)<!--.*?-->|<script\b.*?</script\s*>|<style\b.*?</style\s*>|<textarea\b.*?</textarea\s*>`)
)

// --- <details> with a blank line after its summary holds Markdown ---

type folds struct{}

var (
	foldOpen = regexp.MustCompile(`(?is)^<details(?:\s[^>]*)?>\s*(?:<summary(?:\s[^>]*)?>.*?</summary\s*>)?[ \t]*\r?\n[ \t]*\r?\n`)
	codeSpan = regexp.MustCompile("`[^`\n]+`")
	fenceRe  = regexp.MustCompile("^ {0,3}(```+|~~~+)")
)

func (folds) Trigger() []byte { return []byte{'<'} }
func (folds) Open(_ ast.Node, r text.Reader, pc parser.Context) (ast.Node, parser.State) {
	_, seg := r.PeekLine()
	if pc.BlockOffset() != 0 {
		return nil, parser.NoChildren
	}
	src := r.Source()[seg.Start:]
	head := foldOpen.Find(src)
	if head == nil || bytes.HasPrefix(bytes.ToLower(bytes.TrimSpace(src[len(head):])), []byte("<summary")) {
		return nil, parser.NoChildren
	}
	end := balanced(withoutCode(src), "details")
	if end < 0 {
		return nil, parser.NoChildren
	}
	n := &fold{body: seg.Start + len(head), end: seg.Start + end}
	tag := bytes.LastIndexByte(src[:end], '<')
	n.inText = len(bytes.TrimSpace(src[bytes.LastIndexByte(src[:tag], '\n')+1:tag])) > 0
	n.head.Append(seg)
	r.Advance(seg.Len() - 1)
	return n, parser.NoChildren
}
func (folds) Continue(node ast.Node, r text.Reader, _ parser.Context) parser.State {
	n := node.(*fold)
	line, seg := r.PeekLine()
	switch {
	case seg.Start < n.body:
		n.head.Append(seg)
		r.Advance(max(0, seg.Len()-1))
		return parser.Continue | parser.NoChildren
	case seg.Start >= n.end:
		return parser.Close
	case seg.Stop >= n.end && !n.inText:
		n.tail = bytes.TrimSpace(line)
		r.Advance(max(0, seg.Len()-1))
		return parser.Close
	}
	return parser.Continue | parser.HasChildren
}
func (folds) Close(ast.Node, text.Reader, parser.Context) {}
func (folds) CanInterruptParagraph() bool                 { return true }
func (folds) CanAcceptIndentedLine() bool                 { return false }

// withoutCode blanks code, at the same length, so a tag shown as an example closes nothing.
func withoutCode(src []byte) []byte {
	out := bytes.Clone(src)
	blank := func(b []byte) {
		for i := range b {
			if b[i] != '\n' {
				b[i] = ' '
			}
		}
	}
	var fence []byte
	for at := 0; at < len(out); {
		stop := len(out)
		if i := bytes.IndexByte(out[at:], '\n'); i >= 0 {
			stop = at + i + 1
		}
		line := out[at:stop]
		m := fenceRe.FindSubmatch(line)
		switch {
		case fence != nil:
			if m != nil && bytes.HasPrefix(m[1], fence) && len(bytes.TrimSpace(line)) == len(m[1]) {
				fence = nil
			}
			blank(line)
		case m != nil:
			fence = bytes.Clone(m[1])
			blank(line)
		default:
			for _, s := range codeSpan.FindAllIndex(line, -1) {
				blank(line[s[0]:s[1]])
			}
		}
		at = stop
	}
	return out
}

func (islands) Trigger() []byte { return []byte{'<'} }
func (islands) Open(_ ast.Node, r text.Reader, pc parser.Context) (ast.Node, parser.State) {
	line, seg := r.PeekLine()
	if pc.BlockOffset() != 0 {
		return nil, parser.NoChildren
	}
	m := openTag.FindSubmatch(line)
	if m == nil {
		return nil, parser.NoChildren
	}
	tag := strings.ToLower(string(m[1]))
	if !blockTags[tag] && !strings.Contains(tag, "-") {
		return nil, parser.NoChildren
	}
	src := r.Source()[seg.Start:]
	end := balanced(src, tag)
	if end < 0 {
		return nil, parser.NoChildren
	}
	// The rest of the closing line belongs to the island too.
	if i := bytes.IndexByte(src[end:], '\n'); i >= 0 {
		end += i + 1
	} else {
		end = len(src)
	}
	n := &htmlIsland{end: seg.Start + end}
	n.Lines().Append(seg)
	r.Advance(seg.Len() - 1)
	return n, parser.NoChildren
}
func (islands) Continue(n ast.Node, r text.Reader, _ parser.Context) parser.State {
	_, seg := r.PeekLine()
	if seg.Start >= n.(*htmlIsland).end {
		return parser.Close
	}
	n.Lines().Append(seg)
	r.Advance(max(0, seg.Len()-1))
	return parser.Continue | parser.NoChildren
}
func (islands) Close(ast.Node, text.Reader, parser.Context) {}
func (islands) CanInterruptParagraph() bool                 { return true }
func (islands) CanAcceptIndentedLine() bool                 { return false }

// balanced finds where the tag opened at the start of src closes, or -1.
func balanced(src []byte, tag string) int {
	masked := inert.ReplaceAllFunc(src, func(b []byte) []byte { return bytes.Repeat([]byte{' '}, len(b)) })
	re := regexp.MustCompile(`(?i)<(/?)` + regexp.QuoteMeta(tag) + `(?:\s[^>]*?)?(/?)>`)
	depth := 0
	for _, m := range re.FindAllSubmatchIndex(masked, -1) {
		switch {
		case m[2] < m[3]:
			depth--
		case m[4] < m[5]:
		default:
			depth++
		}
		if depth == 0 {
			return m[1]
		}
	}
	return -1
}

// --- :::info … ::: ---

type callouts struct{}

var calloutOpen = regexp.MustCompile(`^:::\s*([a-z]+)?\s*$`)

func (callouts) Trigger() []byte { return []byte{':'} }
func (callouts) Open(_ ast.Node, r text.Reader, _ parser.Context) (ast.Node, parser.State) {
	line, seg := r.PeekLine()
	m := calloutOpen.FindSubmatch(bytes.TrimSpace(line))
	if m == nil || len(m[1]) == 0 {
		return nil, parser.NoChildren
	}
	r.Advance(seg.Len() - 1)
	return &callout{tone: string(m[1])}, parser.HasChildren
}
func (callouts) Continue(_ ast.Node, r text.Reader, _ parser.Context) parser.State {
	line, seg := r.PeekLine()
	if string(bytes.TrimSpace(line)) == ":::" {
		r.Advance(seg.Len() - 1)
		return parser.Close
	}
	return parser.Continue | parser.HasChildren
}
func (callouts) Close(ast.Node, text.Reader, parser.Context) {}
func (callouts) CanInterruptParagraph() bool                 { return true }
func (callouts) CanAcceptIndentedLine() bool                 { return false }

func markdown(nr renderer.NodeRenderer) goldmark.Markdown {
	return goldmark.New(
		goldmark.WithExtensions(extension.Table, extension.Strikethrough, extension.TaskList, extension.Footnote, extension.DefinitionList, extension.Linkify),
		goldmark.WithParserOptions(
			parser.WithAutoHeadingID(),
			parser.WithBlockParsers(util.Prioritized(folds{}, 849), util.Prioritized(islands{}, 850), util.Prioritized(mathBlocks{}, 690), util.Prioritized(callouts{}, 695)),
			parser.WithInlineParsers(util.Prioritized(mathInline{}, 90), util.Prioritized(markParser{}, 510)),
		),
		goldmark.WithRendererOptions(ghtml.WithUnsafe(), renderer.WithNodeRenderers(util.Prioritized(nr, 100))),
	)
}
