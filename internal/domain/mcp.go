package domain

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
)

// MCPServerName names a Model Context Protocol server in the settings.
type MCPServerName string

// MCPServer is how to reach one MCP server: a command that speaks the
// protocol over stdio, or the URL of one that speaks it over HTTP.
type MCPServer struct {
	// Command is the program and its arguments, for a stdio server.
	Command []string `json:"command,omitempty"`
	// URL is an http or https endpoint, for a remote server.
	URL string `json:"url,omitempty"`
	// Env is added to the environment of a stdio server.
	Env     map[string]string `json:"env,omitempty"`
	Enabled bool              `json:"enabled"`
}

// Remote reports whether the server is reached over HTTP.
func (s MCPServer) Remote() bool { return s.URL != "" }

// MCP validation errors.
var (
	ErrMCPName   = errors.New("names use letters, digits, - and _ only")
	ErrMCPTarget = errors.New("needs a command or a url, not both")
	ErrMCPURL    = errors.New("url must be http or https")
	ErrMCPEnv    = errors.New("env names use letters, digits and _ and do not start with a digit")
)

// These patterns describe what the settings keys and environments can
// carry, not preferences: a name is a settings key segment, so no dots.
var (
	mcpNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	envNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// IsEnvName reports whether s can name an environment variable.
func IsEnvName(s string) bool { return envNamePattern.MatchString(s) }

// Validate checks a name.
func (n MCPServerName) Validate() error {
	if !mcpNamePattern.MatchString(string(n)) {
		return fmt.Errorf("mcp server %q: %w", n, ErrMCPName)
	}
	return nil
}

// Validate checks that the server has exactly one way in and a usable
// environment.
func (s MCPServer) Validate() error {
	if (len(s.Command) == 0) == (s.URL == "") || (len(s.Command) > 0 && s.Command[0] == "") {
		return ErrMCPTarget
	}
	if s.Remote() {
		u, err := url.Parse(s.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return ErrMCPURL
		}
	}
	for k := range s.Env {
		if !IsEnvName(k) {
			return fmt.Errorf("%q: %w", k, ErrMCPEnv)
		}
	}
	return nil
}
