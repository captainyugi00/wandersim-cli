// Package golden compares rendered output with files in testdata/. Run
// `go test ./... -update` to rewrite them after an intended change, then
// review the diff.
package golden

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite golden files")

const (
	dir      = "testdata"
	ext      = ".golden"
	filePerm = 0o644
	dirPerm  = 0o755
)

// Assert compares got with testdata/<name>.golden, or rewrites the file
// when -update is set.
func Assert(t testing.TB, name, got string) {
	t.Helper()
	path := filepath.Join(dir, name+ext)
	if *update {
		if err := os.MkdirAll(dir, dirPerm); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), filePerm); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Fatalf("missing golden %s (run with -update): %v", path, err)
	}
	if w := strings.ReplaceAll(string(want), "\r\n", "\n"); w != got {
		t.Errorf("%s mismatch\n--- want\n%s\n--- got\n%s", path, w, got)
	}
}
