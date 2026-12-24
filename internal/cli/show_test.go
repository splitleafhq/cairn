package cli

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

// commented is a tracker with one issue and n comments a minute apart, and their ids, oldest first.
func commented(t *testing.T, n int) (tr *tracker, issueID string, commentIDs []string) {
	t.Helper()
	tr = newTracker(t)
	issueID = tr.issue("new", "Export the last row").ID
	for range n {
		tr.now = tr.now.Add(time.Minute)
		commentIDs = append(commentIDs, tr.comment("comment", issueID, "--kind", "result", "done").Comment.ID)
	}
	return tr, issueID, commentIDs
}

// show --limit N prints the issue with its newest N comments, oldest of them first as always, and says how many there
// are when it leaves some out: in the text too, where they would be, since a reader can drop stderr. Retracted comments
// count only with --retracted.
func TestShowLimit(t *testing.T) {
	tr, id, cs := commented(t, 5)
	tr.retract(id, cs[3], "--reason", "wrong")
	for _, c := range []struct {
		args    []string
		want    []string
		warning string
	}{
		{[]string{"--limit", "2"}, []string{cs[2], cs[4]}, "2 of 4 comments shown; leave out --limit for all"},
		{[]string{"--limit", "2", "--retracted"}, cs[3:], "2 of 5 comments shown; leave out --limit for all"},
		{[]string{"--limit", "4"}, []string{cs[0], cs[1], cs[2], cs[4]}, ""},
		{[]string{"--limit", "9", "--retracted"}, cs, ""},
	} {
		args := append([]string{"show", id}, c.args...)
		var got []string
		for _, cm := range tr.comments(args[1:]...) {
			got = append(got, cm.ID)
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q: comments %q, want %q", args, got, c.want)
		}
		code, out, errOut := tr.run(args...)
		if code != 0 || errOut != warningLine(c.warning) {
			t.Errorf("%q: exit %d, stderr %q, want %q", args, code, errOut, warningLine(c.warning))
		}
		if env, _ := tr.envelope(args...); c.warning == "" && env["warnings"] != nil ||
			c.warning != "" && !reflect.DeepEqual(env["warnings"], []any{c.warning}) {
			t.Errorf("%q --json: warnings %v, want %q", args, env["warnings"], c.warning)
		}
		if !strings.HasPrefix(out, "id: "+id+"\n") || strings.Count(out, "\n--- c-") != len(c.want) {
			t.Errorf("%q: want the issue and %d comments, got %q", args, len(c.want), out)
		}
		if gap := "\n[" + c.warning + "]\n\n--- " + c.want[0]; strings.Contains(out, gap) != (c.warning != "") ||
			c.warning == "" && strings.Contains(out, "comments shown") {
			t.Errorf("%q: want %q only when comments are left out, got %q", args, gap, out)
		}
	}
	if code, _, errOut := tr.run("show", id, "--limit", "99999999999999999999"); code != 2 ||
		!strings.Contains(errOut, "leave it out for every comment") {
		t.Errorf("a number too large: exit %d, %q", code, errOut)
	}
}

// With --branches, --limit applies to each version, and the warning names the branch it is about.
func TestShowLimitBranches(t *testing.T) {
	tr := gitTracker(t, "main", "")
	id := tr.issue("new", "Export the last row").ID
	say := func() string {
		tr.now = tr.now.Add(time.Minute)
		return tr.comment("comment", id, "--kind", "result", "done").Comment.ID
	}
	say()
	tr.commit(t0, "main")
	tr.git("checkout", "-q", "-b", "side")
	onSide := []string{say(), say()}
	tr.commit(t0.Add(time.Hour), "side")
	tr.git("checkout", "-q", "main")
	code, out, errOut := tr.run("show", id, "--branches", "--limit", "1")
	if want := warningLine("branch side: 1 of 3 comments shown; leave out --limit for all"); code != 0 || errOut != want {
		t.Errorf("exit %d, stderr %q, want %q", code, errOut, want)
	}
	if strings.Contains(out, onSide[0]) || !strings.Contains(out, onSide[1]) || strings.Count(out, "\n--- c-") != 2 {
		t.Errorf("want one comment of each version, the side's newest %s: %q", onSide[1], out)
	}
	if gap := "\n[1 of 3 comments shown; leave out --limit for all]\n\n--- " + onSide[1]; !strings.Contains(out, gap) {
		t.Errorf("want %q in the side's version: %q", gap, out)
	}
}

// show <id> <comment> prints that comment alone, as show prints it in the issue, a retracted one too.
func TestShowOneComment(t *testing.T) {
	tr, id, cs := commented(t, 2)
	tr.retract(id, cs[0], "--reason", "wrong")
	_, whole, _ := tr.run("show", id, "--retracted")
	all := tr.comments(id, "--retracted")
	parts := ""
	for n, commentID := range cs {
		code, out, errOut := tr.run("show", id, commentID)
		if code != 0 || errOut != "" || !strings.HasPrefix(out, "--- "+commentID) {
			t.Errorf("show %s: exit %d, %q, %q", commentID, code, out, errOut)
		}
		parts += "\n" + out
		_, data, _ := tr.json("show", id, commentID)
		var got comment
		if err := json.Unmarshal(data, &got); err != nil || !reflect.DeepEqual(got, all[n]) {
			t.Errorf("show %s --json: %s, %v; want %+v", commentID, data, err, all[n])
		}
	}
	if !strings.HasSuffix(whole, parts) {
		t.Errorf("the comments one by one are %q, want the end of %q", parts, whole)
	}
	tr.wantError(4, "not_found", "show", id, "c-zzzz")
	tr.wantError(4, "not_found", "show", id, "not a comment")
	tr.wantError(4, "not_found", "show", "zzzz", cs[0])
	for _, args := range [][]string{{"--limit", "1"}, {"--branches"}, {"--retracted"}, {cs[1]}} {
		tr.wantError(2, "usage", append([]string{"show", id, cs[0]}, args...)...)
	}
}
