package cli

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/splitleafhq/cairn/internal/model"
	"github.com/splitleafhq/cairn/internal/store"
)

// The title rule: new and edit --title refuse a title that breaks the shape (issue #107), and warn of the style.
// A refusal is the usage error: exit 2, one line, every violation with the measured length and how to fix it.
func titleRefusal(n int, clauses ...string) string {
	return fmt.Sprintf("cairn: title rule: %d characters (limit 80): %s\n", n, strings.Join(clauses, "; "))
}

const (
	tooLongClause    = "too long, shorten it to 80 or fewer"
	itemIDClause     = `item reference "cairn:7f3k5": name the item in words, not its id`
	itemNumberClause = `number "#107": name the item in words, not its number`
)

func prefixWarn(prefix string) string {
	return fmt.Sprintf("title starts with the prefix %q: start with the action, and use a tag for the name", prefix)
}

func verbWarn(word string) string {
	return fmt.Sprintf("title starts with %q, which may not be a verb: start with the action", word)
}

// titleEnvelope is the --json envelope of a new or edit, for the title tests.
type titleEnvelope struct {
	OK       bool     `json:"ok"`
	Data     issue    `json:"data"`
	Warnings []string `json:"warnings"`
}

// titleRun runs the command with --json and returns the exit code, the envelope, and stderr.
func titleRun(tr *tracker, args ...string) (int, titleEnvelope, string) {
	tr.t.Helper()
	code, out, errOut := tr.run(append(args, "--json")...)
	var e titleEnvelope
	if err := json.Unmarshal([]byte(out), &e); err != nil {
		tr.t.Fatalf("%q: stdout is not one JSON envelope: %q", args, out)
	}
	return code, e, errOut
}

// A title of exactly 80 characters is accepted; one character over is refused, and the refused new files nothing.
func TestTitleLengthBoundary(t *testing.T) {
	tr := newTracker(t)
	at80 := strings.Repeat("a", 80)
	tr.wantError(ExitUsage, "usage", "new", at80+"a")
	if code, _, errOut := tr.run("new", at80+"a"); code != ExitUsage || errOut != titleRefusal(81, tooLongClause) {
		t.Errorf("81 characters: exit %d, stderr %q, want %q", code, errOut, titleRefusal(81, tooLongClause))
	}
	if _, data, _ := tr.json("ls"); compact(t, data) != "[]" {
		t.Fatalf("a refused new must not add an issue: %s", data)
	}
	if i := tr.issue("new", at80); i.Title != at80 {
		t.Fatalf("80 characters must be accepted: %+v", i)
	}
}

// Length counts runes, so one emoji is one character however many bytes it takes: 80 CJK runes and 80 emoji pass,
// and the 81st of either is refused at the same measured length.
func TestTitleCountsRunes(t *testing.T) {
	tr := newTracker(t)
	cjk := strings.Repeat("测", 80)
	if i := tr.issue("new", cjk); i.Title != cjk {
		t.Fatalf("80 CJK runes must be accepted: %+v", i)
	}
	tr.wantError(ExitUsage, "usage", "new", cjk+"测")
	if code, _, errOut := tr.run("new", cjk+"测"); code != ExitUsage || errOut != titleRefusal(81, tooLongClause) {
		t.Errorf("81 CJK runes: exit %d, stderr %q, want %q", code, errOut, titleRefusal(81, tooLongClause))
	}
	emoji := strings.Repeat("\U0001F600", 80)
	if i := tr.issue("new", emoji); i.Title != emoji {
		t.Fatalf("80 emoji must be accepted: %+v", i)
	}
	tr.wantError(ExitUsage, "usage", "new", emoji+"\U0001F600")
}

// Every violation is listed together with the measured length and how to fix it: over the limit, a cairn:<id>
// token and a #<digits> token in one title.
func TestTitleListsEveryViolation(t *testing.T) {
	tr := newTracker(t)
	title := "Fix the export bug #107 via cairn:7f3k5 " + strings.Repeat("x", 45)
	want := titleRefusal(85, tooLongClause, itemIDClause, itemNumberClause)
	code, out, errOut := tr.run("new", title)
	if code != ExitUsage || out != "" || errOut != want {
		t.Fatalf("exit %d, stdout %q, stderr %q, want %q", code, out, errOut, want)
	}
	if _, data, _ := tr.json("ls"); compact(t, data) != "[]" {
		t.Fatalf("a refused new must not add an issue: %s", data)
	}
}

// A cairn:<id> token is refused whatever its case, and a #<digits> token too.
func TestTitleRefusesReferences(t *testing.T) {
	tr := newTracker(t)
	for _, c := range []struct{ title, want string }{
		{`Fix the export bug #107`, titleRefusal(23, itemNumberClause)},
		{`Fix the export bug, see issue#107`, titleRefusal(33, itemNumberClause)},
		{`Fix the cairn:7f3k5 export bug`, titleRefusal(30, itemIDClause)},
		{`Fix CAIRN:7F3K5 today`, titleRefusal(21,
			`item reference "CAIRN:7F3K5": name the item in words, not its id`)},
	} {
		code, out, errOut := tr.run("new", c.title)
		if code != ExitUsage || out != "" || errOut != c.want {
			t.Errorf("new %q: exit %d, stdout %q, stderr %q, want %q", c.title, code, out, errOut, c.want)
		}
	}
}

