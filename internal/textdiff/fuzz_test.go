package textdiff

import "testing"

// FuzzDiff: diffs of arbitrary texts never panic and count consistently.
func FuzzDiff(f *testing.F) {
	f.Add("a\nb\nc\n", "a\nc\nd\n")
	f.Add("", "x")
	f.Add("\r\n\r\n", "\n")
	f.Fuzz(func(t *testing.T, a, b string) {
		hunks, ins, del := Diff(a, b, 3)
		n, m := 0, 0
		for _, h := range hunks {
			for _, l := range h.Lines {
				switch l.Kind {
				case "add":
					n++
				case "del":
					m++
				}
			}
		}
		if n != ins || m != del {
			t.Fatalf("counts %d/%d, lines %d/%d", ins, del, n, m)
		}
		if a == b && (ins != 0 || del != 0) {
			t.Fatalf("identical texts differ")
		}
	})
}
