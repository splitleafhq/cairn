package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
)

func TestVersionJSON(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"version", "--json"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d", code)
	}
	var got struct {
		OK   bool              `json:"ok"`
		Data map[string]string `json:"data"`
	}
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || !got.OK || got.Data["version"] != version() {
		t.Fatalf("got %q (%v)", out.String(), err)
	}
}

// The version is the one Go records for the main module, so go install …@v0.1.0 reports v0.1.0 without -ldflags.
func TestVersionFromBuildInfo(t *testing.T) {
	want := "(devel)"
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" {
		want = bi.Main.Version
	}
	if got := version(); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestUnknownCommandIsUsageError(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"nope"}, &out, &errb); code != 2 {
		t.Fatalf("exit %d", code)
	}
	if errb.Len() == 0 {
		t.Fatal("no message on stderr")
	}
}

// The binary gives its commands the folder it starts in, the environment and standard input.
func TestRunPassesItsSurroundings(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("CAIRN_ACTOR", "test-agent")
	text := filepath.Join(dir, "text")
	if err := os.WriteFile(text, []byte("From standard input.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stdin, err := os.Open(text)
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	defer func(f *os.File) { os.Stdin = f }(os.Stdin)
	os.Stdin = stdin
	var out string
	for _, args := range [][]string{{"init"}, {"new", "Export the last row", "--body-file", "-", "--json"}} {
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr); code != 0 {
			t.Fatalf("%q: exit %d: %s", args, code, stderr.String())
		}
		out = stdout.String()
	}
	for _, want := range []string{`"by": "test-agent"`, `"body": "From standard input.\n"`} {
		if !strings.Contains(strings.ReplaceAll(out, `":"`, `": "`), want) {
			t.Errorf("new printed %s, want %s in it", out, want)
		}
	}
}

// In a folder reached through a link, the walk up goes through the folder's real parents, as it does with -C.
func TestStartsInTheRealFolder(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "code", "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "code", "pkg"), filepath.Join(root, "link")); err != nil {
		t.Skip("no links here:", err)
	}
	t.Setenv("XDG_CONFIG_HOME", root) // no global tracker
	t.Setenv("CAIRN_ACTOR", "test-agent")
	cairn := func(args ...string) string {
		t.Helper()
		var out, errb bytes.Buffer
		if code := run(args, &out, &errb); code != 0 {
			t.Fatalf("%q: exit %d: %s", args, code, errb.String())
		}
		return out.String()
	}
	t.Chdir(filepath.Join(root, "code"))
	cairn("init")
	id := strings.TrimSpace(cairn("new", "Export the last row"))
	t.Chdir(filepath.Join(root, "link"))
	if got := cairn("ls"); !strings.HasPrefix(got, id+"\t") {
		t.Errorf("ls through the link: %q, want issue %s", got, id)
	}
}
