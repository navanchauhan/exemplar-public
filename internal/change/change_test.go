package change

import (
	"math/rand"
	"strings"
	"testing"
)

func TestDiffAndEncodeRoundTrip(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	vocab := []string{"sea ", "moon ", "🌊", "late.", "\n", "\n\n", "ünï ", "a", "- ", "$x$ "}
	gen := func() string {
		var b strings.Builder
		for i := 0; i < r.Intn(60); i++ {
			b.WriteString(vocab[r.Intn(len(vocab))])
		}
		return b.String()
	}
	for i := 0; i < 3000; i++ {
		a, b := gen(), gen()
		ed := Diff(a, b)
		ta := FromString(a)
		if got := Apply(ta, ed).String(); got != b {
			t.Fatalf("diff: %q -> %q gave %q", a, b, got)
		}
		back, err := Parse(Encode(ed, len(ta)), len(ta))
		if err != nil || Apply(ta, back).String() != b {
			t.Fatalf("encode: %v %q", err, b)
		}
	}
}

func TestMapRange(t *testing.T) {
	for _, c := range []struct {
		from, to int
		e        []Edit
		a, b     int
		ok       bool
	}{
		{5, 10, []Edit{{0, 0, "xx"}}, 7, 12, true},
		{5, 10, []Edit{{5, 5, "xx"}}, 7, 12, true},
		{5, 10, []Edit{{10, 10, "xx"}}, 5, 10, true},
		{5, 10, []Edit{{7, 7, "xx"}}, 5, 12, true},
		{5, 10, []Edit{{5, 10, "other"}}, 0, 0, false},
		{5, 10, []Edit{{3, 7, "z"}}, 4, 7, true},
		{5, 10, []Edit{{8, 12, "z"}}, 5, 8, true},
		{5, 10, []Edit{{4, 7, ""}, {7, 11, "q"}}, 0, 0, false},
		{5, 10, []Edit{{0, 20, ""}}, 0, 0, false},
	} {
		a, b, _, ok := MapRange(c.from, c.to, c.e)
		if ok != c.ok || ok && (a != c.a || b != c.b) {
			t.Errorf("%v: got %d,%d,%v", c, a, b, ok)
		}
	}
}

func TestParseRejectsNonsense(t *testing.T) {
	for _, s := range []string{`[999]`, `[-1]`, `[[11]]`, `{}`, `[[0,"a\nb"],10]`, `[[]]`, `["x"]`, `[5]`} {
		if _, err := Parse([]byte(s), 10); err == nil {
			t.Errorf("accepted %s", s)
		}
	}
}
