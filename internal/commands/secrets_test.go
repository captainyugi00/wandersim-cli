package commands

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
)

func TestMaskCommandLines(t *testing.T) {
	s, err := LoadSecrets(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"go test ./...":                                 "go test ./...",
		"API_KEY=abc123 make deploy":                    "API_KEY=••• make deploy",
		"export TOKEN='a b c'; run":                     "export TOKEN=•••; run",
		`$env:GITHUB_TOKEN = "x"; gh pr list`:           `$env:GITHUB_TOKEN = •••; gh pr list`,
		"curl -H 'Authorization: Bearer abcdefghij' x":  "curl -H 'Authorization: Bearer •••' x",
		"tool --password hunter2 --verbose":             "tool --password ••• --verbose",
		"tool --api-key=k1 run":                         "tool --api-key=••• run",
		"echo ws_live_0123456789abcdef":                 "echo •••",
		"git clone https://me:s3cret@example.com/r.git": "git clone https://me:•••@example.com/r.git",
	}
	for in, want := range cases {
		if got := s.Mask(in); got != want {
			t.Errorf("Mask(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSecretsValidate(t *testing.T) {
	for name, data := range map[string]string{
		"no mask":     `{"segments": ["env"], "commands": []}`,
		"bad pattern": `{"segments": ["env"], "commands": ["("], "mask": "x"}`,
		"no group":    `{"segments": ["env"], "commands": ["token"], "mask": "x"}`,
	} {
		if _, err := LoadSecrets(fstest.MapFS{SecretsFile: {Data: []byte(data)}}); err == nil || !strings.Contains(err.Error(), SecretsFile) {
			t.Errorf("%s: want an error, got %v", name, err)
		}
	}
}