// Not every colon or hash is a reference: "cairn:" needs id characters after it, and "#" needs digits. These are
// accepted without a warning.
func TestTitleNotReferencesAreAccepted(t *testing.T) {
	for _, title := range []string{
		"Fix the export bug",
		"Notes on cairn: the tool",
		"Fix cairn:v2 parsing",
		"Rename cairn:files",
		"Rename mycairn:test",
		"Darken the colour #1a2b3c",
		"Fix the C# wrapper",
	} {
		t.Run(title, func(t *testing.T) {
			tr := newTracker(t)
			code, env, errOut := titleRun(tr, "new", title)
			if code != 0 || len(env.Warnings) != 0 || errOut != "" {
				t.Fatalf("exit %d, warnings %q, stderr %q, want acceptance without warnings", code, env.Warnings, errOut)
			}
		})
	}
}

// The style warnings never refuse: the issue is filed, with the warning on stderr and in the JSON warnings, and
// the exit code is 0.
func TestTitleStyleWarnings(t *testing.T) {
	for _, c := range []struct{ title, want string }{
		{`Exporter: keep the last row`, prefixWarn("Exporter:")},
		{`Export page: keep the last row`, prefixWarn("Export page:")},
		{`The export drops the last row`, verbWarn("The")},
		{`Configuration of the export`, verbWarn("Configuration")},
	} {
		t.Run(c.title, func(t *testing.T) {
			tr := newTracker(t)
			code, env, errOut := titleRun(tr, "new", c.title)
			if code != 0 {
				t.Fatalf("exit %d, want 0: %q", code, errOut)
			}
			if len(env.Warnings) != 1 || env.Warnings[0] != c.want {
				t.Fatalf("warnings %q, want [%q]", env.Warnings, c.want)
			}
			if errOut != "cairn: warning: "+c.want+"\n" {
				t.Fatalf("stderr %q, want the warning as one line", errOut)
			}
			if env.Data.ID == "" || env.Data.Title != c.title {
				t.Fatalf("the issue was not filed as given: %+v", env.Data)
			}
		})
	}
}

// A title that breaks no rule gives no warning, and neither does a title whose first word may be a verb: a
// question word may start a research item, and a colon after three words or more is part of the sentence.
func TestTitleCleanGivesNoWarning(t *testing.T) {
	for _, title := range []string{
		"Fix the export bug",
		"Which model serves the export best",
		"Document the export path",
		"Compare export formats: speed and size",
		"Fix cmd/export:12",
	} {
		t.Run(title, func(t *testing.T) {
			tr := newTracker(t)
			code, env, errOut := titleRun(tr, "new", title)
			if code != 0 || len(env.Warnings) != 0 || errOut != "" {
				t.Fatalf("exit %d, warnings %q, stderr %q, want acceptance without warnings", code, env.Warnings, errOut)
			}
		})
	}
}

// An edit that does not change the title never checks it, however the stored title reads: no refusal, no warning.
func TestEditUnchangedTitleUntouched(t *testing.T) {
	tr := newTracker(t)
	s, err := store.Find(tr.dir)
	if err != nil {
		t.Fatal(err)
	}
	old := model.Issue{ID: "7f3k", Title: "Exporter: an old stored title", Status: "open", Created: t0, Updated: t0}
	if err := s.SaveIssue(old); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := tr.run("edit", "7f3k", "--title", old.Title, "--status", "done"); code != 0 || errOut != "" {
		t.Fatalf("the same title: exit %d, stderr %q", code, errOut)
	}
	if code, _, errOut := tr.run("edit", "7f3k", "--body", "The details"); code != 0 || errOut != "" {
		t.Fatalf("no --title: exit %d, stderr %q", code, errOut)
	}
	if i := tr.issue("show", "7f3k"); i.Title != old.Title || i.Status != "done" {
		t.Fatalf("show: %+v", i)
	}
}

// A changed title is checked: one that breaks the rule is refused and the issue keeps its title, and one that only
// bends the style is saved with the warning.
func TestEditChangedTitleChecked(t *testing.T) {
	tr := newTracker(t)
	id := tr.issue("new", "Fix the export bug").ID
	tr.wantError(ExitUsage, "usage", "edit", id, "--title", strings.Repeat("a", 81))
	if i := tr.issue("show", id); i.Title != "Fix the export bug" {
		t.Fatalf("a refused edit changed the title: %+v", i)
	}
	code, env, errOut := titleRun(tr, "edit", id, "--title", "The new export fix")
	if code != 0 || len(env.Warnings) != 1 || env.Warnings[0] != verbWarn("The") ||
		errOut != "cairn: warning: "+verbWarn("The")+"\n" {
		t.Fatalf("exit %d, warnings %q, stderr %q", code, env.Warnings, errOut)
	}
	if i := tr.issue("show", id); i.Title != "The new export fix" {
		t.Fatalf("show: %+v", i)
	}
}

// The style warning of a title comes before the similar-issue warnings of the same new.
func TestTitleWarningComesBeforeSimilar(t *testing.T) {
	tr := newTracker(t)
	tr.issue("new", "Fix the export bug")
	code, env, _ := titleRun(tr, "new", "The export bug again")
	if code != 0 || len(env.Warnings) < 2 || env.Warnings[0] != verbWarn("The") {
		t.Fatalf("exit %d, warnings %q, want the verb warning first", code, env.Warnings)
	}
}

// There is no --force: a refused title is refused whatever flags follow it.
func TestTitleNoForce(t *testing.T) {
	tr := newTracker(t)
	id := tr.issue("new", "Fix the export bug").ID
	long := strings.Repeat("a", 81)
	tr.wantError(ExitUsage, "usage", "new", long, "--force")
	tr.wantError(ExitUsage, "usage", "edit", id, "--title", long, "--force")
}
