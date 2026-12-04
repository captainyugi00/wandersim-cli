package tools

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/config"
)

// ShellsFile is the catalogue of shell families, relative to the asset
// root.
const ShellsFile = "shells.json"

// ShellFamily is a kind of shell the shell tool may run, such as
// Windows PowerShell or POSIX sh, and how to write commands for it.
type ShellFamily struct {
	// Programs are the executables of the family, without directory or
	// extension, lower case.
	Programs []string `json:"programs"`
	// Name is how the model is told which shell it is.
	Name string `json:"name"`
	// Syntax is a one-line reminder of the family's syntax.
	Syntax string `json:"syntax"`
}

// Shells is the catalogue of shell families.
type Shells struct {
	Families []ShellFamily `json:"families"`
}

// LoadShells reads the shell families from the assets.
func LoadShells(fsys fs.FS) (Shells, error) {
	raw, err := fs.ReadFile(fsys, ShellsFile)
	if err != nil {
		return Shells{}, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var s Shells
	if err := dec.Decode(&s); err != nil {
		return Shells{}, fmt.Errorf("tools: %s: %w", ShellsFile, err)
	}
	for _, f := range s.Families {
		if len(f.Programs) == 0 || f.Name == "" || f.Syntax == "" {
			return Shells{}, fmt.Errorf("tools: %s: every family needs programs, a name and a syntax", ShellsFile)
		}
	}
	return s, nil
}

// Family returns the family of the shell argv runs. A program the
// catalogue does not know is its own family, named after it, with no
// syntax reminder.
func (s Shells) Family(argv []string) ShellFamily {
	prog := program(argv)
	for _, f := range s.Families {
		if slices.Contains(f.Programs, prog) {
			return f
		}
	}
	return ShellFamily{Name: prog}
}

// program is argv's executable without its directory or extension, in
// lower case. Both separators count, so a Windows path reads the same on
// every OS.
func program(argv []string) string {
	if len(argv) == 0 {
		return ""
	}
	p := argv[0]
	p = p[strings.LastIndexAny(p, `/\`)+1:]
	if i := strings.LastIndexByte(p, '.'); i > 0 {
		p = p[:i]
	}
	return strings.ToLower(p)
}

// Host is the shell the shell tool runs: the command line a command is
// appended to, and its family.
type Host struct {
	Argv   []string
	Family ShellFamily
}

// HostFor is the shell configured for goos, with its family.
func (s Shells) HostFor(cfg config.Tools, goos string) Host {
	argv := cfg.ShellFor(goos)
	return Host{Argv: argv, Family: s.Family(argv)}
}

// Line is the shell's command line as the model reads it.
func (h Host) Line() string { return strings.Join(h.Argv, " ") }
