package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/splitleafhq/cairn/internal/model"
	"github.com/splitleafhq/cairn/internal/store"
)

func runInit(c *call) (output, error) {
	if err := refuseSecondTracker(c.env.Dir); err != nil {
		return output{}, err
	}
	if c.switches[flagOwnBranch] {
		return c.initOwnBranch()
	}
	if originHasTracker(c.env.Dir) {
		return output{}, existsError(originBranch + " holds a tracker: attach it with cairn init --" + flagOwnBranch)
	}
	s, err := store.Init(c.env.Dir)
	if err != nil {
		return output{}, err
	}
	return output{initJSON{Dir: s.Dir}, line("initialized %s", s.Dir)}, nil
}

func runNew(c *call) (output, error) {
	title := c.args[0]
	if blank(title) {
		return output{}, usageError("title must not be blank")
	}
	if err := checkTitle(title); err != nil {
		return output{}, err
	}
	for _, w := range titleWarnings(title) {
		c.warn(w)
	}
	actor, err := c.actor()
	if err != nil {
		return output{}, err
	}
	body, _, err := c.text()
	if err != nil {
		return output{}, err
	}
	s, err := c.openStore()
	if err != nil {
		return output{}, err
	}
	cfg, err := c.config(s)
	if err != nil {
		return output{}, err
	}
	if err := checkBody(body, cfg); err != nil {
		return output{}, err
	}
	status, err := firstStatus(cfg)
	if err != nil {
		return output{}, err
	}
	var tags []string
	for _, t := range c.values[flagTag] {
		if err := checkTag(t, cfg); err != nil {
			return output{}, err
		}
		if !slices.Contains(tags, t) {
			tags = append(tags, t)
		}
	}
	milestone := c.value(flagMilestone)
	if err := checkIssueMilestone(milestone); err != nil {
		return output{}, err
	}
	due, hasDue := c.given(flagDue)
	if hasDue {
		if err := checkDate(due); err != nil {
			return output{}, err
		}
	}
	issueID, err := s.NewIssueID(c.env.Rand)
	if err != nil {
		return output{}, err
	}
	now := c.env.stamp()
	i := model.Issue{
		ID:        issueID,
		Title:     title,
		Status:    status,
		Tags:      tags,
		Milestone: milestone,
		Due:       due,
		By:        actor,
		Persona:   c.value(flagPersona),
		Model:     c.value(flagModel),
		Created:   now,
		Updated:   now,
		Body:      withNewline(body),
	}
	if err := s.SaveIssue(i); err != nil {
		return output{}, err
	}
	c.wroteIssue(s, i.ID)
	c.then = func() { c.warnSimilar(s, cfg, i) }
	return output{issueData(i), i.ID + "\n"}, nil
}

