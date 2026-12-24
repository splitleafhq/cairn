package store

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/splitleafhq/cairn/internal/doc"
	"github.com/splitleafhq/cairn/internal/id"
	"github.com/splitleafhq/cairn/internal/model"
)

// DirName is the tracker's folder.
const DirName = ".cairn"

// ConfigFile is the config's file in the tracker's folder.
const ConfigFile = "config.yml"

// IssuesDir is the folder in the tracker's folder that holds one folder per issue.
const IssuesDir = "issues"

// The other names inside the tracker's folder.
const (
	milestonesDir = "milestones"
	issueFile     = "issue.md"
	ignoreFile    = ".gitignore"
	ignored       = ".index/\n" + tempPattern + "\n"
	docExt        = ".md" // issue, comment and milestone files
)

const (
	dirPerm  fs.FileMode = 0o755
	filePerm fs.FileMode = 0o644
)

// Errors that commands map to exit codes.
var (
	ErrNoTracker = errors.New("store: no " + DirName + " folder here or above")
	ErrExists    = errors.New("store: " + DirName + " folder already exists")
	ErrNotFound  = errors.New("store: no such issue")
	// ErrNoComment is a missing comment on an issue that exists. errors.Is(ErrNoComment, ErrNotFound) is true.
	ErrNoComment error = noComment{}
)

type noComment struct{}

func (noComment) Error() string { return "store: no such comment" }

func (noComment) Is(target error) bool { return target == ErrNotFound }

// Store is an open .cairn folder. Dir is its path.
//
// Ids become paths, so every method checks them first. An issue id that fails id.Valid is ErrNotFound for reads and
// removals and an error for saves. A comment id that fails id.ValidComment is ErrNotFound for removals and an error
// for saves.
type Store struct {
	Dir string
}

// Find walks up from start, which must be an absolute path, and opens the first tracker it finds. In each folder it
// looks first for a ".cairn" folder, then, when the folder is the top of a linked git worktree, for the main
// checkout's ".cairn", which counts only when it is on its own branch (OwnBranch). It returns ErrNoTracker when it
// reaches the root without finding one; a ".cairn" that is a file, or a folder that holds no tracker (trackerAt), does
// not count. A ".cairn" that cannot be checked, as when it is a link to nothing or into a folder that cannot be read,
// is an error, not one more folder to walk past, and so is a linked worktree's main checkout that cannot be read.
//
// It finds the main checkout as git lays it out, reading files and running no git: the worktree's ".git" file says
// "gitdir: <path>", that folder's "commondir" file names the repository's git folder, and the main checkout is that
// folder's parent. Either path can be relative, to the folder of the file that holds it. A ".git" that is a folder or
// says anything else, a gitdir with no commondir (as in a submodule), and a git folder not named ".git" (as in a bare
// repository, which has no main checkout) are no link, and the walk goes on up.
func Find(start string) (*Store, error) {
	for dir := start; ; dir = filepath.Dir(dir) {
		s, err := trackerAt(dir)
		if errors.Is(err, ErrNoTracker) {
			s, err = linkedTracker(dir)
		}
		if !errors.Is(err, ErrNoTracker) {
			return s, err
		}
		if filepath.Dir(dir) == dir {
			return nil, ErrNoTracker
		}
	}
}

// cairnFolder is dir's ".cairn" folder, or ErrNoTracker when it is missing or a file. A link to nothing is an error.
func cairnFolder(dir string) (*Store, error) {
	s := &Store{Dir: filepath.Join(dir, DirName)}
	if _, err := os.Lstat(s.Dir); errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNoTracker
	}
	fi, err := os.Stat(s.Dir)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, ErrNoTracker
	}
	return s, nil
}

