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
	// PerSite tools ask per site instead; see SiteAccess.
	PerSite bool
}

// SiteAccess is a site's rule for the browser tools.
type SiteAccess struct {
	Site string
	Rule permission.Rule
}

// PermissionHost reads and changes the tools' rules.
type PermissionHost interface {
	Access() []ToolAccess
	// SetRule changes a tool's rule for every session and stores it.
	SetRule(name domain.ToolName, r permission.Rule) error
	// Revoke drops this session's "always" grant for a tool.
	Revoke(name domain.ToolName)
	// Sites lists the sites with a rule; SetSite changes one for every
	// session and stores it.
	Sites() []SiteAccess
	SetSite(site string, r permission.Rule) error
}

// Permissions opens a list of the tools, sites and their rules, or sets
// one directly with "/permissions <rule> <tool>" or
// "/permissions <rule> site:<host>".
func Permissions(host PermissionHost) Command {
	return Func{N: PermissionsName, F: func(_ context.Context, spec Spec, inv Invocation) Outcome {
		rule, tool := inv.Arg(spec, "rule"), domain.ToolName(inv.Arg(spec, "tool"))
		if rule == "" {
			v := &permissionsView{host: host, spec: spec}
			v.list.n = v.rows()
			return Open{View: v}
		}
		var r permission.Rule
		if err := r.UnmarshalText([]byte(rule)); err != nil {
			return Notice{Text: err.Error(), Tone: kit.ToneDanger}
		}
		if site, ok := strings.CutPrefix(string(tool), spec.Msg("site_prefix")); ok {
			return setSite(host, spec, strings.ToLower(strings.TrimSpace(site)), r)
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

// setSite applies a site rule typed on the command line.
func setSite(host PermissionHost, spec Spec, site string, r permission.Rule) Outcome {
	if site == "" || strings.ContainsAny(site, "/ ") {
		return Notice{Text: spec.Msg("bad_site"), Tone: kit.ToneDanger}
	}
	if err := host.SetSite(site, r); err != nil {
		return Notice{Text: err.Error(), Tone: kit.ToneDanger}
	}
	return Notice{Text: spec.Msg("saved", spec.Msg("site_prefix")+site, spec.Msg("rule_"+r.String())), Tone: kit.ToneSuccess}
}

type permissionsView struct {
	host   PermissionHost
	spec   Spec
	list   list
	status string
	tone   kit.Tone
}

func (v *permissionsView) Type(string) {}

// rows counts the tools, then the sites with rules.
func (v *permissionsView) rows() int { return len(v.host.Access()) + len(v.host.Sites()) }

func (v *permissionsView) Nav(_ context.Context, n Nav) (Outcome, bool) {
	access := v.host.Access()
	v.list.n = v.rows()
	v.list.sel = min(v.list.sel, max(0, v.list.n-1))
	switch n {
	case NavCancel:
		return None{}, true
	case NavUp, NavDown:
		v.list.move(n)
		v.status = ""
	case NavSelect:
		if v.list.sel >= len(access) {
			v.cycleSite(v.host.Sites()[v.list.sel-len(access)])
			break
		}
		a := access[v.list.sel]
		next := nextRule(a.Rule)
		if err := v.host.SetRule(a.Name, next); err != nil {
			v.status, v.tone = err.Error(), kit.ToneDanger
			break
		}
		v.status, v.tone = v.spec.Msg("saved", a.Name, v.spec.Msg("rule_"+next.String())), kit.ToneSuccess
	case NavErase:
		if v.list.sel < len(access) && access[v.list.sel].Granted {
			a := access[v.list.sel]
			v.host.Revoke(a.Name)
			v.status, v.tone = v.spec.Msg("revoked", a.Name), kit.ToneMuted
		}
	}
	return nil, false
}

// cycleSite moves a site to its next rule; back at default, it leaves
// the list.
func (v *permissionsView) cycleSite(s SiteAccess) {
	next := nextRule(s.Rule)
	if err := v.host.SetSite(s.Site, next); err != nil {
		v.status, v.tone = err.Error(), kit.ToneDanger
		return
	}
	v.list.n = v.rows()
	v.list.sel = min(v.list.sel, max(0, v.list.n-1))
	v.status, v.tone = v.spec.Msg("saved", v.spec.Msg("site_prefix")+s.Site, v.spec.Msg("rule_"+next.String())), kit.ToneSuccess
}

func nextRule(r permission.Rule) permission.Rule {
	rules := permission.Rules()
	return rules[(slices.Index(rules, r)+1)%len(rules)]
}

func (v *permissionsView) Lines(k *kit.Kit, width int) []string {
	access, sites := v.host.Access(), v.host.Sites()
	prefix := v.spec.Msg("site_prefix")
	nameWidth := 0
	for _, a := range access {
		nameWidth = max(nameWidth, kit.Width(string(a.Name)))
	}
	for _, s := range sites {
		nameWidth = max(nameWidth, kit.Width(prefix+s.Site))
	}
	out := []string{panelHead(k, v.spec, width)}
	for i, a := range access {
		cells := []string{pad(string(a.Name), nameWidth), pad(a.Effect.String(), effectWidth), v.state(a)}
		if a.Granted {
			cells = append(cells, k.Glyphs().Check+" "+v.spec.Msg("granted"))
		}
		out = append(out, k.Truncate(k.Row(strings.Join(cells, "  "), i == v.list.sel, width), width))
	}
	for i, s := range sites {
		cells := []string{pad(prefix+s.Site, nameWidth), pad(domain.EffectNet.String(), effectWidth), v.spec.Msg("rule_" + s.Rule.String())}
		out = append(out, k.Truncate(k.Row(strings.Join(cells, "  "), len(access)+i == v.list.sel, width), width))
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
	case a.PerSite && a.Asks:
		return v.spec.Msg("per_site")
	case a.Asks:
		return v.spec.Msg("asks")
	}
	return v.spec.Msg("auto")
}

// effectWidth fits the longest effect name, "write".
const effectWidth = 5
