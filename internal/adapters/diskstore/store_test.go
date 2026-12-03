package diskstore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// stepClock advances one second per call.
type stepClock struct{ t time.Time }

func (c *stepClock) Now() time.Time { c.t = c.t.Add(time.Second); return c.t }

func open(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := Open(Options{Dir: dir, Clock: &stepClock{t: time.Unix(0, 0)}, PreviewLength: 10})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, dir
}

func user(text string) domain.Message {
	return domain.Message{ID: domain.MessageID(text), Role: domain.RoleUser, Text: text}
}

func TestRoundTrip(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	if err := s.Create(ctx, ports.SessionMeta{ID: "s1", Model: "m"}); err != nil {
		t.Fatal(err)
	}
	reply := domain.Message{ID: "r", Role: domain.RoleAssistant, Text: "hi", Usage: domain.Usage{OutputTokens: 3}}
	if err := s.Append(ctx, "s1", user("hello   world, a long prompt"), reply); err != nil {
		t.Fatal(err)
	}
	if err := s.Append(ctx, "s1"); err != nil {
		t.Fatal(err)
	}
	meta, msgs, err := s.Load(ctx, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if meta.Messages != 2 || meta.Preview != "hello worl" || meta.Updated.IsZero() {
		t.Fatalf("meta = %+v", meta)
	}
	if len(msgs) != 2 || msgs[1].Usage.OutputTokens != 3 || msgs[0].Role != domain.RoleUser {
		t.Fatalf("msgs = %+v", msgs)
	}
}

func TestCreateErrors(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	_ = s.Create(ctx, ports.SessionMeta{ID: "dup"})
	if err := s.Create(ctx, ports.SessionMeta{ID: "dup"}); !errors.Is(err, ErrExists) {
		t.Fatalf("err = %v", err)
	}
	for _, id := range []domain.SessionID{"", ".", "..", "../x", `a\b`, "c:"} {
		if err := s.Create(ctx, ports.SessionMeta{ID: id}); !errors.Is(err, ErrBadID) {
			t.Errorf("id %q: err = %v", id, err)
		}
	}
	if _, _, err := s.Load(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestListAndRename(t *testing.T) {
	s, dir := open(t)
	ctx := context.Background()
	for _, id := range []domain.SessionID{"a", "b"} {
		_ = s.Create(ctx, ports.SessionMeta{ID: id})
		_ = s.Append(ctx, id, user("x"))
	}
	name, model, effort := "refactor", domain.ModelID("m2"), domain.EffortHigh
	if err := s.Update(ctx, "a", ports.MetaPatch{Name: &name, Model: &model, Effort: &effort}); err != nil {
		t.Fatal(err)
	}
	_ = os.Mkdir(filepath.Join(dir, "junk"), 0o700) // no meta: skipped
	list, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != "a" || list[0].Name != "refactor" || list[0].Model != "m2" ||
		list[0].Effort == nil || *list[0].Effort != domain.EffortHigh || list[1].Effort != nil {
		t.Fatalf("list = %+v", list)
	}
}

// A crash mid-append leaves a torn last line; the session stays readable.
func TestTornLastLineIsDropped(t *testing.T) {
	s, dir := open(t)
	ctx := context.Background()
	_ = s.Create(ctx, ports.SessionMeta{ID: "c"})
	_ = s.Append(ctx, "c", user("ok"))
	f, _ := os.OpenFile(filepath.Join(dir, "c", transcriptFile), os.O_APPEND|os.O_WRONLY, 0o600)
	_, _ = f.WriteString(`{"id":"half","ro`)
	_ = f.Close()
	_, msgs, err := s.Load(ctx, "c")
	if err != nil || len(msgs) != 1 {
		t.Fatalf("msgs = %v, err = %v", msgs, err)
	}
}

func TestCorruptMiddleLineFails(t *testing.T) {
	s, dir := open(t)
	ctx := context.Background()
	_ = s.Create(ctx, ports.SessionMeta{ID: "d"})
	_ = os.WriteFile(filepath.Join(dir, "d", transcriptFile), []byte("garbage\n{}\n"), 0o600)
	if _, _, err := s.Load(ctx, "d"); err == nil {
		t.Fatal("corruption in the middle must be reported")
	}
}