func runEdit(c *call) (output, error) {
	issueID := c.args[0]
	if _, err := c.actor(); err != nil {
		return output{}, err
	}
	body, hasBody, err := c.text()
	if err != nil {
		return output{}, err
	}
	if blank(body) && c.anyGiven(flagBodyFile) {
		return output{}, usageError(`the text from --body-file is blank; --body "" clears the body`)
	}
	s, err := c.openStore()
	if err != nil {
		return output{}, err
	}
	i, _, err := s.LoadIssue(issueID)
	if err != nil {
		return output{}, noIssue(err, issueID)
	}
	cfg, err := c.config(s)
	if err != nil {
		return output{}, err
	}
	if !hasBody && !c.anyGiven(flagTitle, flagStatus, flagTag, flagMilestone, flagDue) {
		return output{}, usageError("edit requires at least one change")
	}
	retitled := false
	if title, ok := c.given(flagTitle); ok && title != i.Title {
		if blank(title) {
			return output{}, usageError("title must not be blank")
		}
		if err := checkTitle(title); err != nil {
			return output{}, err
		}
		for _, w := range titleWarnings(title) {
			c.warn(w)
		}
		i.Title = title
		retitled = true
	}
	if hasBody {
		// A body that breaks the rules already, from before them, may stay as it is written.
		if err := checkBody(body, cfg); err != nil && checkBody(i.Body, cfg) == nil {
			return output{}, err
		}
		i.Body = withNewline(body)
	}
	if status, ok := c.given(flagStatus); ok {
		if err := checkStatus(status, cfg); err != nil {
			return output{}, err
		}
		i.Status = status
	}
	if edits := c.values[flagTag]; len(edits) > 0 {
		for _, e := range edits {
			if err := checkEditTag(e, cfg); err != nil {
				return output{}, err
			}
		}
		i.Tags = editTags(i.Tags, edits)
	}
	if milestone, ok := c.given(flagMilestone); ok {
		if err := checkIssueMilestone(milestone); err != nil {
			return output{}, err
		}
		i.Milestone = milestone
	}
	if due, ok := c.given(flagDue); ok {
		if err := checkClearableDate(due); err != nil {
			return output{}, err
		}
		i.Due = due
	}
	i.Updated = c.env.stamp()
	if err := s.SaveIssue(i); err != nil {
		return output{}, err
	}
	c.wroteIssue(s, i.ID)
	if retitled {
		c.then = func() { c.keepTitle(s, cfg, i.Title) }
	}
	return output{issueData(i), i.ID + "\n"}, nil
}

func runRm(c *call) (output, error) {
	issueID := c.args[0]
	if _, err := c.actor(); err != nil {
		return output{}, err
	}
	s, err := c.openStore()
	if err != nil {
		return output{}, err
	}
	if err := s.RemoveIssue(issueID); err != nil {
		return output{}, noIssue(err, issueID)
	}
	c.wroteIssue(s, issueID)
	return output{rmJSON{ID: issueID}, "removed " + issueID + "\n"}, nil
}

// showArgs is show's usage error for any other arguments.
const showArgs = "show requires exactly one issue id, or one issue id and one comment id with no other flag"

func runShow(c *call) (output, error) {
	issueID := c.args[0]
	oneComment := len(c.args) == 2
	if len(c.args) > 2 || oneComment && (c.anyGiven(flagLimit) || c.switches[flagRetracted] || c.switches[flagBranches]) {
		return output{}, usageError(showArgs)
	}
	limit := 0
	if c.anyGiven(flagLimit) {
		var err error
		if limit, err = c.limit("leave it out for every comment"); err != nil {
			return output{}, err
		}
	}
	s, err := c.openStore()
	if err != nil {
		return output{}, err
	}
	if c.switches[flagBranches] {
		return showBranches(c, s, issueID, limit)
	}
	i, comments, err := s.LoadIssue(issueID)
	if err != nil {
		return output{}, noIssue(err, issueID)
	}
	if oneComment {
		n := indexOf(comments, c.args[1])
		if n < 0 {
			return output{}, noComment(c.args[1], issueID)
		}
		return output{commentData(comments[n]), commentText(comments[n])}, nil
	}
	i.Updated = i.LastChange(comments)
	comments, leftOut := c.visible(comments, limit, "")
	return output{showData(i, comments), showText(i, comments, leftOut)}, nil
}

// showBranches is show --branches: the checkout's version of the issue when it has one, then each branch's, each with
// its newest limit comments (visible).
func showBranches(c *call, s *store.Store, issueID string, limit int) (output, error) {
	var versions []branchVersion
	switch i, comments, err := s.LoadIssue(issueID); {
	case err == nil:
		versions = append(versions, branchVersion{issue: i, comments: comments})
	case !errors.Is(err, store.ErrNotFound):
		return output{}, err
	case issueID == "": // which branchIssues takes for every issue
		return output{}, noIssue(err, issueID)
	}
	onBranches, err := c.branchIssues(s, issueID)
	if err != nil {
		return output{}, err
	}
	versions = append(versions, onBranches...)
	if len(versions) == 0 {
		return output{}, noIssue(store.ErrNotFound, issueID)
	}
	data := make([]showBranchJSON, len(versions))
	var text strings.Builder
	for n, v := range versions {
		v.issue.Updated = v.issue.LastChange(v.comments)
		comments, leftOut := c.visible(v.comments, limit, v.branch)
		data[n] = showBranchJSON{showData(v.issue, comments), v.branch}
		if n > 0 {
			text.WriteString("\n")
		}
		if v.branch != "" {
			text.WriteString(line("=== branch %s ===", v.branch))
		}
		text.WriteString(showText(v.issue, comments, leftOut))
	}
	return output{data, text.String()}, nil
}

