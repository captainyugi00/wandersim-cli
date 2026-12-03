// Package diskstore persists sessions as append-only JSON Lines files:
//
//	<dir>/<session-id>/meta.json        SessionMeta, rewritten atomically
//	<dir>/<session-id>/transcript.jsonl one domain.Message per line
//
// Every path goes through os.Root, so a crafted session ID cannot leave
// the sessions directory. A line cut short by a crash is ignored on load
// instead of making the session unreadable.
package diskstore

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// File names inside a session directory.
const (
	metaFile       = "meta.json"
	transcriptFile = "transcript.jsonl"
	tempSuffix     = ".tmp"
	dirPerm        = 0o700
	filePerm       = 0o600
)

// Errors.
var (
	ErrNotFound = errors.New("diskstore: session not found")
	ErrExists   = errors.New("diskstore: session already exists")
	ErrBadID    = errors.New("diskstore: invalid session id")
)

// Options configures a Store.
type Options struct {
	Dir           string
	Clock         ports.Clock
	PreviewLength int
}

// Store implements ports.SessionStore on the local disk.
type Store struct {
	opts Options
	root *os.Root
	// mu serialises writers. Sessions are appended a few times per turn,
	// so one lock costs nothing measurable and keeps meta consistent.
	mu sync.Mutex
}

var _ ports.SessionStore = (*Store)(nil)

// Open creates dir if needed and roots the store there.
func Open(opts Options) (*Store, error) {
	if err := os.MkdirAll(opts.Dir, dirPerm); err != nil {
		return nil, fmt.Errorf("diskstore: %w", err)
	}
	root, err := os.OpenRoot(opts.Dir)
	if err != nil {
		return nil, fmt.Errorf("diskstore: %w", err)
	}
	return &Store{opts: opts, root: root}, nil
}

// Close releases the directory handle.
func (s *Store) Close() error { return s.root.Close() }

// dir validates id and returns its directory name. IDs are single path
// elements; os.Root would reject escapes anyway, this gives a clear error.
func dir(id domain.SessionID) (string, error) {
	v := string(id)
	if v == "" || v == "." || v == ".." || strings.ContainsAny(v, `/\:`) {
		return "", fmt.Errorf("%w: %q", ErrBadID, v)
	}
	return v, nil
}

// Create starts a new, empty session.
func (s *Store) Create(_ context.Context, meta ports.SessionMeta) error {
	d, err := dir(meta.ID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.root.Mkdir(d, dirPerm); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("%w: %s", ErrExists, d)
		}
		return fmt.Errorf("diskstore: %w", err)
	}
	return s.writeMeta(d, meta)
}

// Append adds messages to the transcript and updates the metadata.
func (s *Store) Append(_ context.Context, id domain.SessionID, msgs ...domain.Message) error {
	if len(msgs) == 0 {
		return nil
	}
	d, err := dir(id)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	for _, m := range msgs {
		if err := enc.Encode(m); err != nil {
			return fmt.Errorf("diskstore: %w", err)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	meta, err := s.readMeta(d)
	if err != nil {
		return err
	}
	f, err := s.root.OpenFile(filepath.Join(d, transcriptFile), os.O_CREATE|os.O_WRONLY|os.O_APPEND, filePerm)
	if err != nil {
		return fmt.Errorf("diskstore: %w", err)
	}
	_, werr := f.Write(buf.Bytes())
	if err := errors.Join(werr, f.Close()); err != nil {
		return fmt.Errorf("diskstore: %w", err)
	}
	meta.Messages += len(msgs)
	meta.Updated = s.opts.Clock.Now()
	if meta.Preview == "" {
		meta.Preview = s.preview(msgs)
	}
	return s.writeMeta(d, meta)
}

// preview is the start of the first user prompt among msgs.
func (s *Store) preview(msgs []domain.Message) string {
	for _, m := range msgs {
		if m.Role == domain.RoleUser && m.Text != "" {
			text := strings.Join(strings.Fields(m.Text), " ")
			if r := []rune(text); len(r) > s.opts.PreviewLength {
				return string(r[:s.opts.PreviewLength])
			}
			return text
		}
	}
	return ""
}

// Load returns the metadata and full transcript of a session.
func (s *Store) Load(_ context.Context, id domain.SessionID) (ports.SessionMeta, []domain.Message, error) {
	d, err := dir(id)
	if err != nil {
		return ports.SessionMeta{}, nil, err
	}
	meta, err := s.readMeta(d)
	if err != nil {
		return ports.SessionMeta{}, nil, err
	}
	msgs, err := s.readTranscript(d)
	return meta, msgs, err
}

func (s *Store) readTranscript(d string) ([]domain.Message, error) {
	f, err := s.root.Open(filepath.Join(d, transcriptFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("diskstore: %w", err)
	}
	defer f.Close()
	r := bufio.NewReader(f)
	var msgs []domain.Message
	for {
		line, rerr := r.ReadBytes('\n')
		complete := rerr == nil
		if len(bytes.TrimSpace(line)) > 0 {
			var m domain.Message
			if err := json.Unmarshal(line, &m); err != nil {
				if !complete {
					break // torn final line from a crash: drop it
				}
				return nil, fmt.Errorf("diskstore: %s line %d: %w", d, len(msgs)+1, err)
			}
			msgs = append(msgs, m)
		}
		if rerr != nil {
			break
		}
	}
	return msgs, nil
}

// List returns every session, most recently updated first. Directories
// without readable metadata are skipped.
func (s *Store) List(_ context.Context) ([]ports.SessionMeta, error) {
	entries, err := fs.ReadDir(s.root.FS(), ".")
	if err != nil {
		return nil, fmt.Errorf("diskstore: %w", err)
	}
	out := make([]ports.SessionMeta, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if meta, err := s.readMeta(e.Name()); err == nil {
			out = append(out, meta)
		}
	}
	slices.SortFunc(out, func(a, b ports.SessionMeta) int { return b.Updated.Compare(a.Updated) })
	return out, nil
}

// Update changes a session's settings.
func (s *Store) Update(_ context.Context, id domain.SessionID, patch ports.MetaPatch) error {
	d, err := dir(id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	meta, err := s.readMeta(d)
	if err != nil {
		return err
	}
	meta = patch.Apply(meta)
	meta.Updated = s.opts.Clock.Now()
	return s.writeMeta(d, meta)
}

func (s *Store) readMeta(d string) (ports.SessionMeta, error) {
	raw, err := s.root.ReadFile(filepath.Join(d, metaFile))
	if errors.Is(err, fs.ErrNotExist) {
		return ports.SessionMeta{}, fmt.Errorf("%w: %s", ErrNotFound, d)
	}
	if err != nil {
		return ports.SessionMeta{}, fmt.Errorf("diskstore: %w", err)
	}
	var meta ports.SessionMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return ports.SessionMeta{}, fmt.Errorf("diskstore: %s: %w", d, err)
	}
	return meta, nil
}

// writeMeta replaces meta.json atomically.
func (s *Store) writeMeta(d string, meta ports.SessionMeta) error {
	raw, err := json.Marshal(meta)
	if err != nil {
		return fmt.Errorf("diskstore: %w", err)
	}
	final := filepath.Join(d, metaFile)
	tmp := final + tempSuffix
	if err := s.root.WriteFile(tmp, raw, filePerm); err != nil {
		return fmt.Errorf("diskstore: %w", err)
	}
	if err := s.root.Rename(tmp, final); err != nil {
		_ = s.root.Remove(tmp)
		return fmt.Errorf("diskstore: %w", err)
	}
	return nil
}
