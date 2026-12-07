package textdiff

import (
	"strings"
	"testing"
)

func TestDiffCountsAndHunks(t *testing.T) {
	old := "a\nb\nc\nd\ne\nf\ng\nh\ni\nj\n"
	new := "a\nB\nc\nd\ne\nf\ng\nh\ni\nj\nk\n"
	hunks, ins, del := Diff(old, new, 1)
	if ins != 2 || del != 1 {
		t.Fatalf("ins=%d del=%d, want 2/1", ins, del)
	}
	if len(hunks) != 2 {
		t.Fatalf("want 2 separate hunks, got %d", len(hunks))
	}
	if hunks[0].Header != "@@ -1,3 +1,3 @@" {
		t.Errorf("unexpected header %q", hunks[0].Header)
	}
}

func TestDiffIdentical(t *testing.T) {
	hunks, ins, del := Diff("x\ny\n", "x\ny\n", 3)
	if len(hunks) != 0 || ins != 0 || del != 0 {
		t.Fatalf("identical texts must not produce a diff")
	}
}

func TestDiffAddedFile(t *testing.T) {
	hunks, ins, del := Diff("", "one\ntwo\n", 3)
	if ins != 2 || del != 0 || len(hunks) != 1 {
		t.Fatalf("ins=%d del=%d hunks=%d", ins, del, len(hunks))
	}
	for _, l := range hunks[0].Lines {
		if l.Kind != "add" || l.OldNo != 0 {
			t.Fatalf("unexpected line %+v", l)
		}
	}
}

func TestDiffLargeInputFallsBack(t *testing.T) {
	a := strings.Repeat("x\n", 2100)
	b := strings.Repeat("y\n", 2100)
	_, ins, del := Diff(a, b, 3)
	if ins != 2100 || del != 2100 {
		t.Fatalf("ins=%d del=%d", ins, del)
	}
}

func TestDeletionsComeFirst(t *testing.T) {
	hunks, _, _ := Diff("a\nold\nc\n", "a\nnew\nc\n", 1)
	if len(hunks) != 1 || len(hunks[0].Lines) != 4 {
		t.Fatalf("unexpected hunks %+v", hunks)
	}
	if hunks[0].Lines[1].Kind != "del" || hunks[0].Lines[2].Kind != "add" {
		t.Fatalf("want del before add, got %+v", hunks[0].Lines)
	}
}
