package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/teaexec"
)

// leakedSecret is the key the leak test signs in with. Only its last
// four characters may ever show.
const leakedSecret = "ws_neverprintthis0451"

// keylessShell is a shell on the default provider, wandersim, with no
// API key, whose API transport is api: nothing reaches the network.
func keylessShell(t *testing.T, d dirs, api ports.Transport) *shell {
	t.Helper()
	cfg := config.Defaults()
	cfg.UI.Animations = false
	t.Setenv(cfg.API.KeyEnv, "")
	sh, err := newShell(context.Background(), cfg, d)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sh.close)
	lazy := sh.rt.transport.(*lazyTransport)
	lazy.once.Do(func() { lazy.tr = api })
	return sh
}

// typeLine is the key presses that type s and press enter.
func typeLine(s string) []tea.Msg {
	var out []tea.Msg
	for _, ch := range s {
		out = append(out, tea.KeyPressMsg(tea.Key{Code: ch, Text: string(ch)}))
	}
	return append(out, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
}

// TestNoKeyRunsNothing types a chat prompt and an agentic one into a
// shell with no API key: each fails at once with the no-key card, no
// request is sent, no consent card comes up, no swarm starts, and
// nothing is written to the session. The startup banner, welcome and
// status bar say so first.
func TestNoKeyRunsNothing(t *testing.T) {
	api := &slowAPI{}
	sh := keylessShell(t, testDirs(t), api)
	m := sh.model
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 50})
	start := strings.Join(strings.Fields(ansi.Strip(m.View().Content)), " ")
	for _, want := range []string{"no API key · nothing runs · /login or set WANDERSIM_API_KEY", "prompts will not run", "no key"} {
		if !strings.Contains(start, want) {
			t.Fatalf("startup lacks %q:\n%s", want, ansi.Strip(m.View().Content))
		}
	}
	if strings.Contains(start, "MOCK") {
		t.Fatal("no mock marker: the mock is not answering")
	}
	r := teaexec.New(t, m, nil)
	for _, prompt := range []string{"hello there", "refactor the session"} {
		for _, msg := range typeLine(prompt) {
			r.Send(msg, nil)
		}
		s := ansi.Strip(m.View().Content)
		if strings.Count(s, "no API key set · nothing ran") == 0 || strings.Contains(s, "Run it as a swarm?") {
			t.Fatalf("%q: want the no-key card and no consent card:\n%s", prompt, s)
		}
	}
	if strings.Count(ansi.Strip(m.View().Content), "so this prompt did not run") != 2 {
		t.Fatalf("every turn gets the card:\n%s", ansi.Strip(m.View().Content))
	}
	if api.calls.Load() != 0 {
		t.Fatalf("%d requests sent without a key", api.calls.Load())
	}
	if runs := sh.rt.roster.Runs(); len(runs) != 0 {
		t.Fatalf("a swarm started without a key: %+v", runs)
	}
	sessions, err := sh.rt.store.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range sessions {
		if s.Messages != 0 {
			t.Fatalf("nothing is recorded for a turn that did not run: %+v", sessions)
		}
	}
}

