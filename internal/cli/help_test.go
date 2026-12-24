package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

var helpUsage = []string{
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

// helpRules are the rules that help gives: the list under "## Rules" in docs/spec.md, word for word.
func helpRules(t *testing.T) []string {
	t.Helper()
	spec, err := os.ReadFile(filepath.Join("..", "..", "docs", "spec.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, section, _ := strings.Cut(strings.ReplaceAll(string(spec), "\r\n", "\n"), "\n## Rules\n")
	section, _, _ = strings.Cut(section, "\n## ")
	_, list, _ := strings.Cut(section, "\n- ")
	return strings.Split(strings.TrimSpace(list), "\n- ")
}

// help is the only documentation an agent with just the binary has, so it gives every command's usage and the rules.
func TestHelpText(t *testing.T) {
	empty := &tracker{t: t, dir: t.TempDir(), now: t0, rnd: &seq{}}
	want := "Usage: cairn [-C <dir>] <command> [args]\n" +
		"Cairn uses the .cairn here or in a folder above. Outside one, it uses the global tracker: the .cairn in the " +
		"folder named by the line \"tracker: <absolute path>\", between two \"---\" lines, in " +
		"$XDG_CONFIG_HOME/cairn/config.yml, else ~/.config/cairn/config.yml. " +
		"-C <dir> runs as if started in <dir>, and never uses the global tracker.\n" +
		"Every command takes --json: success prints {\"ok\": true, \"data\": …}, plus \"warnings\" when there are any and " +
		"\"total\" on ls and search; failure prints {\"ok\": false, \"error\": {\"code\": \"…\", \"message\": \"…\"}}.\n" +
		"Writes need your name: --as <name>, or CAIRN_ACTOR. They also take --persona and --model.\n\n" +
		"Commands:\n  " + strings.Join(helpUsage, "\n  ") + "\n\n" +
		"Rules:\n  " + strings.Join(helpRules(t), "\n  ") + "\n"
	for _, args := range [][]string{{"help"}, {"--help"}, {"-h"}} {
		if code, out, errOut := empty.run(args...); code != 0 || out != want || errOut != "" {
			t.Fatalf("%q: exit %d, %q\ngot\n%s\nwant\n%s", args, code, errOut, out, want)
		}
	}
}

func TestHelpJSON(t *testing.T) {
	empty := &tracker{t: t, dir: t.TempDir(), now: t0, rnd: &seq{}}
	code, data, _ := empty.json("help")
	var got map[string][]string
	if err := json.Unmarshal(data, &got); code != 0 || err != nil {
		t.Fatalf("exit %d, %s, %v", code, data, err)
	}
	want := map[string][]string{"usage": helpUsage, "rules": helpRules(t)}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

// An agent's first guesses at help get it: help with any arguments, and --help or -h on any command, before "--".
func TestHelpAnywhere(t *testing.T) {
	empty := &tracker{t: t, dir: t.TempDir(), now: t0, rnd: &seq{}}
	_, want, _ := empty.run("help")
	for _, args := range [][]string{
		{"help", "new"},
		{"help", "--tag", "x"},
		{"new", "--help"},
		{"new", "title", "-h"},
		{"ls", "--status", "-h"},
		{"milestone", "new", "--help"},
		{"nosuch", "-h"},
	} {
		if code, out, errOut := empty.run(args...); code != 0 || out != want || errOut != "" {
			t.Errorf("%q: exit %d, stderr %q\ngot\n%s\nwant\n%s", args, code, errOut, out, want)
		}
	}

	_, wantData, _ := empty.json("help")
	if code, data, errOut := empty.json("new", "--help"); code != 0 || string(data) != string(wantData) || errOut != "" {
		t.Errorf("new --help --json: exit %d, stderr %q, data %s, want %s", code, errOut, data, wantData)
	}

	// After "--", -h is an argument like any other.
	if code, out, _ := empty.run("show", "--", "-h"); code == 0 || out != "" {
		t.Errorf("show -- -h: exit %d, out %q; want a failure, not help", code, out)
	}
}
