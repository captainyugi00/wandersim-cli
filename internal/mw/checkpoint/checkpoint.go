// Package checkpoint keeps the content files had before agents changed
// them, per session, on disk, so /rewind can put them back. It is the
// file broker's Checkpointer.
package checkpoint

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// File permissions for checkpoint logs and their directory.
const (
	logPerm = 0o600
	dirPerm = 0o700
	// logExt names a session's checkpoint log.
	logExt = ".jsonl"
)

// ErrUnbound is returned when no session is bound.
var ErrUnbound = errors.New("checkpoint: no session is bound")

// Clock tells record time.
type Clock interface{ Now() time.Time }

// Record is a file's content just before one change.
type Record struct {
	At   time.Time `json:"at"`
	Path string    `json:"path"`
	// Existed is false when the change created the file.
	Existed bool   `json:"existed"`
	Prev    []byte `json:"prev,omitempty"`
}

// Store appends records to one log per session under its directory.
type Store struct {
	dir   string
	clock Clock

	mu      sync.Mutex
	session domain.SessionID
}

// New returns a store keeping logs under dir.
func New(dir string, clock Clock) *Store { return &Store{dir: dir, clock: clock} }

// Bind makes id the session later changes are recorded for.
func (s *Store) Bind(id domain.SessionID) {
	s.mu.Lock()
	s.session = id
	s.mu.Unlock()
}

func (s *Store) log() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.session == "" {
		return "", ErrUnbound
	}
	return string(s.session) + logExt, nil
}

// Save implements fsbroker.Checkpointer.
func (s *Store) Save(_ context.Context, path string, prev []byte, existed bool) error {
	name, err := s.log()
	if err != nil {
		return err
	}
	line, err := json.Marshal(Record{At: s.clock.Now(), Path: path, Existed: existed, Prev: prev})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, dirPerm); err != nil {
		return fmt.Errorf("checkpoint: %w", err)
	}
	root, err := os.OpenRoot(s.dir)
	if err != nil {
		return fmt.Errorf("checkpoint: %w", err)
	}
	defer func() { _ = root.Close() }()
	f, err := root.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_APPEND, logPerm)
	if err != nil {
		return fmt.Errorf("checkpoint: %w", err)
	}
	_, werr := f.Write(append(line, '\n'))
	return errors.Join(werr, f.Close())
}

// Since returns, for every file the bound session changed at or after t,
// its content just before the first of those changes, by path.
func (s *Store) Since(t time.Time) ([]Record, error) {
	name, err := s.log()
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(s.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("checkpoint: %w", err)
	}
	defer func() { _ = root.Close() }()
	f, err := root.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("checkpoint: %w", err)
	}
	defer func() { _ = f.Close() }()
	first := map[string]Record{}
	dec := json.NewDecoder(f)
	for {
		var r Record
		if err := dec.Decode(&r); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, fmt.Errorf("checkpoint: %s: %w", name, err)
		}
		if _, seen := first[r.Path]; !seen && !r.At.Before(t) {
			first[r.Path] = r
		}
	}
	out := make([]Record, 0, len(first))
	for _, r := range first {
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b Record) int { return strings.Compare(a.Path, b.Path) })
	return out, nil
}
