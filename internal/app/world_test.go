package app

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/bus"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/kittest"
)

// A live world follows the bus and lets go of it when closed.
func TestWorldFollowsTheBus(t *testing.T) {
	events := bus.New[domain.Event]()
	defer events.Close()
	h, err := newWorldHost(config.Defaults(), events)
	if err != nil {
		t.Fatal(err)
	}
	s, err := h.Live()
	if err != nil {
		t.Fatal(err)
	}
	events.Publish(domain.AgentStatusChanged{Meta: domain.Meta{Agent: mainAgent}, Status: domain.AgentWorking})
	now := time.Unix(0, 0)
	s.Tick(now)
	s.Tick(now.Add(time.Second))
	k := kittest.New(t, "mono")
	if out := ansi.Strip(strings.Join(s.Lines(k, 80, 0), "\n")); !strings.Contains(out, string(mainAgent)) {
		t.Fatalf("the world shows the main agent:\n%s", out)
	}
	s.Close()
	if n := events.Stats().Subscribers; n != 0 {
		t.Fatalf("%d subscribers after close", n)
	}
	d, err := h.Demo(h.limits().Default)
	if err != nil {
		t.Fatal(err)
	}
	d.Tick(now)
	if !d.Animating() {
		t.Fatal("the demo plays")
	}
	d.Close()
}
