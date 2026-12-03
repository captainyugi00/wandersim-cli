package tools

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// Workspace is the slice of mw/fsbroker the file tools use.
type Workspace interface {
	Read(ctx context.Context, rel string) ([]byte, error)
	Write(ctx context.Context, agent domain.AgentID, rel string, data []byte) error
	FS() fs.FS
}

// Files returns the file tools over ws.
func Files(ws Workspace, cfg config.Tools) []Tool {
	f := files{ws: ws, cfg: cfg}
	return []Tool{
		tool[readArgs]{"read_file", f.read},
		tool[listArgs]{"list_dir", f.list},
		tool[globArgs]{"glob", f.glob},
		tool[grepArgs]{"grep", f.grep},
		tool[writeArgs]{"write_file", f.write},
		tool[editArgs]{"edit_file", f.edit},
	}
}

type files struct {
	ws  Workspace
	cfg config.Tools
}

// rel turns a model-supplied path into a clean fs.FS path, refusing
// anything that leaves the workspace.
func rel(p string) (string, error) {
	p = strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(p, `\`, "/")), "/")
	if p == "" {
		p = "."
	}
	if !fs.ValidPath(p) {
		return "", ErrOutside
	}
	return p, nil
}

// relStrict is rel, but rejects a path that climbs out before cleaning.
func relStrict(p string) (string, error) {
	for _, seg := range strings.Split(strings.ReplaceAll(p, `\`, "/"), "/") {
		if seg == ".." {
			return "", ErrOutside
		}
	}
	if path.IsAbs(strings.ReplaceAll(p, `\`, "/")) || (len(p) > 1 && p[1] == ':') {
		return "", ErrOutside
	}
	return rel(p)
}

func isBinary(b []byte) bool { return bytes.IndexByte(b, 0) >= 0 }

type readArgs struct {
	Path   string `json:"path"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
}

func (f files) read(ctx context.Context, _ domain.AgentID, a readArgs) (string, error) {
	p, err := relStrict(a.Path)
	if err != nil {
		return "", err
	}
	data, err := f.ws.Read(ctx, p)
	if err != nil {
		return "", err
	}
	if isBinary(data) {
		return "", ErrBinary
	}
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	first := max(1, a.Offset)
	limit := f.cfg.ReadMaxLines
	if a.Limit > 0 {
		limit = min(a.Limit, limit)
	}
	if first > len(lines) {
		return fmt.Sprintf("(file has %d lines)", len(lines)), nil
	}
	last := min(len(lines), first-1+limit)
	var b strings.Builder
	for i := first; i <= last; i++ {
		fmt.Fprintf(&b, "%6d\t%s\n", i, lines[i-1])
	}
	if last < len(lines) {
		fmt.Fprintf(&b, "(%d more lines; continue with offset %d)\n", len(lines)-last, last+1)
	}
	return b.String(), nil
}

type listArgs struct {
	Path string `json:"path"`
}

func (f files) list(_ context.Context, _ domain.AgentID, a listArgs) (string, error) {
	p, err := relStrict(a.Path)
	if err != nil {
		return "", err
	}
	entries, err := fs.ReadDir(f.ws.FS(), p)
	if err != nil {
		return "", err
	}
	out := make([]string, 0, min(len(entries), f.cfg.ListMaxEntries))
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() {
			name += "/"
		}
		out = append(out, name)
	}
	return f.capped(out, len(entries)), nil
}

// capped joins lines, keeping at most ListMaxEntries and saying how many
// were left out of total.
func (f files) capped(lines []string, total int) string {
	if len(lines) > f.cfg.ListMaxEntries {
		lines = lines[:f.cfg.ListMaxEntries]
	}
	s := strings.Join(lines, "\n")
	if total > len(lines) {
		s += fmt.Sprintf("\n(%d more)", total-len(lines))
	}
	return s
}

