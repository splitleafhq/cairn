package cli

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/splitleafhq/cairn/internal/model"
)

// The writing rules: what a tracker's config can ask of a new issue's body and of a comment, as the package comment
// says. They are off by default.

// What a body in model.FormatStory has, in this order, as an error and help say it.
const (
	wantStory  = `start with "As <who>, I want <what>, so that <why>."`
	wantDone   = `list what done means under "Done when:", one "- " line each, before the source`
	wantSource = `end with "Source:" and the owner's words or the failure that was seen`
)

// The parts of a body in model.FormatStory. The two sections go by their headings in lowercase.
const (
	partStory  = "story"
	partDone   = "done when"
	partSource = "source"
)

// Each of these is matched with one line, or for storyRe one paragraph, with no white space at either end.
var (
	storyRe = regexp.MustCompile(`(?is)^As\s.+\bI\s+want\s.+\bso\s+that\s+\S`)
	// sectionRe is the start of a section of the format, as "Source: …", or as a heading or in bold as Markdown has them.
	sectionRe = regexp.MustCompile(`(?i)^(?:#+\s+)?(?:\*\*|__)?(done when|source)(?:\*\*|__)?(?::(?:\*\*|__)?(.*))?$`)
	// headingRe is any other heading: Markdown's, or a line in bold that ends in a colon.
	headingRe = regexp.MustCompile(`^(?:#{1,6}\s|(?:\*\*|__).+(?::\*\*|:__|\*\*:|__:)$)`)
	itemRe    = regexp.MustCompile(`^(?:[-*+]|[0-9]+[.)])\s+\S`)
)

// checkBody refuses the body of a new issue that breaks the config's issue_format or issue_max_words. The error lists
// everything that is wrong with it and how to put it right.
func checkBody(body string, cfg model.Config) error {
	var clauses []string
	if cfg.IssueFormat == model.FormatStory {
		clauses = storyProblems(body)
	}
	if n := wordCount(body); cfg.IssueMaxWords > 0 && n > cfg.IssueMaxWords {
		clauses = append(clauses, fmt.Sprintf("%d words (limit %d): keep what the work needs, and put the rest in a comment",
			n, cfg.IssueMaxWords))
	}
	if clauses == nil {
		return nil
	}
	return usageError("issue body: " + strings.Join(clauses, "; "))
}

// storyProblems is what the body lacks of model.FormatStory.
func storyProblems(body string) []string {
	parts := map[string][]string{} // the lines of each part that have text
	part := partStory
	for line := range strings.Lines(body) {
		line = strings.TrimSpace(line)
		if m := sectionRe.FindStringSubmatch(line); m != nil {
			part, line = strings.ToLower(m[1]), strings.TrimSpace(m[2])
			if part == partDone {
				delete(parts, partSource) // a source comes after it
			}
			delete(parts, part)
		} else if headingRe.MatchString(line) || line == "" && part == partStory && parts[partStory] != nil {
			part = ""
		}
		if line != "" {
			parts[part] = append(parts[part], line)
		}
	}
	var problems []string
	if !storyRe.MatchString(strings.Join(parts[partStory], "\n")) {
		problems = append(problems, wantStory)
	}
	if !slices.ContainsFunc(parts[partDone], itemRe.MatchString) {
		problems = append(problems, wantDone)
	}
	if parts[partSource] == nil {
		problems = append(problems, wantSource)
	}
	return problems
}

// wordCount is how many words s has, as the writing rules count them: what is between white space.
func wordCount(s string) int {
	return len(strings.Fields(s))
}

// writingRules are the rules help adds for a tracker whose config turns them on.
func writingRules(cfg model.Config) []string {
	var rules []string
	if cfg.IssueFormat == model.FormatStory {
		rules = append(rules, fmt.Sprintf("In this tracker, write the body of a new issue so: %s Then %s. Then %s. "+
			"cairn new refuses a body that lacks any of these.", wantStory, wantDone, wantSource))
	}
	if cfg.IssueMaxWords > 0 {
		rules = append(rules, fmt.Sprintf("In this tracker, cairn new refuses a body of more than %d words.", cfg.IssueMaxWords))
	}
	if cfg.CommentMaxWords > 0 {
		rules = append(rules, fmt.Sprintf("In this tracker, a comment is at most %d words. A longer one is kept, with a warning.",
			cfg.CommentMaxWords))
	}
	return rules
}