// has reports whether there is anything called name in the tracker's folder.
func (s *Store) has(name string) (bool, error) {
	_, err := os.Lstat(filepath.Join(s.Dir, name))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// trackerAt is the tracker in dir itself, or ErrNoTracker when dir/.cairn is missing, a file, or a leftover: a folder
// with no config.yml, no ".git", and no file in its issues and milestones folders but ones whose names start with ".",
// which are never an issue's, a comment's or a milestone's. Git leaves such a folder behind when it takes a tracker away
// with its branch.
func trackerAt(dir string) (*Store, error) {
	s, err := cairnFolder(dir)
	if err != nil {
		return nil, err
	}
	for _, name := range []string{ConfigFile, gitName} {
		if found, err := s.has(name); found || err != nil {
			return s, err
		}
	}
	found := false
	for _, name := range []string{IssuesDir, milestonesDir} {
		err := filepath.WalkDir(filepath.Join(s.Dir, name), func(_ string, e fs.DirEntry, err error) error {
			switch {
			case errors.Is(err, fs.ErrNotExist):
				return nil
			case err != nil:
				return err
			case !e.IsDir() && !strings.HasPrefix(e.Name(), "."):
				found = true
				return fs.SkipAll
			}
			return nil
		})
		if found || err != nil {
			return s, err
		}
	}
	return nil, ErrNoTracker
}

// UserConfigFile is the user config file's path in the user's config folder.
const UserConfigFile = "cairn/" + ConfigFile

// trackerKey is the user config file's key that names the global tracker's folder.
const trackerKey = "tracker"

// Global opens the global tracker: the ".cairn" folder in the folder that the user config file at path names with its
// tracker key, with its links resolved before any ".." in it. It returns ErrNoTracker when the file does not exist or
// has no tracker key, and ignores other keys. A file that cannot be read or parsed, a tracker that is not one absolute
// path, and a folder that cannot be found or has no ".cairn" folder are errors that name the file.
func Global(path string) (*Store, error) {
	fields, _, err := readDoc(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNoTracker
	}
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(fields, func(f doc.Field) bool { return f.Key == trackerKey })
	if i < 0 {
		return nil, ErrNoTracker
	}
	f := fields[i]
	if f.IsList || !filepath.IsAbs(f.Value) {
		return nil, fileError(path, fmt.Errorf("%s must be an absolute path", trackerKey))
	}
	dir, err := filepath.EvalSymlinks(f.Value)
	if err != nil {
		return nil, fileError(path, fmt.Errorf("%s: %w", trackerKey, err))
	}
	s := &Store{Dir: filepath.Join(dir, DirName)}
	fi, err := os.Stat(s.Dir)
	switch {
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return nil, fileError(path, fmt.Errorf("%s: %w", trackerKey, err))
	case err != nil || !fi.IsDir():
		return nil, fileError(path, fmt.Errorf("%s: no %s folder in %s", trackerKey, DirName, f.Value))
	}
	return s, nil
}

// What a linked worktree's files are called and say, as git lays them out.
const (
	gitName       = ".git"     // a checkout's git folder, a linked worktree's file, and the main repository's git folder
	gitdirPrefix  = "gitdir: " // what a linked worktree's .git file says before its git folder's path
	commondirFile = "commondir"
)

// linkedTracker is the main checkout's tracker when dir is the top of a linked worktree and that tracker is on its own
// branch, as Find describes, else ErrNoTracker.
func linkedTracker(dir string) (*Store, error) {
	link := filepath.Join(dir, gitName)
	if fi, err := os.Stat(link); err == nil && fi.IsDir() {
		return nil, ErrNoTracker
	}
	gitdir, err := pathIn(link, gitdirPrefix, dir)
	if err != nil {
		return nil, err
	}
	common, err := pathIn(filepath.Join(gitdir, commondirFile), "", gitdir)
	if err != nil {
		return nil, err
	}
	if filepath.Base(common) != gitName {
		return nil, ErrNoTracker
	}
	s, err := cairnFolder(filepath.Dir(common))
	if err != nil {
		return nil, err
	}
	own, err := s.has(gitName)
	if err == nil && !own {
		return nil, ErrNoTracker
	}
	return s, err
}

// pathIn is the path that file holds after prefix, joined to base when it is relative. It is ErrNoTracker when there is
// no such file or it does not start with prefix, and an error when it cannot be read.
func pathIn(file, prefix, base string) (string, error) {
	data, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return "", ErrNoTracker
	}
	if err != nil {
		return "", err
	}
	p, ok := strings.CutPrefix(strings.TrimSpace(string(data)), prefix)
	if !ok || p == "" {
		return "", ErrNoTracker
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(base, p)
	}
	return p, nil
}

