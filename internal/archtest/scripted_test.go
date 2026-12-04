package archtest

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// scriptedHome is the one non-test file outside the scripted packages
// that may build scripted components: the composition root's per-mode
// backends (docs/adr/0009).
var scriptedHome = filepath.Join("internal", "app", "backends.go")

// scriptedUses are the ways into scripted behaviour: the mock adapter
// and the template planner.
var scriptedUses = []string{
	`wandersim-cli/internal/adapters/mock"`,
	"plan.NewScripted(",
	"plan.LoadScripts(",
}

// scriptedOwners are the packages that define those scripted pieces.
var scriptedOwners = []string{
	filepath.Join("internal", "adapters", "mock"),
	filepath.Join("internal", "swarm", "plan"),
}

// TestScriptedCodeIsWiredOnlyPerMode fails when production code outside
// the per-mode backends reaches the mock or the scripted planner, so
// nothing scripted can be wired into the wandersim mode by accident.
func TestScriptedCodeIsWiredOnlyPerMode(t *testing.T) {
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
		rel, err := filepath.Rel(repoRoot, path)
		if err != nil {
			return err
		}
		if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") || rel == scriptedHome {
			return nil
		}
		for _, owner := range scriptedOwners {
			if filepath.Dir(rel) == owner {
				return nil
			}
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, use := range scriptedUses {
			if strings.Contains(string(src), use) {
				t.Errorf("%s uses %s: scripted code is wired only in %s", rel, use, scriptedHome)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
