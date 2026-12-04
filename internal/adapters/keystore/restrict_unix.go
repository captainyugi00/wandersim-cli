//go:build !windows

package keystore

import "os"

// restrict makes f readable and writable by its owner only. The file
// was created 0600, but chmod again in case it already existed wider.
func restrict(f *os.File, _ string) error { return f.Chmod(filePerm) }