// walk visits every file under root, skipping configured directories.
func (f files) walk(ctx context.Context, root string, visit func(p string, d fs.DirEntry) error) error {
	return fs.WalkDir(f.ws.FS(), root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.IsDir() {
			if p != root && slices.Contains(f.cfg.SkipDirs, d.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		return visit(p, d)
	})
}

type globArgs struct {
	Pattern string `json:"pattern"`
}

func (f files) glob(ctx context.Context, _ domain.AgentID, a globArgs) (string, error) {
	if _, err := path.Match(strings.ReplaceAll(a.Pattern, "**", "*"), ""); err != nil {
		return "", fmt.Errorf("%w: %v", ErrBadArgs, err) //nolint:errorlint // detail for the model
	}
	var out []string
	err := f.walk(ctx, ".", func(p string, _ fs.DirEntry) error {
		if matchGlob(a.Pattern, p) {
			out = append(out, p)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return f.capped(out, len(out)), nil
}

type grepArgs struct {
	Pattern string `json:"pattern"`
	Path    string `json:"path"`
	Glob    string `json:"glob"`
}

// errEnough stops a search that has all the matches it may return.
var errEnough = errors.New("enough matches")

func (f files) grep(ctx context.Context, _ domain.AgentID, a grepArgs) (string, error) {
	re, err := regexp.Compile(a.Pattern)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrBadArgs, err) //nolint:errorlint // detail for the model
	}
	root, err := relStrict(a.Path)
	if err != nil {
		return "", err
	}
	var out []string
	more := false
	err = f.walk(ctx, root, func(p string, d fs.DirEntry) error {
		if a.Glob != "" && !matchGlob(a.Glob, p) {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() > int64(f.cfg.GrepMaxFileSize) {
			return nil //nolint:nilerr // unreadable and huge files are skipped
		}
		data, err := f.ws.Read(ctx, p)
		if err != nil || isBinary(data) {
			return nil //nolint:nilerr // unreadable and binary files are skipped
		}
		for i, line := range strings.Split(string(data), "\n") {
			if !re.MatchString(line) {
				continue
			}
			if len(out) == f.cfg.GrepMaxMatches {
				more = true
				return errEnough
			}
			out = append(out, p+":"+strconv.Itoa(i+1)+": "+strings.TrimRight(line, "\r"))
		}
		return nil
	})
	if err != nil && !errors.Is(err, errEnough) {
		return "", err
	}
	s := strings.Join(out, "\n")
	if more {
		s += fmt.Sprintf("\n(stopped at %d matches)", f.cfg.GrepMaxMatches)
	}
	if s == "" {
		s = "(no matches)"
	}
	return s, nil
}

type writeArgs struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

func (f files) write(ctx context.Context, agent domain.AgentID, a writeArgs) (string, error) {
	p, err := relStrict(a.Path)
	if err != nil {
		return "", err
	}
	if err := f.ws.Write(ctx, agent, p, []byte(a.Content)); err != nil {
		return "", err
	}
	return fmt.Sprintf("wrote %d bytes to %s", len(a.Content), p), nil
}

type editArgs struct {
	Path string `json:"path"`
	Old  string `json:"old"`
	New  string `json:"new"`
}

func (f files) edit(ctx context.Context, agent domain.AgentID, a editArgs) (string, error) {
	p, err := relStrict(a.Path)
	if err != nil {
		return "", err
	}
	if a.Old == "" {
		return "", fmt.Errorf("%w: old is empty", ErrBadArgs)
	}
	data, err := f.ws.Read(ctx, p)
	if err != nil {
		return "", err
	}
	switch n := strings.Count(string(data), a.Old); n {
	case 0:
		return "", ErrNotFound
	case 1:
	default:
		return "", fmt.Errorf("%w: it occurs %d times", ErrAmbiguous, n)
	}
	updated := strings.Replace(string(data), a.Old, a.New, 1)
	if err := f.ws.Write(ctx, agent, p, []byte(updated)); err != nil {
		return "", err
	}
	return "edited " + p, nil
}
