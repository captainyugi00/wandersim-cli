package cdp

import (
	"bytes"
	"context"
	"os"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/adapters/obscura"
	"github.com/captainyugi00/wandersim-cli/internal/config"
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
	m := obscura.New(obscura.FromConfig(cfg, nil))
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
}
