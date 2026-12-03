package tools

import (
	"path"
	"strings"
)

// MatchGlob reports whether the slash path name matches pattern. Within
// a segment it follows path.Match; a "**" segment matches any number of
// segments, including none.
func MatchGlob(pattern, name string) bool {
	return matchParts(strings.Split(pattern, "/"), strings.Split(name, "/"))
}

func matchParts(p, n []string) bool {
	for len(p) > 0 {
		if p[0] == "**" {
			rest := p[1:]
			for i := 0; i <= len(n); i++ {
				if matchParts(rest, n[i:]) {
					return true
				}
			}
			return false
		}
		if len(n) == 0 {
			return false
		}
		if ok, err := path.Match(p[0], n[0]); err != nil || !ok {
			return false
		}
		p, n = p[1:], n[1:]
	}
	return len(n) == 0
}
