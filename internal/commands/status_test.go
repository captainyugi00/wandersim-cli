package commands

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/kittest"
)

type settingsList []config.Traced

func (s settingsList) Settings() []config.Traced { return s }

func statusSettings() settingsList {
	return settingsList{
		{Key: "ui.theme", Value: `"forest"`, Origin: config.OriginEnv},
		{Key: "ui.fps", Value: "60", Origin: config.OriginUser, From: "/home/me/.wandersim/config.json"},
		{Key: "ui.animations", Value: "true", Origin: config.OriginDefault},
		{Key: "model.default", Value: `""`, Origin: config.OriginDefault},
		{Key: "tools.skip_dirs", Value: `[".git","node_modules","vendor"]`, Origin: config.OriginDefault},
		{Key: "mcp.servers.gh.env.GITHUB_TOKEN", Value: `"ghp_supersecretvalue"`, Origin: config.OriginUser, From: "/home/me/.wandersim/config.json"},
		{Key: "liveness.stale_after", Value: `"3m"`, Origin: config.OriginProject, From: ".wandersim/settings.json"},
	}
}

func openStatus(t *testing.T, host StatusHost, rows int) View {
	t.Helper()
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	secrets, err := LoadSecrets(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSet(subset(cat, StatusName), Status(host, secrets, Panel{Width: 72}))
	if err != nil {
		t.Fatal(err)
	}
	o, ok := mustRun(t, s, "/status").(Open)
	if !ok {
		t.Fatal("/status opens a view")
	}
	o.View.(Sizer).Resize(72, rows)
	return o.View
}

func renderAt(t *testing.T, v View, width int) string {
	t.Helper()
	return ansi.Strip(strings.Join(v.Lines(kittest.New(t, "mono"), width), "\n"))
}

func TestStatusWidths(t *testing.T) {
	v := openStatus(t, statusSettings(), 12)
	for _, w := range []int{72, 48, 30} {
		out := renderAt(t, v, w)
		golden.Assert(t, fmt.Sprintf("status_%d", w), out)
		for _, l := range strings.Split(out, "\n") {
			if ansi.StringWidth(l) > w {
				t.Fatalf("%d: line too wide: %q", w, l)
			}
		}
		if strings.Contains(out, "supersecret") {
			t.Fatal("secrets never show")
		}
	}
}

// gatedList is a status host that reports the account gate.
type gatedList struct {
	settingsList
	state *GateState
}

func (g gatedList) Gate() GateState { return *g.state }

// TestStatusShowsTheGate: /status shows the account gate's adaptive
// limit live, above the settings, and keeps its height.
func TestStatusShowsTheGate(t *testing.T) {
	state := &GateState{Limit: 4, Max: 8, InFlight: 3, Waiting: 2}
	v := openStatus(t, gatedList{statusSettings(), state}, 6)
	lines := strings.Split(renderAt(t, v, 72), "\n")
	if len(lines) != 6 || !strings.Contains(lines[1], "3 in flight · adaptive limit 4 of 8") || !strings.Contains(lines[1], "2 waiting") {
		t.Fatalf("gate line:\n%s", strings.Join(lines, "\n"))
	}
	state.Limit = 2
	if out := renderAt(t, v, 72); !strings.Contains(out, "limit 2 of 8") {
		t.Fatalf("the gate line is live:\n%s", out)
	}
}

func TestStatusScrollsAndFilters(t *testing.T) {
	many := make(settingsList, 0, 200)
	for i := range 200 {
		many = append(many, config.Traced{Key: fmt.Sprintf("ui.setting_%03d", i), Value: fmt.Sprint(i)})
	}
	v := openStatus(t, many, 8)
	if n := len(v.Lines(kittest.New(t, "mono"), 72)); n != 8 {
		t.Fatalf("a long list shows only the rows it has: %d lines", n)
	}
	v.(Pager).Page(PageBottom)
	if out := renderAt(t, v, 72); !strings.Contains(out, "setting_199") || strings.Contains(out, "setting_000") {
		t.Fatalf("end shows the last settings:\n%s", out)
	}
	ctx := context.Background()
	v.Nav(ctx, NavDown)
	if out := renderAt(t, v, 72); !strings.Contains(out, "1/200") {
		t.Fatalf("down wraps to the top:\n%s", out)
	}
	v.(Scroller).Scroll(3)
	if out := renderAt(t, v, 72); !strings.Contains(out, "4/200") {
		t.Fatalf("the wheel moves the selection:\n%s", out)
	}
	v.Type("_15")
	out := renderAt(t, v, 72)
	if !strings.Contains(out, "setting_150") || strings.Contains(out, "setting_001") || !strings.Contains(out, "1/10") {
		t.Fatalf("typing filters:\n%s", out)
	}
	v.Type("zzz")
	if out := renderAt(t, v, 72); !strings.Contains(out, "no setting matches") {
		t.Fatalf("an empty filter result says so:\n%s", out)
	}
	for range 6 {
		v.Nav(ctx, NavErase)
	}
	if out := renderAt(t, v, 72); !strings.Contains(out, "/200") {
		t.Fatalf("erasing restores the list:\n%s", out)
	}
	if _, done := v.Nav(ctx, NavSelect); done {
		t.Fatal("enter does not close a read-only list")
	}
	if _, done := v.Nav(ctx, NavCancel); !done {
		t.Fatal("esc closes it")
	}
}

func TestSecretsHide(t *testing.T) {
	s, err := LoadSecrets(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]bool{
		"mcp.servers.gh.env.TOKEN": true,
		"mcp.servers.gh.command":   false,
		"api.key_env":              false,
		"ui.theme":                 false,
	} {
		if s.Hides(key) != want {
			t.Errorf("Hides(%s) = %v", key, !want)
		}
	}
}
