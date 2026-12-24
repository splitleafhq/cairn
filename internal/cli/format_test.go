package cli

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// story is a body in the format "story".
const story = `As an accountant, I want the last row in every export, so that the totals add up.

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
	noDone   = `list what done means under "Done when:", one "- " line each, before the source`
	noSource = `after "Done when:", put "Source:" and the request, quoted, or the failure that was seen`
)

// With issue_format story, new refuses a body that is not a user story with what done means and a source, and says
// everything that is wrong with it at once. Headings may be written as Markdown writes them.
func TestIssueFormat(t *testing.T) {
	const want = "As an accountant, I want the last row, so that totals add up."
	for _, c := range []struct {
		name, body string
		wrong      []string
	}{
		{"as documented", story, nil},
		{"markdown headings", want + "\n\n## Done when\n1. It has every row.\n\n## Source\nThe request: \"rows are missing\"\n", nil},
		{"bold headings", want + "\n\n**Done when**:\n* It has every row.\n\n**Source:** a log\n", nil},
		{"wrapped, with a section between", "As an agent,\nI want the last row,\nso that totals add up.\n\nCause: a loop.\n\n" +
			"done when:\n- It has every row.\n\nsource: a log\n", nil},
		{"line ends as on Windows", strings.ReplaceAll(want+"\n\n## Done when\n- It has it.\n\n## Source\nA log.\n", "\n", "\r\n"), nil},
		{"other bullets and bold", want + "\n__Done when__\n+ It has it.\n__Source:__ a log\n", nil},
		{"other numbers, and a section at the end", want + "\n## Done when\n1) It has it.\n## Source\nA log.\n## Notes\nNone.\n", nil},
		{"a source in bold", want + "\n\nDone when:\n- It has it.\n\nSource:\n**\"rows are missing\"**\n", nil},
		{"headings closed with #", want + "\n\n## Done when ##\n- It has it.\n\n## Source ##\nA log.\n", nil},
		{"a log in a code block as the source", want + "\n\nDone when:\n- It has it.\n\nSource:\n```\n## Done when\n```\n", nil},
		{"an indented log as the source", want + "\n\nDone when:\n- It has it.\n\n## Source\n\n    # example.org/test-app\n    ./main.go:8: undefined: export\n", nil},
		{"a code block in a numbered step", want + "\n\nDone when:\n- It has it.\n\n## Reproduction\n\n1. ```sh\n   go build ./...\n   ```\n\nSource: it fails.\n", nil},
		{"a code block as what done means", want + "\n\nDone when:\n- ```sh\n  go build ./...\n  ```\n\nSource: a log\n", nil},
		{"code between three backticks on one line", want + "\n\n```go build``` fails.\n\nDone when:\n- It has it.\n\nSource: a log\n", nil},
		{"a story with bold words", "**As** an accountant, **I want** the last row, **so that** totals add up.\n\nDone when:\n- It has it.\n\nSource: a log\n", nil},
		{"no body", "", []string{noStory, noDone, noSource}},
		{"plain text", "The last row is missing.", []string{noStory, noDone, noSource}},
		{"nobody who needs it", "I want the last row, so that totals add up.\n\nDone when:\n- It has it.\n\nSource: a log\n", []string{noStory}},
		{"the story after a heading", "## Need\n" + story, []string{noStory}},
		{"two paragraphs parted by a space", "As an accountant, I want the last row.\n \nThis is so that totals add up.\n\n" +
			"Done when:\n- It has it.\n\nSource: a log\n", []string{noStory}},
		{"the reason in the list", "As an accountant, I want the last row.\n## Done when\n- It is there, so that totals add up.\n\n" +
			"Source: a log\n", []string{noStory}},
		{"the reason in a bullet", "As an accountant, I want the last row.\n- Keep the order, so that totals add up.\n\n" +
			"Done when:\n- It has it.\n\nSource: a log\n", []string{noStory}},
		{"a list and a source only in code blocks", want + "\n\nDone when:\n```diff\n- old\n+ new\n```\n\n" +
			"~~~~yaml\n~~~\nsource: input.csv\n~~~~\n", []string{noDone, noSource}},
		{"a source that is only an underline", want + "\n\nDone when:\n- It has it.\n\nSource\n------\n", []string{noSource}},
		{"empty sections before another with a list", want + "\n\n## Done when\n\n## Source\n\n## Notes\n- a note\n",
			[]string{noDone, noSource}},
		{"the same in bold", want + "\n\n**Done when:**\n\n**Notes:**\n- a note\n\n**Source:** a log\n", []string{noDone}},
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
	standing := helpRules(t)
	if got := rules(tr, "help"); !reflect.DeepEqual(got, standing) {
		t.Errorf("without the keys: %q", got)
	}
	tr.writeConfig("---\nissue_format: story\nissue_max_words: 200\ncomment_max_words: 150\n---\n")
	want := append(slices.Clone(standing),
		"In this tracker, write the body of a new issue so: "+noStory+" Then "+noDone+". Then "+noSource+
			". cairn new refuses a body that lacks any of these.",
		"In this tracker, cairn new refuses a body of more than 200 words.",
		"In this tracker, a comment is at most 150 words. A longer one is kept, with a warning.")
	if got := rules(tr, "help"); !reflect.DeepEqual(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	if _, out, _ := tr.run("help"); !strings.HasSuffix(out, "\n  "+strings.Join(want, "\n  ")+"\n") {
		t.Errorf("as text: %q", out)
	}
	tr.writeConfig("---\ncomment_max_words: 150\n---\n")
	if _, out, _ := tr.run("help"); !strings.HasSuffix(out, "\n  "+standing[len(standing)-1]+"\n  "+want[len(want)-1]+"\n") {
		t.Errorf("with one key, as text: %q", out)
	}
	tr.writeConfig("---\nissue_format: story\nissue_max_words: 200\ncomment_max_words: 150\n---\n")
	outside := &tracker{t: t, dir: t.TempDir(), now: t0, rnd: &seq{}}
	if got := rules(outside, "-C", tr.dir, "help"); !reflect.DeepEqual(got, want) {
		t.Errorf("-C: got  %q\nwant %q", got, want)
	}
	_, plain, _ := outside.run("help")
	if code, out, errOut := tr.run("-C", "missing", "help"); code != 0 || out != plain || errOut != "" {
		t.Errorf("-C with a missing folder: exit %d, %q, %q, want the plain rules", code, out, errOut)
	}
	tr.writeConfig("---\nissue_format: poem\n---\n")
	if got := rules(tr, "help"); !reflect.DeepEqual(got, standing) {
		t.Errorf("with a broken config: %q", got)
	}
	tr.wantError(1, "error", "new", "Export the last row", "--body", story)
}

// Settings below the closing "---" of config.yml have no effect. Each command that uses the settings says so once, and
// still works. Blank lines there are fine.
func TestSettingsBelowTheFrontmatter(t *testing.T) {
	tr := newTracker(t)
	id := tr.issue("new", "Fix the export").ID
	stray := filepath.Join(".cairn", "config.yml") + ` has text after its closing "---", which Cairn ignores: put settings above it` + "\n"
	for text, want := range map[string]int{"---\n---\nissue_max_words: 1\n": 1, "---\n---\n\n \n": 0} {
		tr.writeConfig(text)
		for _, args := range [][]string{
			{"help"}, {"ls"}, {"search", "export"}, {"board"},
			{"new", "Read the import", "--body", "two words"}, {"edit", id, "--body", "two words"},
			{"comment", id, "--kind", "result", "two words"},
		} {
			if code, _, errOut := tr.run(args...); code != 0 || strings.Count(errOut, stray) != want {
				t.Errorf("%q with %q: exit %d, stderr %q, want the warning %d times", args, text, code, errOut, want)
			}
		}
	}
}
