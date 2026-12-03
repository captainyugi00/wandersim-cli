package worktree

import (
	"fmt"
	"hash/fnv"
	"path/filepath"
	"strings"
)

// canon makes p absolute and clean, resolving symlinks (and Windows
// short names) in the longest part of it that exists, so paths git
// reports compare equal to the ones we built, even before they exist.
func canon(p string) string {
	abs, err := filepath.Abs(filepath.FromSlash(p))
	if err != nil {
		abs = filepath.FromSlash(p)
	}
	rest := ""
	for dir := abs; ; {
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Clean(filepath.Join(real, rest))
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return filepath.Clean(abs)
		}
		rest = filepath.Join(filepath.Base(dir), rest)
		dir = parent
	}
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
