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
	"sync/atomic"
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
	cfg, err := s.Config()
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
	rows := make([]branchVersion, len(issues))
	for n, i := range issues {
		rows[n] = branchVersion{issue: i}
	}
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
	if c.switches[flagOwed] {
		// A branch version carries its comments; the checkout's are read only for the rows the other filters kept.
		// The checkout's rows come first.
		var issueIDs []string
		for _, v := range rows {
			if v.branch == "" {
				issueIDs = append(issueIDs, v.issue.ID)
			}
		}
		isOwed := make([]bool, len(rows))
		if err := s.EachComments(issueIDs, func(n int, comments []model.Comment) { isOwed[n] = owed(comments) }); err != nil {
			return output{}, err
		}
		kept := rows[:0]
		for n, v := range rows {
			if isOwed[n] || v.branch != "" && owed(v.comments) {
				kept = append(kept, v)
			}
		}
		rows = kept
	}
	rows = keep(c, rows, limit, true)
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
	query := strings.Join(c.args, " ")
	if len(words.Split(query)) == 0 {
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
	cfg, err := s.Config()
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
	var searched atomic.Int64
	found := make([][]string, len(issues)) // the query's words found in each issue
	err = s.EachComments(issueIDs, func(n int, comments []model.Comment) {
		searched.Add(1)
		found[n] = words.Common(query, searchText(issues[n], comments))
	})
	if err != nil {
		return output{}, err
	}
	var hits []searchHit
	for n, i := range issues {
		if len(found[n]) > 0 {
			hits = append(hits, searchHit{issue: i, words: found[n]})
		}
	}
	rankHits(hits, int(searched.Load()))
	hits = keep(c, hits, limit, false)
	data := make([]searchJSON, len(hits))
	var text strings.Builder
	for n, hit := range hits {
		data[n] = searchJSON{issueSummary(hit.issue), len(hit.words)}
		text.WriteString(line("%s\t%d\t%s", hit.issue.ID, len(hit.words), hit.issue.Title))
	}
	return output{data, text.String()}, nil
}

// searchHit is an issue search found.
type searchHit struct {
	issue model.Issue
	words []string // the query's words found in it
	score int
}

const (
	titleWeight = 2   // how many times more a word counts when the issue's title has it
	scoreUnit   = 1e6 // scores are whole numbers of millionths, so equal ones stay equal in whatever order they add up
)

// rankHits sorts hits best first, out of the number of issues searched. A hit's score adds up its words, each counted
// by how rare it is, as the inverse document frequency log(1 + searched/issues with the word), and titleWeight times
// over when the title has it. Between equal scores the newest issue comes first.
func rankHits(hits []searchHit, searched int) {
	issuesWith := map[string]int{}
	for _, h := range hits {
		for _, w := range h.words {
			issuesWith[w]++
		}
	}
	for n, h := range hits {
		inTitle := words.Split(h.issue.Title)
		for _, w := range h.words {
			weight := int(math.Round(scoreUnit * math.Log(1+float64(searched)/float64(issuesWith[w]))))
			if slices.Contains(inTitle, w) {
				weight *= titleWeight
			}
			hits[n].score += weight
		}
	}
	slices.SortFunc(hits, func(a, b searchHit) int {
		return cmp.Or(cmp.Compare(b.score, a.score), store.CompareIssues(b.issue, a.issue))
	})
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
