package commands

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/permission"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

type gatekeeper struct{ tools []ToolAccess }

func (g *gatekeeper) Access() []ToolAccess { return g.tools }

func (g *gatekeeper) find(name domain.ToolName) *ToolAccess {
	return &g.tools[slices.IndexFunc(g.tools, func(a ToolAccess) bool { return a.Name == name })]
}

func (g *gatekeeper) SetRule(name domain.ToolName, r permission.Rule) error {
	g.find(name).Rule = r
	return nil
}

func (g *gatekeeper) Revoke(name domain.ToolName) { g.find(name).Granted = false }

func toolsAccess() *gatekeeper {
	return &gatekeeper{tools: []ToolAccess{
		{Name: "read_file", Effect: domain.EffectRead},
		{Name: "write_file", Effect: domain.EffectWrite, Asks: true, Granted: true},
		{Name: "shell", Effect: domain.EffectExec, Asks: true, Rule: permission.RuleDeny},
	}}
}

func permissionsSet(t *testing.T, g *gatekeeper) *Set {
	t.Helper()
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSet(subset(cat, PermissionsName), Permissions(g))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestPermissionsView(t *testing.T) {
	g := toolsAccess()
	v := mustRun(t, permissionsSet(t, g), "/permissions").(Open).View
	golden.Assert(t, "permissions_list", render(t, v))

	nav(v, NavSelect)
	if g.tools[0].Rule != permission.RuleAllow || !strings.Contains(render(t, v), "read_file · always allowed") {
		t.Fatalf("enter cycles to allow and says so:\n%s", render(t, v))
	}
	nav(v, NavSelect, NavSelect)
	if g.tools[0].Rule != permission.RuleDefault {
		t.Fatal("deny, then back to default")
	}
	nav(v, NavErase)
	if strings.Contains(render(t, v), "revoked") {
		t.Fatal("no grant, nothing to revoke")
	}
	nav(v, NavDown, NavErase)
	if g.tools[1].Granted || !strings.Contains(render(t, v), "write_file · session grant revoked") {
		t.Fatalf("backspace revokes the grant:\n%s", render(t, v))
	}
	if _, done := v.Nav(context.Background(), NavCancel); !done {
		t.Fatal("esc closes")
	}
}

func TestPermissionsDirect(t *testing.T) {
	g := toolsAccess()
	s := permissionsSet(t, g)
	if n, ok := mustRun(t, s, "/permissions allow shell").(Notice); !ok || n.Tone != kit.ToneSuccess || g.tools[2].Rule != permission.RuleAllow {
		t.Fatalf("%+v %+v", n, g.tools[2])
	}
	if n, ok := mustRun(t, s, "/permissions deny rm_rf").(Notice); !ok || n.Tone != kit.ToneDanger {
		t.Fatal("unknown tools are named")
	}
	if _, err := s.Run(context.Background(), "/permissions maybe shell"); err == nil {
		t.Fatal("rules are a choice")
	}
	spec, _ := s.Spec(PermissionsName)
	names := make([]string, 0, len(permission.Rules()))
	for _, r := range permission.Rules() {
		names = append(names, r.String())
	}
	if !slices.Equal(spec.Args[0].Choices, names) {
		t.Fatalf("catalogue choices %v drift from the rules %v", spec.Args[0].Choices, names)
	}
}
