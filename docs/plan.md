# Build plan

Each step is one PR, made like this:
1. The reviewer writes the step's tests first, as the spec.
2. The drafter (any model, local or hosted) writes only the files listed under "Drafter edits". The tests are context
   and must not change.
3. The reviewer runs `scripts/check.sh`, reads the diff, and opens the PR.

Once a step is built, its text leaves this file, and [spec.md](spec.md) says what it does.

## Later, in this order
1. `pull`, one way: GitHub issues and their comments become Cairn issues and comments.
2. `push`.
3. Meaning search (`.index/`).
4. Release: built binaries for each tag, and a Homebrew tap.

Not planned: a `dupes` command, and a refusal before `new` (exit code 3, `--force`). `new` warns of similar issues
instead.

## Why it is built this way
Reasons that the spec doesn't give. Each measurement is from when the step was built.

### Names
- A name that says less than it means changes, with no alias for the old one:
  - `show --retracted` was `show --all`. That left `--all` free to mean every row.
  - The config key `retracted_match` was `dupe_text`. A config that still has `dupe_text` keeps the line as an unknown
    key, and `retracted_match` takes its default.
  - `comment --json` lists the matches as `retracted_matches`, not `warnings`, since the envelope has a `warnings` too.
- `ls --owed` follows one-word state filters: Taskwarrior's READY and OVERDUE virtual tags, beads' `bd list --overdue`,
  and `--closed` and `--archived` here.

### When an issue last changed
- Cairn used to print the time of the last edit of `issue.md`, which hid most of the work. On a real tracker it was too
  old for 251 of 267 open issues, by 15 days at the median, and 10 issues seemed changed on a day when 60 were.
- GitHub moves an issue's `updated_at` when a comment comes in, and git-bug's `EditTime` is the time of the last
  operation, a comment included.
- The time is worked out from the comments when it is printed. Writing it to `issue.md` with each comment would make two
  branches that comment on one issue conflict.
- `ls` prints no time in its text, so it reads no comments for it. With 1,516 issues and 14,800 comments, `ls --all
  --json` went from 42 to 155 ms and `board` from 41 to 354 ms, on a busy machine.
- `--updated-since` includes the moment it names, as GitLab's `updated_after` does. It is not called `--since`, which
  beside `--due-before` doesn't say since what.

### At most 30 rows
Reading isn't the problem: at 10,000 issues `ls` took under 0.4 s and `search` about 1 s. Output is: there, `ls --json`
printed 2.7 MB, and a tracker of 672 issues already printed 195 KB. `pull` will bring in issues by the hundred.

### Linked worktrees
Cairn finds the main checkout's tracker by reading git's files, in 27 µs. Asking `git rev-parse` took 8 ms.

### Similar issues on new
- Two agents that meet the same failure each file it (issue #15). Of the four duplicates known on the tracker that was
  measured, one came from `search ... && new ...`, because `search` exits 0 on hits.
- Word overlap cannot tell a duplicate from titles that follow one template, and no score threshold works, so `new`
  does not refuse. It files the issue, then lists the nearest.
- Only titles are compared: bodies and tags pulled the hardest pair apart in the data.
- Not built: issues on other branches, which the data does not cover; a field for them in `new`'s data, since the
  warnings carry the list; a list of the issues similar to a given one (#16), which can reuse `internal/similar`; and
  removing cache files for titles that no longer exist.

### Board
Not built: `board [dir...]` over several trackers and `serve`, which wait for a second tracker; grouping by project; and
a cap on the cards a terminal board prints.

### Write lock
- Without a lock, writes met on git's index lock and were left uncommitted, where only a later write to the same issue
  picked them up, and two edits of one issue lost one of them.
- A write holds the lock from before it reads the tracker until its commit is done. A lock around the git steps alone,
  or a retry of them, keeps every commit but still loses edits.
- A write gives up after 30 seconds with nothing changed. Going on without the lock would bring back the lost edits, and
  waiting for ever would hang every session behind one stuck hook.
- Git's automatic clean-up stays in the foreground, under the lock. In git 2.54.0 the background one doesn't hold its
  own lock (fixed in 2.55.0): on a copy of a real tracker, 70 writes in a row by one writer started about 50 repacks on
  top of each other and lost commits in 3 of 5 runs. `gc.auto=0` doesn't stop it in that version, and
  `maintenance.auto=false` would, but then nothing ever packs the objects that every write adds.
- A system where the standard library has no `flock` (such as Windows, Solaris and AIX) has no lock, and a dependency
  for it isn't worth one.
