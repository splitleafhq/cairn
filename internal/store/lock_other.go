//go:build !(darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd)

package store

import "os"

// Locks reports whether Lock locks on this system.
const Locks = false

// flock does nothing: Go's standard library has no flock here.
func flock(*os.File) error { return nil }