// OwnBranch reports whether the tracker is on a branch of its own: its folder holds a ".git" of its own, so it is a
// git repository apart from the code's.
func (s *Store) OwnBranch() bool {
	own, _ := s.has(gitName)
	return own
}

// SaveConfig writes config.yml with c's fields and an empty body.
func (s *Store) SaveConfig(c model.Config) error {
	return writeDoc(filepath.Join(s.Dir, ConfigFile), c.Fields(), "")
}

// Place has build make a tracker, .cairn, in a new folder .cairn-tmp-init-<random> in dir, and moves it to dir/.cairn.
// So another process sees no tracker or a whole one, and of two that make one at once, one wins: the other's error is
// ErrExists. A .gitignore in the new folder hides it from the git of the code around it.
func Place(dir string, build func(temp string) error) error {
	temp, err := os.MkdirTemp(dir, DirName+"-tmp-init-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	if err := WriteFileAtomic(filepath.Join(temp, ignoreFile), []byte("*\n"), filePerm); err != nil {
		return err
	}
	if err := build(temp); err != nil {
		return err
	}
	to := filepath.Join(dir, DirName)
	if err := os.Rename(filepath.Join(temp, DirName), to); err != nil {
		if _, statErr := os.Lstat(to); statErr == nil {
			return ErrExists
		}
		return err
	}
	return nil
}

// Init makes dir/.cairn with config.yml (DefaultConfig's fields, empty body), an issues and a milestones folder, and
// a .gitignore holding ".index/\n" and ".cairn-tmp-*\n", so git never sees WriteFileAtomic's temporary files. It
// returns ErrExists when dir/.cairn already exists and changes nothing.
func Init(dir string) (*Store, error) {
	err := Place(dir, func(temp string) error {
		s := &Store{Dir: filepath.Join(temp, DirName)}
		for _, sub := range []string{IssuesDir, milestonesDir} {
			if err := os.MkdirAll(filepath.Join(s.Dir, sub), dirPerm); err != nil {
				return err
			}
		}
		if err := s.SaveConfig(model.DefaultConfig()); err != nil {
			return err
		}
		return WriteFileAtomic(filepath.Join(s.Dir, ignoreFile), []byte(ignored), filePerm)
	})
	if err != nil {
		return nil, err
	}
	return &Store{Dir: filepath.Join(dir, DirName)}, nil
}

// Config reads config.yml, or returns model.DefaultConfig when the file is missing. On a tracker on its own branch a
// missing file is an error: init commits one there, and a checkout in the code repository takes it away when the branch
// it comes from holds a .cairn of its own.
func (s *Store) Config() (model.Config, error) {
	fields, body, err := readDoc(filepath.Join(s.Dir, ConfigFile))
	if errors.Is(err, fs.ErrNotExist) {
		if s.OwnBranch() {
			quoted := "'" + strings.ReplaceAll(s.Dir, "'", `'\''`) + "'" // for a shell
			return model.Config{}, fmt.Errorf("%s is missing; to bring it back, run: git -C %s checkout -- %s",
				filepath.Join(s.Dir, ConfigFile), quoted, ConfigFile)
		}
		return model.DefaultConfig(), nil
	}
	if err != nil {
		return model.Config{}, err
	}
	c, err := model.ParseConfig(fields)
	if err != nil {
		return model.Config{}, fileError(filepath.Join(s.Dir, ConfigFile), err)
	}
	c.HasBody = len(bytes.TrimSpace(body)) > 0
	return c, nil
}

// LoadIssue reads issues/<id> on disk, as ReadIssue reads a folder. A missing folder is ErrNotFound too.
func (s *Store) LoadIssue(issueID string) (model.Issue, []model.Comment, error) {
	f, err := s.issueFolder(issueID)
	if err != nil {
		return model.Issue{}, nil, err
	}
	return ReadIssue(issueID, f)
}

