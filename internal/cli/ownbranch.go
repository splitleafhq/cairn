package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/splitleafhq/cairn/internal/store"
)

// What init --own-branch names in git.
const (
	ownBranch    = "cairn"
	originName   = "origin"
	originBranch = originName + gitSep + ownBranch // how git names the remote's branch
	originRef    = originPrefix + ownBranch
	excludeLine  = "/" + store.DirName // the code repository's ignore line for the tracker's folder
	excludePath  = "info/exclude"      // where the code repository keeps ignore lines it does not commit
	initMessage  = commitPrefix + "init"

	// fetchOrigin brings origin/cairn into a clone that follows other branches only.
	fetchOrigin = "git fetch " + originName + " " + ownBranch + ":" + originRef
)

// originWait is how long init --own-branch waits for origin to say whether it has the branch. A test shortens it.
var originWait = 10 * time.Second

// identityKeys are the settings that name the author of a commit.
var identityKeys = []string{"user.name", "user.email"}

// notSet is git config --get's exit status for a setting that is not there.
const notSet = 1

// The modes of the exclude file and its folder when init makes them.
const (
	excludePerm    fs.FileMode = 0o644
	excludeDirPerm fs.FileMode = 0o755
)

// checkoutGit is what a checkout's top folder holds: git's folder, or in a linked worktree a file that points to it.
const checkoutGit = ".git"

// refuseSecondTracker is "exists" when dir already has a .cairn, or when store.Find from dir reaches a tracker on
// its own branch, so that init never starts a tracker that would hide one already serving dir. When store.Find cannot
// tell, its error stands. Links in dir are resolved first, as findStore does.
func refuseSecondTracker(dir string) error {
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	own := filepath.Join(dir, store.DirName)
	inWay := exists(own) // before Find, so a tracker that another init puts in place in between is not taken for a leftover
	s, err := store.Find(dir)
	if err != nil && !errors.Is(err, store.ErrNoTracker) {
		return err
	}
	switch {
	case inWay && (err != nil || s.Dir != own):
		return existsError(own + " is in the way: it holds no tracker (no " + store.ConfigFile +
			", issue or milestone). Move it away and run init again")
	case inWay:
		return store.ErrExists
	case err == nil && s.OwnBranch():
		return existsError("a tracker on its own branch already serves this folder: " + s.Dir)
	}
	return nil
}

// exists reports whether there is anything at p, a link to nothing included.
func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// originHasTracker reports whether dir is a checkout's top folder whose origin/cairn holds a tracker: a config.yml at
// its top. It runs git only when dir has a .git, and a git failure counts as no.
func originHasTracker(dir string) bool {
	return exists(filepath.Join(dir, checkoutGit)) && gitRepo{dir: dir}.holdsTracker()
}

// holdsTracker reports whether origin/cairn has a config.yml at its top.
func (g gitRepo) holdsTracker() bool {
	_, err := g.run("cat-file", "-e", originRef+":"+store.ConfigFile)
	return err == nil
}

// initOwnBranch runs init --own-branch, as the package doc describes: every check first, then the exclude line, then
// the clone or the new repository.
func (c *call) initOwnBranch() (output, error) {
	g := gitRepo{dir: c.env.Dir}
	out, err := g.run("rev-parse", "--show-prefix", "--git-dir", "--git-common-dir", "--git-path", excludePath)
	if err != nil {
		return output{}, fmt.Errorf("init --%s needs a git repository: %w", flagOwnBranch, err)
	}
	lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(lines) != 4 {
		return output{}, fmt.Errorf("git rev-parse printed %q", out)
	}
	prefix, gitDir, commonDir, exclude := lines[0], lines[1], lines[2], lines[3]
	if prefix != "" {
		return output{}, fmt.Errorf("init --%s runs in the repository's top folder, not in %s", flagOwnBranch, prefix)
	}
	if gitDir != commonDir {
		return output{}, fmt.Errorf("init --%s runs in the main checkout, not in a linked worktree", flagOwnBranch)
	}
	attach := g.holdsTracker()
	_, err = g.run("rev-parse", "-q", "--verify", originRef)
	fetched := err == nil
	if fetched && !attach {
		return output{}, fmt.Errorf("%s is not a tracker: it has no %s at its top", originBranch, store.ConfigFile)
	}
	url := ""
	if out, err := g.run("remote", "get-url", originName); err == nil {
		url = strings.TrimSuffix(string(out), "\n")
	}
	if url != "" && !fetched {
		if err := c.refuseUnfetched(g); err != nil {
			return output{}, err
		}
	}
	if !filepath.IsAbs(exclude) {
		exclude = filepath.Join(c.env.Dir, exclude)
	}
	added, err := addExclude(exclude)
	if err != nil {
		return output{}, err
	}
	dir := filepath.Join(c.env.Dir, store.DirName)
	text := line("initialized %s on branch %s", dir, ownBranch)
	if attach {
		text = line("attached %s to %s", dir, originBranch)
	}
	err = store.Place(c.env.Dir, func(temp string) error {
		t := gitRepo{dir: filepath.Join(temp, store.DirName)}
		if attach {
			if _, err := g.run("clone", "-q", "--single-branch", "--branch", ownBranch, url, t.dir); err != nil {
				return err
			}
			return g.copyIdentity(t)
		}
		if err := setUpOwnBranch(temp, remoteFrom(c.env.Dir, url)); err != nil {
			return err
		}
		if err := g.copyIdentity(t); err != nil {
			return err
		}
		_, err := t.run("add", "-A")
		if err == nil {
			_, err = t.run("commit", "-q", "-m", initMessage)
		}
		if err != nil {
			c.warn(notCommittedPrefix + err.Error())
		}
		return nil
	})
	if err != nil {
		// A plain tracker, one that another init made meanwhile or one made later, must not be ignored.
		if s := (&store.Store{Dir: dir}); added && !s.OwnBranch() {
			err = errors.Join(err, dropExclude(exclude))
		}
		return output{}, err
	}
	return output{initJSON{Dir: dir, Branch: ownBranch}, text}, nil
}

