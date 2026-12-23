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

// Count returns how many times s has each of terms, which are words as Split gives them, and how many words s has.
func Count(terms []string, s string) (counts []int, total int) {
	index := make(map[string]int, len(terms))
	for i, t := range terms {
		index[t] = i
	}
	counts = make([]int, len(terms))
	for w := range strings.FieldsFuncSeq(s, notWordRune) {
		total++
		if i, ok := index[strings.ToLower(w)]; ok {
			counts[i]++
		}
	}
	return counts, total
}

// Overlap is the word-overlap score of a and b: the number of distinct words in both, divided as a float64 by the
// number of distinct words in either (Jaccard similarity), with words as Split gives them. It is 0 when neither has
// a word and 1 when both have the same words.
func Overlap(a, b string) float64 {
	wa := Split(a)
	counts, _ := Count(wa, b)
	both := 0
	for _, n := range counts {
		if n > 0 {
			both++
		}
	}
	either := len(wa) + len(Split(b)) - both
	if either == 0 {
		return 0
	}
	return float64(both) / float64(either)
}

func notWordRune(r rune) bool {
	return !unicode.IsLetter(r) && !unicode.IsDigit(r)
}
