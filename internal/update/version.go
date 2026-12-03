package update

import (
	"cmp"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// ErrBadVersion is wrapped by every ParseVersion failure.
var ErrBadVersion = errors.New("update: not a semantic version")

// Version is a SemVer 2.0 version. Build metadata is dropped: it does
// not affect precedence.
type Version struct {
	Major, Minor, Patch uint64
	// Pre is the dot-separated pre-release identifiers, if any.
	Pre []string
}

// versionPrefix is the tag prefix release-please writes.
const versionPrefix = "v"

// Version core and identifier separators.
const (
	coreParts = 3
	preSep    = "-"
	buildSep  = "+"
	dotSep    = "."
)

// ParseVersion reads "v1.2.3", "1.2.3-rc.1" or "1.2.3+meta".
func ParseVersion(s string) (Version, error) {
	rest := strings.TrimPrefix(s, versionPrefix)
	rest, _, _ = strings.Cut(rest, buildSep)
	core, pre, hasPre := strings.Cut(rest, preSep)
	parts := strings.Split(core, dotSep)
	if len(parts) != coreParts {
		return Version{}, fmt.Errorf("%w: %q", ErrBadVersion, s)
	}
	var nums [coreParts]uint64
	for i, p := range parts {
		n, err := numeric(p)
		if err != nil {
			return Version{}, fmt.Errorf("%w: %q", ErrBadVersion, s)
		}
		nums[i] = n
	}
	v := Version{Major: nums[0], Minor: nums[1], Patch: nums[2]}
	if hasPre {
		v.Pre = strings.Split(pre, dotSep)
		for _, id := range v.Pre {
			if id == "" {
				return Version{}, fmt.Errorf("%w: %q", ErrBadVersion, s)
			}
		}
	}
	return v, nil
}

// numeric parses a numeric identifier: digits without a leading zero.
func numeric(s string) (uint64, error) {
	if s == "" || (len(s) > 1 && s[0] == '0') {
		return 0, ErrBadVersion
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, ErrBadVersion
		}
	}
	return strconv.ParseUint(s, 10, 64)
}

// Prerelease reports whether v is a pre-release.
func (v Version) Prerelease() bool { return len(v.Pre) > 0 }

// String renders v as a tag, e.g. "v1.2.3-rc.1".
func (v Version) String() string {
	s := fmt.Sprintf("%s%d.%d.%d", versionPrefix, v.Major, v.Minor, v.Patch)
	if v.Prerelease() {
		s += preSep + strings.Join(v.Pre, dotSep)
	}
	return s
}

// Compare orders versions by SemVer precedence: -1, 0 or +1.
func (v Version) Compare(o Version) int {
	if c := cmp.Compare(v.Major, o.Major); c != 0 {
		return c
	}
	if c := cmp.Compare(v.Minor, o.Minor); c != 0 {
		return c
	}
	if c := cmp.Compare(v.Patch, o.Patch); c != 0 {
		return c
	}
	// A release outranks its pre-releases.
	switch {
	case !v.Prerelease() && !o.Prerelease():
		return 0
	case !v.Prerelease():
		return 1
	case !o.Prerelease():
		return -1
	}
	for i := range min(len(v.Pre), len(o.Pre)) {
		if c := compareIdent(v.Pre[i], o.Pre[i]); c != 0 {
			return c
		}
	}
	return cmp.Compare(len(v.Pre), len(o.Pre))
}

// compareIdent orders pre-release identifiers: numbers numerically and
// below text, text by ASCII.
func compareIdent(a, b string) int {
	an, aErr := numeric(a)
	bn, bErr := numeric(b)
	switch {
	case aErr == nil && bErr == nil:
		return cmp.Compare(an, bn)
	case aErr == nil:
		return -1
	case bErr == nil:
		return 1
	default:
		return strings.Compare(a, b)
	}
}
