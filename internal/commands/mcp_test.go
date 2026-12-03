package commands

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/kittest"
)

// mcpServers keeps servers in memory; a stdio server is ready when its
// program is "present".
type mcpServers struct {
	servers map[domain.MCPServerName]domain.MCPServer
	fail    error
}

func (m *mcpServers) Servers() ([]MCPEntry, error) {
	out := make([]MCPEntry, 0, len(m.servers))
	for _, name := range slices.Sorted(maps.Keys(m.servers)) {
		s := m.servers[name]
		st := MCPMissing
		switch {
		case !s.Enabled:
			st = MCPOff
		case s.Remote():
			st = MCPRemote
		case s.Command[0] == "present":
			st = MCPReady
		}
		out = append(out, MCPEntry{Name: name, Server: s, Status: st})
	}
	return out, nil
}

func (m *mcpServers) Add(name domain.MCPServerName, s domain.MCPServer) error {
	m.servers[name] = s
	return nil
}

func (m *mcpServers) Remove(name domain.MCPServerName) error {
	delete(m.servers, name)
	return nil
}

func (m *mcpServers) SetEnabled(name domain.MCPServerName, on bool) error {
	if m.fail != nil {
		return m.fail
	}
	s := m.servers[name]
	s.Enabled = on
	m.servers[name] = s
	return nil
}

func someServers() *mcpServers {
	return &mcpServers{servers: map[domain.MCPServerName]domain.MCPServer{
		"filesystem": {Command: []string{"present", "--root", "."}, Enabled: true},
		"github":     {Command: []string{"gh-mcp"}, Env: map[string]string{"GITHUB_TOKEN": "x"}, Enabled: true},
		"docs":       {URL: "https://mcp.example.com/sse", Enabled: true},
		"old":        {Command: []string{"present"}},
	}}
}

