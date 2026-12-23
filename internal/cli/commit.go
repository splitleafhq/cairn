package cli

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/splitleafhq/cairn/internal/store"
)

// write is what a write changed, for commit on write: the tracker, the issue's or milestone's id, and the path to
// commit, relative to the tracker's folder.
type write struct {
	store *store.Store
	id    string
	path  string
}

// What commit on write puts before its message, and before its warning.
const (
	commitPrefix       = "chore(cairn): "
	notCommittedPrefix = "not committed: "
)

// literal starts a pathspec that git takes as it is, so a "*" or "?" in a milestone id matches no other file.
const literal = ":(literal)"

// wroteIssue records that the write changed the issue issueID.
func (c *call) wroteIssue(s *store.Store, issueID string) {
	c.wrote = &write{store: s, id: issueID, path: path.Join(store.IssuesDir, issueID)}
}

// wroteMilestone records that the write changed the milestone milestoneID.
func (c *call) wroteMilestone(s *store.Store, milestoneID string) {
	c.wrote = &write{store: s, id: milestoneID, path: store.MilestoneFile(milestoneID)}
}

// commit commits what the write recorded when the config's commit is true, with command in the message, as the
// package doc describes. A failure is a warning: the write stands.
func (c *call) commit(command string) {
	w := c.wrote
	cfg, err := w.store.Config()
	if err != nil {
		c.warn(notCommittedPrefix + err.Error())
		return
	}
	if !cfg.Commit {
		return
	}
	actor, _ := c.actor() // the write has checked it
	msg := fmt.Sprintf("%s%s %s (by %s)", commitPrefix, command, w.id, actor)
	g := gitRepo{dir: w.store.Dir}
	spec := literal + w.path
	_, err = g.run("add", "-A", "--", spec)
	if err == nil {
		_, err = g.run("commit", "-m", msg, "--", spec)
	}
	if err != nil && !g.clean(spec) {
		c.warn(notCommittedPrefix + err.Error())
	}
}

// What clean reads in git status's output: the start of an ignored path's line, and the end of the names of Cairn's
// files.
const (
	ignoredMark = "!! "
	cairnExt    = ".md"
)

// clean reports whether git status shows nothing left to commit at p. A file or folder of Cairn's that the repository
// ignores is left: git add skips it or refuses it. An ignored file that is not Cairn's does not count. It takes no
// optional lock, so it does not get in the way of the writer it is checking on.
func (g gitRepo) clean(p string) bool {
	// Named, since a config can turn untracked files off, and git then refuses --ignored.
	out, err := g.run("--no-optional-locks", "status", "--porcelain", "-z", "--ignored", "--untracked-files=normal", "--", p)
	return err == nil && !slices.ContainsFunc(records(out, "\x00"), func(line string) bool {
		name, ignored := strings.CutPrefix(line, ignoredMark)
		return !ignored || strings.HasSuffix(name, "/") || strings.HasSuffix(name, cairnExt)
	})
}
