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
	wantDone   = `list what done means under "Done when:", one "- " line each`
	wantSource = `end with "Source:" and the owner's words or the failure that was seen`
)

var (
	// storyRe is a user story in one paragraph.
	storyRe = regexp.MustCompile(`(?is)^As\s.+\bI\s+want\s.+\bso\s+that\s+\S`)
	// sectionRe starts a section, as "Source: …", or as a heading or in bold, as Markdown writes them.
	sectionRe = regexp.MustCompile(`(?im)^[ \t]*(?:#+[ \t]+)?(?:\*\*)?(done when|source)(?:\*\*)?(?::(?:\*\*)?|[ \t]*$)`)
	// itemRe is an item of a list that has text.
	itemRe = regexp.MustCompile(`(?m)^[ \t]*(?:[-*]|[0-9]+\.)[ \t]+\S`)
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
	var problems []string
	story, _, _ := strings.Cut(strings.TrimSpace(body), "\n\n")
	if !storyRe.MatchString(story) {
		problems = append(problems, wantStory)
	}
	// Each section goes on to the next one.
	done, source := "", ""
	sections := sectionRe.FindAllStringSubmatchIndex(body, -1)
	for n, s := range sections {
		end := len(body)
		if n+1 < len(sections) {
			end = sections[n+1][0]
		}
		text := strings.TrimSpace(body[s[1]:end])
		if strings.EqualFold(body[s[2]:s[3]], "source") {
			source = text
		} else {
			done, source = text, "" // the source comes after it
		}
	}
	if !itemRe.MatchString(done) {
		problems = append(problems, wantDone)
	}
	if source == "" {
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
		rules = append(rules, fmt.Sprintf("In this tracker, cairn new refuses a body that does not %s, %s, and %s.",
			wantStory, wantDone, wantSource))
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
