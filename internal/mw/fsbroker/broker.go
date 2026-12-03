// Package fsbroker is the only way agents touch files. It confines every
// path to the workspace with os.Root, deduplicates concurrent reads,
// serialises and atomically commits writes, rations disk and memory
// through the governor, checkpoints previous content and publishes a
// FileWritten event for every change.
package fsbroker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/governor"
)

// Errors.
var (
	ErrTooLarge = errors.New("fsbroker: file exceeds the read limit")
	ErrClosed   = errors.New("fsbroker: closed")
)

// Rationer is the slice of the governor the broker needs.
type Rationer interface {
	Acquire(ctx context.Context, c governor.Class, n int64) (governor.Release, error)
	Reserve(ctx context.Context, bytes int64) (governor.Release, error)
}

// Checkpointer saves a file's previous content before it changes, so
// edits can be rewound. existed is false when the write creates the file.
type Checkpointer interface {
	Save(ctx context.Context, path string, prev []byte, existed bool) error
}

// Publisher receives the broker's events.
type Publisher interface {
	Publish(e domain.Event) int
}

// Clock tells event time.
type Clock interface{ Now() time.Time }

// Options configures a Broker.
type Options struct {
	Root        string
	MaxReadSize int64
	LockStripes int
	Rationer    Rationer
	Checkpoint  Checkpointer // optional
	Events      Publisher    // optional
	Clock       Clock
}

// Broker mediates file access inside one workspace root.
type Broker struct {
	opts   Options
	root   *os.Root
	reads  singleflight.Group
	locks  []sync.Mutex
	bufs   sync.Pool
	closed atomic.Bool

	diskReads atomic.Uint64
	writes    atomic.Uint64
}

// File permissions for created files and directories.
const (
	filePerm = 0o644
	dirPerm  = 0o755
	tempTag  = ".wandersim-tmp-"
)

// Open roots a broker at opts.Root.
func Open(opts Options) (*Broker, error) {
	root, err := os.OpenRoot(opts.Root)
	if err != nil {
		return nil, fmt.Errorf("fsbroker: %w", err)
	}
	b := &Broker{opts: opts, root: root, locks: make([]sync.Mutex, max(opts.LockStripes, 1))}
	b.bufs.New = func() any { return new(bytes.Buffer) }
	return b, nil
}

// Close releases the root handle.
func (b *Broker) Close() error {
	if b.closed.Swap(true) {
		return nil
	}
	return b.root.Close()
}

// clean converts a slash or OS path relative to the root into the form
// os.Root expects. Escapes are rejected by os.Root itself.
func clean(rel string) string { return filepath.Clean(filepath.FromSlash(rel)) }

// Read returns the content of rel. Concurrent reads of the same path
// share one disk read; every caller receives its own copy.
func (b *Broker) Read(ctx context.Context, rel string) ([]byte, error) {
	if b.closed.Load() {
		return nil, ErrClosed
	}
	path := clean(rel)
	v, err, shared := b.reads.Do(path, func() (any, error) { return b.readDisk(ctx, path) })
	if err != nil {
		return nil, err
	}
	data, ok := v.([]byte)
	if !ok {
		return nil, fmt.Errorf("fsbroker: internal: unexpected %T", v)
	}
	if shared {
		return bytes.Clone(data), nil
	}
	return data, nil
}

