package doctor

import (
	"context"
	"errors"
	"strings"
	"testing"

	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/registry"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

func fixed(r Result) func(context.Context) Result {
	return func(context.Context) Result { return r }
}

func text(t *testing.T) Text {
	t.Helper()
	tx, err := LoadText(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	return tx
}

func TestRunAndWrite(t *testing.T) {
	s := NewSuite()
	checks := []struct {
		name Name
		c    Check
	}{
		{"version", Check{Run: fixed(OK("v0.2.0 · up to date"))}},
		{"python", Check{Required: true, Run: fixed(OK("/home/u/.wandersim/python/venv/bin/python · Python 3.12.4 (private environment)"))}},
		{"wreq", Check{Required: true, Run: fixed(Fail("wreq is not importable · run wandersim setup"))}},
		{"obscura", Check{Run: fixed(Fail("not found"))}},
		{"api_key", Check{Run: fixed(Warn("not set"))}},
	}
	for _, c := range checks {
		if err := s.Register(c.name, c.c); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Register("wreq", Check{}); !errors.Is(err, registry.ErrDuplicate) {
		t.Fatalf("duplicate check: %v", err)
	}
	r := s.Run(context.Background())
	if r.Failed != 1 || len(r.Lines) != len(checks) {
		t.Fatalf("report = %+v", r)
	}
	if r.Lines[3].Result.Status != StatusWarn {
		t.Fatal("a failing optional check must be reported as a warning")
	}
	var b strings.Builder
	if err := r.Write(&b, text(t)); err != nil {
		t.Fatal(err)
	}
	golden.Assert(t, "doctor_report", b.String())
}

func TestAllPassSummary(t *testing.T) {
	s := NewSuite()
	_ = s.Register("state_dir", Check{Required: true, Run: fixed(OK("/state"))})
	var b strings.Builder
	r := s.Run(context.Background())
	if err := r.Write(&b, text(t)); err != nil || r.Failed != 0 {
		t.Fatal(err, r.Failed)
	}
	if !strings.HasSuffix(b.String(), text(t)[MsgSummaryOK]+"\n") {
		t.Fatalf("summary missing: %q", b.String())
	}
}

func TestCancelStopsRun(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	s := NewSuite()
	_ = s.Register("a", Check{Run: func(context.Context) Result { cancel(); return OK("") }})
	_ = s.Register("b", Check{Run: func(context.Context) Result { t.Fatal("ran after cancel"); return Result{} }})
	if r := s.Run(ctx); len(r.Lines) != 1 {
		t.Fatalf("lines = %d", len(r.Lines))
	}
}

func TestText(t *testing.T) {
	tx := text(t)
	for _, s := range domain.SetupStages() {
		if tx.Stage(s, "x") == "" {
			t.Errorf("no copy for setup stage %s", s)
		}
	}
	if tx.PythonHint("plan9", "3.12") != tx.Msg(msgHintPrefix+hintDefault, "3.12") {
		t.Error("an unknown OS must get the default hint")
	}
	for _, goos := range []string{hintWindows, hintDarwin, "linux"} {
		if h := tx.PythonHint(goos, "3.12"); !strings.Contains(h, "3.12") || strings.Contains(h, "%!") {
			t.Errorf("hint for %s = %q", goos, h)
		}
	}
	if tx.Label("nope") != "nope" || tx.HasLabel("nope") {
		t.Error("unlabelled checks print their name")
	}
}