func mcpSet(t *testing.T, h MCPHost) *Set {
	t.Helper()
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSet(subset(cat, MCPName), MCP(h))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestParseMCPTarget(t *testing.T) {
	tests := []struct {
		in   string
		want domain.MCPServer
		err  error
	}{
		{"npx -y @mcp/fs .", domain.MCPServer{Command: []string{"npx", "-y", "@mcp/fs", "."}}, nil},
		{"TOKEN=abc A_2= gh-mcp --stdio", domain.MCPServer{Command: []string{"gh-mcp", "--stdio"}, Env: map[string]string{"TOKEN": "abc", "A_2": ""}}, nil},
		{"https://mcp.example.com/sse", domain.MCPServer{URL: "https://mcp.example.com/sse"}, nil},
		{"ftp://example.com", domain.MCPServer{URL: "ftp://example.com"}, domain.ErrMCPURL},
		{"TOKEN=abc", domain.MCPServer{Env: map[string]string{"TOKEN": "abc"}}, domain.ErrMCPTarget},
		{"", domain.MCPServer{}, domain.ErrMCPTarget},
	}
	for _, tt := range tests {
		got, err := ParseMCPTarget(tt.in)
		if !errors.Is(err, tt.err) {
			t.Errorf("%q: err %v, want %v", tt.in, err, tt.err)
		}
		tt.want.Enabled = true
		if !slices.Equal(got.Command, tt.want.Command) || got.URL != tt.want.URL || !maps.Equal(got.Env, tt.want.Env) || !got.Enabled {
			t.Errorf("%q: %+v, want %+v", tt.in, got, tt.want)
		}
	}
}

func TestMCPDirect(t *testing.T) {
	h := &mcpServers{servers: map[domain.MCPServerName]domain.MCPServer{}}
	s := mcpSet(t, h)
	tests := []struct {
		in   string
		tone kit.Tone
		text string
	}{
		{"/mcp add fs npx -y @mcp/fs .", kit.ToneSuccess, "fs · added and enabled"},
		{"/mcp add fs other", kit.ToneDanger, "a server is already called fs · remove it first"},
		{"/mcp add web https://mcp.example.com", kit.ToneSuccess, "web · added and enabled"},
		{"/mcp add bad ftp://x", kit.ToneDanger, domain.ErrMCPURL.Error()},
		{"/mcp add bad.name x", kit.ToneDanger, "names use letters"},
		{"/mcp add", kit.ToneDanger, "/mcp add needs a server name"},
		{"/mcp add solo", kit.ToneDanger, domain.ErrMCPTarget.Error()},
		{"/mcp disable fs", kit.ToneSuccess, "fs · disabled"},
		{"/mcp enable fs", kit.ToneSuccess, "fs · enabled"},
		{"/mcp enable fs now", kit.ToneDanger, "/mcp enable takes only a server name"},
		{"/mcp remove nope", kit.ToneDanger, "no server is called nope"},
		{"/mcp remove web", kit.ToneSuccess, "web · removed"},
	}
	for _, tt := range tests {
		n, ok := mustRun(t, s, tt.in).(Notice)
		if !ok || n.Tone != tt.tone || !strings.Contains(n.Text, tt.text) {
			t.Errorf("%s: %+v, want %q", tt.in, n, tt.text)
		}
	}
	if len(h.servers) != 1 || !h.servers["fs"].Enabled || !slices.Equal(h.servers["fs"].Command, []string{"npx", "-y", "@mcp/fs", "."}) {
		t.Fatalf("%+v", h.servers)
	}
	if _, err := s.Run(context.Background(), "/mcp restart fs"); !errors.Is(err, ErrBadChoice) {
		t.Fatalf("actions are a choice: %v", err)
	}
	spec, _ := s.Spec(MCPName)
	names := make([]string, 0, mcpActions.Len())
	for _, a := range mcpActions.All() {
		names = append(names, a.String())
	}
	if !slices.Equal(spec.Args[0].Choices, names) {
		t.Fatalf("catalogue choices %v drift from the actions %v", spec.Args[0].Choices, names)
	}
}

func openMCP(t *testing.T, h MCPHost) View {
	t.Helper()
	o, ok := mustRun(t, mcpSet(t, h), "/mcp").(Open)
	if !ok {
		t.Fatal("/mcp opens the list")
	}
	return o.View
}

func TestMCPView(t *testing.T) {
	h := someServers()
	v := openMCP(t, h)
	golden.Assert(t, "mcp_list", render(t, v))

	nav(v, NavSelect)
	if h.servers["docs"].Enabled || !strings.Contains(render(t, v), "docs · disabled") {
		t.Fatalf("enter disables:\n%s", render(t, v))
	}
	nav(v, NavSelect)
	if !h.servers["docs"].Enabled {
		t.Fatal("enter again enables")
	}
	nav(v, NavDown, NavErase)
	if _, ok := h.servers["filesystem"]; !ok || !strings.Contains(render(t, v), "backspace again to remove filesystem") {
		t.Fatalf("the first backspace only asks:\n%s", render(t, v))
	}
	nav(v, NavDown, NavErase)
	if !strings.Contains(render(t, v), "backspace again to remove github") {
		t.Fatal("moving disarms; backspace arms the new row")
	}
	nav(v, NavErase)
	if _, ok := h.servers["github"]; ok || !strings.Contains(render(t, v), "github · removed") {
		t.Fatalf("the second backspace removes:\n%s", render(t, v))
	}
	nav(v, NavDown, NavDown, NavDown)
	h.fail = errors.New("disk full")
	nav(v, NavSelect)
	if !strings.Contains(render(t, v), "disk full") {
		t.Fatal("a failed save says why")
	}
	if _, done := v.Nav(context.Background(), NavCancel); !done {
		t.Fatal("esc closes")
	}
}

func TestMCPViewEmpty(t *testing.T) {
	v := openMCP(t, &mcpServers{servers: map[domain.MCPServerName]domain.MCPServer{}})
	if !strings.Contains(render(t, v), "no servers yet") {
		t.Fatal(render(t, v))
	}
	if out, done := v.Nav(context.Background(), NavSelect); done || out != nil {
		t.Fatal("nothing to select")
	}
}

func TestMCPViewThemes(t *testing.T) {
	v := openMCP(t, someServers())
	seen := map[string]bool{}
	for _, th := range kittest.Themes {
		seen[strings.Join(v.Lines(kittest.New(t, th), 72), "\n")] = true
	}
	if len(seen) != len(kittest.Themes) {
		t.Fatal("each theme must paint the list its own way")
	}
}
