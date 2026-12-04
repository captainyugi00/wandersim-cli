package commands

import (
	"context"
	"slices"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/enum"
)

// MCPName is the /mcp command's name.
const MCPName Name = "mcp"

// MCPStatus is what the shell knows about a server without connecting.
type MCPStatus uint8

// Server statuses. Ready means a stdio server's program is on the PATH;
// a remote server is not contacted, so it stays unchecked.
const (
	MCPOff MCPStatus = iota
	MCPReady
	MCPMissing
	MCPRemote
)

var mcpStatuses = enum.New[MCPStatus]("mcp status", "off", "ready", "missing", "remote")

func (s MCPStatus) String() string { return mcpStatuses.Name(s) }

// MCPEntry is one configured server and its status.
type MCPEntry struct {
	Name   domain.MCPServerName
	Server domain.MCPServer
	Status MCPStatus
}

// MCPHost reads and changes the configured servers. Changes are saved to
// the settings file.
type MCPHost interface {
	// Servers lists the servers by name.
	Servers() ([]MCPEntry, error)
	Add(name domain.MCPServerName, s domain.MCPServer) error
	Remove(name domain.MCPServerName) error
	SetEnabled(name domain.MCPServerName, on bool) error
}

// mcpAction is /mcp's first argument.
type mcpAction uint8

const (
	mcpAdd mcpAction = iota
	mcpRemove
	mcpEnable
	mcpDisable
)

var mcpActions = enum.New[mcpAction]("mcp action", "add", "remove", "enable", "disable")

func (a mcpAction) String() string { return mcpActions.Name(a) }

// MCP opens a list of the configured MCP servers, or changes one with
// "/mcp add <name> [KEY=value...] <command...|url>", "/mcp remove <name>",
// "/mcp enable <name>" or "/mcp disable <name>".
func MCP(host MCPHost) Command {
	return Func{N: MCPName, F: func(_ context.Context, spec Spec, inv Invocation) Outcome {
		raw := inv.Arg(spec, "action")
		if raw == "" {
			v := &mcpView{host: host, spec: spec}
			if err := v.refresh(); err != nil {
				return Notice{Text: err.Error(), Tone: kit.ToneDanger}
			}
			return Open{View: v}
		}
		action, _ := mcpActions.Parse(raw) // validation checked the choice
		text, err := mcpRun(host, spec, action, domain.MCPServerName(inv.Arg(spec, "name")), inv.Arg(spec, "target"))
		if err != nil {
			return Notice{Text: err.Error(), Tone: kit.ToneDanger}
		}
		return Notice{Text: text, Tone: kit.ToneSuccess}
	}}
}

// mcpError is a refusal worded by the catalogue.
type mcpError string

func (e mcpError) Error() string { return string(e) }

// mcpRun applies a direct form and returns its confirmation.
func mcpRun(host MCPHost, spec Spec, action mcpAction, name domain.MCPServerName, target string) (string, error) {
	if name == "" {
		return "", mcpError(spec.Msg("need_name", action.String()))
	}
	if err := name.Validate(); err != nil {
		return "", err
	}
	if action != mcpAdd && target != "" {
		return "", mcpError(spec.Msg("extra", action.String()))
	}
	servers, err := host.Servers()
	if err != nil {
		return "", err
	}
	exists := slices.ContainsFunc(servers, func(e MCPEntry) bool { return e.Name == name })
	switch {
	case action == mcpAdd && exists:
		return "", mcpError(spec.Msg("exists", name))
	case action != mcpAdd && !exists:
		return "", mcpError(spec.Msg("unknown", name))
	}
	switch action {
	case mcpAdd:
		srv, err := ParseMCPTarget(target)
		if err != nil {
			return "", err
		}
		if err := host.Add(name, srv); err != nil {
			return "", err
		}
		return spec.Msg("added", name), nil
	case mcpRemove:
		if err := host.Remove(name); err != nil {
			return "", err
		}
		return spec.Msg("removed", name), nil
	case mcpEnable, mcpDisable:
		on := action == mcpEnable
		if err := host.SetEnabled(name, on); err != nil {
			return "", err
		}
		return toggled(spec, name, on), nil
	}
	return "", nil
}

