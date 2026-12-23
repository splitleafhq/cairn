package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/splitleafhq/cairn/internal/store"
)

// waiting runs a command as another process would, with random ids and lockWait as Env.LockWait. Unlike run, it can
// be called from any goroutine.
func (tr *tracker) waiting(lockWait time.Duration, args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = Run(args, Env{Dir: tr.dir, Stdout: &out, Stderr: &errOut, LockWait: lockWait,
		Getenv: func(k string) string { return tr.env[k] }, Now: func() time.Time { return tr.now }})
	return code, out.String(), errOut.String()
}

// Writers that run at the same moment take turns: each write is committed with no warning, and no edit to an issue
// that several of them change is lost.
func TestConcurrentWrites(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no write lock")
	}
	const writers, edits = 8, 4
	tr := commitTracker(t, "")
	shared := tr.write("new", "shared")
	var want []string
	var wg sync.WaitGroup
	for w := range writers {
		cmds := [][]string{{"new", fmt.Sprintf("title%d", w)}}
		for e := range edits {
			tag := fmt.Sprintf("w%de%d", w, e)
			want = append(want, tag)
			cmds = append(cmds, []string{"edit", shared, "--tag", tag})
		}
		wg.Go(func() {
			for _, args := range cmds {
				if code, _, errOut := tr.waiting(0, args...); code != 0 || errOut != "" {
					t.Errorf("%q: exit %d, stderr %q", args, code, errOut)
				}
			}
		})
	}
	wg.Wait()
	if st := tr.status(); st != nil {
		t.Errorf("left uncommitted: %q", st)
	}
	got := tr.issue("show", shared).Tags
	slices.Sort(got)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("lost edits: tags %q, want %q", got, want)
	}
}

// new and edit --title commit, and let the next writer go, before they ask the embeddings endpoint: while it is slow
// to answer, another write finds theirs committed and does not wait.
func TestEmbeddingsHoldUpNoWriter(t *testing.T) {
	for _, command := range []string{"new", "edit"} {
		t.Run(command, func(t *testing.T) {
			tr := commitTracker(t, "")
			a := tr.write("new", "alpha")
			b := tr.write("new", "beta")
			var asked bool
			var subject, failed string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				asked = true
				_, subject, _ = tr.head()
				if code, _, errOut := tr.waiting(5*time.Second, "comment", b, "--kind", "result", "Done"); code != 0 {
					failed = errOut
				}
				http.Error(w, "unavailable", http.StatusServiceUnavailable)
			}))
			defer srv.Close()
			tr.writeConfig("---\ncommit: true\nembeddings_url: " + srv.URL + "\n---\n")
			args := []string{"new", "gamma"}
			if command == "edit" {
				args = []string{"edit", a, "--title", "gamma"}
			}
			code, out, errOut := tr.run(args...)
			if code != 0 || !asked {
				t.Fatalf("exit %d, endpoint asked %v, stderr %q", code, asked, errOut)
			}
			want := fmt.Sprintf("chore(cairn): %s %s (by alice)", command, strings.TrimSuffix(out, "\n"))
			if subject != want {
				t.Errorf("last commit when the endpoint was asked: %q, want %q", subject, want)
			}
			if failed != "" {
				t.Errorf("a write during the request failed: %s", failed)
			}
		})
	}
}

// A write that has waited Env.LockWait for another one fails and changes nothing, so it can be run again. Reading
// never waits.
func TestWriteGivesUpWaiting(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no write lock")
	}
	tr := commitTracker(t, "")
	a := tr.write("new", "a")
	before := tr.headCommit()
	s, err := store.Find(tr.dir)
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := s.Lock(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	comment := []string{"comment", a, "--kind", "decision", "A note", "--json"}
	code, out, _ := tr.waiting(time.Millisecond, comment...)
	var e failureJSON
	if err := json.Unmarshal([]byte(out), &e); err != nil || code != 1 || e.Error.Code != "error" ||
		!strings.Contains(e.Error.Message, "nothing was written") {
		t.Errorf("exit %d, stdout %q", code, out)
	}
	if got := tr.files(a); len(got) != 1 || tr.headCommit() != before || tr.status() != nil {
		t.Errorf("a write that gave up changed something: files %q, status %q", got, tr.status())
	}
	if code, _, errOut := tr.waiting(time.Millisecond, "show", a); code != 0 {
		t.Errorf("show waited for the lock: exit %d, stderr %q", code, errOut)
	}
	unlock()
	if code, _, errOut := tr.waiting(0, comment...); code != 0 || errOut != "" {
		t.Errorf("after the lock was released: exit %d, stderr %q", code, errOut)
	}
}

// Git cleans a repository up after a commit, by default in the background. A write returns only when the clean-up its
// commit started is done, so it never runs beside another write's: here one is due, and no pack is left to merge.
func TestCleanUpEndsWithTheWrite(t *testing.T) {
	tr := commitTracker(t, "")
	tr.git("repack", "-q", "-d")
	tr.write("new", "alpha")
	tr.git("repack", "-q", "-d")
	tr.git("config", "gc.autoPackLimit", "1") // two packs are now too many, for git gc and for git maintenance
	tr.write("new", "beta")
	packs, err := filepath.Glob(filepath.Join(tr.dir, ".git", "objects", "pack", "*.pack"))
	if err != nil || len(packs) != 1 {
		t.Errorf("packs when the write returned: %q, %v; want one", packs, err)
	}
}
