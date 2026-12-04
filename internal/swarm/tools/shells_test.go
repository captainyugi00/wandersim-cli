package tools

import (
	"runtime"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/config"
)

// nativeHost is the configured shell for the OS the tests run on.
func nativeHost(t *testing.T, cfg config.Tools) Host {
	t.Helper()
	shells, err := LoadShells(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	return shells.HostFor(cfg, runtime.GOOS)
}

func TestShellFamilies(t *testing.T) {
	shells, err := LoadShells(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		argv []string
		want string
	}{
		{[]string{"powershell", "-Command"}, "Windows PowerShell 5.1"},
		{[]string{`C:\Windows\System32\WindowsPowerShell\v1.0\PowerShell.exe`}, "Windows PowerShell 5.1"},
		{[]string{"pwsh.exe", "-c"}, "PowerShell 7"},
		{[]string{"cmd", "/c"}, "cmd.exe"},
		{[]string{"/bin/sh", "-c"}, "POSIX sh"},
		{[]string{"bash", "-c"}, "POSIX sh"},
		{[]string{"/opt/bin/nu", "-c"}, "nu"},
		{nil, ""},
	}
	for _, tt := range tests {
		if got := shells.Family(tt.argv).Name; got != tt.want {
			t.Errorf("%q: %q, want %q", tt.argv, got, tt.want)
		}
	}
	if f := shells.Family([]string{"/opt/bin/nu"}); f.Syntax != "" {
		t.Errorf("an unknown shell has no syntax reminder: %q", f.Syntax)
	}
}

func TestLoadShellsNeedsEveryField(t *testing.T) {
	fsys := fstest.MapFS{ShellsFile: {Data: []byte(`{"families": [{"programs": ["sh"], "name": "sh"}]}`)}}
	if _, err := LoadShells(fsys); err == nil {
		t.Fatal("a family without a syntax line is refused")
	}
}

// TestShellDescriptionNamesTheShell renders the shell tool's spec for
// each OS's configured shell: the model reads which shell runs its
// commands in the tool itself.
func TestShellDescriptionNamesTheShell(t *testing.T) {
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	shells, err := LoadShells(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults().Tools
	tests := []struct {
		goos, want string
	}{
		{"windows", "Run a command in the workspace root through `powershell -NoProfile -NonInteractive -Command` (Windows PowerShell 5.1); write it in that shell's syntax. Returns its combined output and exit status."},
		{"linux", "Run a command in the workspace root through `sh -c` (POSIX sh); write it in that shell's syntax. Returns its combined output and exit status."},
		{"darwin", "Run a command in the workspace root through `sh -c` (POSIX sh); write it in that shell's syntax. Returns its combined output and exit status."},
	}
	for _, tt := range tests {
		only := Catalogue{"shell": cat["shell"]}
		set, err := NewSet(only, Shell(t.TempDir(), free{}, cfg, nil, shells.HostFor(cfg, tt.goos)))
		if err != nil {
			t.Fatal(err)
		}
		specs := set.For("a").Specs()
		if len(specs) != 1 || specs[0].Description != tt.want {
			t.Errorf("%s:\n got %q\nwant %q", tt.goos, specs[0].Description, tt.want)
		}
		if strings.Contains(specs[0].Description, "%") {
			t.Errorf("%s: the format is filled: %q", tt.goos, specs[0].Description)
		}
	}
}
