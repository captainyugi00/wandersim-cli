// Package keystore keeps the wandersim API key. The environment wins:
// when its variable is set, that is the key. Otherwise the key is the
// one /login saved to a file in the state directory, readable by the
// user only (0600 on Unix, an owner-only access list on Windows). Every
// path goes through os.Root, and no error, log or event ever carries the
// key itself.
package keystore

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// File modes and the temporary name a key is written under first.
const (
	dirPerm    = 0o700
	filePerm   = 0o600
	tempSuffix = ".tmp"
)

// ErrBadKey is returned by Save for anything shaped unlike a key. It
// never quotes the key.
var ErrBadKey = errors.New("keystore: not a wandersim API key")

// Options say where the key is kept.
type Options struct {
	// Env names the variable that holds the key.
	Env string
	// Dir holds the key file; File is its name inside Dir.
	Dir  string
	File string
	// Prefix starts every key.
	Prefix string
	// Getenv reads the environment; nil means os.Getenv.
	Getenv func(string) string
}

// Store implements ports.KeyStore.
type Store struct{ o Options }

var _ ports.KeyStore = (*Store)(nil)

// New returns a store. Nothing is read until a key is asked for, and
// it is read again on every call, so /login and /logout take effect at
// once.
func New(o Options) *Store {
	if o.Getenv == nil {
		o.Getenv = os.Getenv
	}
	o.File = filepath.FromSlash(o.File)
	return &Store{o: o}
}

// APIKey implements ports.KeySource: the environment's key, else the
// saved one, else ports.ErrNoAPIKey.
func (s *Store) APIKey(context.Context) (domain.APIKey, error) {
	if k := domain.APIKey(strings.TrimSpace(s.o.Getenv(s.o.Env))); !k.Empty() {
		return k, nil
	}
	root, err := os.OpenRoot(s.o.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return "", ports.ErrNoAPIKey
	}
	if err != nil {
		return "", fmt.Errorf("keystore: %w", err)
	}
	defer func() { _ = root.Close() }()
	raw, err := root.ReadFile(s.o.File)
	if errors.Is(err, fs.ErrNotExist) {
		return "", ports.ErrNoAPIKey
	}
	if err != nil {
		return "", fmt.Errorf("keystore: %w", err)
	}
	if k := domain.APIKey(strings.TrimSpace(string(raw))); !k.Empty() {
		return k, nil
	}
	return "", ports.ErrNoAPIKey
}

// Save implements ports.KeyStore. The file is created readable by the
// user only and replaced atomically.
func (s *Store) Save(_ context.Context, key domain.APIKey) error {
	if !key.Shaped(s.o.Prefix) {
		return fmt.Errorf("%w: it starts with %s", ErrBadKey, s.o.Prefix)
	}
	if err := os.MkdirAll(s.o.Dir, dirPerm); err != nil {
		return fmt.Errorf("keystore: %w", err)
	}
	root, err := os.OpenRoot(s.o.Dir)
	if err != nil {
		return fmt.Errorf("keystore: %w", err)
	}
	defer func() { _ = root.Close() }()
	if dir := filepath.Dir(s.o.File); dir != "." {
		if err := root.MkdirAll(dir, dirPerm); err != nil {
			return fmt.Errorf("keystore: %w", err)
		}
	}
	tmp := s.o.File + tempSuffix
	if err := s.write(root, tmp, key); err != nil {
		_ = root.Remove(tmp)
		return err
	}
	if err := root.Rename(tmp, s.o.File); err != nil {
		_ = root.Remove(tmp)
		return fmt.Errorf("keystore: %w", err)
	}
	return nil
}

// write creates name empty, locks it to the user, and only then writes
// the key, so the key is never readable by anyone else.
func (s *Store) write(root *os.Root, name string, key domain.APIKey) error {
	_ = root.Remove(name)
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, filePerm)
	if err != nil {
		return fmt.Errorf("keystore: %w", err)
	}
	if err := restrict(f, filepath.Join(s.o.Dir, name)); err != nil {
		_ = f.Close()
		return fmt.Errorf("keystore: %w", err)
	}
	if _, err := f.WriteString(key.Reveal() + "\n"); err != nil {
		_ = f.Close()
		return fmt.Errorf("keystore: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("keystore: %w", err)
	}
	return nil
}

// Forget implements ports.KeyStore: the saved key is removed. A key in
// the environment stays; the caller asks APIKey to find out.
func (s *Store) Forget(context.Context) error {
	root, err := os.OpenRoot(s.o.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("keystore: %w", err)
	}
	defer func() { _ = root.Close() }()
	if err := root.Remove(s.o.File); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("keystore: %w", err)
	}
	return nil
}
