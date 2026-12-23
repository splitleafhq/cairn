//go:build !(darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd)

package store

import "os"

// flock does nothing: Go's standard library has no file lock here.
func flock(*os.File) error { return nil }
