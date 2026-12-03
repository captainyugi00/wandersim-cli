//go:build !linux

package obscura

import "os/exec"

// keepWithParent does nothing where the OS has no parent-death signal;
// Close stops obscura on every orderly exit, signals included.
func keepWithParent(*exec.Cmd) {}