// TestKeyNeverLeaks has a turn refused without a key, signs in through
// the wired shell, runs a turn on the API without a restart, has a key
// refused, and signs out, then searches the screen, every bus event,
// the journal and every file the CLI wrote for the key.
func TestKeyNeverLeaks(t *testing.T) {
	ctx := context.Background()
	d := testDirs(t)
	api := &slowAPI{}
	sh := keylessShell(t, d, api)
	cfg := sh.rt.cfg
	events, err := sh.rt.events.Subscribe(math.MaxInt16, nil)
	if err != nil {
		t.Fatal(err)
	}
	var errs []error
	sh.rt.modelsWith = func(ctx context.Context, src ports.KeySource) ([]domain.Model, error) {
		k, err := src.APIKey(ctx)
		if err != nil || k.Reveal() == leakedSecret {
			return sh.rt.models, err
		}
		e := &domain.APIError{Status: 401, Code: domain.APIInvalidKey, Message: "invalid api key"}
		errs = append(errs, e)
		return nil, e
	}
	m := sh.model
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	r := teaexec.New(t, m, nil)
	var seen strings.Builder
	look := func() { seen.WriteString(ansi.Strip(m.View().Content) + "\n") }
	do := func(msgs ...tea.Msg) {
		for _, msg := range msgs {
			r.Send(msg, nil)
			look()
		}
	}
	line := typeLine

	if !strings.Contains(ansi.Strip(m.View().Content), "/login") {
		t.Fatal("with no key, the shell points at /login")
	}
	// Before signing in the turn is refused and nothing is sent.
	do(line("hello there")...)
	if s := ansi.Strip(m.View().Content); !strings.Contains(s, "no API key set") || api.calls.Load() != 0 {
		t.Fatalf("without a key: the card, and %d requests:\n%s", api.calls.Load(), s)
	}
	do(line("/login")...)
	do(tea.PasteMsg{Content: leakedSecret}, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if s := ansi.Strip(m.View().Content); !strings.Contains(s, "signed in · ws_…0451") || strings.Contains(s, "nothing runs") {
		t.Fatalf("signed in, and the banner went:\n%s", s)
	}
	if k, err := sh.rt.keys.APIKey(ctx); err != nil || k.Reveal() != leakedSecret {
		t.Fatalf("saved %v %v", k, err)
	}
	// The next turn goes to the API in the same session: no restart.
	do(line("hello again")...)
	if s := ansi.Strip(m.View().Content); api.calls.Load() != 1 || !strings.Contains(s, "api") {
		t.Fatalf("after /login the turn runs on the API: %d requests\n%s", api.calls.Load(), s)
	}
	do(line("/login")...)
	do(tea.PasteMsg{Content: "ws_wrongkeyvalue7777"}, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if s := ansi.Strip(m.View().Content); !strings.Contains(s, "401 invalid_api_key") {
		t.Fatalf("a refused key gets the guidance card:\n%s", s)
	}
	if k, _ := sh.rt.keys.APIKey(ctx); k.Reveal() != leakedSecret {
		t.Fatal("a refused key must not replace the saved one")
	}
	// Before signing out, the key file is the one place the key is.
	files := filesWith(t, d, leakedSecret)
	if len(files) != 1 || filepath.Base(files[0]) != filepath.Base(cfg.Auth.KeyFile) {
		t.Fatalf("the key is written only to its key file: %v", files)
	}
	do(line("/logout")...)
	if s := ansi.Strip(m.View().Content); !strings.Contains(s, "signed out") {
		t.Fatalf("logout:\n%s", s)
	}

	if strings.Contains(seen.String(), "neverprintthis") {
		t.Fatal("the key reached the screen")
	}
	published := drainEvents(events.C())
	entries, _ := sh.rt.journal.Since(0, math.MaxInt32, nil)
	if len(published) == 0 || len(entries) == 0 {
		t.Fatal("the turn must have published events to search")
	}
	for _, e := range published {
		assertClean(t, "bus event", e)
	}
	for _, e := range entries {
		assertClean(t, "journal entry", e)
	}
	for _, e := range errs {
		assertClean(t, "error", e.Error())
	}
	if files := filesWith(t, d, "neverprintthis"); len(files) > 0 {
		t.Fatalf("the key is on disk after /logout: %v", files)
	}
}

// drainEvents takes every event already published.
func drainEvents(c <-chan domain.Event) []domain.Event {
	var out []domain.Event
	for {
		select {
		case e := <-c:
			out = append(out, e)
		default:
			return out
		}
	}
}

// assertClean fails if v shows the key in any print or JSON form.
func assertClean(t *testing.T, what string, v any) {
	t.Helper()
	raw, _ := json.Marshal(v)
	for _, s := range []string{fmt.Sprintf("%+v %#v", v, v), string(raw)} {
		if strings.Contains(s, "neverprintthis") {
			t.Fatalf("the key leaked into a %s: %s", what, s)
		}
	}
}

// filesWith lists the files under the state and workspace directories
// that contain s.
func filesWith(t *testing.T, d dirs, s string) []string {
	t.Helper()
	var out []string
	for _, root := range []string{d.State, d.Workspace} {
		err := filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() {
				return err
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if strings.Contains(string(b), s) {
				out = append(out, path)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}
