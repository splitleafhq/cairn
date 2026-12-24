package cli

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/splitleafhq/cairn/internal/model"
)

// The writing rules: what a tracker's config can ask of a new issue's body and of a comment, as the package comment
// says. They are off by default.

// What a body in model.FormatStory has, in this order, as an error and help say it.
const (
	wantStory  = `start with "As <who>, I want <what>, so that <why>."`
	wantDone   = `list what done means under "Done when:", one "- " line each, before the source`
	wantSource = `after "Done when:", put "Source:" and the request, quoted, or the failure that was seen`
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
	sectionRe = regexp.MustCompile(`(?i)^(?:#+\s+)?(?:\*\*|__)?(done when|source)(?:\*\*|__)?(?::(?:\*\*|__)?(.*)|\s+#+)?$`)
	// headingRe is any other heading: Markdown's, or a line in bold that ends in a colon.
	headingRe = regexp.MustCompile(`^(?:#{1,6}\s|(?:\*\*|__).+(?::\*\*|:__|\*\*:|__:)$)`)
	itemRe    = regexp.MustCompile(`^(?:[-*+]|[0-9]+[.)])\s+\S`)
	// fenceRe is the start of a block of code, in a list or not. Code between backticks on one line is none.
	fenceRe  = regexp.MustCompile("^(?:(?:[-*+]|[0-9]+[.)])\\s+)?(?:(`{3,})[^`]*|(~{3,}).*)$")
	indentRe = regexp.MustCompile(`^(?: {4}|\t)`) // of code without a fence, such as a log
	lineRe   = regexp.MustCompile(`^(?:-+|=+)$`)  // drawn across the page or under a heading
)

// emphasis takes Markdown's bold and italic marks out of a story before it is matched.
var emphasis = strings.NewReplacer("*", "", "_", "")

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

// storyProblems is what the body lacks of model.FormatStory. In a block of code nothing is a heading or an item.
func storyProblems(body string) []string {
	var story []string // the lines of the first paragraph
	hasItem, hasSource := false, false
	part, fence := partStory, "" // where the line is, and what the block of code it is in started with
	for line := range strings.Lines(body) {
		indented := indentRe.MatchString(line)
		line = strings.TrimSpace(line)
		if fence != "" {
			if strings.HasPrefix(line, fence) && strings.Trim(line, fence[:1]) == "" {
				fence = ""
			}
			continue
		}
		if m := fenceRe.FindStringSubmatch(line); m != nil {
			fence = m[1] + m[2]
		}
		if m := sectionRe.FindStringSubmatch(line); m != nil {
			part, line = strings.ToLower(m[1]), strings.TrimSpace(m[2])
			hasItem = hasItem && part == partSource
			hasSource = false // it comes after what done means
		} else if !indented && headingRe.MatchString(line) {
			part = ""
		} else if part == partStory && (fence != "" || itemRe.MatchString(line) || line == "" && story != nil) {
			part = ""
		}
		switch {
		case line == "" || lineRe.MatchString(line):
		case part == partStory:
			story = append(story, line)
		case part == partDone:
			hasItem = hasItem || itemRe.MatchString(line)
		case part == partSource:
			hasSource = true
		}
	}
	var problems []string
	if !storyRe.MatchString(emphasis.Replace(strings.Join(story, "\n"))) {
		problems = append(problems, wantStory)
	}
	if !hasItem {
		problems = append(problems, wantDone)
	}
	if !hasSource {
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
