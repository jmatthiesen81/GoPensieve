// Package textdiff computes line-based unified diffs for Markdown documents.
package textdiff

import (
	"fmt"
	"strings"

	"gopensieve/internal/view"
)

// maxCells bounds the LCS table; larger inputs are shown as full replacement.
const maxCells = 4_000_000

type op struct {
	kind     string // context | add | del
	old, new int    // 1-based line numbers, 0 if not applicable
	text     string
}

// Lines splits text into lines without trailing newline characters.
func Lines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// Diff compares two texts and returns hunks with the given context lines.
func Diff(oldText, newText string, context int) (hunks []view.Hunk, ins, del int) {
	ops := diffOps(Lines(oldText), Lines(newText))
	for _, o := range ops {
		switch o.kind {
		case "add":
			ins++
		case "del":
			del++
		}
	}
	return group(ops, context), ins, del
}

func diffOps(a, b []string) []op {
	n, m := len(a), len(b)
	// Strip common prefix and suffix to keep the table small.
	pre := 0
	for pre < n && pre < m && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < n-pre && suf < m-pre && a[n-1-suf] == b[m-1-suf] {
		suf++
	}
	var ops []op
	for i := 0; i < pre; i++ {
		ops = append(ops, op{"context", i + 1, i + 1, a[i]})
	}
	ma, mb := a[pre:n-suf], b[pre:m-suf]
	ops = append(ops, middle(ma, mb, pre)...)
	for i := 0; i < suf; i++ {
		oi, ni := n-suf+i, m-suf+i
		ops = append(ops, op{"context", oi + 1, ni + 1, a[oi]})
	}
	return ops
}

func middle(a, b []string, offset int) []op {
	n, m := len(a), len(b)
	var ops []op
	if n*m > maxCells {
		for i, l := range a {
			ops = append(ops, op{"del", offset + i + 1, 0, l})
		}
		for j, l := range b {
			ops = append(ops, op{"add", 0, offset + j + 1, l})
		}
		return ops
	}
	// lcs[i][j] = length of LCS of a[i:] and b[j:]
	lcs := make([][]int32, n+1)
	for i := range lcs {
		lcs[i] = make([]int32, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	i, j := 0, 0
	for i < n || j < m {
		switch {
		case i < n && j < m && a[i] == b[j]:
			ops = append(ops, op{"context", offset + i + 1, offset + j + 1, a[i]})
			i++
			j++
		case i < n && (j == m || lcs[i+1][j] >= lcs[i][j+1]):
			// Deletions before additions, like git, so that a changed line
			// shows its old version first and pairs up in the split view.
			ops = append(ops, op{"del", offset + i + 1, 0, a[i]})
			i++
		default:
			ops = append(ops, op{"add", 0, offset + j + 1, b[j]})
			j++
		}
	}
	return ops
}

func group(ops []op, context int) []view.Hunk {
	var hunks []view.Hunk
	i := 0
	for i < len(ops) {
		// find next change
		for i < len(ops) && ops[i].kind == "context" {
			i++
		}
		if i == len(ops) {
			break
		}
		start := max(0, i-context)
		end := i
		// extend while changes are within 2*context of each other
		for end < len(ops) {
			if ops[end].kind != "context" {
				end++
				continue
			}
			k := end
			for k < len(ops) && ops[k].kind == "context" {
				k++
			}
			if k < len(ops) && k-end <= 2*context {
				end = k
				continue
			}
			end = min(len(ops), end+context)
			break
		}
		hunks = append(hunks, makeHunk(ops[start:end]))
		i = end
	}
	return hunks
}

func makeHunk(ops []op) view.Hunk {
	var h view.Hunk
	oldStart, newStart, oldLen, newLen := 0, 0, 0, 0
	for _, o := range ops {
		if o.old > 0 {
			if oldStart == 0 {
				oldStart = o.old
			}
			oldLen++
		}
		if o.new > 0 {
			if newStart == 0 {
				newStart = o.new
			}
			newLen++
		}
		h.Lines = append(h.Lines, view.DiffLine{Kind: o.kind, OldNo: o.old, NewNo: o.new, Text: o.text})
	}
	h.Header = fmt.Sprintf("@@ -%d,%d +%d,%d @@", oldStart, oldLen, newStart, newLen)
	return h
}
