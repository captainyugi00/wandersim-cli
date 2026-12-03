package app

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/mw/checkpoint"
)

func TestRestoreFiles(t *testing.T) {
	ctx := context.Background()
	cfg := config.Defaults()
	rt, err := newStack(ctx, cfg, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer rt.close()
	work := t.TempDir()
	if err := os.WriteFile(filepath.Join(work, "kept.txt"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	cps := checkpoint.New(filepath.Join(t.TempDir(), checkpointDir), rt.clock)
	cps.Bind("s1")
	_, broker, err := newTools(cfg, rt, work, cps)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = broker.Close() }()

	since := rt.clock.Now()
	for path, data := range map[string]string{"kept.txt": "new", "sub/made.txt": "x"} {
		if err := broker.Write(ctx, mainAgent, path, []byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	rew := &rewinder{cps: cps, broker: broker, clock: rt.clock}
	files, err := rew.restore(ctx, since)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(files, []string{"kept.txt", "sub/made.txt"}) {
		t.Fatalf("restored %v", files)
	}
	if b, err := os.ReadFile(filepath.Join(work, "kept.txt")); err != nil || string(b) != "old" {
		t.Fatalf("an edited file gets its old content back: %q %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(work, "sub", "made.txt")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a created file is removed: %v", err)
	}
}