// visible is the comments show prints: the active ones, or all of them with --retracted, and of those the newest limit
// unless limit is 0. When that leaves some out it says how many are left, and warns of it too, with the branch they are
// on unless that is "".
func (c *call) visible(comments []model.Comment, limit int, branch string) (shown []model.Comment, leftOut string) {
	if !c.switches[flagRetracted] {
		comments = slices.DeleteFunc(comments, model.Comment.Retracted)
	}
	total := len(comments)
	if limit == 0 || total <= limit {
		return comments, ""
	}
	leftOut = fmt.Sprintf("%d of %d comments shown; leave out --%s for all", limit, total, flagLimit)
	if branch != "" {
		branch = "branch " + branch + ": "
	}
	c.warn(branch + leftOut)
	return comments[total-limit:], leftOut
}

// showText is the issue and its comments for a person to read, with leftOut, unless it is "", where the comments that
// are not among them would be.
func showText(i model.Issue, comments []model.Comment, leftOut string) string {
	var b strings.Builder
	field := func(key, value string) { b.WriteString(line("%s: %s", key, value)) }
	optField := func(key, value string) {
		if value != "" {
			field(key, value)
		}
	}
	field("id", i.ID)
	field("title", i.Title)
	field("status", i.Status)
	if len(i.Tags) > 0 {
		field("tags", strings.Join(i.Tags, ", "))
	}
	optField("milestone", i.Milestone)
	optField("due", i.Due)
	optField("by", i.By)
	optField("persona", i.Persona)
	optField("model", i.Model)
	field("created", model.FormatTime(i.Created))
	field("updated", model.FormatTime(i.Updated))
	if i.Body != "" {
		b.WriteString("\n" + i.Body)
	}
	if leftOut != "" {
		b.WriteString("\n" + line("[%s]", leftOut))
	}
	for _, cm := range comments {
		b.WriteString("\n" + commentText(cm))
	}
	return b.String()
}

// commentText is a comment for a person to read.
func commentText(cm model.Comment) string {
	var b strings.Builder
	field := func(key, value string) { b.WriteString(line("%s: %s", key, value)) }
	optField := func(key, value string) {
		if value != "" {
			field(key, value)
		}
	}
	mark := ""
	if cm.Retracted() {
		mark = " [retracted]"
	}
	fmt.Fprintf(&b, "--- %s%s ---\n", cm.ID, mark)
	field("kind", cm.Kind)
	field("by", cm.By)
	optField("persona", cm.Persona)
	optField("model", cm.Model)
	field("at", model.FormatTime(cm.At))
	optField("source", cm.Source)
	if cm.Retracted() {
		field("retracted_by", cm.RetractedBy)
		field("retracted_at", model.FormatTime(cm.RetractedAt))
		field("retracted_reason", cm.RetractedReason)
		optField("disproved_by", cm.DisprovedBy)
	}
	if cm.Body != "" {
		b.WriteString("\n" + cm.Body)
	}
	return b.String()
}

// Tag syntax: tagForbidden are the characters no tag may hold, tagGroupSep ends a tag's group, and an edit's
// --tag adds a tag (with or without tagAdd) or removes it (tagRemove).
const (
	tagForbidden = " \n,[]"
	tagGroupSep  = ":"
	tagAdd       = "+"
	tagRemove    = "-"
)

