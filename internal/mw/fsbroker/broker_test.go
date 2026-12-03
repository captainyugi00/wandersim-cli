package fsbroker

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/bus"
	"github.com/captainyugi00/wandersim-cli/internal/mw/governor"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

const testMaxRead = 1024

// slowRationer wraps the governor and makes FS acquisitions slow enough
// that concurrent reads overlap.
type slowRationer struct {
	*governor.Governor
	delay time.Duration
}

func (s slowRationer) Acquire(ctx context.Context, c governor.Class, n int64) (governor.Release, error) {
	time.Sleep(s.delay)
	return s.Governor.Acquire(ctx, c, n)
}

type recorder struct {
	mu    sync.Mutex
	saves []string
}

func (r *recorder) Save(_ context.Context, path string, prev []byte, existed bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.saves = append(r.saves, fmt.Sprintf("%s existed=%v prev=%q", filepath.ToSlash(path), existed, prev))
	return nil
}

type fixture struct {
	dir    string
	broker *Broker
	events *bus.Bus[domain.Event]
	cp     *recorder
}

func newFixture(t *testing.T, delay time.Duration) fixture {
	t.Helper()
	dir := t.TempDir()
	gov := governor.New(context.Background(), config.Runtime{
		Workers: 1, Queue: 1, WorkerIdle: config.Duration(time.Second),
		Slots:        config.Slots{CPU: 1, FS: 64, Net: 1, Model: 1},
		MemoryBudget: 1 * config.MiB,
	}, nil)
	t.Cleanup(gov.Close)
	events := bus.New[domain.Event]()
	t.Cleanup(events.Close)
	cp := &recorder{}
	b, err := Open(Options{
		Root: dir, MaxReadSize: testMaxRead, LockStripes: 8,
		Rationer: slowRationer{gov, delay}, Checkpoint: cp, Events: events, Clock: clock{},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	return fixture{dir: dir, broker: b, events: events, cp: cp}
}

type clock struct{}

func (clock) Now() time.Time { return time.Unix(0, 0) }

func write(t *testing.T, dir, rel, content string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReadAndWrite(t *testing.T) {
	f := newFixture(t, 0)
	ctx := context.Background()
	if err := f.broker.Write(ctx, "agent-1", "src/main.go", []byte("package main")); err != nil {
		t.Fatal(err)
	}
	got, err := f.broker.Read(ctx, "src/main.go")
	if err != nil || string(got) != "package main" {
		t.Fatalf("read = %q, %v", got, err)
	}
	info, err := f.broker.Stat("src/main.go")
	if err != nil || info.Size() != int64(len("package main")) {
		t.Fatalf("stat = %v, %v", info, err)
	}
}

func TestJailRejectsEscapes(t *testing.T) {
	f := newFixture(t, 0)
	outside := filepath.Join(filepath.Dir(f.dir), "outside.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(outside) })
	ctx := context.Background()
	for _, rel := range []string{"../outside.txt", "a/../../outside.txt", outside} {
		if _, err := f.broker.Read(ctx, rel); err == nil {
			t.Errorf("read %q escaped the root", rel)
		}
		if err := f.broker.Write(ctx, "a", rel, []byte("x")); err == nil {
			t.Errorf("write %q escaped the root", rel)
		}
	}
	if err := os.Symlink(outside, filepath.Join(f.dir, "link")); err == nil {
		if _, err := f.broker.Read(ctx, "link"); err == nil {
			t.Error("symlink escaped the root")
		}
	}
}

// Concurrent reads of one file must hit the disk once.
func TestConcurrentReadsShareOneDiskRead(t *testing.T) {
	f := newFixture(t, 20*time.Millisecond)
	write(t, f.dir, "big.txt", "hello")
	const readers = 50
	var wg sync.WaitGroup
	var bad atomic.Int32
	results := make([][]byte, readers)
	for i := range readers {
		wg.Go(func() {
			got, err := f.broker.Read(context.Background(), "big.txt")
			if err != nil || string(got) != "hello" {
				bad.Add(1)
			}
			results[i] = got
		})
	}
	wg.Wait()
	if bad.Load() != 0 {
		t.Fatal("a reader got wrong content")
	}
	if n := f.broker.Stats().DiskReads; n != 1 {
		t.Fatalf("disk reads = %d, want 1", n)
	}
	results[0][0] = 'X' // callers own their copies
	if string(results[1]) != "hello" {
		t.Fatal("readers share a buffer")
	}
}

func TestReadLimit(t *testing.T) {
	f := newFixture(t, 0)
	write(t, f.dir, "huge.bin", strings.Repeat("x", testMaxRead+1))
	if _, err := f.broker.Read(context.Background(), "huge.bin"); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v", err)
	}
}

func TestWriteIsAtomicAndCheckpointed(t *testing.T) {
	f := newFixture(t, 0)
	ctx := context.Background()
	sub, _ := f.events.Subscribe(8, nil)
	if err := f.broker.Write(ctx, "a1", "notes.md", []byte("v1")); err != nil {
		t.Fatal(err)
	}
	if err := f.broker.Write(ctx, "a1", "notes.md", []byte("v2")); err != nil {
		t.Fatal(err)
	}
	want := []string{`notes.md existed=false prev=""`, `notes.md existed=true prev="v1"`}
	if strings.Join(f.cp.saves, "|") != strings.Join(want, "|") {
		t.Fatalf("checkpoints = %v", f.cp.saves)
	}
	first, second := <-sub.C(), <-sub.C()
	fw1, ok1 := first.(domain.FileWritten)
	fw2, ok2 := second.(domain.FileWritten)
	if !ok1 || !ok2 || !fw1.Created || fw2.Created || fw2.Path != "notes.md" || fw2.Agent != "a1" {
		t.Fatalf("events = %+v %+v", first, second)
	}
	entries, _ := os.ReadDir(f.dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), tempTag) {
			t.Fatalf("temp file left behind: %s", e.Name())
		}
	}
}

// Many writers on one path: the file always holds one complete value.
func TestConcurrentWritesSerialise(t *testing.T) {
	f := newFixture(t, 0)
	const writers = 200
	var wg sync.WaitGroup
	for i := range writers {
		wg.Go(func() {
			payload := strings.Repeat(fmt.Sprintf("%03d", i), 50)
			if err := f.broker.Write(context.Background(), "w", "race.txt", []byte(payload)); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	got, err := os.ReadFile(filepath.Join(f.dir, "race.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 150 || strings.Count(string(got), string(got[:3])) != 50 {
		t.Fatalf("torn write: %q", got)
	}
	if f.broker.Stats().Writes != writers {
		t.Fatalf("writes = %d", f.broker.Stats().Writes)
	}
}

func TestClosed(t *testing.T) {
	f := newFixture(t, 0)
	_ = f.broker.Close()
	_ = f.broker.Close()
	if _, err := f.broker.Read(context.Background(), "x"); !errors.Is(err, ErrClosed) {
		t.Fatalf("err = %v", err)
	}
	if err := f.broker.Write(context.Background(), "a", "x", nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("err = %v", err)
	}
}

func BenchmarkRead(b *testing.B) {
	dir := b.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "f.txt"), []byte(strings.Repeat("x", 4096)), 0o644)
	gov := governor.New(context.Background(), config.Runtime{
		Workers: 1, Queue: 1, WorkerIdle: config.Duration(time.Second),
		Slots: config.Slots{CPU: 1, FS: 64, Net: 1, Model: 1}, MemoryBudget: config.MiB,
	}, nil)
	defer gov.Close()
	br, _ := Open(Options{Root: dir, MaxReadSize: config.MiB.Int64(), LockStripes: 8, Rationer: gov, Clock: clock{}})
	defer br.Close()
	b.ReportAllocs()
	for range b.N {
		_, _ = br.Read(context.Background(), "f.txt")
	}
}
