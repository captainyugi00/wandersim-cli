package keystore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

const (
	saved   domain.APIKey = "ws_savedsecretkey0001"
	fromEnv domain.APIKey = "ws_envsecretkey0002"
	envVar                = "WANDERSIM_API_KEY"
)

func newStore(t *testing.T, env map[string]string) (*Store, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "state")
	return New(Options{Env: envVar, Dir: dir, File: "api_key", Prefix: "ws_", Getenv: func(k string) string { return env[k] }}), dir
}

func TestNoKey(t *testing.T) {
	s, _ := newStore(t, nil)
	if _, err := s.APIKey(context.Background()); !errors.Is(err, ports.ErrNoAPIKey) {
		t.Fatalf("err = %v, want ErrNoAPIKey", err)
	}
	if err := s.Forget(context.Background()); err != nil {
		t.Fatalf("forgetting nothing: %v", err)
	}
}

func TestSaveReadForget(t *testing.T) {
	ctx := context.Background()
	s, dir := newStore(t, nil)
	if err := s.Save(ctx, saved); err != nil {
		t.Fatal(err)
	}
	if k, err := s.APIKey(ctx); err != nil || k != saved {
		t.Fatalf("got %v %v", k, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "api_key"+tempSuffix)); !os.IsNotExist(err) {
		t.Fatalf("temporary file left behind: %v", err)
	}
	// A second save replaces the first.
	if err := s.Save(ctx, "ws_replacementkey0003"); err != nil {
		t.Fatal(err)
	}
	if k, _ := s.APIKey(ctx); k != "ws_replacementkey0003" {
		t.Fatalf("not replaced: %v", k)
	}
	if err := s.Forget(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.APIKey(ctx); !errors.Is(err, ports.ErrNoAPIKey) {
		t.Fatalf("after forget: %v", err)
	}
}

func TestEnvironmentWins(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t, map[string]string{envVar: "  " + fromEnv.Reveal() + "\n"})
	if err := s.Save(ctx, saved); err != nil {
		t.Fatal(err)
	}
	if k, err := s.APIKey(ctx); err != nil || k != fromEnv {
		t.Fatalf("got %v %v, want the environment's key", k, err)
	}
	if err := s.Forget(ctx); err != nil {
		t.Fatal(err)
	}
	if k, err := s.APIKey(ctx); err != nil || k != fromEnv {
		t.Fatalf("forget must leave the environment's key: %v %v", k, err)
	}
}

func TestSaveRefusesBadShapes(t *testing.T) {
	for _, k := range []domain.APIKey{"", "ws_", "sk_abcdef123456", "ws_has space", "ws_line\nbreak", "  "} {
		s, dir := newStore(t, nil)
		err := s.Save(context.Background(), k)
		if !errors.Is(err, ErrBadKey) {
			t.Errorf("%q: err = %v, want ErrBadKey", k.Reveal(), err)
		}
		if len(k) > len("ws_") && strings.Contains(err.Error(), k.Reveal()) {
			t.Errorf("the error quotes the key: %v", err)
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("%q: nothing may be written", k.Reveal())
		}
	}
}

func TestKeyFileIsPrivate(t *testing.T) {
	s, dir := newStore(t, nil)
	if err := s.Save(context.Background(), saved); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, "api_key"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if perm := info.Mode().Perm(); perm != filePerm {
			t.Fatalf("mode %o, want %o", perm, filePerm)
		}
		if perm := mustStat(t, dir).Mode().Perm(); perm != dirPerm {
			t.Fatalf("dir mode %o, want %o", perm, dirPerm)
		}
	}
}

func TestNestedKeyFile(t *testing.T) {
	dir := t.TempDir()
	s := New(Options{Env: envVar, Dir: dir, File: "keys/api_key", Prefix: "ws_", Getenv: func(string) string { return "" }})
	if err := s.Save(context.Background(), saved); err != nil {
		t.Fatal(err)
	}
	if k, err := s.APIKey(context.Background()); err != nil || k != saved {
		t.Fatalf("got %v %v", k, err)
	}
}

func mustStat(t *testing.T, path string) os.FileInfo {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info
}