// errNoStatuses is the error for a config that lists no statuses, which leaves new issues and milestones none.
var errNoStatuses = errors.New(store.ConfigFile + " lists no statuses")

// firstStatus is the status a new issue or milestone starts with.
func firstStatus(cfg model.Config) (string, error) {
	if len(cfg.Statuses) == 0 {
		return "", errNoStatuses
	}
	return cfg.Statuses[0], nil
}

func checkStatus(status string, cfg model.Config) error {
	if !slices.Contains(cfg.Statuses, status) {
		return usageError(fmt.Sprintf("status %q is not one of: %s", status, strings.Join(cfg.Statuses, ", ")))
	}
	return nil
}

func checkTag(t string, cfg model.Config) error {
	if t == "" {
		return usageError("tag must not be empty")
	}
	if strings.ContainsAny(t, tagForbidden) || strings.TrimSpace(t) != t {
		return usageError(fmt.Sprintf("tag %q contains an invalid character", t))
	}
	if group, _, ok := strings.Cut(t, tagGroupSep); ok && !slices.Contains(cfg.TagGroups, group) {
		return usageError(fmt.Sprintf("tag group %q is not in the config: add it to %s in %s",
			group, model.TagGroupsKey, filepath.Join(store.DirName, store.ConfigFile)))
	}
	return nil
}

// checkEditTag checks one edit --tag value. A removal only needs a tag, so one whose group has left the config can
// still be removed.
func checkEditTag(e string, cfg model.Config) error {
	if t, ok := strings.CutPrefix(e, tagRemove); ok {
		if t == "" {
			return usageError("tag operation has an empty tag")
		}
		return nil
	}
	return checkTag(strings.TrimPrefix(e, tagAdd), cfg)
}

// editTags applies edit --tag values to tags, in order, and returns the result in a new slice.
func editTags(tags, edits []string) []string {
	tags = slices.Clone(tags)
	for _, e := range edits {
		if t, ok := strings.CutPrefix(e, tagRemove); ok {
			tags = slices.DeleteFunc(tags, func(have string) bool { return have == t })
		} else if t := strings.TrimPrefix(e, tagAdd); !slices.Contains(tags, t) {
			tags = append(tags, t)
		}
	}
	return tags
}

// checkIssueMilestone checks the milestone an issue names, which need not have a file yet: a milestone id, or "".
func checkIssueMilestone(m string) error {
	if m != "" && !model.ValidMilestoneID(m) {
		return usageError(`milestone must not contain "/" or start with "."`)
	}
	return nil
}

func checkDate(d string) error {
	if _, err := time.Parse(model.DateLayout, d); err != nil {
		return usageError(fmt.Sprintf("invalid date %q", d))
	}
	return nil
}

// checkClearableDate is checkDate for a flag where "" clears the date.
func checkClearableDate(d string) error {
	if d == "" {
		return nil
	}
	return checkDate(d)
}

func blank(s string) bool {
	return strings.TrimSpace(s) == ""
}

// text is the text that --body or --body-file gives, and whether either was given; both is a usage error. A write calls
// it before openStore, so that one which waits for standard input does not hold the lock.
func (c *call) text() (string, bool, error) {
	body, hasBody := c.given(flagBody)
	file, hasFile := c.given(flagBodyFile)
	switch {
	case hasBody && hasFile:
		return "", false, usageError("give --body or --body-file, not both")
	case !hasFile:
		return body, hasBody, nil
	case file == "":
		return "", false, usageError("--body-file needs a file name")
	case file != stdinName:
		data, err := os.ReadFile(c.env.path(file))
		return string(data), true, err
	case c.env.Stdin == nil:
		return "", true, nil
	}
	data, err := io.ReadAll(c.env.Stdin)
	return string(data), true, err
}

// withNewline is a body as it is stored: a non-empty one ends in "\n".
func withNewline(body string) string {
	if body != "" && !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	return body
}
