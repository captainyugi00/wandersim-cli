package manual

import (
	"strings"
	"testing"
	"testing/fstest"

	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/tools"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

// data builds the manual's input from the real catalogues and defaults.
func data(t *testing.T) Data {
	t.Helper()
	tc, err := tools.LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	cc, err := commands.LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	d := Data{Agent: "main", Config: config.Defaults()}
	for name, e := range tc {
		d.Tools = append(d.Tools, domain.ToolSpec{Name: name, Description: e.Description, Effect: e.Effect})
	}
	for name, e := range cc {
		spec := commands.Spec{Name: name, Entry: e}
		d.Commands = append(d.Commands, Command{Usage: spec.Usage(), Description: e.Description})
	}
	return d
}

// Every tool, command and limit in the manual comes from its input.
func TestManualIsGeneratedFromItsInput(t *testing.T) {
	m, err := Load(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	d := data(t)
	out, err := m.Render(d)
	if err != nil {
		t.Fatal(err)
	}
	want := make([]string, 0, len(d.Tools)+len(d.Commands))
	for _, tl := range d.Tools {
		want = append(want, "`"+string(tl.Name)+"` ("+tl.Effect.String()+"): "+tl.Description)
	}
	for _, c := range d.Commands {
		want = append(want, "`"+c.Usage+"`: "+c.Description)
	}
	c := d.Config
	want = append(want, "agent `main`", "cpu 8", c.Runtime.MemoryBudget.String(), c.Liveness.StaleAfter.String(),
		c.Tools.ShellTimeout.String(), "[write exec net]")
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("manual lacks %q", w)
		}
	}
	if strings.Contains(out, "<no value>") || strings.Contains(out, "{{") {
		t.Fatalf("unrendered template:\n%s", out)
	}

	d.Config.Runtime.Slots.CPU = 3
	if again, _ := m.Render(d); !strings.Contains(again, "cpu 3") {
		t.Fatal("limits must follow the config")
	}
}

// TestSpawnSection: an agent with the spawn tools is told what they do,
// when they pay off and the limits, from the config; it is never told it
// cannot start agents. One without them is told nothing about it.
func TestSpawnSection(t *testing.T) {
	m, err := Load(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	d := data(t)
	d.Spawn = true
	d.Config.Swarm.MaxRuns, d.Config.Swarm.MaxAgents, d.Config.API.MaxConcurrent = 3, 12, 5
	out, err := m.Render(d)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{
		"Other agents you can start", "`swarm`", "`agent`", "broad exploration", "small question",
		"at most 12", "At most 3 swarms", "5 model requests", "branch the user reviews", "may decline",
		"`list_agents`", "`send_message`", "`/workflows`",
	} {
		if !strings.Contains(out, w) {
			t.Errorf("manual lacks %q", w)
		}
	}
	if strings.Contains(strings.ToLower(out), "cannot start") || strings.Contains(strings.ToLower(out), "cannot spawn") {
		t.Error("the manual must never say the agent cannot start agents")
	}
	d.Spawn = false
	if out, _ = m.Render(d); strings.Contains(out, "Other agents you can start") {
		t.Error("an agent without the spawn tools is not told about them")
	}
}

func TestLoadErrors(t *testing.T) {
	if _, err := Load(fstest.MapFS{}); err == nil {
		t.Fatal("missing template must fail")
	}
	if _, err := Load(fstest.MapFS{File: {Data: []byte("{{.Nope")}}); err == nil {
		t.Fatal("bad template must fail")
	}
	m, err := Load(fstest.MapFS{File: {Data: []byte("{{.Nope}}")}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Render(Data{}); err == nil {
		t.Fatal("unknown field must fail")
	}
}
