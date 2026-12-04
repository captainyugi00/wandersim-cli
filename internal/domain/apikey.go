package domain

import (
	"fmt"
	"strings"
)

// APIKey is a wandersim API key. Every way of printing or encoding it
// shows only a redacted form, so a key cannot leak into a log, a
// transcript or an error by accident; [APIKey.Reveal] is the one way to
// read it, for the Authorization header.
type APIKey string

// apiKeyShown is how many trailing characters the redacted form keeps.
const apiKeyShown = 4

// Reveal returns the key itself. Call it only to build a request.
func (k APIKey) Reveal() string { return string(k) }

// Empty reports whether no key is set.
func (k APIKey) Empty() bool { return strings.TrimSpace(string(k)) == "" }

// Shaped reports whether k looks like a key: prefix, then more, with no
// spaces or control characters. It says nothing of whether the API
// accepts it.
func (k APIKey) Shaped(prefix string) bool {
	s := string(k)
	return strings.HasPrefix(s, prefix) && len(s) > len(prefix) && !strings.ContainsFunc(s, isSpaceOrControl)
}

// isSpaceOrControl matches spaces and ASCII control characters.
func isSpaceOrControl(r rune) bool { return r <= ' ' || r == asciiDelete }

// asciiDelete is the DEL control character.
const asciiDelete = 0x7f

// String returns the redacted key: its prefix and last characters.
func (k APIKey) String() string {
	s := string(k)
	if s == "" {
		return ""
	}
	prefix, _, found := strings.Cut(s, "_")
	if !found || len(s) <= len(prefix)+1+apiKeyShown {
		return "…"
	}
	return prefix + "_…" + s[len(s)-apiKeyShown:]
}

// GoString redacts the key under %#v.
func (k APIKey) GoString() string { return fmt.Sprintf("domain.APIKey(%q)", k.String()) }

// Format redacts the key under every verb.
func (k APIKey) Format(f fmt.State, verb rune) {
	if verb == 'v' && f.Flag('#') {
		_, _ = fmt.Fprint(f, k.GoString())
		return
	}
	_, _ = fmt.Fprint(f, k.String())
}

// MarshalText redacts the key in JSON and any other text encoding.
func (k APIKey) MarshalText() ([]byte, error) { return []byte(k.String()), nil }
