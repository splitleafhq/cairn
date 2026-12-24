package cli

import (
	"strings"
	"testing"
	"time"
)

// Whatever prints an issue's updated time counts its comments: a decision added today, or one retracted today, on an
// issue last edited in the spring is a change of today. With only the file's own time, an issue that several sessions
// were working on looked untouched for weeks.
func TestUpdatedCountsComments(t *testing.T) {
	tr := newTracker(t)
	ids := tr.many(3, "issue")
	tr.now = t0.Add(time.Hour)
	kept := tr.comment("comment", ids[0], "--kind", "decision", "go").Comment.ID
	tr.now = t0.Add(2 * time.Hour)
	tr.comment("comment", ids[1], "--kind", "decision", "go")
	tr.now = t0.Add(3 * time.Hour)
	tr.retract(ids[0], kept, "--reason", "misquoted")

	want := map[string]string{
		ids[0]: "2026-10-18T12:30:00.123Z", // the retraction, though show leaves the comment out
		ids[1]: "2026-10-18T11:30:00.123Z",
		ids[2]: "2026-10-18T09:30:03.123Z", // no comments: the file's own time
	}
	for _, args := range [][]string{{"ls"}, {"ls", "--owed"}, {"ls", "--limit", "1"}, {"search", "issue"}} {
		for _, row := range tr.list(args...) {
			if id := row["id"].(string); row["updated"] != want[id] {
				t.Errorf("%q: %s updated %v, want %s", args, id, row["updated"], want[id])
			}
		}
	}
	for id, updated := range want {
		if _, out, _ := tr.run("show", id); !strings.Contains(out, "\nupdated: "+updated+"\n") {
			t.Errorf("show %s: want updated %s in\n%s", id, updated, out)
		}
	}
	cards := "backlog (3)\n"
	for n, id := range ids {
		cards += "\t" + id + "\t" + want[id] + "\t\tissue " + string(rune('1'+n)) + "\n"
	}
	if _, out, _ := tr.run("board"); !strings.HasPrefix(out, cards) {
		t.Errorf("board: got\n%swant the last change first:\n%s", out, cards)
	}
}

// ls --updated-since keeps the issues changed at that moment or later, comments counted. A date is its first moment in
// UTC, as Cairn writes its times.
func TestLsUpdatedSince(t *testing.T) {
	tr := newTracker(t)
	ids := tr.many(4, "issue") // 2026-10-18T09:30:01.123Z and the three seconds after it
	tr.now = time.Date(2026, 10, 19, 23, 59, 59, 999_000_000, time.UTC)
	tr.issue("edit", ids[1], "--tag", "area:export")
	tr.now = time.Date(2026, 10, 20, 0, 0, 0, 0, time.UTC)
	tr.comment("comment", ids[2], "--kind", "decision", "go")
	tr.now = time.Date(2026, 10, 21, 0, 0, 0, 0, time.UTC)
	tr.issue("edit", ids[3], "--status", "done")

	for _, c := range []struct {
		args []string
		rows []string
	}{
		{[]string{"--updated-since", "2026-10-19"}, []string{ids[1], ids[2]}},
		{[]string{"--updated-since", "2026-10-20"}, []string{ids[2]}},
		{[]string{"--updated-since", "2026-10-20T00:00:00.001Z"}, []string{}},
		{[]string{"--updated-since", "2026-10-19T19:59:59-04:00"}, []string{ids[1], ids[2]}},
		{[]string{"--updated-since", "2026-10-20", "--closed"}, []string{ids[2], ids[3]}},
		{[]string{"--updated-since", "2026-10-19", "--owed"}, []string{ids[2]}},
	} {
		checkRows(t, tr, append([]string{"ls"}, c.args...), c.rows)
	}
	tr.wantError(2, "usage", "ls", "--updated-since", "yesterday")
}
