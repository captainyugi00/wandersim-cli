package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/permission"
)

var specs = []domain.ToolSpec{
	{Name: "write_file", Effect: domain.EffectWrite},
	{Name: "shell", Effect: domain.EffectExec},
	{Name: "read_file", Effect: domain.EffectRead},
}

func TestPermissionsPersist(t *testing.T) {
	file := config.File{Path: filepath.Join(t.TempDir(), settingsFile)}
	rules := permission.NewRuleSet(config.Defaults().Permissions)
	p := newPermissions(rules, file, specs)
	if names := []domain.ToolName{p.Access()[0].Name, p.Access()[1].Name, p.Access()[2].Name}; !slices.Equal(names, []domain.ToolName{"read_file", "write_file", "shell"}) {
		t.Fatalf("tools are listed by effect: %v", names)
	}
	if err := p.SetRule("shell", permission.RuleDeny); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(file)
	if err != nil || !slices.Contains(cfg.Permissions.Deny, "shell") || len(cfg.Permissions.Ask) == 0 {
		t.Fatalf("saved and still valid: %+v %v", cfg.Permissions, err)
	}
}

func TestPermissionsRollBack(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	rules := permission.NewRuleSet(config.Defaults().Permissions)
	p := newPermissions(rules, config.File{Path: filepath.Join(blocker, settingsFile)}, specs)
	if err := p.SetRule("shell", permission.RuleAllow); err == nil {
		t.Fatal("the file cannot be written")
	}
	if rules.Rule("shell") != permission.RuleDefault {
		t.Fatal("an unsaved rule is rolled back")
	}
}