// LoadComments reads the comments in issues/<id> on disk, sorted as ReadIssue sorts them, without reading issue.md.
// It returns ErrNotFound when the id is not valid or the folder has no issue.md, so for an issue that ListIssues has
// just listed, it means that another process removed the issue since.
func (s *Store) LoadComments(issueID string) ([]model.Comment, error) {
	if err := s.checkIssue(issueID); err != nil {
		return nil, err
	}
	f, err := s.issueFolder(issueID)
	if err != nil {
		return nil, err
	}
	return readComments(f)
}

// EachComments calls do with the comments of each of issueIDs, as LoadComments reads them, and n, the issue's place in
// issueIDs. It reads several issues at once, so do runs for several at once too, in no order. An issue that is
// ErrNotFound, as when another process removed it since it was listed, is left out.
func (s *Store) EachComments(issueIDs []string, do func(n int, comments []model.Comment)) error {
	return atOnce(len(issueIDs), func(n int) error {
		comments, err := s.LoadComments(issueIDs[n])
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		if err == nil {
			do(n, comments)
		}
		return err
	})
}

// MaxReaders is how many issues a list command reads at once. Nearly all of its time is the system opening small files.
// On an idle Mac with 6 performance cores, eight at once took a tenth less time than four, and 62% more processor time.
const MaxReaders = 4

// atOnce calls do for each n from 0 to count-1, in order and at most MaxReaders at a time. After an error it starts no
// more, and it returns the error of the lowest n that failed: every lower one had started, so that is always the same.
func atOnce(count int, do func(n int) error) error {
	errs := make([]error, count)
	next, failed := 0, false
	var mu sync.Mutex // guards next and failed together, so that nothing starts once failed is set
	start := func() (n int, ok bool) {
		mu.Lock()
		defer mu.Unlock()
		if failed || next == count {
			return 0, false
		}
		next++
		return next - 1, true
	}
	var wg sync.WaitGroup
	for range min(MaxReaders, count) {
		wg.Go(func() {
			for n, ok := start(); ok; n, ok = start() {
				if errs[n] = do(n); errs[n] != nil {
					mu.Lock()
					failed = true
					mu.Unlock()
				}
			}
		})
	}
	wg.Wait()
	return cmp.Or(errs...)
}

// issueFolder is issues/<id> on disk, holding the files in it. It returns ErrNotFound when the id is not valid or the
// folder is missing.
func (s *Store) issueFolder(issueID string) (Folder, error) {
	if !id.Valid(issueID) {
		return Folder{}, ErrNotFound
	}
	dir := s.issueDir(issueID)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return Folder{}, ErrNotFound
	}
	if err != nil {
		return Folder{}, err
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	return diskFolder(dir, names), nil
}

// Folder is an issue folder, wherever its files are: on disk, or in a git commit.
type Folder struct {
	Path  string                            // the folder, as errors name it
	Names []string                          // the files in it, not its subfolders
	Read  func(name string) ([]byte, error) // a missing file is fs.ErrNotExist
}

// diskFolder is the folder dir on disk, holding the files names.
func diskFolder(dir string, names []string) Folder {
	return Folder{Path: dir, Names: names, Read: func(name string) ([]byte, error) {
		return os.ReadFile(filepath.Join(dir, name))
	}}
}

// path is the file name in f, as errors name it.
func (f Folder) path(name string) string {
	return filepath.Join(f.Path, name)
}

// parse reads and parses the file name in f. A read error is f.Read's; a parse error is a fileError.
func (f Folder) parse(name string) ([]doc.Field, []byte, error) {
	data, err := f.Read(name)
	if err != nil {
		return nil, nil, err
	}
	return parseDoc(f.path(name), data)
}

// ReadIssue reads the issue issueID from its folder f: issue.md and every c-*.md file beside it. Comments are sorted
// by At, then by ID. Other files, temporary ones included, are ignored. It returns ErrNotFound when the id is not
// valid or issue.md is missing, and an error when a file does not parse or its id does not match its folder or file
// name. A comment file that is gone by the time it is read, as when another process purges it, is left out.
func ReadIssue(issueID string, f Folder) (model.Issue, []model.Comment, error) {
	if !id.Valid(issueID) {
		return model.Issue{}, nil, ErrNotFound
	}
	issue, err := readIssue(issueID, f)
	if err != nil {
		return model.Issue{}, nil, err
	}
	comments, err := readComments(f)
	if err != nil {
		return model.Issue{}, nil, err
	}
	return issue, comments, nil
}

