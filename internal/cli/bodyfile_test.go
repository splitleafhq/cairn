package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// shellText holds what a shell would change inside double quotes.
const shellText = "Run `rm -r \"$HOME/x\"`, then 'stop'.\n\n--not a flag\n"

// new, edit and comment take their text from a file as it is, or from standard input when the file is "-".
func TestBodyFile(t *testing.T) {
	tr := newTracker(t)
	file := filepath.Join(tr.dir, "body.md")
	if err := os.WriteFile(file, []byte(shellText), 0o644); err != nil {
		t.Fatal(err)
	}
	for title, from := range map[string]string{"relative": "body.md", "absolute": file, "piped": "-"} {
		want := shellText
		if from == "-" {
			want = "From standard input: " + shellText
		}
		tr.stdin = strings.NewReader(want)
		id := tr.write("new", title, "--body-file", from)
		if got := tr.issue("show", id); got.Body != want {
			t.Errorf("new --body-file %s: body %q", from, got.Body)
		}
		tr.write("edit", id, "--body", "other")
		tr.stdin = strings.NewReader(want)
		tr.write("edit", id, "--body-file", from)
		if got := tr.issue("show", id); got.Body != want {
			t.Errorf("edit --body-file %s: body %q", from, got.Body)
		}
		tr.stdin = strings.NewReader(want)
		tr.write("comment", id, "--kind", "result", "--body-file", from)
		if got := tr.comments(id); len(got) != 1 || got[0].Body != want {
			t.Errorf("comment --body-file %s: %+v", from, got)
		}
	}
}

// A text comes from one place. A call that gives two or none, or a file that can't be read, changes nothing.
func TestBodyFileRefused(t *testing.T) {
	tr := newTracker(t)
	id := tr.issue("new", "Keep the text as it is", "--body", "first").ID
	if err := os.WriteFile(filepath.Join(tr.dir, "blank.md"), []byte(" \n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"new", "Add a second one", "--body", "a", "--body-file", "blank.md"},
		{"new", "Add a second one", "--body-file", ""},
		{"edit", id, "--body", "a", "--body-file", "blank.md"},
		{"edit", id, "--body-file", "blank.md"}, // what a failed command before a pipe gives
		{"comment", id, "a", "--kind", "result", "--body-file", "blank.md"},
		{"comment", id, "--kind", "result", "--body-file", "blank.md"},
		{"comment", id, "--kind", "result"},
		{"comment", id, "a", "b", "--kind", "result"},
		{"comment", "--kind", "result", "--body-file", "blank.md"},
	} {
		tr.wantError(2, "usage", args...)
	}
	for _, args := range [][]string{
		{"new", "Add a second one", "--body-file", "missing.md"},
		{"edit", id, "--body-file", "missing.md"},
		{"comment", id, "--kind", "result", "--body-file", "."},
	} {
		tr.wantError(1, "error", args...)
	}
	if got := tr.issue("show", id); got.Body != "first\n" {
		t.Errorf("a refused edit left the body %q", got.Body)
	}
	tr.write("edit", id, "--body", "")
	if got := tr.issue("show", id); got.Body != "" {
		t.Errorf("--body \"\" left the body %q", got.Body)
	}
	if got := tr.list("ls"); len(got) != 1 {
		t.Errorf("a refused new added an issue: %v", got)
	}
	if got := tr.files(id); !reflect.DeepEqual(got, []string{"issue.md"}) {
		t.Errorf("a refused comment left %q", got)
	}
}

// readerFunc is a function as an io.Reader.
type readerFunc func(p []byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// A write reads its text before it takes the lock, so one that waits for standard input holds up no other write.
func TestBodyFileReadBeforeTheLock(t *testing.T) {
	tr := newTracker(t)
	id := tr.write("new", "Keep the text as it is")
	for _, args := range [][]string{
		{"new", "Add a second one", "--body-file", "-"},
		{"edit", id, "--body-file", "-"},
		{"comment", id, "--kind", "result", "--body-file", "-"},
	} {
		text := bytes.NewReader([]byte("text"))
		tr.stdin = readerFunc(func(p []byte) (int, error) {
			if code, _, errOut := tr.waiting(50*time.Millisecond, "edit", id, "--tag", "other"); code != 0 {
				t.Errorf("%q: another write while it reads: exit %d, %q", args, code, errOut)
			}
			return text.Read(p)
		})
		tr.write(args...)
	}
}
