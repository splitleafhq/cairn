package cli

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/splitleafhq/cairn/internal/model"
	"github.com/splitleafhq/cairn/internal/store"
	"github.com/splitleafhq/cairn/internal/words"
)

// defaultLimit is how many rows ls and search print when neither --limit nor --all is given.
const defaultLimit = 30

// allRows is how ls and search say to get every row (call.limit).
const allRows = "use --all for every row"

// limit is how many rows ls and search keep, as the package doc describes, or 0 with --all, for every row. The error
// for a number too large ends with forAll, which says how to get everything.
func (c *call) limit(forAll string) (int, error) {
	v, given := c.given(flagLimit)
	switch {
	case given && c.switches[flagAll]:
		return 0, usageError("--limit and --all cannot both be given")
	case c.switches[flagAll]:
		return 0, nil
	case !given:
		return defaultLimit, nil
	}
	n, err := strconv.Atoi(v)
	if errors.Is(err, strconv.ErrRange) && n > 0 {
		return 0, usageError(fmt.Sprintf("--limit %s is too large: %s", v, forAll))
	}
	if err != nil || n < 1 {
		return 0, usageError(fmt.Sprintf("--limit must be a whole number of 1 or more, not %q", v))
	}
	return n, nil
}

// keep is what ls or search prints of rows: every row when limit is 0 or there are no more than limit, else the
// last limit rows when fromEnd (ls) and the first limit otherwise (search). It sets the envelope's total to
// len(rows), and warns when it drops rows.
func keep[T any](c *call, rows []T, limit int, fromEnd bool) []T {
	total := len(rows)
	c.total = &total
	if limit == 0 || total <= limit {
		return rows
	}
	c.warn(fmt.Sprintf("%d of %d shown; --limit N or --all for more", limit, total))
	if fromEnd {
		return rows[total-limit:]
	}
	return rows[:limit]
}

func runLs(c *call) (output, error) {
	limit, err := c.limit(allRows)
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
	issues, err := s.ListIssues()
	if err != nil {
		return output{}, err
	}
	dueBefore, byDue := c.given(flagDueBefore)
	if byDue {
		if err := checkDate(dueBefore); err != nil {
			return output{}, err
		}
	}
	since, bySince, err := c.updatedSince()
	if err != nil {
		return output{}, err
	}
	rows := checkoutRows(issues)
	withBranches := c.switches[flagBranches]
	if withBranches {
		versions, err := c.branchIssues(s, "")
		if err != nil {
			return output{}, err
		}
		rows = append(rows, versions...)
	}
	status, byStatus := c.given(flagStatus)
	milestone, tags := c.value(flagMilestone), c.values[flagTag]
	closed, archived := c.switches[flagClosed], c.switches[flagArchived]
	rows = slices.DeleteFunc(rows, func(v branchVersion) bool {
		i := v.issue
		return byStatus && i.Status != status ||
			!byStatus && hidden(cfg, i.Status, closed, archived) ||
			milestone != "" && i.Milestone != milestone ||
			slices.ContainsFunc(tags, func(t string) bool { return !slices.Contains(i.Tags, t) }) ||
			byDue && (i.Due == "" || i.Due >= dueBefore)
	})
	byOwed := c.switches[flagOwed]
	if byOwed || bySince {
		rows, err = readRows(s, rows, func(v branchVersion, comments []model.Comment) bool {
			return (!byOwed || owed(comments)) && (!bySince || !v.issue.Updated.Before(since))
		})
		if err != nil {
			return output{}, err
		}
	}
	rows = keep(c, rows, limit, true)
	if c.switches[flagJSON] && !byOwed && !bySince {
		// Only the data has the updated time, so the text of a plain ls reads no comments.
		rows, err = readRows(s, rows, anyRow)
		if err != nil {
			return output{}, err
		}
	}
	data := make([]lsJSON, len(rows))
	var text strings.Builder
	for n, v := range rows {
		data[n] = lsJSON{issueSummaryJSON: issueSummary(v.issue)}
		if withBranches {
			data[n].Branch = &v.branch
		}
		row := []string{v.issue.ID, v.issue.Status, v.issue.Title}
		if v.branch != "" {
			row = append(row, v.branch)
		}
		text.WriteString(line("%s", strings.Join(row, "\t")))
	}
	return output{data, text.String()}, nil
}

