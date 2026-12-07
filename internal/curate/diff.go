package curate

import "strings"

// DiffLine is one line of a diff: Op is ' ' (kept), '-' (only before) or
// '+' (only after).
type DiffLine struct {
	Op   byte
	Text string
}

// Class names the line for the panel's styles.
func (d DiffLine) Class() string {
	switch d.Op {
	case '-':
		return "del"
	case '+':
		return "add"
	}
	return "same"
}

// maxDiffLines caps each side; past it the rest is shown as replaced.
const maxDiffLines = 400

// Diff compares two texts line by line (longest common subsequence).
func Diff(before, after string) []DiffLine {
	a, b := strings.Split(before, "\n"), strings.Split(after, "\n")
	var tailA, tailB []string
	if len(a) > maxDiffLines {
		a, tailA = a[:maxDiffLines], a[maxDiffLines:]
	}
	if len(b) > maxDiffLines {
		b, tailB = b[:maxDiffLines], b[maxDiffLines:]
	}
	// lcs[i][j] is the common length of a[i:] and b[j:].
	lcs := make([][]int, len(a)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	var out []DiffLine
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		switch {
		case a[i] == b[j]:
			out = append(out, DiffLine{' ', a[i]})
			i, j = i+1, j+1
		case lcs[i+1][j] >= lcs[i][j+1]:
			out = append(out, DiffLine{'-', a[i]})
			i++
		default:
			out = append(out, DiffLine{'+', b[j]})
			j++
		}
	}
	for ; i < len(a); i++ {
		out = append(out, DiffLine{'-', a[i]})
	}
	for ; j < len(b); j++ {
		out = append(out, DiffLine{'+', b[j]})
	}
	for _, l := range tailA {
		out = append(out, DiffLine{'-', l})
	}
	for _, l := range tailB {
		out = append(out, DiffLine{'+', l})
	}
	return out
}