// ParseMCPTarget reads "[KEY=value...] <command args...|url>": leading
// assignments become the server's environment, a lone http(s) URL makes
// a remote server, and anything else is the command line. The server
// starts enabled.
func ParseMCPTarget(target string) (domain.MCPServer, error) {
	words := strings.Fields(target)
	srv := domain.MCPServer{Enabled: true}
	for len(words) > 0 {
		k, v, ok := strings.Cut(words[0], "=")
		if !ok || !domain.IsEnvName(k) {
			break
		}
		if srv.Env == nil {
			srv.Env = map[string]string{}
		}
		srv.Env[k] = v
		words = words[1:]
	}
	if len(words) == 1 && strings.Contains(words[0], urlMark) {
		srv.URL = words[0]
	} else {
		srv.Command = words
	}
	return srv, srv.Validate()
}

// urlMark tells a URL from a program name.
const urlMark = "://"

// toggled confirms that a server was enabled or disabled.
func toggled(spec Spec, name domain.MCPServerName, on bool) string {
	if on {
		return spec.Msg("enabled", name)
	}
	return spec.Msg("disabled", name)
}

type mcpView struct {
	host    MCPHost
	spec    Spec
	servers []MCPEntry
	list    list
	// armed is the server a first backspace marked for removal.
	armed  domain.MCPServerName
	status string
	tone   kit.Tone
}

// refresh rereads the servers after a change, so Lines stays pure.
func (v *mcpView) refresh() error {
	servers, err := v.host.Servers()
	if err != nil {
		return err
	}
	v.servers, v.list.N = servers, len(servers)
	v.list.Sel = min(v.list.Sel, max(0, len(servers)-1))
	return nil
}

func (v *mcpView) Type(string) {}

func (v *mcpView) Nav(_ context.Context, n Nav) (Outcome, bool) {
	if n == NavCancel {
		return None{}, true
	}
	if len(v.servers) == 0 {
		return nil, false
	}
	e := v.servers[v.list.Sel]
	armed := v.armed
	v.armed, v.status = "", ""
	var err error
	switch n {
	case NavUp, NavDown:
		v.list.move(n)
	case NavSelect:
		on := !e.Server.Enabled
		if err = v.host.SetEnabled(e.Name, on); err == nil {
			v.status, v.tone = toggled(v.spec, e.Name, on), kit.ToneSuccess
		}
	case NavErase:
		if armed != e.Name {
			v.armed, v.status, v.tone = e.Name, v.spec.Msg("confirm", e.Name), kit.TonePrimary
			break
		}
		if err = v.host.Remove(e.Name); err == nil {
			v.status, v.tone = v.spec.Msg("removed", e.Name), kit.ToneMuted
		}
	case NavCancel:
	}
	if err == nil {
		err = v.refresh()
	}
	if err != nil {
		v.status, v.tone = err.Error(), kit.ToneDanger
	}
	return nil, false
}

func (v *mcpView) Lines(k *kit.Kit, width int) []string {
	out := []string{panelHead(k, v.spec, width)}
	if len(v.servers) == 0 {
		out = append(out, k.Paint(kit.ToneMuted, "  "+v.spec.Msg("empty")))
	}
	nameWidth, chipWidth := 0, 0
	for _, e := range v.servers {
		nameWidth = max(nameWidth, kit.Width(string(e.Name)))
		chipWidth = max(chipWidth, kit.Width(v.chipLabel(e.Status)))
	}
	for i, e := range v.servers {
		label, target := v.chipLabel(e.Status), v.target(e.Server)
		if i == v.list.Sel {
			line := strings.Join([]string{pad(string(e.Name), nameWidth), pad(" "+label, chipWidth+chipPad), target}, "  ")
			out = append(out, k.Truncate(k.Row(line, true, width), width))
			continue
		}
		variant := kit.Outline
		if e.Status == MCPReady {
			variant = kit.Filled
		}
		chip := k.Chip(label, variant) + strings.Repeat(" ", chipWidth-kit.Width(label))
		line := k.Paint(kit.ToneText, pad(string(e.Name), nameWidth)) + "  " + chip + "  " + k.Paint(kit.ToneMuted, target)
		out = append(out, k.Truncate(k.Row(line, false, width), width))
	}
	foot := k.Paint(kit.ToneMuted, "  "+v.spec.Msg("legend"))
	if v.status != "" {
		foot = k.Paint(v.tone, "  "+v.status)
	}
	return append(out, k.Truncate(foot, width))
}

// chipPad is the space a chip adds around its label.
const chipPad = 2

func (v *mcpView) chipLabel(s MCPStatus) string { return v.spec.Msg("status_" + s.String()) }

// target is how the server is reached, with a note of its environment.
func (v *mcpView) target(s domain.MCPServer) string {
	t := s.URL
	if !s.Remote() {
		t = strings.Join(s.Command, " ")
	}
	if len(s.Env) > 0 {
		t += "  " + v.spec.Msg("env", len(s.Env))
	}
	return t
}
