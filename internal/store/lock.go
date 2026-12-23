package store

import (
	"errors"
	"os"
	"path/filepath"
	"time"
)

// lockFile, in the tracker's folder, is the file whose lock Lock takes. Its name matches tempPattern, so the
// tracker's .gitignore already keeps it out of git. It stays after the lock is released, always empty.
const lockFile = ".cairn-tmp-lock"

// ErrLocked is Lock's error when another process still holds the lock after the wait.
var ErrLocked = errors.New("store: another process holds the write lock")

// Lock takes the tracker's write lock and returns the function that releases it. One process holds it at a time, and
// Lock waits its turn for at most wait. A writer holds it from before its first read to after its commit, so no other
// writer changes what it read or meets it in git; reading alone needs no lock. The system releases it when the process
// ends, however it ends. It is an advisory lock on lockFile: git run by hand, and a Cairn from before the lock, don't
// ask for it. On a system without flock, such as Windows, it does nothing.
func (s *Store) Lock(wait time.Duration) (unlock func(), err error) {
	path := filepath.Join(s.Dir, lockFile)
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, filePerm)
	if err != nil {
		return nil, err
	}
	locked := make(chan error, 1)
	go func() { locked <- flock(f) }()
	select {
	case err := <-locked:
		if err != nil {
			f.Close()
			return nil, fileError(path, err)
		}
		return func() { f.Close() }, nil
	case <-time.After(wait):
		go func() { // the lock can still come, and must not stay with a write that gave up
			<-locked
			f.Close()
		}()
		return nil, ErrLocked
	}
}
