package cli

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/splitleafhq/cairn/internal/id"
)

// The title rule: a title is a short, imperative summary of the work (issue #107). new and edit --title check a new
// or changed title only: a title that breaks the shape is refused, and one that only bends the style warns. An edit
// that does not change the title never checks it.

// titleMaxLength is the most characters a title may hold, counted as runes.
const titleMaxLength = 80

// titleNonVerbs are first words that can not start an imperative: articles, demonstratives and possessives.
// Question words are not here, because a research item may start with "which", "why" or "how".
var titleNonVerbs = []string{"the", "this", "that", "my", "our", "your"}

// titleNounSuffixes end the nouns and adjectives that are not verbs. The verb check is a heuristic and only warns:
// a first word that is neither a function word nor ends in one of these passes, so a noun like "list" passes too.
var titleNounSuffixes = []string{"tion", "sion", "ment", "ness", "ity", "ful", "less", "ous", "ism"}

// titleVerbs are verbs that end like the nouns above.
var titleVerbs = []string{"augment", "comment", "condition", "document", "experiment", "fragment", "harness", "implement",
	"mention", "partition", "position", "provision", "question", "segment", "supplement"}

// The tokens a title may not hold: an item id, as cairn:<id>, and an issue or pull request number, as #<digits>.
// An id is 4 to 8 characters of id.Alphabet, matched whatever the case, so a reference is caught as it was typed.
var (
	cairnTokenRe  = regexp.MustCompile(`(?i)\bcairn:[` + id.Alphabet + `]{4,8}\b`)
	numberTokenRe = regexp.MustCompile(`#[0-9]+\b`)
)

// namePrefix is a name put before the title proper, as in "Exporter: keep the last row": one or two words, a colon and
// a space. After three words or more, a colon is part of the sentence.
var namePrefix = regexp.MustCompile(`^[\s\p{Zs}]*[^\s\p{Zs}:]+([\s\p{Zs}]+[^\s\p{Zs}:]+)?:[\s\p{Zs}]`)

// checkTitle refuses a title that breaks the shape rule, listing every violation together with the measured length
// and how to fix it, as the package comment says.
func checkTitle(title string) error {
	n := utf8.RuneCountInString(title)
	var clauses []string
	if n > titleMaxLength {
		clauses = append(clauses, fmt.Sprintf("too long, shorten it to %d or fewer", titleMaxLength))
	}
	for _, tok := range cairnTokenRe.FindAllString(title, -1) {
		clauses = append(clauses, fmt.Sprintf("item reference %q: name the item in words, not its id", tok))
	}
	for _, tok := range numberTokenRe.FindAllString(title, -1) {
		clauses = append(clauses, fmt.Sprintf("number %q: name the item in words, not its number", tok))
	}
	if len(clauses) == 0 {
		return nil
	}
	return usageError(fmt.Sprintf("title rule: %d characters (limit %d): %s",
		n, titleMaxLength, strings.Join(clauses, "; ")))
}

// titleWarnings are the style warnings for a title the rule accepts. They never refuse: the command files the
// title and the warnings go to stderr and to the envelope's "warnings".
func titleWarnings(title string) []string {
	var warnings []string
	if p := namePrefix.FindString(title); p != "" {
		return []string{fmt.Sprintf("title starts with the prefix %q: start with the action, and use a tag for the name",
			strings.TrimSpace(p))}
	}
	if w := firstWord(title); w != "" && mayNotBeVerb(w) {
		warnings = append(warnings,
			fmt.Sprintf("title starts with %q, which may not be a verb: start with the action", w))
	}
	return warnings
}

// mayNotBeVerb reports whether w may not be a verb: a function word that can not start an imperative, or a word
// that ends in a suffix that marks a noun or an adjective.
func mayNotBeVerb(w string) bool {
	w = strings.ToLower(w)
	if slices.Contains(titleNonVerbs, w) {
		return true
	}
	if slices.Contains(titleVerbs, w) {
		return false
	}
	return slices.ContainsFunc(titleNounSuffixes, func(suffix string) bool {
		return len(w) > len(suffix) && strings.HasSuffix(w, suffix)
	})
}

// firstWord is the first word of s as it is written: a run of letters and digits, as words.Split reads them, or ""
// when s holds none.
func firstWord(s string) string {
	for i, r := range s {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			continue
		}
		rest := s[i:]
		notWord := func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }
		if j := strings.IndexFunc(rest, notWord); j >= 0 {
			return rest[:j]
		}
		return rest
	}
	return ""
}
