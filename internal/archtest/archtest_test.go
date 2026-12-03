package archtest

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.uber.org/goleak"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

// repoRoot is where go.mod lives, relative to this package.
const repoRoot = "../.."

// leakCheck is the call every tested package must make (AGENTS.md,
// "Resources").
const leakCheck = "goleak.VerifyTestMain("

// TestEveryTestedPackageChecksLeaks fails when a package has tests but
// no goleak TestMain, so a new package cannot skip leak checking.
func TestEveryTestedPackageChecksLeaks(t *testing.T) {
	tested := map[string]bool{}
	err := filepath.WalkDir(repoRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); path != repoRoot && (strings.HasPrefix(name, ".") || name == "testdata" || name == "sidecar") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		dir := filepath.Dir(path)
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		tested[dir] = tested[dir] || strings.Contains(string(src), leakCheck)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(tested) == 0 {
		t.Fatal("found no test files: wrong repo root?")
	}
	for dir, ok := range tested {
		if !ok {
			t.Errorf("%s has tests but no %s...) TestMain", dir, leakCheck)
		}
	}
}
