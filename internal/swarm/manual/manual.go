// Package manual renders the runtime manual every agent gets in its
// system prompt: what the CLI is, the middleware it runs on, its tools,
// its limits and the user's commands. The prose is an embedded template;
// every list and number comes from the registries and the config, so the
// manual is generated, never maintained by hand. It also renders the
// environment block (Env): where an agent runs, refreshed every turn.
package manual

import (
	"fmt"
	"io/fs"
	"strings"
	"text/template"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// File is the manual's template, relative to the asset root.
const File = "manual.md"

// Command is a slash command as the manual lists it.
type Command struct {
	Usage       string
	Description string
}

// Data is what the manual is generated from.
type Data struct {
	Agent    domain.AgentID
	Tools    []domain.ToolSpec
	Commands []Command
	Config   config.Config
	// Spawn is set when the agent has the spawn tools (swarm, agent).
	Spawn bool
	// Browser is set when the agent has the browser tools: obscura is
	// installed.
	Browser bool
}

// Manual is a parsed manual template.
type Manual struct{ t *template.Template }

// Load parses the template from the assets.
func Load(fsys fs.FS) (Manual, error) { return parse(fsys, File) }

// parse reads and parses the template file name.
func parse(fsys fs.FS, name string) (Manual, error) {
	raw, err := fs.ReadFile(fsys, name)
	if err != nil {
		return Manual{}, err
	}
	t, err := template.New(name).Option("missingkey=error").Parse(string(raw))
	if err != nil {
		return Manual{}, fmt.Errorf("manual: %w", err)
	}
	return Manual{t: t}, nil
}

// Render generates the manual for d.
func (m Manual) Render(d Data) (string, error) { return m.render(d) }

// render executes the template over data, trimmed.
func (m Manual) render(data any) (string, error) {
	var b strings.Builder
	if err := m.t.Execute(&b, data); err != nil {
		return "", fmt.Errorf("manual: %w", err)
	}
	return strings.TrimSpace(b.String()), nil
}
