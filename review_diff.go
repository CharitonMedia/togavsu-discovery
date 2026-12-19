package discovery

import (
	"regexp"
	"strings"
)

// The word diff the review screen draws between two versions of an answer: the client's
// answer history and the firm answer's versions. Words are compared, not characters, so
// a paralegal sees "added three words" rather than a scatter of letters.

// diffCellLimit caps the comparison table. Common opening and closing words are trimmed
// first, so a normal edit compares a few words; two long answers that share nothing past
// the limit read as the old text removed and the new text added.
var diffCellLimit = one << 22

// Diff op kinds.
const (
	diffSame    = "same"
	diffAdded   = "added"
	diffRemoved = "removed"
)

// diffOp is one run of words that stayed, were added or were removed.
type diffOp struct {
	Op   string `json:"op"`
	Text string `json:"text"`
}

// Added and Removed are for page templates.
func (d diffOp) Added() bool   { return d.Op == diffAdded }
func (d diffOp) Removed() bool { return d.Op == diffRemoved }

// wordToken is a word with the space before it, so a diff keeps line breaks.
var wordToken = regexp.MustCompile(`\s*\S+`)

// wordDiff compares two texts word by word and returns runs in reading order. Runs of
// the same kind are joined, and an unchanged text is one same run (or none when empty).
func wordDiff(before, after string) []diffOp {
	a := wordToken.FindAllString(before, -1)
	b := wordToken.FindAllString(after, -1)
	key := func(s string) string { return strings.TrimSpace(s) }
	var ops []diffOp
	add := func(op, text string) {
		if text == "" {
			return
		}
		if n := len(ops); n > zero && ops[n-one].Op == op {
			ops[n-one].Text += text
			return
		}
		ops = append(ops, diffOp{Op: op, Text: text})
	}
	// Common opening words.
	start := zero
	for start < len(a) && start < len(b) && key(a[start]) == key(b[start]) {
		start++
	}
	// Common closing words.
	endA, endB := len(a), len(b)
	for endA > start && endB > start && key(a[endA-one]) == key(b[endB-one]) {
		endA--
		endB--
	}
	add(diffSame, strings.Join(b[:start], ""))
	midA, midB := a[start:endA], b[start:endB]
	if len(midA)*len(midB) > diffCellLimit {
		add(diffRemoved, strings.Join(midA, ""))
		add(diffAdded, strings.Join(midB, ""))
	} else {
		for _, op := range lcsOps(midA, midB, key) {
			add(op.Op, op.Text)
		}
	}
	add(diffSame, strings.Join(b[endB:], ""))
	if len(ops) > zero {
		ops[zero].Text = strings.TrimLeft(ops[zero].Text, " \t")
	}
	return ops
}

// lcsOps is the longest-common-subsequence walk over two token lists: removed tokens
// come before the added tokens that replace them.
func lcsOps(a, b []string, key func(string) string) []diffOp {
	n, m := len(a), len(b)
	if n == zero && m == zero {
		return nil
	}
	w := m + one
	table := make([]int32, (n+one)*w)
	for i := n - one; i >= zero; i-- {
		for j := m - one; j >= zero; j-- {
			if key(a[i]) == key(b[j]) {
				table[i*w+j] = table[(i+one)*w+j+one] + int32(one)
			} else if table[(i+one)*w+j] >= table[i*w+j+one] {
				table[i*w+j] = table[(i+one)*w+j]
			} else {
				table[i*w+j] = table[i*w+j+one]
			}
		}
	}
	var out []diffOp
	i, j := zero, zero
	for i < n && j < m {
		switch {
		case key(a[i]) == key(b[j]):
			out = append(out, diffOp{Op: diffSame, Text: b[j]})
			i++
			j++
		case table[(i+one)*w+j] >= table[i*w+j+one]:
			out = append(out, diffOp{Op: diffRemoved, Text: a[i]})
			i++
		default:
			out = append(out, diffOp{Op: diffAdded, Text: b[j]})
			j++
		}
	}
	for ; i < n; i++ {
		out = append(out, diffOp{Op: diffRemoved, Text: a[i]})
	}
	for ; j < m; j++ {
		out = append(out, diffOp{Op: diffAdded, Text: b[j]})
	}
	return out
}

// diffCounts is how many words a diff added and removed, for a one-line summary.
func diffCounts(ops []diffOp) (added, removed int) {
	for _, op := range ops {
		n := len(strings.Fields(op.Text))
		switch op.Op {
		case diffAdded:
			added += n
		case diffRemoved:
			removed += n
		}
	}
	return added, removed
}
