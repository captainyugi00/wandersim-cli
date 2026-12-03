package session

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/bus"
	"github.com/captainyugi00/wandersim-cli/internal/mw/meter"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

// memStore is an in-memory SessionStore for tests.
type memStore struct {
	meta map[domain.SessionID]ports.SessionMeta
	msgs map[domain.SessionID][]domain.Message
}

func newMem() *memStore {
	return &memStore{meta: map[domain.SessionID]ports.SessionMeta{}, msgs: map[domain.SessionID][]domain.Message{}}
}

var errMissing = errors.New("missing")

func (m *memStore) Create(_ context.Context, meta ports.SessionMeta) error {
	m.meta[meta.ID] = meta
	return nil
}

func (m *memStore) Append(_ context.Context, id domain.SessionID, msgs ...domain.Message) error {
	m.msgs[id] = append(m.msgs[id], msgs...)
	return nil
}

func (m *memStore) Load(_ context.Context, id domain.SessionID) (ports.SessionMeta, []domain.Message, error) {
	meta, ok := m.meta[id]
	if !ok {
		return meta, nil, errMissing
	}
	return meta, m.msgs[id], nil
}

func (m *memStore) List(context.Context) ([]ports.SessionMeta, error) { return nil, nil }

func (m *memStore) Update(_ context.Context, id domain.SessionID, p ports.MetaPatch) error {
	m.meta[id] = p.Apply(m.meta[id])
	return nil
}

type fixedClock struct{}

func (fixedClock) Now() time.Time { return time.Unix(1, 0) }

type seqIDs struct{ n int }

func (s *seqIDs) NewID() string { s.n++; return string(rune('a' + s.n)) }

func deps(t *testing.T) (Deps, *bus.Bus[domain.Event]) {
	t.Helper()
	b := bus.New[domain.Event]()
	t.Cleanup(b.Close)
	return Deps{Store: newMem(), Meter: meter.New(), Events: b, Clock: fixedClock{}, IDs: &seqIDs{}}, b
}

var priced = domain.Model{ID: "m", Pricing: domain.Pricing{InputPerM: 1_000_000, OutputPerM: 2_000_000}}

func TestAppendMetersAndPublishes(t *testing.T) {
	d, b := deps(t)
	sub, _ := b.Subscribe(4, nil)
	s, err := Start(context.Background(), config.Defaults(), d, "m")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	msgs := []domain.Message{
		{Role: domain.RoleUser, Text: "hi"},
		{Role: domain.RoleAssistant, Text: "yo", Usage: domain.Usage{InputTokens: 10, OutputTokens: 5}},
	}
	if err := s.Append(context.Background(), "main", priced, msgs...); err != nil {
		t.Fatal(err)
	}
	snap := d.Meter.Snapshot()
	if snap.Usage.Total() != 15 || snap.Cost != 20 {
		t.Fatalf("meter = %+v", snap)
	}
	ev, ok := (<-sub.C()).(domain.UsageRecorded)
	if !ok || ev.Cost != 20 || ev.Session != s.ID() || ev.Agent != "main" {
		t.Fatalf("event = %+v", ev)
	}
	_, got, _ := s.Transcript(context.Background())
	if len(got) != 2 {
		t.Fatalf("transcript = %v", got)
	}
}

// Closing a session stops every goroutine it started.
func TestCloseStopsGoroutines(t *testing.T) {
	d, _ := deps(t)
	s, _ := Start(context.Background(), config.Defaults(), d, "m")
	for range 100 {
		if err := s.Go(func(ctx context.Context) { <-ctx.Done() }); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	s.Close()
	if err := s.Go(func(context.Context) {}); !errors.Is(err, ErrClosed) {
		t.Fatalf("err = %v", err)
	}
	if err := s.Append(context.Background(), "a", priced); !errors.Is(err, ErrClosed) {
		t.Fatalf("err = %v", err)
	}
}

func TestResume(t *testing.T) {
	d, _ := deps(t)
	s, _ := Start(context.Background(), config.Defaults(), d, "m")
	name := "named"
	_ = s.Update(context.Background(), ports.MetaPatch{Name: &name})
	s.Close()
	again, err := Resume(context.Background(), config.Defaults(), d, s.ID())
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	meta, _, _ := again.Transcript(context.Background())
	if meta.Name != "named" || again.Config().UI.Theme == "" {
		t.Fatalf("meta = %+v", meta)
	}
	if _, err := Resume(context.Background(), config.Defaults(), d, "nope"); !errors.Is(err, errMissing) {
		t.Fatalf("err = %v", err)
	}
}
