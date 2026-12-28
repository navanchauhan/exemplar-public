package change

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"
)

// Whatever is matched, both texts must come back exactly, and an edit list must turn one into the other.
func TestSegmentsAreExact(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	pool := []string{"The sea", " ", "answers", "late.", "\n", "\n\n", "Harbour.", "é", "🌊", "- x", "a", "b", ","}
	text := func() string {
		var b strings.Builder
		for range r.Intn(40) {
			b.WriteString(pool[r.Intn(len(pool))])
		}
		return b.String()
	}
	for n := range 20000 {
		a, b := text(), text()
		if n%2 == 0 && len(a) > 0 { // related texts
			ls := strings.SplitAfter(a, "\n")
			r.Shuffle(len(ls), func(i, j int) { ls[i], ls[j] = ls[j], ls[i] })
			b = strings.Join(ls, "")
		}
		var x, y strings.Builder
		for _, s := range Segments(a, b) {
			if s.Op != "insert" {
				x.WriteString(s.Text)
			}
			if s.Op != "delete" {
				y.WriteString(s.Text)
			}
		}
		if x.String() != a || y.String() != b {
			t.Fatalf("%q -> %q: %v", a, b, Segments(a, b))
		}
		if got := Apply(FromString(a), Diff(a, b)).String(); got != b {
			t.Fatalf("%q -> %q gave %q", a, b, got)
		}
	}
}

func TestLargeRewriteIsQuick(t *testing.T) {
	var a, b strings.Builder
	for i := range 6000 {
		fmt.Fprintf(&a, "Paragraph %d keeps its own delay and the sea answers late.\n\n", i)
		fmt.Fprintf(&b, "Section %d holds a different delay and the sea never answers.\n\n", (i*7)%6000)
	}
	at := time.Now()
	Diff(a.String(), b.String())
	if d := time.Since(at); d > 3*time.Second {
		t.Errorf("took %v", d)
	} else {
		t.Log(d)
	}
}

func TestCharactersStayWhole(t *testing.T) {
	text := FromString("wave 🌊 end")
	for in, want := range map[string]string{`[6,[1,"\udf08"],4]`: "wave 🌈 end", `[5,[2,"\ud83c\udf08"],4]`: "wave 🌈 end", `[6,[0,"x"],5]`: "", `[5,[1],5]`: "", `[5,[2,"\ud83c"],4]`: "", `[5,[0,"\u00e9 \\ud83c"],6]`: "wave é \\ud83c🌊 end"} {
		e, err := ParseOver(json.RawMessage(in), text)
		got := ""
		if err == nil {
			got = Apply(text, e).String()
		}
		if got != want {
			t.Errorf("%s: %q, want %q (%v)", in, got, want, err)
		}
	}
}
