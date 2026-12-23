package cli

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// story is a body in the format "story".
const story = `As the owner, I want the last row in every export, so that the totals add up.

Done when:
- An export of a file without a last line break has every row.

Source: export_test.go:42 fails.
`

const (
	storyConfig  = "---\nissue_format: story\n---\n"
	limitsConfig = "---\nissue_max_words: 5\ncomment_max_words: 3\n---\n"
)

// What an issue body in the format "story" is refused for.
const (
	noStory  = `start with "As <who>, I want <what>, so that <why>."`
	noDone   = `list what done means under "Done when:", one "- " line each`
	noSource = `end with "Source:" and the owner's words or the failure that was seen`
)

// With issue_format story, new refuses a body that is not a user story with what done means and a source, and says
// everything that is wrong with it at once. Headings may be written as Markdown writes them.
func TestIssueFormat(t *testing.T) {
	const want = "As the owner, I want the last row, so that totals add up."
	for _, c := range []struct {
		name, body string
		wrong      []string
	}{
		{"as documented", story, nil},
		{"markdown headings", want + "\n\n## Done when\n1. It has every row.\n\n## Source\nThe owner: \"rows are missing\"\n", nil},
		{"bold headings", want + "\n\n**Done when**:\n* It has every row.\n\n**Source:** a log\n", nil},
		{"wrapped, with a section between", "As an agent,\nI want the last row,\nso that totals add up.\n\nCause: a loop.\n\n" +
			"done when:\n- It has every row.\n\nsource: a log\n", nil},
		{"no body", "", []string{noStory, noDone, noSource}},
		{"plain text", "The last row is missing.", []string{noStory, noDone, noSource}},
		{"no reason", "As the owner, I want the last row.\n\nDone when:\n- It has it.\n\nSource: a log\n", []string{noStory}},
		{"the story after a heading", "## Need\n" + story, []string{noStory}},
		{"the story over two paragraphs", "As the owner, I want the last row.\n\nThis is so that totals add up.\n\n" +
			"Done when:\n- It has it.\n\nSource: a log\n", []string{noStory}},
		{"done in a sentence", want + "\n\nDone when: it has every row.\n\nSource: a log\n", []string{noDone}},
		{"an empty list", want + "\n\nDone when:\n- \n\nSource: a log\n", []string{noDone}},
		{"the list under another heading", want + "\n\nDone when:\n\nSource:\n- a log\n", []string{noDone}},
		{"an empty source", want + "\n\nDone when:\n- It has it.\n\nSource:\n", []string{noSource}},
		{"a source before what done means", want + "\n\nSource: a log\n\nDone when:\n- It has it.\n", []string{noSource}},
		{"a sentence that starts with source", want + "\n\nDone when:\n- It has it.\n\nSource files are left out.\n",
			[]string{noSource}},
	} {
		t.Run(c.name, func(t *testing.T) {
			tr := newTracker(t)
			tr.writeConfig(storyConfig)
			code, _, errOut := tr.run("new", "Export the last row", "--body", c.body)
			if c.wrong == nil {
				if code != 0 || errOut != "" {
					t.Fatalf("exit %d, %q", code, errOut)
				}
				return
			}
			if want := "cairn: issue body: " + strings.Join(c.wrong, "; ") + "\n"; code != 2 || errOut != want {
				t.Errorf("exit %d, %q, want %q", code, errOut, want)
			}
			if got := tr.list("ls"); len(got) != 0 {
				t.Errorf("a refused new left %v", got)
			}
		})
	}
}

// issue_max_words refuses a longer body of a new issue, and comment_max_words only warns, since the comment is written
// by then. A word is what is between white space.
func TestMaxWords(t *testing.T) {
	tr := newTracker(t)
	tr.writeConfig(limitsConfig)
	id := tr.write("new", "Export the last row", "--body", "one two three-four five\nsix/seven")
	if code, _, errOut := tr.run("new", "Import the first row", "--body", "one two three four five six"); code != 2 ||
		errOut != "cairn: issue body: 6 words (limit 5): keep what the work needs, and put the rest in a comment\n" {
		t.Errorf("a long body: exit %d, %q", code, errOut)
	}
	tr.write("comment", id, "--kind", "result", "one two three")
	code, _, errOut := tr.run("comment", id, "--kind", "result", "one two three four")
	if want := warningLine("comment has 4 words (limit 3): keep the next one shorter"); code != 0 || errOut != want {
		t.Errorf("a long comment: exit %d, %q, want %q", code, errOut, want)
	}
	if got := tr.comments(id); len(got) != 2 || got[1].Body != "one two three four\n" {
		t.Errorf("comments %+v, want the long one kept", got)
	}
}

// An edit may not break a body that keeps the rules, and leaves one that never did, from before the rules, free.
func TestEditFormat(t *testing.T) {
	tr := newTracker(t)
	old := tr.write("new", "Import the first row", "--body", "From before the rules.")
	tr.writeConfig(storyConfig)
	tr.write("edit", old, "--body", "Still not a story.")
	tr.write("edit", old, "--body", story)
	tr.wantError(2, "usage", "edit", old, "--body", "No longer a story.")
	tr.write("edit", old, "--status", "open")
	if got := tr.issue("show", old); got.Body != story || got.Status != "open" {
		t.Errorf("got body %q, status %q", got.Body, got.Status)
	}
}

// help says what the tracker it is run in asks for, and the plain rules anywhere else.
func TestHelpFormat(t *testing.T) {
	tr := newTracker(t)
	rules := func(from *tracker, args ...string) []string {
		t.Helper()
		code, data, _ := from.json(args...)
		var got struct{ Rules []string }
		if err := json.Unmarshal(data, &got); code != 0 || err != nil {
			t.Fatalf("%q: exit %d, %s, %v", args, code, data, err)
		}
		return got.Rules
	}
	if got := rules(tr, "help"); !reflect.DeepEqual(got, helpRules) {
		t.Errorf("without the keys: %q", got)
	}
	tr.writeConfig("---\nissue_format: story\nissue_max_words: 200\ncomment_max_words: 150\n---\n")
	want := append(slices.Clone(helpRules),
		`In this tracker, cairn new refuses a body that does not `+noStory+`, `+noDone+`, and `+noSource+`.`,
		"In this tracker, cairn new refuses a body of more than 200 words.",
		"In this tracker, a comment is at most 150 words. A longer one is kept, with a warning.")
	if got := rules(tr, "help"); !reflect.DeepEqual(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	outside := &tracker{t: t, dir: t.TempDir(), now: t0, rnd: &seq{}}
	if got := rules(outside, "-C", tr.dir, "help"); !reflect.DeepEqual(got, want) {
		t.Errorf("-C: got  %q\nwant %q", got, want)
	}
	tr.writeConfig("---\nissue_format: poem\n---\n")
	if got := rules(tr, "help"); !reflect.DeepEqual(got, helpRules) {
		t.Errorf("with a broken config: %q", got)
	}
	tr.wantError(1, "error", "new", "Export the last row", "--body", story)
}