func (b *Broker) readDisk(ctx context.Context, path string) ([]byte, error) {
	release, err := b.opts.Rationer.Acquire(ctx, governor.ClassFS, 1)
	if err != nil {
		return nil, err
	}
	defer release()
	f, err := b.root.Open(path)
	if err != nil {
		return nil, fmt.Errorf("fsbroker: %w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("fsbroker: %w", err)
	}
	if info.Size() > b.opts.MaxReadSize {
		return nil, fmt.Errorf("%w: %s is %d bytes (limit %d)", ErrTooLarge, path, info.Size(), b.opts.MaxReadSize)
	}
	unreserve, err := b.opts.Rationer.Reserve(ctx, info.Size())
	if err != nil {
		return nil, err
	}
	defer unreserve()
	buf, ok := b.bufs.Get().(*bytes.Buffer)
	if !ok {
		buf = new(bytes.Buffer)
	}
	defer func() { buf.Reset(); b.bufs.Put(buf) }()
	if _, err := buf.ReadFrom(io.LimitReader(f, b.opts.MaxReadSize+1)); err != nil {
		return nil, fmt.Errorf("fsbroker: %w", err)
	}
	b.diskReads.Add(1)
	return bytes.Clone(buf.Bytes()), nil
}

// Write atomically replaces rel with data on behalf of agent. Writes to
// the same path are serialised; readers never observe a partial file.
func (b *Broker) Write(ctx context.Context, agent domain.AgentID, rel string, data []byte) error {
	if b.closed.Load() {
		return ErrClosed
	}
	path := clean(rel)
	mu := b.lockFor(path)
	mu.Lock()
	defer mu.Unlock()

	release, err := b.opts.Rationer.Acquire(ctx, governor.ClassFS, 1)
	if err != nil {
		return err
	}
	defer release()

	existed, err := b.checkpoint(ctx, path)
	if err != nil {
		return err
	}
	if err := b.commit(path, data); err != nil {
		return err
	}
	b.writes.Add(1)
	if b.opts.Events != nil {
		b.opts.Events.Publish(domain.FileWritten{
			Meta: domain.Meta{At: b.opts.Clock.Now(), Agent: agent},
			Path: filepath.ToSlash(path), Bytes: len(data), Created: !existed,
		})
	}
	return nil
}

// Remove deletes rel on behalf of agent, checkpointing its content first
// so a rewind can bring it back. Removing a missing file does nothing.
func (b *Broker) Remove(ctx context.Context, agent domain.AgentID, rel string) error {
	if b.closed.Load() {
		return ErrClosed
	}
	path := clean(rel)
	mu := b.lockFor(path)
	mu.Lock()
	defer mu.Unlock()
	release, err := b.opts.Rationer.Acquire(ctx, governor.ClassFS, 1)
	if err != nil {
		return err
	}
	defer release()
	existed, err := b.checkpoint(ctx, path)
	if err != nil || !existed {
		return err
	}
	if err := b.root.Remove(path); err != nil {
		return fmt.Errorf("fsbroker: %w", err)
	}
	b.writes.Add(1)
	if b.opts.Events != nil {
		b.opts.Events.Publish(domain.FileRemoved{Meta: domain.Meta{At: b.opts.Clock.Now(), Agent: agent}, Path: filepath.ToSlash(path)})
	}
	return nil
}

// checkpoint saves path's current content, if a checkpointer is set,
// and reports whether the file exists. The caller holds path's lock.
func (b *Broker) checkpoint(ctx context.Context, path string) (bool, error) {
	prev, readErr := b.root.ReadFile(path)
	existed := readErr == nil
	if readErr != nil && !errors.Is(readErr, fs.ErrNotExist) {
		return false, fmt.Errorf("fsbroker: %w", readErr)
	}
	if b.opts.Checkpoint != nil {
		if err := b.opts.Checkpoint.Save(ctx, path, prev, existed); err != nil {
			return false, fmt.Errorf("fsbroker: checkpoint: %w", err)
		}
	}
	return existed, nil
}

// commit writes data to a temp file beside path, syncs it and renames it
// over path.
func (b *Broker) commit(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := b.root.MkdirAll(dir, dirPerm); err != nil {
		return fmt.Errorf("fsbroker: %w", err)
	}
	tmp := filepath.Join(dir, tempTag+filepath.Base(path))
	f, err := b.root.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, filePerm)
	if err != nil {
		return fmt.Errorf("fsbroker: %w", err)
	}
	_, werr := f.Write(data)
	serr := f.Sync()
	cerr := f.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		_ = b.root.Remove(tmp)
		return fmt.Errorf("fsbroker: %w", err)
	}
	if err := b.root.Rename(tmp, path); err != nil {
		_ = b.root.Remove(tmp)
		return fmt.Errorf("fsbroker: %w", err)
	}
	return nil
}

func (b *Broker) lockFor(path string) *sync.Mutex {
	h := fnv.New32a()
	_, _ = h.Write([]byte(path))
	return &b.locks[h.Sum32()%uint32(len(b.locks))] //nolint:gosec // len(locks) is a small positive config value
}

// FS returns the workspace as a read-only fs.FS, for listing and walking.
// File content should still be read with Read, which is rationed.
func (b *Broker) FS() fs.FS { return b.root.FS() }

// Stat describes rel.
func (b *Broker) Stat(rel string) (fs.FileInfo, error) {
	info, err := b.root.Stat(clean(rel))
	if err != nil {
		return nil, fmt.Errorf("fsbroker: %w", err)
	}
	return info, nil
}

// Stats counts what the broker did.
type Stats struct {
	DiskReads uint64
	Writes    uint64
}

// Stats reports lifetime counters.
func (b *Broker) Stats() Stats {
	return Stats{DiskReads: b.diskReads.Load(), Writes: b.writes.Load()}
}
