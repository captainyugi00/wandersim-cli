// Package promptdir keeps the user's system prompts as markdown files:
//
//	<dir>/<name>.md
//
// in a user directory and a project directory. A file may open with
// front matter between "---" lines carrying "name:" and "description:";
// everything after it is the prompt, sent as written. Every path goes
// through os.Root, so a prompt name cannot leave its directory.
package promptdir

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// File layout.
const (
	ext        = ".md"
	fence      = "---"
	keyName    = "name"
	keyDesc    = "description"
	tempSuffix = ".tmp"
	dirPerm    = 0o700
	filePerm   = 0o600
)

// Errors.
var (
	ErrBadName   = errors.New("promptdir: a prompt name is letters, digits, dashes, underscores and dots")
	ErrNotFound  = errors.New("promptdir: no such prompt")
	ErrBadScope  = errors.New("promptdir: unknown scope")
	ErrNoProject = errors.New("promptdir: no project directory")
)

// Library implements ports.PromptLibrary over two directories.
type Library struct {
	dirs map[domain.PromptScope]string
}

var _ ports.PromptLibrary = (*Library)(nil)

// New returns a library keeping user prompts in user and project prompts
// in project. Neither has to exist yet; an empty project means none.
func New(user, project string) *Library {
	dirs := map[domain.PromptScope]string{domain.ScopeUser: user}
	if project != "" {
		dirs[domain.ScopeProject] = project
	}
	return &Library{dirs: dirs}
}

// List implements ports.PromptLibrary.
func (l *Library) List(ctx context.Context) ([]domain.Prompt, error) {
	byName := map[domain.PromptName]domain.Prompt{}
	for _, scope := range domain.PromptScopes() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		dir, ok := l.dirs[scope]
		if !ok {
			continue
		}
		found, err := read(dir, scope)
		if err != nil {
			return nil, err
		}
		for _, p := range found {
			// Later scopes win.
			byName[p.Name] = p
		}
	}
	out := make([]domain.Prompt, 0, len(byName))
	for _, p := range byName {
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b domain.Prompt) int { return cmp.Compare(a.Name, b.Name) })
	return out, nil
}

// read loads every prompt file in dir. A missing dir holds none.
func read(dir string, scope domain.PromptScope) ([]domain.Prompt, error) {
	root, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("promptdir: %w", err)
	}
	defer func() { _ = root.Close() }()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, fmt.Errorf("promptdir: %w", err)
	}
	var out []domain.Prompt
	for _, e := range entries {
		stem, ok := strings.CutSuffix(e.Name(), ext)
		if !ok || e.IsDir() || !domain.PromptName(stem).Valid() {
			continue
		}
		raw, err := root.ReadFile(e.Name())
		if err != nil {
			return nil, fmt.Errorf("promptdir: %w", err)
		}
		p := Parse(string(raw))
		p.Name, p.Scope, p.Path = domain.PromptName(stem), scope, filepath.Join(dir, e.Name())
		out = append(out, p)
	}
	return out, nil
}

// Save implements ports.PromptLibrary. The file is replaced atomically.
func (l *Library) Save(_ context.Context, p domain.Prompt) (domain.Prompt, error) {
	if !p.Name.Valid() {
		return domain.Prompt{}, ErrBadName
	}
	dir, err := l.dir(p.Scope)
	if err != nil {
		return domain.Prompt{}, err
	}
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return domain.Prompt{}, fmt.Errorf("promptdir: %w", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return domain.Prompt{}, fmt.Errorf("promptdir: %w", err)
	}
	defer func() { _ = root.Close() }()
	final := string(p.Name) + ext
	tmp := final + tempSuffix
	if err := root.WriteFile(tmp, []byte(Format(p)), filePerm); err != nil {
		return domain.Prompt{}, fmt.Errorf("promptdir: %w", err)
	}
	if err := root.Rename(tmp, final); err != nil {
		_ = root.Remove(tmp)
		return domain.Prompt{}, fmt.Errorf("promptdir: %w", err)
	}
	p.Path = filepath.Join(dir, final)
	return p, nil
}

// Delete implements ports.PromptLibrary.
func (l *Library) Delete(_ context.Context, name domain.PromptName, scope domain.PromptScope) error {
	if !name.Valid() {
		return ErrBadName
	}
	dir, err := l.dir(scope)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: %s", ErrNotFound, name)
	}
	if err != nil {
		return fmt.Errorf("promptdir: %w", err)
	}
	defer func() { _ = root.Close() }()
	if err := root.Remove(string(name) + ext); errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: %s", ErrNotFound, name)
	} else if err != nil {
		return fmt.Errorf("promptdir: %w", err)
	}
	return nil
}

func (l *Library) dir(scope domain.PromptScope) (string, error) {
	if !scope.Valid() {
		return "", fmt.Errorf("%w: %s", ErrBadScope, scope)
	}
	dir, ok := l.dirs[scope]
	if !ok {
		return "", ErrNoProject
	}
	return dir, nil
}

// Parse reads a prompt file: optional front matter, then the body. The
// name comes from the file, not the front matter.
func Parse(raw string) domain.Prompt {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	var p domain.Prompt
	rest, ok := strings.CutPrefix(raw, fence+"\n")
	if !ok {
		p.Body = strings.TrimSpace(raw)
		return p
	}
	sc := bufio.NewScanner(strings.NewReader(rest))
	consumed := 0
	closed := false
	for sc.Scan() {
		line := sc.Text()
		consumed += len(line) + 1
		if strings.TrimSpace(line) == fence {
			closed = true
			break
		}
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		if strings.TrimSpace(key) == keyDesc {
			p.Description = strings.TrimSpace(val)
		}
	}
	if !closed {
		// No closing fence: it was never front matter.
		return domain.Prompt{Body: strings.TrimSpace(raw)}
	}
	p.Body = strings.TrimSpace(rest[min(consumed, len(rest)):])
	return p
}

// Format writes p as a prompt file, front matter first.
func Format(p domain.Prompt) string {
	var b strings.Builder
	b.WriteString(fence + "\n")
	b.WriteString(keyName + ": " + string(p.Name) + "\n")
	b.WriteString(keyDesc + ": " + strings.Join(strings.Fields(p.Description), " ") + "\n")
	b.WriteString(fence + "\n\n")
	if body := strings.TrimSpace(p.Body); body != "" {
		b.WriteString(body + "\n")
	}
	return b.String()
}