// SaveIssue writes issues/<i.ID>/issue.md, making the folder when needed. It leaves comment files alone. When it fails,
// a folder it made is gone again.
func (s *Store) SaveIssue(i model.Issue) error {
	if !id.Valid(i.ID) {
		return fmt.Errorf("store: bad issue id %q", i.ID)
	}
	dir := s.issueDir(i.ID)
	if err := os.MkdirAll(filepath.Dir(dir), dirPerm); err != nil {
		return err
	}
	made := os.Mkdir(dir, dirPerm)
	if made != nil && !errors.Is(made, fs.ErrExist) {
		return made
	}
	err := writeDoc(filepath.Join(dir, issueFile), i.Fields(), i.Body)
	if err != nil && made == nil {
		os.Remove(dir) // the folder just made, still empty; one that was there before stays
	}
	return err
}

// SaveComment writes issues/<issueID>/<c.ID>.md. It returns ErrNotFound when the issue does not exist.
func (s *Store) SaveComment(issueID string, c model.Comment) error {
	if err := s.checkIssue(issueID); err != nil {
		return err
	}
	if !id.ValidComment(c.ID) {
		return fmt.Errorf("store: bad comment id %q", c.ID)
	}
	return writeDoc(filepath.Join(s.issueDir(issueID), c.ID+docExt), c.Fields(), c.Body)
}

// ListIssues reads issue.md from every issue folder, sorted by Created, then by ID, without reading comments. Entries
// in issues/ whose name is not a valid id, and folders without issue.md, are ignored. A file that does not parse, or
// whose id does not match its folder, is an error. A missing issues folder gives an empty list.
func (s *Store) ListIssues() ([]model.Issue, error) {
	issueIDs, err := s.issueIDs()
	if err != nil {
		return nil, err
	}
	issues := make([]model.Issue, len(issueIDs))
	err = atOnce(len(issueIDs), func(n int) (err error) {
		// Only issue.md is read, so the folder's names are not needed.
		issues[n], err = readIssue(issueIDs[n], diskFolder(s.issueDir(issueIDs[n]), nil))
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	issues = slices.DeleteFunc(issues, func(i model.Issue) bool { return i.ID == "" }) // not found
	slices.SortFunc(issues, CompareIssues)
	return issues, nil
}

// CompareIssues orders issues as the store lists them: by Created, then by ID.
func CompareIssues(a, b model.Issue) int {
	return cmp.Or(a.Created.Compare(b.Created), strings.Compare(a.ID, b.ID))
}

// NewIssueID returns an unused issue id. Its length is id.Length of the number of folders in issues/ named with a
// valid id, whether or not they hold issue.md. r is passed to id.New.
func (s *Store) NewIssueID(r io.Reader) (string, error) {
	issueIDs, err := s.issueIDs()
	if err != nil {
		return "", err
	}
	taken := map[string]bool{}
	for _, issueID := range issueIDs {
		taken[issueID] = true
	}
	return id.New(id.Length(len(taken)), taken, r)
}

// NewCommentID returns a comment id from id.NewComment, unused among the issue's comments. It returns ErrNotFound
// when the issue does not exist.
func (s *Store) NewCommentID(issueID string, r io.Reader) (string, error) {
	if err := s.checkIssue(issueID); err != nil {
		return "", err
	}
	f, err := s.issueFolder(issueID)
	if err != nil {
		return "", err
	}
	taken := map[string]bool{}
	for _, name := range f.Names {
		if commentID, ok := commentFileID(name); ok {
			taken[commentID] = true
		}
	}
	return id.NewComment(taken, r)
}

// RemoveIssue deletes issues/<id> and everything in it. It returns ErrNotFound when the id is not valid or the issue
// does not exist.
func (s *Store) RemoveIssue(issueID string) error {
	if !id.Valid(issueID) {
		return ErrNotFound
	}
	dir := s.issueDir(issueID)
	if _, err := os.Stat(dir); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return ErrNotFound
		}
		return err
	}
	return os.RemoveAll(dir)
}

