package store

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"testing"
	"time"
)

// lockDirEnv, in the environment of TestLockEndsWithItsProcess's child, is the tracker it locks.
const lockDirEnv = "CAIRN_TEST_LOCK_DIR"

// The lock goes with the process that holds it, killed or not, so a writer that dies stops no other one.
func TestLockEndsWithItsProcess(t *testing.T) {
	if !Locks {
		t.Skip("no write lock on this system")
	}
	if dir := os.Getenv(lockDirEnv); dir != "" { // the child: takes the lock, says so, and waits to be killed
		unlock, err := (&Store{Dir: dir}).Lock(time.Minute)
		fmt.Println("lock:", err)
		time.Sleep(time.Minute)
		runtime.KeepAlive(unlock) // else the lock's file can be collected, and closed, before the kill
		return
	}
	s := &Store{Dir: t.TempDir()}
	child := exec.Command(os.Args[0], "-test.run=^TestLockEndsWithItsProcess$")
	child.Env = append(os.Environ(), lockDirEnv+"="+s.Dir)
	out, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer child.Wait()
	defer child.Process.Kill()
	if line, err := bufio.NewReader(out).ReadString('\n'); line != "lock: <nil>\n" {
		t.Fatalf("the child said %q, %v", line, err)
	}
	if _, err := s.Lock(time.Millisecond); !errors.Is(err, ErrLocked) {
		t.Fatalf("while the child holds it: %v, want ErrLocked", err)
	}
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	unlock, err := s.Lock(time.Minute)
	if err != nil {
		t.Fatalf("after the child was killed: %v", err)
	}
	unlock()
}
