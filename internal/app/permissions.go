package app

import (
	"cmp"
	"slices"
	"sync"

	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/permission"
)

// permissionsKey is the settings section /permissions writes.
const permissionsKey = "permissions"

// permissions is /permissions' host: the shared rules, the settings file
// they are saved to, and the current session's gate for its grants.
type permissions struct {
	rules *permission.RuleSet
	file  config.File
	tools []domain.ToolSpec

	mu   sync.Mutex
	gate *permission.Gate
}

func newPermissions(rules *permission.RuleSet, file config.File, tools []domain.ToolSpec) *permissions {
	sorted := slices.Clone(tools)
	slices.SortFunc(sorted, func(a, b domain.ToolSpec) int {
		return cmp.Or(cmp.Compare(a.Effect, b.Effect), cmp.Compare(a.Name, b.Name))
	})
	return &permissions{rules: rules, file: file, tools: sorted}
}

// bind makes g the gate whose grants /permissions shows.
func (p *permissions) bind(g *permission.Gate) {
	p.mu.Lock()
	p.gate = g
	p.mu.Unlock()
}

func (p *permissions) current() *permission.Gate {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.gate
}

// Access implements commands.PermissionHost.
func (p *permissions) Access() []commands.ToolAccess {
	g := p.current()
	out := make([]commands.ToolAccess, 0, len(p.tools))
	for _, t := range p.tools {
		out = append(out, commands.ToolAccess{
			Name: t.Name, Effect: t.Effect, Rule: p.rules.Rule(t.Name), Asks: p.rules.Asks(t.Effect),
			Granted: g != nil && g.Granted(t.Name), PerSite: t.PerSite,
		})
	}
	return out
}

// Sites implements commands.PermissionHost.
func (p *permissions) Sites() []commands.SiteAccess {
	rules := p.rules.SiteRules()
	out := make([]commands.SiteAccess, 0, len(rules))
	for site, r := range rules {
		out = append(out, commands.SiteAccess{Site: site, Rule: r})
	}
	slices.SortFunc(out, func(a, b commands.SiteAccess) int { return cmp.Compare(a.Site, b.Site) })
	return out
}

// SetSite implements commands.PermissionHost, rolling back like SetRule.
func (p *permissions) SetSite(site string, r permission.Rule) error {
	was := p.rules.SiteRules()[site]
	if err := p.file.Patch(permissionsKey, p.rules.SetSite(site, r)); err != nil {
		p.rules.SetSite(site, was)
		return err
	}
	return nil
}

// SetRule implements commands.PermissionHost. The rule applies at once;
// if it cannot be saved, it is rolled back.
func (p *permissions) SetRule(name domain.ToolName, r permission.Rule) error {
	was := p.rules.Rule(name)
	if err := p.file.Patch(permissionsKey, p.rules.Set(name, r)); err != nil {
		p.rules.Set(name, was)
		return err
	}
	return nil
}

// Revoke implements commands.PermissionHost.
func (p *permissions) Revoke(name domain.ToolName) {
	if g := p.current(); g != nil {
		g.Revoke(name)
	}
}
