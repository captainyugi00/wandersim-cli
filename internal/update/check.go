// Package update checks GitHub Releases for newer versions of the CLI.
// It depends only on ports: the release source and clock are injected
// by internal/app, so tests run without a network.
package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// ErrDevBuild is returned for binaries not built by the release
// pipeline: they never report updates.
var ErrDevBuild = errors.New("update: development build")

// Stamp is the remembered answer of the last successful check.
type Stamp struct {
	Checked time.Time            `json:"checked"`
	Channel domain.UpdateChannel `json:"channel"`
	// Latest is the newest tag on the channel; empty when there was none.
	Latest string `json:"latest"`
	Page   string `json:"page"`
}

// Cache keeps the last Stamp between runs.
type Cache interface {
	Load() (Stamp, error)
	Save(Stamp) error
}

// Options configures a Checker.
type Options struct {
	Source ports.ReleaseSource
	Clock  ports.Clock
	Cache  Cache
	// Current is the running version; Released says whether the release
	// pipeline built it.
	Current  string
	Released bool
	Channel  domain.UpdateChannel
	// Interval is how long a stamp is reused before asking again.
	Interval time.Duration
}

// Checker answers "is there a newer version?".
type Checker struct{ opts Options }

// NewChecker returns a checker.
func NewChecker(opts Options) *Checker { return &Checker{opts: opts} }

// Result is a check's answer.
type Result struct {
	Current Version
	// Latest is the newest version on the channel.
	Latest Version
	// Page is Latest's release page.
	Page string
	// Found is false when the channel has no release yet.
	Found bool
	// Newer is true when Latest outranks Current.
	Newer bool
}

// Check returns the newest release on the channel. Unless force is set,
// an answer younger than the interval is reused without a request.
func (c *Checker) Check(ctx context.Context, force bool) (Result, error) {
	if !c.opts.Released {
		return Result{}, ErrDevBuild
	}
	cur, err := ParseVersion(c.opts.Current)
	if err != nil {
		return Result{}, fmt.Errorf("%w: %w", ErrDevBuild, err)
	}
	now := c.opts.Clock.Now()
	stamp, err := c.opts.Cache.Load()
	fresh := err == nil && stamp.Channel == c.opts.Channel && now.Sub(stamp.Checked) < c.opts.Interval && !stamp.Checked.After(now)
	if force || !fresh {
		rels, err := c.opts.Source.Releases(ctx)
		if err != nil {
			return Result{}, err
		}
		stamp = Stamp{Checked: now, Channel: c.opts.Channel}
		if rel, v, ok := Latest(rels, c.opts.Channel); ok {
			stamp.Latest, stamp.Page = v.String(), rel.Page
		}
		// A cache that cannot be written only costs a repeat request.
		_ = c.opts.Cache.Save(stamp)
	}
	res := Result{Current: cur, Page: stamp.Page}
	if latest, err := ParseVersion(stamp.Latest); err == nil {
		res.Latest, res.Found = latest, true
		res.Newer = latest.Compare(cur) > 0
	}
	return res, nil
}

// Latest picks the highest version among rels on channel ch. The stable
// channel skips anything GitHub or the tag marks as a pre-release; tags
// that are not versions are ignored.
func Latest(rels []ports.Release, ch domain.UpdateChannel) (ports.Release, Version, bool) {
	var (
		best    ports.Release
		bestVer Version
		found   bool
	)
	for _, r := range rels {
		v, err := ParseVersion(r.Tag)
		if err != nil || !accepts(ch, r, v) {
			continue
		}
		if !found || v.Compare(bestVer) > 0 {
			best, bestVer, found = r, v, true
		}
	}
	return best, bestVer, found
}

func accepts(ch domain.UpdateChannel, r ports.Release, v Version) bool {
	switch ch {
	case domain.ChannelStable:
		return !r.Prerelease && !v.Prerelease()
	case domain.ChannelPrerelease:
		return true
	default:
		return false
	}
}

// FileCache keeps the stamp in a JSON file, replaced atomically.
type FileCache struct{ Path string }

const (
	cacheDirPerm  = 0o700
	cacheFilePerm = 0o600
)

// Load implements Cache. A missing file is an empty stamp.
func (f FileCache) Load() (Stamp, error) {
	raw, err := os.ReadFile(f.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return Stamp{}, nil
	}
	if err != nil {
		return Stamp{}, err
	}
	var s Stamp
	if err := json.Unmarshal(raw, &s); err != nil {
		return Stamp{}, fmt.Errorf("update: %s: %w", f.Path, err)
	}
	return s, nil
}

// Save implements Cache.
func (f FileCache) Save(s Stamp) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	dir := filepath.Dir(f.Path)
	if err := os.MkdirAll(dir, cacheDirPerm); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(f.Path)+".*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(raw)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr, os.Chmod(tmp.Name(), cacheFilePerm)); err != nil {
		return errors.Join(err, os.Remove(tmp.Name()))
	}
	if err := os.Rename(tmp.Name(), f.Path); err != nil {
		return errors.Join(err, os.Remove(tmp.Name()))
	}
	return nil
}