// updatedSince is --updated-since: a date, for its first moment in UTC, or a time.
func (c *call) updatedSince() (since time.Time, given bool, err error) {
	v, given := c.given(flagUpdatedSince)
	if !given {
		return time.Time{}, false, nil
	}
	for _, layout := range []string{model.DateLayout, time.RFC3339} {
		if since, err = time.Parse(layout, v); err == nil {
			return since, true, nil
		}
	}
	return time.Time{}, true, usageError(fmt.Sprintf("--%s must be a date such as 2026-10-17 or a time such as "+
		"2026-10-17T19:20:00Z, not %q", flagUpdatedSince, v))
}

// checkoutRows are the rows of the checkout's own issues, without their comments.
func checkoutRows(issues []model.Issue) []branchVersion {
	rows := make([]branchVersion, len(issues))
	for n, i := range issues {
		rows[n] = branchVersion{issue: i}
	}
	return rows
}

// anyRow is the want of readRows for every row.
func anyRow(branchVersion, []model.Comment) bool { return true }

// readRows reads the comments of rows, sets each issue's updated time to its last change, and returns the rows that
// want keeps. The checkout's rows come first; a branch version has its comments already. An issue of the checkout that
// another process removed since it was listed is left out.
func readRows(s *store.Store, rows []branchVersion, want func(v branchVersion, comments []model.Comment) bool) ([]branchVersion, error) {
	wanted := make([]bool, len(rows))
	read := func(n int, comments []model.Comment) {
		rows[n].issue.Updated = rows[n].issue.LastChange(comments)
		wanted[n] = want(rows[n], comments)
	}
	var issueIDs []string
	for n, v := range rows {
		if v.branch == "" {
			issueIDs = append(issueIDs, v.issue.ID)
		} else {
			read(n, v.comments)
		}
	}
	if err := s.EachComments(issueIDs, read); err != nil {
		return nil, err
	}
	kept := rows[:0]
	for n, v := range rows {
		if wanted[n] {
			kept = append(kept, v)
		}
	}
	return kept, nil
}

func runTags(c *call) (output, error) {
	s, err := c.openStore()
	if err != nil {
		return output{}, err
	}
	issues, err := s.ListIssues()
	if err != nil {
		return output{}, err
	}
	counts := map[string]int{}
	for _, i := range issues {
		for _, t := range slices.Compact(slices.Sorted(slices.Values(i.Tags))) {
			counts[t]++
		}
	}
	data := make([]tagJSON, 0, len(counts))
	var text strings.Builder
	for _, t := range slices.Sorted(maps.Keys(counts)) {
		data = append(data, tagJSON{Tag: t, Count: counts[t]})
		text.WriteString(line("%s\t%d", t, counts[t]))
	}
	return output{data, text.String()}, nil
}

func runSearch(c *call) (output, error) {
	terms := words.Split(strings.Join(c.args, " "))
	if len(terms) == 0 {
		return output{}, usageError("search query has no words")
	}
	limit, err := c.limit(allRows)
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
	issues, err := s.ListIssues()
	if err != nil {
		return output{}, err
	}
	archived := c.switches[flagArchived]
	issues = slices.DeleteFunc(issues, func(i model.Issue) bool { return hidden(cfg, i.Status, true, archived) })
	issueIDs := make([]string, len(issues))
	for n, i := range issues {
		issueIDs[n] = i.ID
	}
	docs := make([]searchDoc, len(issues))
	err = s.EachComments(issueIDs, func(n int, comments []model.Comment) {
		docs[n] = newSearchDoc(issues[n], comments, terms)
		docs[n].issue.Updated = issues[n].LastChange(comments)
	})
	if err != nil {
		return output{}, err
	}
	hits := rank(docs, len(terms))
	hits = keep(c, hits, limit, false)
	data := make([]searchJSON, len(hits))
	var text strings.Builder
	for n, hit := range hits {
		data[n] = searchJSON{issueSummary(hit.issue), hit.matches}
		text.WriteString(line("%s\t%d\t%s", hit.issue.ID, hit.matches, hit.issue.Title))
	}
	return output{data, text.String()}, nil
}