// RemoveComment deletes issues/<issueID>/<commentID>.md and nothing else, without reading it, so a file that does not
// parse can still go. It returns ErrNotFound when the issue id is not valid or the issue does not exist, and
// ErrNoComment when the comment id is not valid or the comment file does not exist.
func (s *Store) RemoveComment(issueID, commentID string) error {
	if err := s.checkIssue(issueID); err != nil {
		return err
	}
	if !id.ValidComment(commentID) {
		return ErrNoComment
	}
	err := os.Remove(filepath.Join(s.issueDir(issueID), commentID+docExt))
	if errors.Is(err, fs.ErrNotExist) {
		return ErrNoComment
	}
	return err
}

// ListMilestones reads every <id>.md file in milestones/, sorted by ID. Folders, names that do not end in ".md", and
// names that start with "." (temporary files included) are ignored. A file that does not parse, or whose id does not
// match its file name, is an error. A missing milestones folder gives an empty list.
func (s *Store) ListMilestones() ([]model.Milestone, error) {
	ids, err := s.MilestoneIDs()
	if err != nil {
		return nil, err
	}
	var milestones []model.Milestone
	for _, milestoneID := range ids {
		m, err := s.LoadMilestone(milestoneID)
		if err != nil {
			return nil, err
		}
		milestones = append(milestones, m)
	}
	slices.SortFunc(milestones, func(a, b model.Milestone) int { return strings.Compare(a.ID, b.ID) })
	return milestones, nil
}

// MilestoneIDs returns the ids of the files in milestones/, without reading them: each file name without ".md" that
// passes model.ValidMilestoneID. A missing milestones folder holds none.
func (s *Store) MilestoneIDs() ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(s.Dir, milestonesDir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, e := range entries {
		milestoneID, ok := strings.CutSuffix(e.Name(), docExt)
		if !e.IsDir() && ok && model.ValidMilestoneID(milestoneID) {
			ids = append(ids, milestoneID)
		}
	}
	return ids, nil
}

// LoadMilestone reads milestones/<id>.md. It returns ErrNotFound when the file is missing or the id cannot name one
// (empty, with a "/", or starting with "."), and an error when the file does not parse or its id does not match its
// file name.
func (s *Store) LoadMilestone(milestoneID string) (model.Milestone, error) {
	if !model.ValidMilestoneID(milestoneID) {
		return model.Milestone{}, ErrNotFound
	}
	path := s.milestonePath(milestoneID)
	fields, body, err := readDoc(path)
	if errors.Is(err, fs.ErrNotExist) {
		return model.Milestone{}, ErrNotFound
	}
	if err != nil {
		return model.Milestone{}, err
	}
	m, err := model.ParseMilestone(fields, body)
	if err != nil {
		return model.Milestone{}, fileError(path, err)
	}
	if m.ID != milestoneID {
		return model.Milestone{}, fileError(path, fmt.Errorf("milestone id %q does not match the file name", m.ID))
	}
	return m, nil
}

// SaveMilestone writes milestones/<m.ID>.md, making the folder when needed. An id that is empty, has a "/" or starts
// with "." is an error.
func (s *Store) SaveMilestone(m model.Milestone) error {
	if !model.ValidMilestoneID(m.ID) {
		return fmt.Errorf("store: bad milestone id %q", m.ID)
	}
	if err := os.MkdirAll(filepath.Join(s.Dir, milestonesDir), dirPerm); err != nil {
		return err
	}
	return writeDoc(s.milestonePath(m.ID), m.Fields(), m.Body)
}

func (s *Store) issueDir(issueID string) string {
	return filepath.Join(s.Dir, IssuesDir, issueID)
}

// IssueFile is the file of issue issueID relative to the tracker's folder, with "/" between names as git writes them.
func IssueFile(issueID string) string {
	return path.Join(IssuesDir, issueID, issueFile)
}

// CommentFile is the file of comment commentID on issue issueID, as IssueFile gives an issue's.
func CommentFile(issueID, commentID string) string {
	return path.Join(IssuesDir, issueID, commentID+docExt)
}

// MilestoneFile is the file of milestone milestoneID relative to the tracker's folder, with "/" between names as git
// takes them.
func MilestoneFile(milestoneID string) string {
	return path.Join(milestonesDir, milestoneID+docExt)
}

