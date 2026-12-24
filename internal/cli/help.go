package cli

import (
	"slices"
	"strings"

	"github.com/splitleafhq/cairn/internal/store"
)

func runVersion(c *call) (output, error) {
	return output{versionJSON{Version: c.env.Version}, "cairn " + c.env.Version + "\n"}, nil
}

// runHelp prints the help, with the writing rules of the tracker the command would use, if there is one it can read.
// dirErr is what is wrong with the folder of dirFlag: there is no such tracker then.
func runHelp(c *call, dirErr error) (output, error) {
	rules := slices.Clone(agentRules)
	if dirErr == nil {
		if s, err := c.findStore(); err == nil {
			if cfg, err := c.config(s); err == nil {
				rules = append(rules, writingRules(cfg)...)
			}
		}
	}
	const indent = "\n  "
	text := "Usage: cairn [" + dirFlag + " <dir>] <command> [args]\n" +
		"Cairn uses the .cairn here or in a folder above. Outside one, it uses the global tracker: the .cairn in the " +
		"folder named by the line \"tracker: <absolute path>\", between two \"---\" lines, in $" + configHomeEnv + "/" +
		store.UserConfigFile + ", else ~/" + configInHome + "/" + store.UserConfigFile + ". " + dirFlag +
		" <dir> runs as if started in <dir>, and never uses the global tracker.\n" +
		`Every command takes --json: success prints {"ok": true, "data": …}, plus "warnings" when there are any and ` +
		`"total" on ls and search; failure prints {"ok": false, "error": {"code": "…", "message": "…"}}.` + "\n" +
		"Writes need your name: --as <name>, or " + actorEnv + ". They also take --persona and --model.\n\n" +
		"Commands:" + indent + strings.Join(commandUsage, indent) + "\n\n" +
		"Rules:" + indent + strings.Join(rules, indent) + "\n"
	return output{helpJSON{Usage: commandUsage, Rules: rules}, text}, nil
}

// commandUsage is one usage line per command, in the order help prints them.
var commandUsage = []string{
	`init [--own-branch]`,
	`new "title" [--body text | --body-file <file>] [--tag t]... [--milestone m] [--due YYYY-MM-DD]`,
	`edit <id> [--title t] [--body text | --body-file <file>] [--status s] [--tag +t|-t]... [--milestone m] [--due YYYY-MM-DD]`,
	`rm <id>`,
	`show <id> [<comment> | [--retracted] [--branches] [--limit N]]`,
	`ls [--status s] [--closed] [--archived] [--owed] [--tag t]... [--milestone m] [--due-before YYYY-MM-DD] [--updated-since YYYY-MM-DD[THH:MM:SSZ]] [--branches] [--limit N | --all]`,
	`comment <id> --kind evidence|decision|result [--source s] ("text" | --body-file <file>)`,
	`retract <id> <comment> --reason "text" [--disproved-by <comment>]`,
	`purge <id> <comment>`,
	`tags`,
	`milestones`,
	`milestone new <id> "title" [--due YYYY-MM-DD]`,
	`milestone edit <id> [--title t] [--status s] [--due YYYY-MM-DD]`,
	`search <words>... [--archived] [--limit N | --all]`,
	`board [--html <file>]`,
	`version`,
	`help`,
}

// agentRules are the rules for using Cairn that docs/spec.md gives, word for word.
var agentRules = []string{
	"cairn new lists the existing issues nearest its title as warnings. If one is the same work, comment there and remove the new issue. Run cairn search first anyway: it also reads bodies.",
	"A title is at most 80 characters, starts with a verb and says the outcome in plain words. cairn new and cairn edit --title refuse a longer one, and one that holds an issue id or number (cairn:7f3k, #12).",
	"Give a text that holds quotes, backticks or a dollar sign with --body-file <file>, so the shell can't change it. \"-\" as the file is standard input. Start it with <<'EOF'; with <<EOF the shell still changes the text.",
	"Comment on an issue someone else owns rather than editing it: comments never conflict across branches.",
	"evidence needs --source, decision quotes the maintainer, result says what was done.",
	"To close an issue, add a result comment, then cairn edit <id> --status done.",
	"Retract a wrong comment instead of deleting it. purge removes a comment that must not stay: a pasted secret, or one that adds nothing. Git history still has it, so change the secret too.",
	"One deliverable per issue: a decision that adds another deliverable becomes a new issue that names its parent.",
	"When you stop before an issue is done and you did work on it, add an evidence comment that says what is done and what is left.",
	"To park an issue on purpose, add a result comment that names what brings it back, and leave it open.",
}
