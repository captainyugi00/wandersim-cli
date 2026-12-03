package worktree

import (
	"fmt"
	"hash/fnv"
	"path/filepath"
	"strings"
)

// canon makes p absolute and clean, resolving symlinks when p exists,
// so paths git reports compare equal to the ones we built.
func canon(p string) string {
	abs, err := filepath.Abs(filepath.FromSlash(p))
	if err != nil {
		abs = filepath.FromSlash(p)
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	return filepath.Clean(abs)
}

// within reports whether child is parent or inside it.
func within(child, parent string) bool {
	rel, err := filepath.Rel(canon(parent), canon(child))
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// samePath reports whether a and b name the same directory.
func samePath(a, b string) bool { return within(a, b) && within(b, a) }

// slugFallback names a branch segment that had no usable characters.
const slugFallback = "x"

// slug turns an ID into a branch and directory segment: letters, digits,
// '-' and '_' survive, anything else becomes '-'.
func slug(s string) string {
	out := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			return r
		default:
			return '-'
		}
	}, s)
	out = strings.Trim(out, "-")
	if out == "" {
		return slugFallback
	}
	return out
}

// repoKey names a repository's directory under the worktree root: its
// base name plus a hash of its full path, so two clones never collide.
func repoKey(top string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(strings.ToLower(canon(top))))
	return fmt.Sprintf("%s-%08x", slug(filepath.Base(top)), h.Sum32())
}
