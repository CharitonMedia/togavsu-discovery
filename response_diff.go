package discovery

import (
	"strings"
	"unicode"
)

// A word diff for the import preview: what's on file against what the imported
// document says, word by word, so staff see each change before they load it.

// diffPart is one run of words: same in both, added by the import, or removed by it.
type diffPart struct {
	Op   string `json:"op"` // same, add or del
	Text string `json:"text"`
}

// Added and Removed are for page templates.
func (d diffPart) Added() bool   { return d.Op == "add" }
func (d diffPart) Removed() bool { return d.Op == "del" }

// diffCellMax bounds the comparison table; longer answers show as one change.
var diffCellMax = one << 22

// diffWords splits a and b into words (each with the spaces after it) and returns the
// runs that turn a into b.
func diffWords(a, b string) []diffPart {
	x, y := wordTokens(a), wordTokens(b)
	if len(x)*len(y) > diffCellMax {
		return mergeParts([]diffPart{{Op: "del", Text: a}, {Op: "add", Text: b}})
	}
	// lcs[i][j] is the longest common run of x[i:] and y[j:].
	lcs := make([][]int, len(x)+one)
	for i := range lcs {
		lcs[i] = make([]int, len(y)+one)
	}
	for i := len(x) - one; i >= zero; i-- {
		for j := len(y) - one; j >= zero; j-- {
			if sameWord(x[i], y[j]) {
				lcs[i][j] = lcs[i+one][j+one] + one
			} else {
				lcs[i][j] = max(lcs[i+one][j], lcs[i][j+one])
			}
		}
	}
	var out []diffPart
	i, j := zero, zero
	for i < len(x) && j < len(y) {
		switch {
		case sameWord(x[i], y[j]):
			out = append(out, diffPart{Op: "same", Text: y[j]})
			i, j = i+one, j+one
		case lcs[i+one][j] >= lcs[i][j+one]:
			out = append(out, diffPart{Op: "del", Text: x[i]})
			i++
		default:
			out = append(out, diffPart{Op: "add", Text: y[j]})
			j++
		}
	}
	for ; i < len(x); i++ {
		out = append(out, diffPart{Op: "del", Text: x[i]})
	}
	for ; j < len(y); j++ {
		out = append(out, diffPart{Op: "add", Text: y[j]})
	}
	return mergeParts(out)
}

// wordTokens is s as words, each word carrying the space after it.
func wordTokens(s string) []string {
	var out []string
	var cur strings.Builder
	inSpace := false
	for _, r := range s {
		sp := unicode.IsSpace(r)
		if !sp && inSpace {
			out = append(out, cur.String())
			cur.Reset()
		}
		cur.WriteRune(r)
		inSpace = sp
	}
	if cur.Len() > zero {
		out = append(out, cur.String())
	}
	return out
}

// sameWord compares two words, ignoring the space after each.
func sameWord(a, b string) bool { return strings.TrimSpace(a) == strings.TrimSpace(b) }

// mergeParts joins neighbor runs of the same kind and drops empty ones.
func mergeParts(parts []diffPart) []diffPart {
	var out []diffPart
	for _, p := range parts {
		if p.Text == "" {
			continue
		}
		if n := len(out); n > zero && out[n-one].Op == p.Op {
			out[n-one].Text += p.Text
			continue
		}
		out = append(out, p)
	}
	return out
}
