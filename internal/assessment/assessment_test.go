package assessment

import "testing"

func TestExactEvidence(t *testing.T) {
	for _, bad := range []string{"-4.75", "1.4.75", "14.75", "4.752", "€14.75", "4.75g", "x4.75"} {
		if ok, _ := arithmetic(calculate("(0.1 + 0.2) / 3 + 4.65"), "4.75", bad); ok || quoteOccurs(bad, "4.75") {
			t.Errorf("partial numeric match in %s", bad)
		}
	}
	if ok, _ := arithmetic(calculate("(0.1 + 0.2) / 3 + 4.65"), "4.75", "14.75 and 4.750."); !ok {
		t.Error("missing exact total")
	}
	for _, bad := range []string{"1/0", "1e3", "01//2", "func()", "1/*2*/", "3<<2", "0x10", "(1+)"} {
		if calculate(bad) != nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestColumn(t *testing.T) {
	for _, bad := range []string{"a,a\n1,2\n", "a\n", "a,b\n1\n", "a\nred\n", "b\n2\n"} {
		if sumCSV([]byte(bad), "a") != nil {
			t.Errorf("bad csv passed: %q", bad)
		}
	}
	if ok, _ := arithmetic(sumCSV([]byte("a,b\n0.2,\"12,34\"\n0.1,1\n"), "a"), ".3", "Total 0.3."); !ok {
		t.Error("missing total")
	}
}