func (s *Store) milestonePath(milestoneID string) string {
	return filepath.Join(s.Dir, milestonesDir, milestoneID+docExt)
}

// checkIssue returns ErrNotFound when issueID is not valid or its folder holds no issue.md, and the system's error when
// it can't tell.
func (s *Store) checkIssue(issueID string) error {
	if !id.Valid(issueID) {
		return ErrNotFound
	}
	_, err := os.Stat(filepath.Join(s.issueDir(issueID), issueFile))
	if errors.Is(err, fs.ErrNotExist) {
		return ErrNotFound
	}
	return err
}

// issueIDs returns the names of the folders in issues/ that are valid issue ids, whether or not they hold issue.md.
// A missing issues folder holds none.
func (s *Store) issueIDs() ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(s.Dir, IssuesDir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, e := range entries {
		if e.IsDir() && id.Valid(e.Name()) {
			ids = append(ids, e.Name())
		}
	}
	return ids, nil
}

// commentFileID returns the comment id that a file in an issue folder is named for, if it is a comment file.
func commentFileID(name string) (string, bool) {
	commentID, ok := strings.CutSuffix(name, docExt)
	return commentID, ok && id.ValidComment(commentID)
}

// readIssue reads issue.md in f for the issue issueID. It returns ErrNotFound when the file is missing.
func readIssue(issueID string, f Folder) (model.Issue, error) {
	fields, body, err := f.parse(issueFile)
	if errors.Is(err, fs.ErrNotExist) {
		return model.Issue{}, ErrNotFound
	}
	if err != nil {
		return model.Issue{}, err
	}
	issue, err := model.ParseIssue(fields, body)
	if err != nil {
		return model.Issue{}, fileError(f.path(issueFile), err)
	}
	if issue.ID != issueID {
		err := fmt.Errorf("issue id %q does not match the folder", issue.ID)
		return model.Issue{}, fileError(f.path(issueFile), err)
	}
	return issue, nil
}

// readComments reads every comment file in f, sorted by At, then by ID.
func readComments(f Folder) ([]model.Comment, error) {
	var comments []model.Comment
	for _, name := range f.Names {
		commentID, ok := commentFileID(name)
		if !ok {
			continue
		}
		c, err := readComment(commentID, f)
		if errors.Is(err, fs.ErrNotExist) {
			continue // purged since the folder was listed
		}
		if err != nil {
			return nil, err
		}
		comments = append(comments, c)
	}
	slices.SortFunc(comments, func(a, b model.Comment) int {
		return cmp.Or(a.At.Compare(b.At), strings.Compare(a.ID, b.ID))
	})
	return comments, nil
}

// readComment reads <commentID>.md in f.
func readComment(commentID string, f Folder) (model.Comment, error) {
	name := commentID + docExt
	fields, body, err := f.parse(name)
	if err != nil {
		return model.Comment{}, err
	}
	c, err := model.ParseComment(fields, body)
	if err != nil {
		return model.Comment{}, fileError(f.path(name), err)
	}
	if c.ID != commentID {
		err := fmt.Errorf("comment id %q does not match the file name", c.ID)
		return model.Comment{}, fileError(f.path(name), err)
	}
	return c, nil
}

// readDoc reads and parses one file on disk. A read error is os.ReadFile's, which names the file.
func readDoc(path string) ([]doc.Field, []byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	return parseDoc(path, data)
}

// parseDoc parses data, the contents of the file at path. A parse error is a fileError.
func parseDoc(path string, data []byte) ([]doc.Field, []byte, error) {
	fields, body, err := doc.Parse(data)
	if err != nil {
		return nil, nil, fileError(path, err)
	}
	return fields, body, nil
}

// fileError is err about the file at path, named in its message.
func fileError(path string, err error) error {
	return fmt.Errorf("store: %s: %w", path, err)
}

// writeDoc formats fields and body and writes them to path through WriteFileAtomic.
func writeDoc(path string, fields []doc.Field, body string) error {
	data, err := doc.Format(fields, []byte(body))
	if err != nil {
		return err
	}
	return WriteFileAtomic(path, data, filePerm)
}
