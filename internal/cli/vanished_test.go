//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/splitleafhq/cairn/internal/store"
)

// search, board, and ls when it needs comments, list the issues first and read the comments after. An issue that another writer removes in
// between is left out, as if it had gone before; the command does not fail. A comment that is a named pipe holds its
// reader there. As many pipes as there are readers, on the first issues, hold the command until the test has removed the
// issue after them.
func TestReadersSkipARemovedIssue(t *testing.T) {
	for _, args := range [][]string{{"search", "issue"}, {"ls", "--updated-since", "2026-01-01"}} {
		t.Run(args[0], func(t *testing.T) {
			tr := newTracker(t)
			ids := tr.many(store.MaxReaders+2, "issue")
			held, gone := ids[:store.MaxReaders], ids[store.MaxReaders]
			for _, id := range ids {
				tr.write("comment", id, "a choice", "--kind", "decision")
			}
			pipes := map[string][]byte{} // each pipe, and the comment it stands in for
			for _, id := range held {
				comments, err := filepath.Glob(filepath.Join(tr.dir, ".cairn", "issues", id, "c-*.md"))
				if err != nil || len(comments) != 1 {
					t.Fatalf("comments %q, %v", comments, err)
				}
				pipe := comments[0]
				if pipes[pipe], err = os.ReadFile(pipe); err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(pipe); err != nil {
					t.Fatal(err)
				}
				if err := syscall.Mkfifo(pipe, 0o600); err != nil {
					t.Skip("no named pipes here:", err)
				}
			}
			removed, done := make(chan error, 1), make(chan struct{})
			go func() {
				open := map[*os.File][]byte{}
				for pipe, text := range pipes {
					w, err := os.OpenFile(pipe, os.O_WRONLY, 0) // returns once the command reads the pipe
					if err != nil {
						removed <- err
						return
					}
					open[w] = text
				}
				err := os.RemoveAll(filepath.Join(tr.dir, ".cairn", "issues", gone))
				for w, text := range open {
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
				t.Fatal("the command never read every pipe")
			}
			select {
			case <-done:
			case <-late:
				t.Fatal("the command hangs on a pipe")
			}
			var env map[string]any
			if err := json.Unmarshal([]byte(out), &env); err != nil || code != 0 {
				t.Fatalf("%q: exit %d, stdout %q, stderr %q", args, code, out, errOut)
			}
			got := rowIDs(t, env)
			slices.Sort(got)
			want := slices.DeleteFunc(ids, func(id string) bool { return id == gone })
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("%q: %q, want %q", args, got, want)
			}
		})
	}
}

// Only a comment that is gone is left out. One that can't be read stops search and ls --owed with an error that names
// the file, so an issue never drops out of the results unseen.
func TestReadersFailOnABrokenComment(t *testing.T) {
	tr := newTracker(t)
	ids := tr.many(2, "issue")
	for _, id := range ids {
		tr.write("comment", id, "a choice", "--kind", "decision")
	}
	broken := filepath.Join(tr.dir, ".cairn", "issues", ids[0], "c-zzzz.md")
	if err := os.WriteFile(broken, []byte("not frontmatter\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"search", "issue"}, {"ls", "--owed"}} {
		if code, out, errOut := tr.run(args...); code != 1 || out != "" || !strings.Contains(errOut, broken) {
			t.Errorf("%q: exit %d, stdout %q, stderr %q, want an error that names %s", args, code, out, errOut, broken)
		}
	}
}
