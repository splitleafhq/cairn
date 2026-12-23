// Package words scores how alike two texts are by the words they share.
package words

import (
	"strings"
	"unicode"
)

// Split returns the distinct words of s in the order they first appear. A word is a run of letters and digits
// (unicode.IsLetter or unicode.IsDigit), lowercased; everything else separates words.
func Split(s string) []string {
	var result []string
	seen := map[string]bool{}
	for w := range strings.FieldsFuncSeq(s, notWordRune) {
		w = strings.ToLower(w)
		if !seen[w] {
			seen[w] = true
			result = append(result, w)
		}
	}
	return result
}

// Common returns the distinct words that a and b both have, in the order b has them, with words as Split gives them.
// They are a's strings, so keeping them doesn't keep b in memory, which can be all the text of an issue.
func Common(a, b string) []string {
	return common(Split(a), Split(b))
}

// Overlap is the word-overlap score of a and b: the number of distinct words in both, divided as a float64 by the
// number of distinct words in either (Jaccard similarity), with words as Split gives them. It is 0 when neither has
// a word and 1 when both have the same words.
func Overlap(a, b string) float64 {
	wa, wb := Split(a), Split(b)
	both := len(common(wa, wb))
	either := len(wa) + len(wb) - both
	if either == 0 {
		return 0
	}
	return float64(both) / float64(either)
}

// common is the words in both a and b, which each hold distinct words, in b's order and as a's strings.
func common(a, b []string) []string {
	inA := make(map[string]string, len(a))
	for _, w := range a {
		inA[w] = w
	}
	var both []string
	for _, w := range b {
		if fromA, ok := inA[w]; ok {
			both = append(both, fromA)
		}
	}
	return both
}

func notWordRune(r rune) bool {
	return !unicode.IsLetter(r) && !unicode.IsDigit(r)
}