// refuseUnfetched is "exists" when origin has the branch cairn, which g has no copy of: a tracker made here would be a
// second one, and could not be pushed over the first. When origin does not answer in originWait, or only with a
// password nobody is asked for, it warns and lets init go on.
func (c *call) refuseUnfetched(g gitRepo) error {
	asking := gitRepo{dir: g.dir, env: g.quiet(), limit: originWait}
	out, err := asking.run("ls-remote", originName, headsPrefix+ownBranch)
	if err != nil {
		c.warn(fmt.Sprintf("not checked whether %s has a branch %s: %v", originName, ownBranch, err))
		return nil
	}
	// git also lists a branch whose name only ends in the one asked for.
	if slices.ContainsFunc(records(out, "\n"), func(line string) bool {
		_, ref, _ := strings.Cut(line, "\t")
		return ref == headsPrefix+ownBranch
	}) {
		return existsError(fmt.Sprintf("%s has a branch %s that this clone has not fetched: run %s, then cairn init --%s",
			originName, ownBranch, fetchOrigin, flagOwnBranch))
	}
	return nil
}

// quiet is the environment in which git and ssh fail instead of asking a person, and in which the helper that git runs
// for the network gives up by itself: stopping git does not stop it. What the user has set to answer for them stays:
// git's own askpass program, and an ssh command, which then has to be quiet by itself.
func (g gitRepo) quiet() []string {
	seconds := fmt.Sprint(int(originWait.Seconds()))
	env := []string{"GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never", "SSH_ASKPASS=",
		"GIT_HTTP_LOW_SPEED_LIMIT=1", "GIT_HTTP_LOW_SPEED_TIME=" + seconds}
	_, err := g.run("config", "--get", "core.sshCommand")
	if err != nil && os.Getenv("GIT_SSH_COMMAND") == "" && os.Getenv("GIT_SSH") == "" {
		env = append(env, "GIT_SSH_COMMAND=ssh -o BatchMode=yes -o ConnectTimeout="+seconds)
	}
	return env
}

// copyIdentity gives the repository to the author that g's own config sets, in its file or in one it includes, so
// commits in both are by the same one.
func (g gitRepo) copyIdentity(to gitRepo) error {
	for _, key := range identityKeys {
		out, err := g.run("config", "--local", "--includes", "--get", key)
		if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == notSet {
			continue // git's global config serves both
		}
		if err != nil {
			return err
		}
		if _, err := to.run("config", key, strings.TrimSuffix(string(out), "\n")); err != nil {
			return err
		}
	}
	return nil
}

// setUpOwnBranch makes a tracker in dir, with commit on write on, and its folder a git repository on ownBranch, with
// url, when it is not empty, as its origin and the upstream of ownBranch.
func setUpOwnBranch(dir, url string) error {
	s, err := store.Init(dir)
	if err != nil {
		return err
	}
	cfg, err := s.Config()
	if err != nil {
		return err
	}
	cfg.Commit = true
	if err := s.SaveConfig(cfg); err != nil {
		return err
	}
	t := gitRepo{dir: s.Dir}
	setup := [][]string{{"init", "-q", "--initial-branch", ownBranch}}
	if url != "" {
		setup = append(setup, []string{"remote", "add", originName, url},
			[]string{"config", "branch." + ownBranch + ".remote", originName},
			[]string{"config", "branch." + ownBranch + ".merge", headsPrefix + ownBranch})
	}
	for _, args := range setup {
		if _, err := t.run(args...); err != nil {
			return err
		}
	}
	return nil
}

// remoteFrom is a remote's url as another repository can use it: a relative path, which git reads from the folder of the
// repository that names it, is put after dir. It is not filepath.Join, which would drop a ".." that follows a link. As
// git does, it takes a url with a ":" before any "/" for no path, and one that starts with "~" for a home folder.
func remoteFrom(dir, url string) string {
	first, _, _ := strings.Cut(url, "/")
	if url == "" || os.IsPathSeparator(url[0]) || url[0] == '~' || strings.Contains(first, ":") {
		return url
	}
	return dir + string(filepath.Separator) + url
}

// addExclude adds excludeLine to the exclude file at path, making the file and its folder when they are missing, and
// reports whether it did: not when a line already says it.
func addExclude(path string) (bool, error) {
	text, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	for line := range strings.SplitSeq(string(text), "\n") {
		if strings.TrimSpace(line) == excludeLine {
			return false, nil
		}
	}
	if len(text) > 0 && !strings.HasSuffix(string(text), "\n") {
		text = append(text, '\n')
	}
	text = append(text, excludeLine+"\n"...)
	if err := os.MkdirAll(filepath.Dir(path), excludeDirPerm); err != nil {
		return false, err
	}
	return true, store.WriteFileAtomic(path, text, excludePerm)
}

// dropExclude takes out the line that addExclude added to the exclude file at path.
func dropExclude(path string) error {
	text, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	lines := slices.DeleteFunc(strings.SplitAfter(string(text), "\n"), func(line string) bool {
		return line == excludeLine+"\n"
	})
	return store.WriteFileAtomic(path, []byte(strings.Join(lines, "")), excludePerm)
}
