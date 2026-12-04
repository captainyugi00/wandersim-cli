package commands

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

var epoch = time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

type past struct {
	list    []ports.SessionMeta
	current domain.SessionID
	resumed []domain.SessionID
}

func (p *past) Sessions(context.Context) ([]ports.SessionMeta, error) { return p.list, nil }
func (p *past) ID() domain.SessionID                                  { return p.current }
func (p *past) Now() time.Time                                        { return epoch }

func (p *past) Resume(_ context.Context, id domain.SessionID) ([]domain.Message, error) {
	if id == "broken" {
		return nil, errors.New("transcript unreadable")
	}
	p.resumed = append(p.resumed, id)
	return []domain.Message{{Role: domain.RoleUser, Text: "earlier"}}, nil
}

func sessionAt(id, name, preview string, ago time.Duration, n int) ports.SessionMeta {
	return ports.SessionMeta{ID: domain.SessionID(id), Name: name, Preview: preview, Model: "glm-5.3-abliterated", Updated: epoch.Add(-ago), Messages: n}
}

func resumeSet(t *testing.T, p *past, rows int) *Set {
	t.Helper()
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSet(subset(cat, ResumeName), Resume(p, rows))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func pastSessions() *past {
	return &past{current: "now", list: []ports.SessionMeta{
		sessionAt("old", "", "fix the flaky\nretry test", 50*time.Hour, 12),
		sessionAt("now", "", "", 0, 2),
		sessionAt("empty", "", "", time.Minute, 0),
		sessionAt("auth", "auth refactor", "move tokens to the store", 3*time.Hour, 40),
		sessionAt("broken", "", "", 10*time.Minute, 3),
	}}
}

func TestResumePicker(t *testing.T) {
	p := pastSessions()
	o, ok := mustRun(t, resumeSet(t, p, 12), "/resume").(Open)
	if !ok {
		t.Fatal("/resume opens a picker")
	}
	golden.Assert(t, "resume_picker", render(t, o.View))

	nav(o.View, NavDown, NavDown)
	out, done := o.View.Nav(context.Background(), NavSelect)
	b, ok := out.(Batch)
	if !done || !ok || len(p.resumed) != 1 || p.resumed[0] != "auth" {
		t.Fatalf("enter resumes the session under the cursor: %+v %v", out, p.resumed)
	}
	if r, ok := b[0].(Replay); !ok || len(r.Messages) != 1 {
		t.Fatalf("its transcript replays: %+v", b)
	}
}

func TestResumeEdges(t *testing.T) {
	p := pastSessions()
	s := resumeSet(t, p, 2)
	o := mustRun(t, s, "/resume").(Open)
	if out, _ := o.View.Nav(context.Background(), NavSelect); out != (None{}) {
		t.Fatalf("the current session stays: %+v", out)
	}
	if lines := render(t, o.View); len(splitLines(lines)) != 3 {
		t.Fatalf("rows caps the list:\n%s", lines)
	}
	o = mustRun(t, s, "/resume flaky").(Open)
	if out, _ := o.View.Nav(context.Background(), NavSelect); len(p.resumed) != 1 || p.resumed[0] != "old" {
		t.Fatalf("a query filters: %+v %v", out, p.resumed)
	}
	o = mustRun(t, s, "/resume").(Open)
	nav(o.View, NavDown)
	if n, ok := mustOutcome(t, o.View).(Notice); !ok || n.Tone != kit.ToneDanger {
		t.Fatalf("a failure is a notice: %+v", n)
	}
	lonely := &past{current: "now", list: []ports.SessionMeta{sessionAt("now", "", "", 0, 4), sessionAt("e", "", "", 0, 0)}}
	if n, ok := mustRun(t, resumeSet(t, lonely, 4), "/resume").(Notice); !ok || n.Tone != kit.ToneMuted {
		t.Fatal("nothing to resume says so")
	}
}

func TestResumePickerScrolls(t *testing.T) {
	p := pastSessions()
	o := mustRun(t, resumeSet(t, p, 2), "/resume").(Open)
	pg, ok := o.View.(Pager)
	sc, scrolls := o.View.(Scroller)
	if !ok || !scrolls {
		t.Fatal("a windowed picker pages and takes the wheel")
	}
	pg.Page(PageBottom)
	golden.Assert(t, "resume_picker_scrolled", render(t, o.View))
	pg.Page(PageTop)
	if !sc.Scroll(2) {
		t.Fatal("the wheel moves the cursor")
	}
	if out := mustOutcome(t, o.View); len(p.resumed) != 1 || p.resumed[0] != "auth" {
		t.Fatalf("the wheel's pick resumes: %+v %v", out, p.resumed)
	}
}

func mustOutcome(t *testing.T, v View) Outcome {
	t.Helper()
	out, done := v.Nav(context.Background(), NavSelect)
	if !done {
		t.Fatal("enter picks")
	}
	return out
}
