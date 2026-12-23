//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"
)

// search and ls --owed list the issues first and read the comments after. An issue that another writer removes in
// between is left out, as if it had gone before; the command does not fail. A comment that is a named pipe holds the
// command there: it waits on the first issue's comment until the test has removed the second issue.
func TestReadersSkipARemovedIssue(t *testing.T) {
	for _, args := range [][]string{{"search", "issue"}, {"ls", "--owed"}} {
		t.Run(args[0], func(t *testing.T) {
			tr := newTracker(t)
			ids := tr.many(3, "issue")
			for _, id := range ids {
				tr.write("comment", id, "a choice", "--kind", "decision")
			}
			comments, err := filepath.Glob(filepath.Join(tr.dir, ".cairn", "issues", ids[0], "c-*.md"))
			if err != nil || len(comments) != 1 {
				t.Fatalf("comments %q, %v", comments, err)
			}
			pipe := comments[0]
			text, err := os.ReadFile(pipe)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(pipe); err != nil {
				t.Fatal(err)
			}
			if err := syscall.Mkfifo(pipe, 0o600); err != nil {
				t.Skip("no named pipes here:", err)
			}
			removed, done := make(chan error, 1), make(chan struct{})
			go func() {
				w, err := os.OpenFile(pipe, os.O_WRONLY, 0) // returns once the command reads the pipe
				if err == nil {
					err = os.RemoveAll(filepath.Join(tr.dir, ".cairn", "issues", ids[1]))
					w.Write(text)
					w.Close()
				}
				removed <- err
			}()
			var code int
			var out, errOut string
			go func() {
				code, out, errOut = tr.run(append(args, "--json")...)
				close(done)
			}()
			late := time.After(10 * time.Second)
			select {
			case err := <-removed:
				if err != nil {
					t.Fatal(err)
				}
			case <-late:
				t.Fatal("the command never read the pipe")
			}
			select {
			case <-done:
			case <-late:
				t.Fatal("the command hangs on the pipe")
			}
			var env map[string]any
			if err := json.Unmarshal([]byte(out), &env); err != nil || code != 0 {
				t.Fatalf("%q: exit %d, stdout %q, stderr %q", args, code, out, errOut)
			}
			got := rowIDs(t, env)
			slices.Sort(got)
			want := []string{ids[0], ids[2]}
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("%q: %q, want %q", args, got, want)
			}
		})
	}
}
