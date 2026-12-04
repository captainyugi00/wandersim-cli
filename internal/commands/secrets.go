package commands

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strings"
)

// SecretsFile lists the setting names whose values are never shown.
const SecretsFile = "secrets.json"

// Secrets are setting key segments whose values, and everything under
// them, /status hides: "env" hides mcp.servers.*.env.*.
//
// Commands are patterns of secrets in command lines, each with a group
// named "v" for the value that Mask replaces with the Mask text.
type Secrets struct {
	Segments []string `json:"segments"`
	Commands []string `json:"commands"`
	MaskText string   `json:"mask"`
	patterns []*regexp.Regexp
}

// LoadSecrets reads the secret key segments and command patterns.
func LoadSecrets(fsys fs.FS) (Secrets, error) {
	raw, err := fs.ReadFile(fsys, SecretsFile)
	if err != nil {
		return Secrets{}, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var s Secrets
	if err := dec.Decode(&s); err != nil {
		return Secrets{}, fmt.Errorf("commands: %s: %w", SecretsFile, err)
	}
	if len(s.Segments) == 0 || s.MaskText == "" {
		return Secrets{}, fmt.Errorf("commands: %s: needs segments and a mask", SecretsFile)
	}
	for _, c := range s.Commands {
		re, err := regexp.Compile(c)
		if err != nil {
			return Secrets{}, fmt.Errorf("commands: %s: %w", SecretsFile, err)
		}
		if re.SubexpIndex(secretGroup) < 0 {
			return Secrets{}, fmt.Errorf("commands: %s: %q has no (?P<%s>...) group", SecretsFile, c, secretGroup)
		}
		s.patterns = append(s.patterns, re)
	}
	return s, nil
}

// Hides reports whether key's value is secret.
func (s Secrets) Hides(key string) bool {
	for seg := range strings.SplitSeq(key, ".") {
		if slices.Contains(s.Segments, strings.ToLower(seg)) {
			return true
		}
	}
	return false
}

// secretGroup names the part of a command pattern that is the secret.
const secretGroup = "v"

// Mask hides the secrets in a command line: every value the command
// patterns name becomes the mask text.
func (s Secrets) Mask(line string) string {
	for _, re := range s.patterns {
		g := re.SubexpIndex(secretGroup)
		var b strings.Builder
		last := 0
		for _, loc := range re.FindAllStringSubmatchIndex(line, -1) {
			start, end := loc[2*g], loc[2*g+1]
			if start < 0 {
				continue
			}
			b.WriteString(line[last:start])
			b.WriteString(s.MaskText)
			last = end
		}
		b.WriteString(line[last:])
		line = b.String()
	}
	return line
}
