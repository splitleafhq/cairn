package cli

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/splitleafhq/cairn/internal/store"
)

// write is what a write changed, for commit on write: the tracker, the issue's or milestone's id, the path to commit, and
// the one file it wrote or removed there. Both are relative to the tracker's folder.
type write struct {
	store *store.Store
	id    string
	path  string
	file  string
}

// What commit on write puts before its message, and before its warning.
const (
	commitPrefix       = "chore(cairn): "
	notCommittedPrefix = "not committed: "
)

// literal starts a pathspec that git takes as it is, so a "*" or "?" in a milestone id matches no other file.
const literal = ":(literal)"

// ignoredMark starts an ignored path's line in git status's output.
const ignoredMark = "!! "

// wroteIssue records that the write changed the issue issueID.
func (c *call) wroteIssue(s *store.Store, issueID string) {
	c.wrote = &write{store: s, id: issueID, path: path.Join(store.IssuesDir, issueID), file: store.IssueFile(issueID)}
}

// wroteComment records that the write changed the comment commentID on the issue issueID.
func (c *call) wroteComment(s *store.Store, issueID, commentID string) {
	c.wroteIssue(s, issueID)
	c.wrote.file = store.CommentFile(issueID, commentID)
}

// wroteMilestone records that the write changed the milestone milestoneID.
func (c *call) wroteMilestone(s *store.Store, milestoneID string) {
	file := store.MilestoneFile(milestoneID)
	c.wrote = &write{store: s, id: milestoneID, path: file, file: file}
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
	add := []string{"add", "-A", "--", spec}
	if exists(filepath.Join(w.store.Dir, w.file)) {
		add = append(add, literal+w.file) // by name, since git skips an ignored file in a folder without an error
	}
	_, err = g.run(add...)
	if err == nil {
		_, err = g.run("commit", "-m", msg, "--", spec)
	}
	if err != nil && (g.ignored(w.file) || !g.clean(spec)) {
		c.warn(notCommittedPrefix + err.Error())
	}
}

// clean reports whether git status shows nothing to commit at p, untracked files included whatever the config says. It
// takes no optional lock, so it does not get in the way of the writer it is checking on.
func (g gitRepo) clean(p string) bool {
	out, err := g.run("--no-optional-locks", "status", "--porcelain", "--untracked-files=normal", "--", p)
	return err == nil && len(out) == 0
}

// ignored reports whether the file p is there and the repository ignores it, by its own name or a folder's. A plain git
// status lists nothing there, but git add refuses it, so the write is left uncommitted.
func (g gitRepo) ignored(p string) bool {
	out, err := g.run("--no-optional-locks", "status", "--porcelain", "--ignored", "--untracked-files=all", "--", literal+p)
	return err == nil && strings.HasPrefix(string(out), ignoredMark)
}

// exists reports whether there is anything at p, a link to nothing included.
func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}
