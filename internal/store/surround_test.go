package store

import (
	"strings"
	"testing"

	"github.com/navanchauhan/exemplar-public/internal/change"
)

func settings(t string, key string) ([]setting, []int) {
	l := cutLines(change.FromString(t))
	k := change.FromString(key)
	at := l.find(k, -1)
	return l.arounds(at, len(k)), at
}

func TestPairFollowsSurroundings(t *testing.T) {
	const s = "The sea answers late."
	for name, c := range map[string]struct {
		was, now, key string
		own, want     int
	}{
		"swapped sections under one heading": {"## Notes\n\nAnn.\n\n## Notes\n\nBob.", "## Notes\n\nBob.\n\n## Notes\n\nAnn.", "Notes", 0, 1},
		"deleted section":                    {"## Notes\n\nAnn.\n\n## Notes\n\nBob.", "## Notes\n\nBob.", "Notes", 0, -1},
		"named by the heading above":         {"## A\n\n" + s + "\n\n## B\n\n" + s, "## B\n\n" + s + "\n\n## A\n\n" + s, s, 0, 1},
		"named by the parent item":           {"- A\n  - todo\n- B\n  - todo", "- B\n  - todo\n- A\n  - todo", "todo", 1, 0},
		"own line":                           {"A. " + s + "\n\nB. " + s, "B. " + s + "\n\nA. " + s, s, 0, 1},
		"named by the line below":            {"Status: open\nOwner: Ann\n\nStatus: open\nOwner: Bob", "Status: open\nOwner: Bob\n\nStatus: open\nOwner: Ann", "Status: open", 0, 1},
		"an earlier record deleted":          {"Status: open\nOwner: Ann\n\nStatus: open\nOwner: Bob", "Status: open\nOwner: Bob", "Status: open", 1, 0},
		"a question above deleted":           {"**Did Ann go?**\n\nYes.\n\n**Did Bob go?**\n\nYes.", "**Did Bob go?**\n\nYes.", "Yes", 1, 0},
		"its own record deleted":             {"Status: open\nOwner: Ann\n\nStatus: open\nOwner: Bob", "Status: open\nOwner: Bob", "Status: open", 0, -1},
		"identical, one gone":                {"x\nx\nx", "x\nx", "x", 1, -1},
	} {
		was, _ := settings(c.was, c.key)
		now, _ := settings(c.now, c.key)
		if got, _ := pair(was, now, c.own, -1); got != c.want {
			t.Errorf("%s: got %d, want %d", name, got, c.want)
		}
	}
}

// A quote that occurs everywhere must not make a rewrite slow.
func TestManyLookAlikes(t *testing.T) {
	text := strings.Repeat("- the same item\n", 5000)
	was, at := settings(text, "the")
	now, _ := settings("- first\n"+text, "the")
	if len(at) != 5000 {
		t.Fatal(len(at))
	}
	if got, _ := pair(was, now, 2500, 2500); got != 2500 {
		t.Fatal(got)
	}
}
