package commands

import (
	"context"
	"slices"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/permission"
)

// PermissionsName is the /permissions command's name.
const PermissionsName Name = "permissions"

// ToolAccess is one tool's standing in the permission gate.
type ToolAccess struct {
	Name   domain.ToolName
	Effect domain.ToolEffect
	Rule   permission.Rule
	// Asks is whether the tool's effect is asked about by default.
	Asks bool
	// Granted is an "always" answer given in this session.
	Granted bool
}

// PermissionHost reads and changes the tools' rules.
type PermissionHost interface {
	Access() []ToolAccess
	// SetRule changes a tool's rule for every session and stores it.
	SetRule(name domain.ToolName, r permission.Rule) error
	// Revoke drops this session's "always" grant for a tool.
	Revoke(name domain.ToolName)
}

// Permissions opens a list of the tools and their rules, or sets one
// directly with "/permissions <rule> <tool>".
func Permissions(host PermissionHost) Command {
	return Func{N: PermissionsName, F: func(_ context.Context, spec Spec, inv Invocation) Outcome {
		rule, tool := inv.Arg(spec, "rule"), domain.ToolName(inv.Arg(spec, "tool"))
		if rule == "" {
			return Open{View: &permissionsView{host: host, spec: spec, list: list{n: len(host.Access())}}}
		}
		var r permission.Rule
		if err := r.UnmarshalText([]byte(rule)); err != nil {
			return Notice{Text: err.Error(), Tone: kit.ToneDanger}
		}
		if !slices.ContainsFunc(host.Access(), func(a ToolAccess) bool { return a.Name == tool }) {
			return Notice{Text: spec.Msg("unknown", tool), Tone: kit.ToneDanger}
		}
		if err := host.SetRule(tool, r); err != nil {
			return Notice{Text: err.Error(), Tone: kit.ToneDanger}
		}
		return Notice{Text: spec.Msg("saved", tool, spec.Msg("rule_"+r.String())), Tone: kit.ToneSuccess}
	}}
}

type permissionsView struct {
	host   PermissionHost
	spec   Spec
	list   list
	status string
	tone   kit.Tone
}

func (v *permissionsView) Type(string) {}

func (v *permissionsView) Nav(_ context.Context, n Nav) (Outcome, bool) {
	access := v.host.Access()
	switch n {
	case NavCancel:
		return None{}, true
	case NavUp, NavDown:
		v.list.move(n)
		v.status = ""
	case NavSelect:
		a := access[v.list.sel]
		rules := permission.Rules()
		next := rules[(slices.Index(rules, a.Rule)+1)%len(rules)]
		if err := v.host.SetRule(a.Name, next); err != nil {
			v.status, v.tone = err.Error(), kit.ToneDanger
			break
		}
		v.status, v.tone = v.spec.Msg("saved", a.Name, v.spec.Msg("rule_"+next.String())), kit.ToneSuccess
	case NavErase:
		if a := access[v.list.sel]; a.Granted {
			v.host.Revoke(a.Name)
			v.status, v.tone = v.spec.Msg("revoked", a.Name), kit.ToneMuted
		}
	}
	return nil, false
}

func (v *permissionsView) Lines(k *kit.Kit, width int) []string {
	access := v.host.Access()
	nameWidth := 0
	for _, a := range access {
		nameWidth = max(nameWidth, kit.Width(string(a.Name)))
	}
	out := []string{panelHead(k, v.spec, width)}
	for i, a := range access {
		cells := []string{pad(string(a.Name), nameWidth), pad(a.Effect.String(), effectWidth), v.state(a)}
		if a.Granted {
			cells = append(cells, k.Glyphs().Check+" "+v.spec.Msg("granted"))
		}
		out = append(out, k.Truncate(k.Row(strings.Join(cells, "  "), i == v.list.sel, width), width))
	}
	foot := k.Paint(kit.ToneMuted, "  "+v.spec.Msg("legend"))
	if v.status != "" {
		foot = k.Paint(v.tone, "  "+v.status)
	}
	return append(out, k.Truncate(foot, width))
}

// state names what happens to a call: a rule, or the effect's default.
func (v *permissionsView) state(a ToolAccess) string {
	switch {
	case a.Rule != permission.RuleDefault:
		return v.spec.Msg("rule_" + a.Rule.String())
	case a.Asks:
		return v.spec.Msg("asks")
	}
	return v.spec.Msg("auto")
}

// effectWidth fits the longest effect name, "write".
const effectWidth = 5
