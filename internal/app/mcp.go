package app

import (
	"cmp"
	"os/exec"
	"slices"

	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// mcpServersKey is the settings section /mcp writes; a server is the
// key under it named after the server.
const mcpServersKey = "mcp.servers."

// mcpHost is /mcp's host: it reads the servers from the same sources the
// shell started with and edits them in the settings file. Nothing here
// connects to a server: the status comes from the definition, and for a
// stdio server whether its program is on the PATH.
type mcpHost struct {
	file     config.File
	sources  []config.Source
	lookPath func(string) (string, error)
}

func newMCPHost(file config.File) *mcpHost {
	return &mcpHost{file: file, sources: []config.Source{file, config.Env{}}, lookPath: exec.LookPath}
}

// Servers implements commands.MCPHost.
func (h *mcpHost) Servers() ([]commands.MCPEntry, error) {
	cfg, err := config.Load(h.sources...)
	if err != nil {
		return nil, err
	}
	out := make([]commands.MCPEntry, 0, len(cfg.MCP.Servers))
	for name, srv := range cfg.MCP.Servers {
		out = append(out, commands.MCPEntry{Name: name, Server: srv, Status: h.status(srv)})
	}
	slices.SortFunc(out, func(a, b commands.MCPEntry) int { return cmp.Compare(a.Name, b.Name) })
	return out, nil
}

func (h *mcpHost) status(s domain.MCPServer) commands.MCPStatus {
	switch {
	case !s.Enabled:
		return commands.MCPOff
	case s.Remote():
		return commands.MCPRemote
	}
	if _, err := h.lookPath(s.Command[0]); err != nil {
		return commands.MCPMissing
	}
	return commands.MCPReady
}

// Add implements commands.MCPHost.
func (h *mcpHost) Add(name domain.MCPServerName, s domain.MCPServer) error {
	return h.file.Patch(mcpServersKey+string(name), s)
}

// Remove implements commands.MCPHost.
func (h *mcpHost) Remove(name domain.MCPServerName) error {
	return h.file.Unset(mcpServersKey + string(name))
}

// SetEnabled implements commands.MCPHost.
func (h *mcpHost) SetEnabled(name domain.MCPServerName, on bool) error {
	return h.file.Patch(mcpServersKey+string(name)+".enabled", on)
}
