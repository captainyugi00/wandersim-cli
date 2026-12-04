package cdp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/adapters/obscura"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// integrationEnv opts in to driving a real obscura from PATH. It is off
// by default so tests never start a browser by surprise.
const integrationEnv = "WANDERSIM_OBSCURA_IT"

type managerSource struct{ m *obscura.Manager }

func (s managerSource) Acquire(ctx context.Context) (Endpoint, func(), error) {
	ep, release, err := s.m.Acquire(ctx)
	return Endpoint{URL: ep.URL(), Token: ep.Token, Generation: ep.Generation}, release, err
}

func TestAgainstObscura(t *testing.T) {
	if os.Getenv(integrationEnv) == "" {
		t.Skipf("set %s=1 with obscura on PATH to run against a real browser", integrationEnv)
	}
	cfg := config.Defaults().Browser
	m := obscura.New(obscura.FromConfig(cfg, "", nil))
	defer m.Close()
	if _, err := m.Locate(); err != nil {
		t.Skip(err)
	}
	b := New(managerSource{m}, Options{MaxMessage: 64 << 20, ConsoleBuffer: 16, NetworkBuffer: 16})
	defer b.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	tab, err := b.NewTab(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	v, err := b.Evaluate(ctx, tab.ID, "document.title = 'wandersim'; console.log('hi'); 6 * 7")
	if err != nil || string(v) != "42" {
		t.Fatalf("evaluate = %s, %v", v, err)
	}
	logged, err := b.Console(ctx, tab.ID)
	if err != nil || !slices.ContainsFunc(logged, func(e ports.ConsoleEntry) bool { return e.Text == "hi" }) {
		t.Fatalf("console = %+v, %v", logged, err)
	}
	var size struct{ W, H int }
	if v, err := b.Evaluate(ctx, tab.ID, "({w: innerWidth, h: innerHeight})"); err != nil || json.Unmarshal(v, &size) != nil {
		t.Fatalf("viewport = %s, %v", v, err)
	}

	page := "data:text/html,<title>form</title><input id=q autofocus>"
	got, err := b.Navigate(ctx, tab.ID, page)
	if err != nil || got.Title != "form" {
		t.Fatalf("navigate = %+v, %v", got, err)
	}
	if _, err := b.Evaluate(ctx, tab.ID, "document.getElementById('q').focus()"); err != nil {
		t.Fatal(err)
	}
	if err := b.Type(ctx, tab.ID, "obscura"); err != nil {
		t.Fatal(err)
	}
	if err := b.Key(ctx, tab.ID, "Enter"); err != nil {
		t.Fatal(err)
	}
	if v, err := b.Evaluate(ctx, tab.ID, "document.getElementById('q').value"); err != nil || string(v) != `"obscura"` {
		t.Fatalf("typed value = %s, %v", v, err)
	}
	center := ports.Point{X: float64(size.W) / 2, Y: float64(size.H) / 2}
	if err := b.Click(ctx, tab.ID, center); err != nil {
		t.Fatal(err)
	}
	if err := b.Scroll(ctx, tab.ID, center, ports.Point{Y: 100}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Evaluate(ctx, tab.ID, "throw new Error('boom')"); !errors.Is(err, ErrScript) {
		t.Fatalf("throw = %v, want ErrScript", err)
	}
	tabs, err := b.Tabs(ctx)
	if err != nil || !slices.ContainsFunc(tabs, func(x ports.Tab) bool { return x.ID == tab.ID }) {
		t.Fatalf("tabs = %+v, %v", tabs, err)
	}
	if _, err := b.Network(ctx, tab.ID); err != nil {
		t.Fatal(err)
	}

	png, err := b.Screenshot(ctx, tab.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(png, []byte("\x89PNG")) {
		t.Fatalf("screenshot is not a PNG: % x", png[:min(len(png), 8)])
	}
	if err := b.CloseTab(ctx, tab.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Evaluate(ctx, tab.ID, "1"); !errors.Is(err, ports.ErrNoTab) {
		t.Fatalf("evaluate on a closed tab = %v, want ErrNoTab", err)
	}
}