// searchDoc is an issue as search ranks it.
type searchDoc struct {
	issue   model.Issue
	length  int   // how many words its text has
	counts  []int // how many times it has each term, each one in the title titleWeight times; nil when it was not read
	matches int   // how many of the terms it has
	score   int64
}

// The constants of BM25, as SQLite's FTS5 has them, and the title's weight.
const (
	k1          = 1.2  // how fast a term said again stops adding to the score
	b           = 0.75 // how much a long text counts against an issue
	titleWeight = 2
	scoreUnit   = 1e6 // scores are whole millionths, so equal ones stay equal however they add up
)

func newSearchDoc(i model.Issue, comments []model.Comment, terms []string) searchDoc {
	d := searchDoc{issue: i}
	d.counts, d.length = words.Count(terms, searchText(i, comments))
	inTitle, _ := words.Count(terms, i.Title)
	for t, n := range inTitle {
		d.counts[t] += (titleWeight - 1) * n
		if d.counts[t] > 0 {
			d.matches++
		}
	}
	return d
}

// rank returns the docs that have any of the terms, scored by BM25 and sorted best first. Between equal scores the
// newest issue comes first.
func rank(docs []searchDoc, terms int) []searchDoc {
	searched, length := 0, int64(0)
	docsWith := make([]int, terms)
	for _, d := range docs {
		if d.counts == nil {
			continue
		}
		searched++
		length += int64(d.length)
		for t, n := range d.counts {
			if n > 0 {
				docsWith[t]++
			}
		}
	}
	hits := slices.DeleteFunc(docs, func(d searchDoc) bool { return d.matches == 0 })
	for h, d := range hits {
		parts := make([]float64, terms)
		norm := k1 * (1 - b + b*float64(d.length)*float64(searched)/float64(length))
		for t, n := range d.counts {
			with := float64(docsWith[t])
			rarity := math.Log(1 + (float64(searched)-with+0.5)/(with+0.5))
			parts[t] = rarity * float64(n) * (k1 + 1) / (float64(n) + norm)
		}
		slices.Sort(parts) // so the same parts always add up to the same sum
		sum := 0.0
		for _, p := range parts {
			sum += p
		}
		hits[h].score = int64(math.Round(sum * scoreUnit))
	}
	slices.SortFunc(hits, func(a, b searchDoc) int {
		return cmp.Or(cmp.Compare(b.score, a.score), store.CompareIssues(b.issue, a.issue))
	})
	return hits
}

// owed reports whether the latest active decision among comments has no active result with a later at.
func owed(comments []model.Comment) bool {
	var decided, done time.Time
	for _, c := range comments {
		switch {
		case c.Retracted():
		case c.Kind == model.KindDecision && c.At.After(decided):
			decided = c.At
		case c.Kind == model.KindResult && c.At.After(done):
			done = c.At
		}
	}
	return !decided.IsZero() && !done.After(decided)
}

// hidden reports whether ls or search leaves out an issue with status: a closed one unless closed is true, and an
// archived one unless archived is true.
func hidden(cfg model.Config, status string, closed, archived bool) bool {
	return !closed && cfg.IsClosed(status) || !archived && cfg.IsArchived(status)
}

// searchText is the text search looks in: the issue's title and body, and the bodies and sources of its active
// comments.
func searchText(i model.Issue, comments []model.Comment) string {
	parts := []string{i.Title, i.Body}
	for _, cm := range comments {
		if !cm.Retracted() {
			parts = append(parts, cm.Body, cm.Source)
		}
	}
	return strings.Join(parts, " ")
}
