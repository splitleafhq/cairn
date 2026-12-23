package store

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestWriteFileAtomicReplaces(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.md")
	if err := WriteFileAtomic(p, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileAtomic(p, []byte("two"), 0o600); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if string(b) != "two" {
		t.Fatalf("got %q", b)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode().Perm())
	}
	assertOnly(t, dir, "a.md")
}

func TestWriteFileAtomicMissingFolder(t *testing.T) {
	dir := t.TempDir()
	if err := WriteFileAtomic(filepath.Join(dir, "missing", "a.md"), []byte("x"), 0o644); err == nil {
		t.Fatal("want an error")
	}
	assertOnly(t, dir)
}

func TestWriteFileAtomicIntoFolderPathFails(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileAtomic(sub, []byte("x"), 0o644); err == nil {
		t.Fatal("want an error when path is a folder")
	}
	assertOnly(t, dir, "sub")
}

// A write replaces the file and never writes into it, so a reader that has the old file open still reads all of it.
func TestWriteFileAtomicLeavesTheOldFileWhole(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("an open file can't be replaced")
	}
	p := filepath.Join(t.TempDir(), "a.md")
	if err := WriteFileAtomic(p, []byte("the old text"), 0o644); err != nil {
		t.Fatal(err)
	}
	old, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	if err := WriteFileAtomic(p, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(old); err != nil || string(got) != "the old text" {
		t.Errorf("a reader of the old file got %q, %v", got, err)
	}
}

func assertOnly(t *testing.T, dir string, names ...string) {
	t.Helper()
	es, _ := os.ReadDir(dir)
	var got []string
	for _, e := range es {
		got = append(got, e.Name())
	}
	if strings.Join(got, ",") != strings.Join(names, ",") {
		t.Fatalf("folder holds %v, want %v", got, names)
	}
}

// The temporary file goes in the folder that the rename puts path in. Through "link/..", that is the folder above the
// link's target, not the folder holding the link, which here is read-only so that a temporary file there fails.
func TestWriteFileAtomicLinkThenDotDot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links and read-only folders work differently")
	}
	if os.Getuid() == 0 {
		t.Skip("root writes to read-only folders")
	}
	dir := t.TempDir()
	target, from := filepath.Join(dir, "target"), filepath.Join(dir, "from")
	if err := os.MkdirAll(filepath.Join(target, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(from, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(target, "sub"), filepath.Join(from, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(from, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(from, 0o755) })
	sep := string(filepath.Separator)
	if err := WriteFileAtomic(from+sep+"link"+sep+".."+sep+"page.html", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(target, "page.html")); err != nil || string(b) != "x" {
		t.Fatalf("got %q, %v", b, err)
	}
	assertOnly(t, target, "page.html", "sub")
}
