package cli

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/splitleafhq/cairn/internal/store"
)

// codeClone is a clone, code, of a bare repository, origin.git, with one commit on main pushed, both in one temp
// folder with symlinks resolved, and a tracker whose folder is code, with no .cairn yet.
func codeClone(t *testing.T) *tracker {
	t.Helper()
	isolateGit(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tr := &tracker{t: t, dir: root, now: t0, env: map[string]string{"CAIRN_ACTOR": "alice"}, rnd: &seq{}}
	tr.git("init", "-q", "--bare", "-b", "main", "origin.git")
	tr.git("clone", "-q", "origin.git", "code")
	tr.dir = filepath.Join(root, "code")
	tr.gitAt(t0.Add(-2*day), "commit", "-q", "--allow-empty", "-m", "start")
	tr.git("push", "-q", "origin", "main")
	return tr
}

// at is a tracker like tr in the folder dir.
func (tr *tracker) at(dir string) *tracker {
	return &tracker{t: tr.t, dir: dir, now: tr.now, env: tr.env, rnd: tr.rnd}
}

// noCairn fails the test when dir holds a .cairn.
func noCairn(t *testing.T, dir string) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(dir, ".cairn")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s holds a .cairn: %v", dir, err)
	}
}

// excludes reports whether the repository at tr's folder lists pattern in .git/info/exclude.
func (tr *tracker) excludes(pattern string) bool {
	tr.t.Helper()
	text, _ := os.ReadFile(filepath.Join(tr.dir, ".git", "info", "exclude"))
	return slices.Contains(strings.Split(string(text), "\n"), pattern)
}

// init --own-branch makes .cairn a git repository of its own on the branch cairn, with commit on write on and that
// first config committed, origin's URL as its remote and origin/cairn as its upstream, and the code repository
// ignoring it. Writes then commit in the tracker's repository, and the code repository sees none of it.
func TestInitOwnBranch(t *testing.T) {
	tr := codeClone(t)
	dir := filepath.Join(tr.dir, ".cairn")
	code, data, errCode := tr.json("init", "--own-branch")
	var got map[string]string
	if code != 0 || json.Unmarshal(data, &got) != nil || got["dir"] != dir || got["branch"] != "cairn" {
		t.Fatalf("exit %d (%s), data %s", code, errCode, data)
	}
	if b := tr.git("-C", ".cairn", "symbolic-ref", "--short", "HEAD"); b != "cairn\n" {
		t.Errorf("tracker's branch %q", b)
	}
	if log := tr.git("-C", ".cairn", "log", "--format=%s"); log != "chore(cairn): init\n" {
		t.Errorf("tracker's log %q", log)
	}
	if files := tr.git("-C", ".cairn", "ls-files"); files != ".gitignore\nconfig.yml\n" {
		t.Errorf("tracker's files %q", files)
	}
	if cfg, _ := os.ReadFile(filepath.Join(dir, "config.yml")); !strings.Contains(string(cfg), "\ncommit: true\n") {
		t.Errorf("config.yml %q", cfg)
	}
	for key, want := range map[string]string{
		"remote.origin.url":   tr.git("remote", "get-url", "origin"),
		"branch.cairn.remote": "origin\n",
		"branch.cairn.merge":  "refs/heads/cairn\n",
	} {
		if v := tr.git("-C", ".cairn", "config", key); v != want {
			t.Errorf("%s = %q, want %q", key, v, want)
		}
	}
	if !tr.excludes("/.cairn") {
		t.Error(".git/info/exclude does not list /.cairn")
	}
	if st := tr.git("status", "--porcelain", "--untracked-files=all"); st != "" {
		t.Errorf("code repository status %q", st)
	}
	issueID := tr.write("new", "first")
	if s := tr.git("-C", ".cairn", "log", "-1", "--format=%s"); s != "chore(cairn): new "+issueID+" (by alice)\n" {
		t.Errorf("the write's commit %q", s)
	}
	if n := tr.git("rev-list", "--count", "HEAD"); n != "1\n" {
		t.Errorf("code repository has %q commits, want 1", n)
	}
	if st := tr.git("status", "--porcelain", "--untracked-files=all"); st != "" {
		t.Errorf("code repository status after a write %q", st)
	}
}

