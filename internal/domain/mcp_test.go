package domain

import (
	"errors"
	"testing"
)

func TestMCPServerValidate(t *testing.T) {
	tests := []struct {
		name string
		srv  MCPServer
		want error
	}{
		{"stdio", MCPServer{Command: []string{"npx", "-y", "server"}, Env: map[string]string{"TOKEN_1": "x"}}, nil},
		{"remote", MCPServer{URL: "https://mcp.example.com/sse"}, nil},
		{"neither", MCPServer{}, ErrMCPTarget},
		{"both", MCPServer{Command: []string{"x"}, URL: "https://h"}, ErrMCPTarget},
		{"empty program", MCPServer{Command: []string{""}}, ErrMCPTarget},
		{"scheme", MCPServer{URL: "ftp://h/x"}, ErrMCPURL},
		{"no host", MCPServer{URL: "https:///x"}, ErrMCPURL},
		{"env name", MCPServer{Command: []string{"x"}, Env: map[string]string{"1BAD": "x"}}, ErrMCPEnv},
	}
	for _, tt := range tests {
		if err := tt.srv.Validate(); !errors.Is(err, tt.want) {
			t.Errorf("%s: %v, want %v", tt.name, err, tt.want)
		}
	}
}

func TestMCPServerName(t *testing.T) {
	for name, ok := range map[MCPServerName]bool{"fs": true, "git-hub_2": true, "": false, "a.b": false, "a b": false} {
		if err := name.Validate(); (err == nil) != ok {
			t.Errorf("%q: %v", name, err)
		}
	}
}
