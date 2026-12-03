package app

import (
	"errors"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

func TestMCPHost(t *testing.T) {
	file := config.File{Path: filepath.Join(t.TempDir(), settingsFile)}
	h := &mcpHost{file: file, sources: []config.Source{file}, lookPath: func(p string) (string, error) {
		if p == "present" {
			return p, nil
		}
		return "", exec.ErrNotFound
	}}
	add := map[domain.MCPServerName]domain.MCPServer{
		"b-here": {Command: []string{"present", "--stdio"}, Enabled: true},
		"a-gone": {Command: []string{"absent"}, Enabled: true},
		"c-web":  {URL: "https://mcp.example.com", Enabled: true},
	}
	for name, s := range add {
		if err := h.Add(name, s); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.SetEnabled("c-web", false); err != nil {
		t.Fatal(err)
	}
	got, err := h.Servers()
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		name   domain.MCPServerName
		status commands.MCPStatus
	}{{"a-gone", commands.MCPMissing}, {"b-here", commands.MCPReady}, {"c-web", commands.MCPOff}}
	if len(got) != len(want) {
		t.Fatalf("%+v", got)
	}
	for i, w := range want {
		if got[i].Name != w.name || got[i].Status != w.status {
			t.Errorf("%d: %s %s, want %s %s", i, got[i].Name, got[i].Status, w.name, w.status)
		}
	}
	if err := h.SetEnabled("c-web", true); err != nil {
		t.Fatal(err)
	}
	if got, _ := h.Servers(); got[2].Status != commands.MCPRemote {
		t.Fatalf("an enabled url server is remote: %s", got[2].Status)
	}
	if err := h.Remove("a-gone"); err != nil {
		t.Fatal(err)
	}
	if got, _ := h.Servers(); len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	if err := h.Remove("a-gone"); !errors.Is(err, config.ErrNoSetting) {
		t.Fatalf("removing twice: %v", err)
	}
	if err := h.Add("bad", domain.MCPServer{URL: "ftp://x"}); err == nil {
		t.Fatal("an invalid server is not saved")
	}
}