// A repository with no origin, as before its first push, gets a tracker too, with no remote and nothing to warn of.
func TestInitOwnBranchWithoutOrigin(t *testing.T) {
	isolateGit(t)
	tr := &tracker{t: t, dir: t.TempDir(), now: t0, env: map[string]string{"CAIRN_ACTOR": "test-agent"}, rnd: &seq{}}
	tr.git("init", "-q")
	tr.write("init", "--own-branch")
	issueID := tr.write("new", "first")
	want := "chore(cairn): new " + issueID + " (by test-agent)\nchore(cairn): init\n"
	if log := tr.git("-C", ".cairn", "log", "--format=%s", "cairn"); log != want {
		t.Errorf("the log of cairn %q, want %q", log, want)
	}
	if remotes := tr.git("-C", ".cairn", "remote"); remotes != "" {
		t.Errorf("tracker's remotes %q", remotes)
	}
}

// Once the branch is pushed, init in a fresh clone refuses to start a second tracker and names the command that
// attaches the first, and init --own-branch attaches it: a clone of origin/cairn, ignored by the code repository.
func TestInitOwnBranchAttach(t *testing.T) {
	a := codeClone(t)
	code, out, errOut := a.run("init", "--own-branch")
	if want := "initialized " + filepath.Join(a.dir, ".cairn") + " on branch cairn\n"; code != 0 || out != want || errOut != "" {
		t.Fatalf("init --own-branch: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	issueID := a.write("new", "from a")
	a.git("-C", ".cairn", "push", "-q")

	b := a.at(filepath.Join(filepath.Dir(a.dir), "b"))
	a.git("clone", "-q", filepath.Join(filepath.Dir(a.dir), "origin.git"), b.dir)
	code, out, errOut = b.run("init")
	if code != 1 || out != "" || !strings.Contains(errOut, "cairn init --own-branch") {
		t.Fatalf("init in a fresh clone: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	b.wantError(1, "exists", "init")
	noCairn(t, b.dir)

	code, out, errOut = b.run("init", "--own-branch")
	if want := "attached " + filepath.Join(b.dir, ".cairn") + " to origin/cairn\n"; code != 0 || out != want || errOut != "" {
		t.Fatalf("attach: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	if got := b.write("ls"); !strings.HasPrefix(got, issueID+"\t") {
		t.Errorf("ls after attach %q, want %s first", got, issueID)
	}
	if up := b.git("-C", ".cairn", "rev-parse", "--abbrev-ref", "cairn@{upstream}"); up != "origin/cairn\n" {
		t.Errorf("attached tracker's upstream %q", up)
	}
	if !b.excludes("/.cairn") {
		t.Error("the fresh clone's .git/info/exclude does not list /.cairn")
	}
	if st := b.git("status", "--porcelain", "--untracked-files=all"); st != "" {
		t.Errorf("fresh clone's status %q", st)
	}
}

// A clone of one branch has no origin/cairn, so init --own-branch asks the remote. When the remote has the branch, init
// refuses to start a second tracker and names the fetch that brings the first; after that fetch it attaches it. When
// the remote does not answer, init says so and goes on.
func TestInitOwnBranchUnfetched(t *testing.T) {
	a := codeClone(t)
	a.write("init", "--own-branch")
	issueID := a.write("new", "from a")
	a.git("-C", ".cairn", "push", "-q")
	origin := filepath.Join(filepath.Dir(a.dir), "origin.git")
	b := a.at(filepath.Join(filepath.Dir(a.dir), "b"))
	a.git("clone", "-q", "--single-branch", origin, b.dir)

	const fetch = "git fetch origin cairn:refs/remotes/origin/cairn"
	b.wantError(1, "exists", "init", "--own-branch")
	if _, _, errOut := b.run("init", "--own-branch"); !strings.Contains(errOut, fetch) {
		t.Errorf("stderr %q does not name %q", errOut, fetch)
	}
	noCairn(t, b.dir)
	if b.excludes("/.cairn") {
		t.Error("a refused init wrote an exclude line")
	}

	b.git(strings.Fields(fetch)[1:]...)
	b.write("init", "--own-branch")
	if got := b.write("ls"); !strings.HasPrefix(got, issueID+"\t") {
		t.Errorf("ls after the fetch %q, want %s first", got, issueID)
	}

	c := a.at(filepath.Join(filepath.Dir(a.dir), "c"))
	a.git("clone", "-q", "--single-branch", origin, c.dir)
	if err := os.Rename(origin, origin+".gone"); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := c.run("init", "--own-branch")
	if code != 0 || !strings.HasPrefix(out, "initialized ") || !strings.HasPrefix(errOut, "cairn: warning: ") {
		t.Errorf("no answer from the remote: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
}

// Only the remote's branch cairn counts, not one whose name ends the same way.
func TestInitOwnBranchOtherBranch(t *testing.T) {
	tr := codeClone(t)
	tr.git("push", "-q", "origin", "main:refs/heads/feature/refs/heads/cairn")
	if code, out, errOut := tr.run("init", "--own-branch"); code != 0 || errOut != "" {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
}

// Asking the remote never hangs, and git and ssh don't prompt by themselves: init warns and goes on. git asks for a
// password through SSH_ASKPASS, and runs ssh from the PATH, so scripts in their places write down how they were called.
// An ssh command or an askpass program that the user has set is run as it is, so that one can prompt.
func TestInitOwnBranchAsksQuietly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-ins are shell scripts")
	}
	old := originWait
	t.Cleanup(func() { originWait = old })
	var waited atomic.Bool
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/locked") {
			w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		select {
		case <-release:
		case <-time.After(5 * time.Second):
			waited.Store(true)
		}
	}))
	defer srv.Close()
	defer close(release)
	for _, c := range []struct {
		name, url         string
		set, to           string // a variable or a git setting that the user has set
		wait              time.Duration
		called, notCalled string // what the stand-ins' log holds, and what it does not
	}{
		{"password", srv.URL + "/locked.git", "", "", old, "", "askpass"},
		{"own askpass", srv.URL + "/locked.git", "core.askPass", "own-askpass", old, "own-askpass Username", "BatchMode"},
		{"ssh", "ssh://test.invalid/x.git", "", "", old, "ssh -o BatchMode=yes", "askpass"},
		{"own ssh command", "ssh://test.invalid/x.git", "GIT_SSH_COMMAND", "own-ssh -v", old, "own-ssh -v", "BatchMode"},
		{"own ssh setting", "ssh://test.invalid/x.git", "core.sshCommand", "own-ssh -v", old, "own-ssh -v", "BatchMode"},
		{"own ssh program", "ssh://test.invalid/x.git", "GIT_SSH", "own-ssh", old, "own-ssh", "BatchMode"},
		{"no answer", srv.URL + "/silent.git", "", "", 200 * time.Millisecond, "", "askpass"},
	} {
		t.Run(c.name, func(t *testing.T) {
			tr := codeClone(t)
			bin, log := t.TempDir(), filepath.Join(t.TempDir(), "log")
			for _, name := range []string{"ssh", "own-ssh", "askpass", "own-askpass"} {
				script := "#!/bin/sh\necho " + name + " \"$@\" >> '" + log + "'\nexit 1\n"
				if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("SSH_ASKPASS", filepath.Join(bin, "askpass"))
			for _, k := range []string{"GIT_ASKPASS", "GIT_SSH", "GIT_SSH_COMMAND", "http_proxy", "all_proxy", "ALL_PROXY"} {
				t.Setenv(k, "")
				os.Unsetenv(k)
			}
			switch {
			case strings.HasPrefix(c.set, "GIT_"):
				t.Setenv(c.set, c.to)
			case c.set != "":
				tr.git("config", c.set, c.to)
			}
			tr.git("remote", "set-url", "origin", c.url)
			originWait = c.wait
			code, _, errOut := tr.run("init", "--own-branch")
			if code != 0 || !strings.HasPrefix(errOut, "cairn: warning: not checked whether origin has a branch cairn: ") {
				t.Errorf("exit %d, stderr %q", code, errOut)
			}
			calls, _ := os.ReadFile(log)
			if !strings.Contains(string(calls), c.called) || strings.Contains(string(calls), c.notCalled) {
				t.Errorf("calls %q, want %q and not %q", calls, c.called, c.notCalled)
			}
			if waited.Load() {
				t.Error("init waited for the remote")
			}
		})
	}
}

// The tracker is in its place only once it is whole, so no other process writes to one that a failed setup would
// delete: the first commit's hook finds no .cairn yet. The code repository doesn't see the folder it is made in, and
// nothing else stays behind.
func TestInitOwnBranchAppearsWhole(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the hook is a shell script")
	}
	tr := codeClone(t)
	seen := filepath.Join(t.TempDir(), "seen")
	tr.duringSetup("{ ls -d .cairn; git status --porcelain --untracked-files=all; } > '" + seen + "' 2>/dev/null")
	tr.write("init", "--own-branch")
	if got, err := os.ReadFile(seen); err != nil || len(got) > 0 {
		t.Errorf("during the setup: %q, %v; want no .cairn and nothing for git to add", got, err)
	}
	if rest, _ := filepath.Glob(filepath.Join(tr.dir, ".cairn-*")); rest != nil {
		t.Errorf("left behind: %q", rest)
	}
}

// The code repository doesn't see the folder that plain init makes its tracker in either.
func TestInitHidesItsFolder(t *testing.T) {
	tr := codeClone(t)
	err := store.Place(tr.dir, func(temp string) error {
		_, err := store.Init(temp)
		if st := tr.git("status", "--porcelain", "--untracked-files=all"); st != "" {
			t.Errorf("during the setup the code repository's git sees %q", st)
		}
		return err
	})
	if err != nil {
		t.Error(err)
	}
}

// When plain init makes a tracker during the setup, that one stays as it is, and the code repository doesn't ignore it.
func TestInitOwnBranchLosesToPlainInit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the hook is a shell script")
	}
	tr := codeClone(t)
	tr.duringSetup("mkdir .cairn && echo plain > .cairn/config.yml")
	tr.wantError(1, "exists", "init", "--own-branch")
	if got, err := os.ReadFile(filepath.Join(tr.dir, ".cairn", "config.yml")); err != nil || string(got) != "plain\n" {
		t.Errorf("the plain tracker's config.yml is now %q, %v", got, err)
	}
	if st := tr.git("status", "--porcelain", "--untracked-files=all"); st != "?? .cairn/config.yml\n" {
		t.Errorf("code repository status %q, want the plain tracker's file", st)
	}
}

// duringSetup has init --own-branch run script in the code repository, from the hook of the tracker's first commit.
func (tr *tracker) duringSetup(script string) {
	tr.t.Helper()
	template := tr.t.TempDir()
	if err := os.Mkdir(filepath.Join(template, "hooks"), 0o755); err != nil {
		tr.t.Fatal(err)
	}
	hook := "#!/bin/sh\nunset $(git rev-parse --local-env-vars)\ncd '" + tr.dir + "'\n" + script + "\nexit 0\n"
	if err := os.WriteFile(filepath.Join(template, "hooks", "pre-commit"), []byte(hook), 0o755); err != nil {
		tr.t.Fatal(err)
	}
	tr.t.Setenv("GIT_TEMPLATE_DIR", template)
}

// Commits in the tracker carry the identity that the code repository's own config sets, not the global one, in a new
// tracker and in an attached one, also when that config includes it from another file.
func TestInitOwnBranchKeepsTheIdentity(t *testing.T) {
	a := codeClone(t)
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL"} {
		os.Unsetenv(k) // isolateGit restores them
	}
	global := filepath.Join(filepath.Dir(a.dir), "global")
	if err := os.WriteFile(global, []byte("[user]\n\tname = test-global\n\temail = global@example.com\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	b := a.at(filepath.Join(filepath.Dir(a.dir), "b"))
	for _, tr := range []*tracker{a, b} {
		if tr == b {
			a.git("-C", ".cairn", "push", "-q")
			a.git("clone", "-q", filepath.Join(filepath.Dir(a.dir), "origin.git"), b.dir)
		}
		tr.git("config", "user.name", "test-persona")
		if tr == b {
			tr.git("config", "--file", "../included", "user.email", "persona@example.com")
			tr.git("config", "include.path", "../../included")
		} else {
			tr.git("config", "user.email", "persona@example.com")
		}
		tr.write("init", "--own-branch")
		tr.write("new", "issue"+filepath.Base(tr.dir))
		const want = "test-persona <persona@example.com>\n"
		if got := tr.git("-C", ".cairn", "log", "-1", "--format=%an <%ae>"); got != want {
			t.Errorf("%s: the write's author %q, want %q", filepath.Base(tr.dir), got, want)
		}
	}
}

// A worktree outside the main checkout uses the main checkout's tracker, and init there, with or without
// --own-branch, refuses to start another one and names the tracker that serves it.
func TestOwnBranchWorktree(t *testing.T) {
	tr := codeClone(t)
	tr.write("init", "--own-branch")
	first := tr.write("new", "from the main checkout")
	wt := tr.at(filepath.Join(filepath.Dir(tr.dir), "wt"))
	tr.git("worktree", "add", "-q", "-b", "wt", wt.dir)
	if got := wt.write("ls"); !strings.HasPrefix(got, first+"\t") {
		t.Errorf("ls in the worktree %q, want %s first", got, first)
	}
	second := wt.write("new", "worktree issue")
	if s := tr.git("-C", ".cairn", "log", "-1", "--format=%s"); s != "chore(cairn): new "+second+" (by alice)\n" {
		t.Errorf("the worktree's write committed %q in the main checkout's tracker", s)
	}
	for _, args := range [][]string{{"init"}, {"init", "--own-branch"}} {
		wt.wantError(1, "exists", args...)
		if _, _, errOut := wt.run(args...); !strings.Contains(errOut, filepath.Join(tr.dir, ".cairn")) {
			t.Errorf("%q: stderr %q does not name the main checkout's tracker", args, errOut)
		}
	}
	noCairn(t, wt.dir)
}

// init --own-branch runs in a main checkout's top folder, and refuses an origin/cairn that is not a tracker. A
// refusal leaves no .cairn and no exclude line. Plain init takes such a branch for what it is, a code branch.
func TestInitOwnBranchRefused(t *testing.T) {
	t.Run("not a repository", func(t *testing.T) {
		isolateGit(t)
		tr := &tracker{t: t, dir: t.TempDir(), now: t0, rnd: &seq{}}
		tr.wantError(1, "error", "init", "--own-branch")
		noCairn(t, tr.dir)
	})
	t.Run("a subfolder", func(t *testing.T) {
		tr := codeClone(t)
		sub := tr.at(filepath.Join(tr.dir, "sub"))
		if err := os.Mkdir(sub.dir, 0o755); err != nil {
			t.Fatal(err)
		}
		sub.wantError(1, "error", "init", "--own-branch")
		noCairn(t, sub.dir)
		if tr.excludes("/sub/.cairn") || tr.excludes("/.cairn") {
			t.Error("a refused init wrote an exclude line")
		}
	})
	t.Run("a linked worktree", func(t *testing.T) {
		tr := codeClone(t)
		wt := tr.at(filepath.Join(filepath.Dir(tr.dir), "wt"))
		tr.git("worktree", "add", "-q", "-b", "wt", wt.dir)
		wt.wantError(1, "error", "init", "--own-branch")
		noCairn(t, wt.dir)
		if tr.excludes("/.cairn") {
			t.Error("a refused init wrote an exclude line")
		}
	})
	t.Run(".cairn already there", func(t *testing.T) {
		tr := codeClone(t)
		tr.write("init")
		tr.wantError(1, "exists", "init", "--own-branch")
		if _, err := os.Lstat(filepath.Join(tr.dir, ".cairn", ".git")); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the tracker in the tree got a .git: %v", err)
		}
	})
	t.Run("origin/cairn is a code branch", func(t *testing.T) {
		tr := codeClone(t)
		tr.git("switch", "-q", "-c", "cairn")
		tr.gitAt(t0.Add(-day), "commit", "-q", "--allow-empty", "-m", "code")
		tr.git("push", "-q", "origin", "cairn")
		tr.git("switch", "-q", "main")
		tr.wantError(1, "error", "init", "--own-branch")
		noCairn(t, tr.dir)
		if tr.excludes("/.cairn") {
			t.Error("a refused init wrote an exclude line")
		}
		code, data, errCode := tr.json("init")
		var got map[string]string
		if code != 0 || json.Unmarshal(data, &got) != nil || got["branch"] != "" {
			t.Fatalf("plain init: exit %d (%s), data %s", code, errCode, data)
		}
	})
	t.Run("only init takes it", func(t *testing.T) {
		tr := newTracker(t)
		tr.wantError(2, "usage", "ls", "--own-branch")
	})
}

// A tracker on its own branch has no other branches to read, so --branches adds nothing and is not an error.
func TestOwnBranchBranches(t *testing.T) {
	tr := codeClone(t)
	tr.write("init", "--own-branch")
	issueID := tr.write("new", "first")
	if got := tr.write("ls", "--branches"); got != issueID+"\tbacklog\tfirst" {
		t.Errorf("ls --branches %q", got)
	}
	code, data, errCode := tr.json("show", issueID, "--branches")
	var versions []map[string]any
	if code != 0 || json.Unmarshal(data, &versions) != nil || len(versions) != 1 || versions[0]["branch"] != "" {
		t.Fatalf("show --branches: exit %d (%s), data %s", code, errCode, data)
	}
}

// A setup step that fails in the tracker's repository, here git init, is an error that leaves no .cairn behind, so
// init --own-branch runs again once the cause is gone. The lines that were in .git/info/exclude stay, both times.
func TestInitOwnBranchSetupFails(t *testing.T) {
	tr := codeClone(t)
	exclude := filepath.Join(tr.dir, ".git", "info", "exclude")
	if err := os.WriteFile(exclude, []byte("*.log\nlocal/"), 0o644); err != nil { // no line break at the end
		t.Fatal(err)
	}
	root := filepath.Dir(tr.dir)
	bad, global := filepath.Join(root, "bad"), filepath.Join(root, "global")
	// A config that git reads only in a repository at .cairn, and cannot parse, so git init there fails.
	if err := os.WriteFile(bad, []byte("[\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(global, []byte("[includeIf \"gitdir:**/.cairn/\"]\n\tpath = "+bad+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	tr.wantError(1, "error", "init", "--own-branch")
	noCairn(t, tr.dir)
	if text, err := os.ReadFile(exclude); err != nil || string(text) != "*.log\nlocal/\n" {
		t.Errorf("info/exclude after a failed init %q, %v", text, err)
	}

	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	if code, out, errOut := tr.run("init", "--own-branch"); code != 0 || errOut != "" {
		t.Fatalf("init --own-branch again: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	if text, err := os.ReadFile(exclude); err != nil || string(text) != "*.log\nlocal/\n/.cairn\n" {
		t.Errorf("info/exclude after init %q, %v", text, err)
	}
}

// A first commit that fails leaves the tracker made, uncommitted, with the warning "not committed: …".
func TestInitOwnBranchCommitFails(t *testing.T) {
	tr := codeClone(t)
	t.Setenv("GIT_AUTHOR_NAME", "") // git refuses an empty author name
	code, out, errOut := tr.run("init", "--own-branch")
	if code != 0 || !strings.HasPrefix(out, "initialized ") || !strings.HasPrefix(errOut, "cairn: warning: not committed: ") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(tr.dir, ".cairn", ".git")); err != nil {
		t.Fatal(err)
	}
}

// Git sets GIT_DIR, and for a commit GIT_INDEX_FILE, for a hook it runs in a linked worktree. A write that the hook
// starts still commits in the tracker's repository, and the code's branch and index stay as they were.
func TestWriteFromAHookOfTheCode(t *testing.T) {
	tr := codeClone(t)
	tr.write("init", "--own-branch")
	head := tr.git("rev-parse", "HEAD")
	gitDir := filepath.Join(tr.dir, ".git")
	t.Setenv("GIT_DIR", gitDir)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(gitDir, "index"))
	issueID := tr.write("new", "first")
	os.Unsetenv("GIT_DIR") // the test's own git calls take them too
	os.Unsetenv("GIT_INDEX_FILE")
	if s := tr.git("-C", ".cairn", "log", "-1", "--format=%s"); s != "chore(cairn): new "+issueID+" (by alice)\n" {
		t.Errorf("the tracker's last commit %q", s)
	}
	if got := tr.git("rev-parse", "HEAD"); got != head {
		t.Errorf("the write went to the code's branch: %q", tr.git("log", "--format=%s"))
	}
	if st := tr.status(); st != nil {
		t.Errorf("the code repository's status %q", st)
	}
}

// A .cairn that holds no tracker, such as the one git leaves when it takes a tracker away with its branch, is in init's
// way, and init says so.
func TestInitNamesALeftover(t *testing.T) {
	tr := &tracker{t: t, dir: t.TempDir(), now: t0, rnd: &seq{}}
	if err := os.MkdirAll(filepath.Join(tr.dir, ".cairn", "milestones"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init"}, {"init", "--own-branch"}} {
		if code, _, errOut := tr.run(args...); code != 1 || !strings.Contains(errOut, "holds no tracker") || !strings.Contains(errOut, "Move it away") {
			t.Errorf("%q: exit %d, %q, want an error that says to move .cairn away", args, code, errOut)
		}
	}
}

// Through a link to a folder in a repository, init sees the tracker that serves that folder, as the other commands do.
func TestInitThroughALink(t *testing.T) {
	tr := codeClone(t)
	tr.write("init", "--own-branch")
	pkg, link := filepath.Join(tr.dir, "pkg"), filepath.Join(t.TempDir(), "link")
	if err := os.Mkdir(pkg, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(pkg, link); err != nil {
		t.Skip("no links here:", err)
	}
	tr.at(link).wantError(1, "exists", "init")
	noCairn(t, pkg)
}

// In a linked worktree whose main checkout's tracker can't be read, init starts no second one.
func TestInitBesideAnUnreadableTracker(t *testing.T) {
	if os.Geteuid() <= 0 {
		t.Skip("root reads any folder, and Windows has no such mode")
	}
	tr := codeClone(t)
	tr.write("init", "--own-branch")
	wt := tr.at(filepath.Join(filepath.Dir(tr.dir), "wt"))
	tr.git("worktree", "add", "-q", "-b", "wt", wt.dir)
	main := filepath.Join(tr.dir, ".cairn")
	if err := os.Chmod(main, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(main, 0o755) })
	wt.wantError(1, "error", "init")
	noCairn(t, wt.dir)
}

// Checking out a code branch that holds a .cairn of its own and coming back takes the tracker's config.yml away. Then a
// command that reads the config stops, where the defaults would turn commit on write off without a word, and the command
// that its message gives brings the file back, whatever the folder is called.
func TestOwnBranchLostConfig(t *testing.T) {
	isolateGit(t)
	tr := &tracker{t: t, dir: filepath.Join(t.TempDir(), "it's $HOME"), now: t0,
		env: map[string]string{"CAIRN_ACTOR": "alice"}, rnd: &seq{}}
	if err := os.Mkdir(tr.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	tr.git("init", "-q")
	tr.write("init", "--own-branch")
	id := tr.write("new", "Keep committing")
	if err := os.Remove(filepath.Join(tr.dir, ".cairn", "config.yml")); err != nil {
		t.Fatal(err)
	}
	var command string
	for _, args := range [][]string{{"new", "Add another"}, {"edit", id, "--tag", "x"}, {"ls"}} {
		code, _, errOut := tr.run(args...)
		var ok bool
		if _, command, ok = strings.Cut(errOut, "run: "); code != 1 || !ok {
			t.Fatalf("%q: exit %d, %q, want an error with a command to run", args, code, errOut)
		}
	}
	if out, err := exec.Command("sh", "-c", command).CombinedOutput(); err != nil {
		t.Fatalf("%s: %v, %s", command, err, out)
	}
	id = tr.write("new", "Add another")
	if got := tr.git("-C", ".cairn", "log", "-1", "--format=%s"); got != "chore(cairn): new "+id+" (by alice)\n" {
		t.Errorf("the write after it: last commit %q", got)
	}
}
