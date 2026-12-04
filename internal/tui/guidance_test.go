package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

// failingModel is a shell whose turns fail with err.
func failingModel(t *testing.T, err error) *Model {
	t.Helper()
	m := testModel(t, &script{chunks: []domain.Chunk{domain.TextDelta{Text: "Let me"}}, err: err})
	m.opts.Links = config.Defaults().Auth.Links
	return m
}

func TestAPIErrorCards(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{
			"guidance_invalid_key", &domain.APIError{Status: 401, Code: domain.APIInvalidKey, Message: "invalid api key"},
			"wandersim.lol/dashboard",
		},
		{
			"guidance_insufficient_balance", &domain.APIError{Status: 402, Code: domain.APIInsufficientBalance, Message: "top up"},
			"wandersim.lol/dashboard/billing",
		},
		// Retryable codes reach the shell only after resilience gave up,
		// wrapped in its error.
		{"guidance_too_many_requests", fmt.Errorf("gave up after 3 attempts: %w",
			&domain.APIError{Status: 429, Code: domain.APITooManyRequests, Message: "slow down"}), "8 requests at once"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := failingModel(t, tt.err)
			submit(m, "hi")
			s := screen(m)
			golden.Assert(t, tt.name, s)
			if !strings.Contains(strings.Join(strings.Fields(s), " "), tt.want) {
				t.Fatalf("card lacks %q:\n%s", tt.want, s)
			}
		})
	}
}

// TestEveryCodeHasGuidance checks each code gets its own wording, with
// every template filled.
func TestEveryCodeHasGuidance(t *testing.T) {
	m := failingModel(t, nil)
	seen := map[string]domain.APIErrorCode{}
	for c := domain.APIUnknown; c.Valid(); c++ {
		card, ok := m.guidance(&domain.APIError{Status: 400, Code: c, Message: "the model's words"})
		if !ok || card.Body == "" || strings.Contains(card.Body+card.Title, "%!") {
			t.Fatalf("%s: %+v", c, card)
		}
		if prev, dup := seen[card.Body]; dup {
			t.Fatalf("%s and %s share guidance", prev, c)
		}
		seen[card.Body] = c
	}
	if card, _ := m.guidance(&domain.APIError{Status: 500, Code: domain.APIModelError, Message: "context too long"}); !strings.Contains(card.Body, "context too long") {
		t.Fatal("a model error passes the model's message through")
	}
	if _, ok := m.guidance(errors.New("connection reset")); ok {
		t.Fatal("only API errors get a card")
	}
}

func TestNoKeyBannerAndWelcome(t *testing.T) {
	m := testModel(t, nil)
	info := m.info
	info.NoKey = true
	m.Update(InfoMsg(info))
	lines := strings.Split(screen(m), "\n")
	golden.Assert(t, "no_key_banner", strings.Join(lines[len(lines)-3:], "\n"))

	fresh := New(Options{
		Kit: m.opts.Kit, UI: m.opts.UI, Keys: m.opts.Keys, Text: m.opts.Text, KeyEnv: m.opts.KeyEnv,
		Links: config.Defaults().Auth.Links, Info: func() Info { return info },
	})
	fresh.Update(tea.WindowSizeMsg{Width: testWidth, Height: testHeight})
	welcome := strings.Join(strings.Fields(screen(fresh)), " ")
	for _, want := range []string{"prompts will not run", "/login signs in", "WANDERSIM_API_KEY", "wandersim.lol"} {
		if !strings.Contains(welcome, want) {
			t.Fatalf("the welcome says nothing runs and points at /login (%q):\n%s", want, screen(fresh))
		}
	}
	info.NoKey, info.Key = false, "ws_live_0123456789abcd"
	m.Update(InfoMsg(info))
	if s := screen(m); strings.Contains(s, "no API key") || strings.Contains(s, "no key") {
		t.Fatalf("the banner and the status warning go once a key is set:\n%s", s)
	}
}

// TestNoKeyCard: a turn refused for want of a key gets the error card,
// naming /login, the key variable and the sign-up page.
func TestNoKeyCard(t *testing.T) {
	m := failingModel(t, fmt.Errorf("turn: %w", ports.ErrNoAPIKey))
	m.opts.KeyEnv = "WANDERSIM_API_KEY"
	submit(m, "hi")
	s := screen(m)
	golden.Assert(t, "guidance_no_key", s)
	flat := strings.Join(strings.Fields(s), " ")
	for _, want := range []string{"no API key set", "/login", "WANDERSIM_API_KEY", config.Defaults().Auth.Links.SignUp} {
		if !strings.Contains(flat, want) {
			t.Fatalf("card lacks %q:\n%s", want, s)
		}
	}
}

// TestMockMarker: while the scripted mock answers, the header and the
// status bar say MOCK, so its answers never pass for real ones.
func TestMockMarker(t *testing.T) {
	m := testModel(t, nil)
	info := m.info
	info.Backend = BackendMock
	m.Update(InfoMsg(info))
	lines := strings.Split(screen(m), "\n")
	golden.Assert(t, "mock_marker", lines[0]+"\n"+lines[len(lines)-1])
	if !strings.Contains(lines[0], "MOCK") || !strings.Contains(lines[len(lines)-1], "MOCK") {
		t.Fatalf("the header and the status bar mark the mock:\n%s", strings.Join(lines, "\n"))
	}
	info.Backend = BackendAPI
	m.Update(InfoMsg(info))
	if strings.Contains(screen(m), "MOCK") {
		t.Fatal("no marker while the API answers")
	}
}

// entryView records what is typed or pasted into it.
type entryView struct{ got string }

func (v *entryView) Lines(*kit.Kit, int) []string { return []string{"entry"} }
func (v *entryView) Type(s string)                { v.got += s }
func (v *entryView) Nav(context.Context, commands.Nav) (commands.Outcome, bool) {
	return nil, false
}

func TestTasksFailuresAndPastes(t *testing.T) {
	view := &entryView{}
	apiErr := &domain.APIError{Status: 403, Code: domain.APIAccountSuspended, Message: "suspended"}
	cat := commands.Catalogue{"probe": {Description: "probe"}, "fail": {Description: "fail"}}
	set, err := commands.NewSet(cat,
		commands.Func{N: "probe", F: func(context.Context, commands.Spec, commands.Invocation) commands.Outcome {
			return commands.Batch{commands.Open{View: view}, commands.Task{Run: func(context.Context) commands.Outcome {
				return commands.Notice{Text: "task finished"}
			}}}
		}},
		commands.Func{N: "fail", F: func(context.Context, commands.Spec, commands.Invocation) commands.Outcome {
			return commands.Failure{Err: apiErr}
		}},
	)
	if err != nil {
		t.Fatal(err)
	}
	m := testModel(t, nil)
	m.opts.Commands, m.opts.Links = set, config.Defaults().Auth.Links
	submit(m, "/probe")
	if !strings.Contains(screen(m), "task finished") {
		t.Fatalf("a task's outcome is applied:\n%s", screen(m))
	}
	m.Update(tea.PasteMsg{Content: "ws_pasted"})
	if view.got != "ws_pasted" || strings.Contains(m.editor.Value(), "ws_pasted") {
		t.Fatalf("a paste goes to the open view, not the prompt: %q %q", view.got, m.editor.Value())
	}
	press(m, "ctrl+c")
	m.panel = nil
	submit(m, "/fail")
	if s := strings.Join(strings.Fields(screen(m)), " "); !strings.Contains(s, "403 account_suspended") || !strings.Contains(s, "wandersim.lol/support") {
		t.Fatalf("a failure gets the card:\n%s", screen(m))
	}
}
