package update

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

func TestParseVersion(t *testing.T) {
	good := map[string]string{
		"v1.2.3": "v1.2.3", "1.2.3": "v1.2.3", "v0.1.0-rc.1": "v0.1.0-rc.1", "v1.0.0+build.5": "v1.0.0",
	}
	for in, want := range good {
		v, err := ParseVersion(in)
		if err != nil || v.String() != want {
			t.Errorf("ParseVersion(%q) = %v, %v; want %s", in, v, err, want)
		}
	}
	for _, in := range []string{"dev", "", "v1.2", "v1.2.3.4", "v01.2.3", "v1.2.x", "v1.2.3-", "v1.2.3-a..b"} {
		if _, err := ParseVersion(in); !errors.Is(err, ErrBadVersion) {
			t.Errorf("ParseVersion(%q) err = %v, want ErrBadVersion", in, err)
		}
	}
}

func TestCompareFollowsSemVerPrecedence(t *testing.T) {
	// SemVer 2.0 §11 example, ascending.
	order := []string{
		"1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-alpha.beta", "1.0.0-beta", "1.0.0-beta.2",
		"1.0.0-beta.11", "1.0.0-rc.1", "1.0.0", "1.0.1", "1.1.0", "2.0.0",
	}
	for i := range order {
		for j := range order {
			a, _ := ParseVersion(order[i])
			b, _ := ParseVersion(order[j])
			want := 0
			if i < j {
				want = -1
			} else if i > j {
				want = 1
			}
			if got := a.Compare(b); got != want {
				t.Errorf("%s vs %s = %d, want %d", order[i], order[j], got, want)
			}
		}
	}
}

var releases = []ports.Release{
	{Tag: "v0.3.0-rc.1", Prerelease: true, Page: "p/rc"},
	{Tag: "v0.2.0", Page: "p/2"},
	{Tag: "nightly"},
	{Tag: "v0.1.0", Page: "p/1"},
}

func TestLatestByChannel(t *testing.T) {
	if _, v, ok := Latest(releases, domain.ChannelStable); !ok || v.String() != "v0.2.0" {
		t.Fatalf("stable = %v %v", v, ok)
	}
	if _, v, ok := Latest(releases, domain.ChannelPrerelease); !ok || v.String() != "v0.3.0-rc.1" {
		t.Fatalf("prerelease = %v %v", v, ok)
	}
	if _, _, ok := Latest(nil, domain.ChannelStable); ok {
		t.Fatal("found a release in an empty list")
	}
}

type fakeSource struct {
	rels  []ports.Release
	err   error
	calls int
}

func (f *fakeSource) Releases(context.Context) ([]ports.Release, error) {
	f.calls++
	return f.rels, f.err
}

func (*fakeSource) Open(context.Context, ports.ReleaseAsset) (io.ReadCloser, error) {
	return nil, errors.New("no assets")
}

type memCache struct{ s Stamp }

func (m *memCache) Load() (Stamp, error) { return m.s, nil }
func (m *memCache) Save(s Stamp) error   { m.s = s; return nil }

type clock struct{ t time.Time }

func (c *clock) Now() time.Time { return c.t }

func checker(src ports.ReleaseSource, c Cache, clk ports.Clock, current string, released bool) *Checker {
	return NewChecker(Options{
		Source: src, Clock: clk, Cache: c, Current: current, Released: released,
		Channel: domain.ChannelStable, Interval: time.Hour,
	})
}

func TestCheckReportsNewerAndThrottles(t *testing.T) {
	src := &fakeSource{rels: releases}
	clk := &clock{t: time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)}
	c := checker(src, &memCache{}, clk, "v0.1.0", true)
	res, err := c.Check(context.Background(), false)
	if err != nil || !res.Newer || res.Latest.String() != "v0.2.0" || res.Page != "p/2" {
		t.Fatalf("check = %+v, %v", res, err)
	}
	clk.t = clk.t.Add(30 * time.Minute)
	if _, err := c.Check(context.Background(), false); err != nil || src.calls != 1 {
		t.Fatalf("throttled check asked again: calls=%d err=%v", src.calls, err)
	}
	if _, err := c.Check(context.Background(), true); err != nil || src.calls != 2 {
		t.Fatalf("forced check did not ask: calls=%d", src.calls)
	}
	clk.t = clk.t.Add(2 * time.Hour)
	if _, err := c.Check(context.Background(), false); err != nil || src.calls != 3 {
		t.Fatalf("stale stamp reused: calls=%d", src.calls)
	}
}

func TestCheckUpToDate(t *testing.T) {
	c := checker(&fakeSource{rels: releases}, &memCache{}, &clock{}, "v0.2.0", true)
	if res, err := c.Check(context.Background(), false); err != nil || res.Newer {
		t.Fatalf("check = %+v, %v", res, err)
	}
}

func TestDevBuildsNeverReport(t *testing.T) {
	src := &fakeSource{rels: releases}
	for _, c := range []*Checker{
		checker(src, &memCache{}, &clock{}, "v0.1.0", false),
		checker(src, &memCache{}, &clock{}, "dev", true),
	} {
		if _, err := c.Check(context.Background(), true); !errors.Is(err, ErrDevBuild) {
			t.Fatalf("err = %v, want ErrDevBuild", err)
		}
	}
	if src.calls != 0 {
		t.Fatal("a dev build asked for releases")
	}
}

func TestCheckFailureIsNotCached(t *testing.T) {
	src := &fakeSource{err: errors.New("offline")}
	cache := &memCache{}
	c := checker(src, cache, &clock{t: time.Unix(1000, 0)}, "v0.1.0", true)
	if _, err := c.Check(context.Background(), false); err == nil {
		t.Fatal("offline check succeeded")
	}
	if !cache.s.Checked.IsZero() {
		t.Fatal("a failed check was remembered")
	}
}

func TestLoadText(t *testing.T) {
	if _, err := LoadText(assets.FS()); err != nil {
		t.Fatalf("embedded copy: %v", err)
	}
	partial := fstest.MapFS{TextFile: {Data: []byte(`{"newer":"%s"}`)}}
	if _, err := LoadText(partial); err == nil {
		t.Fatal("copy with missing keys loaded")
	}
}

func TestFileCacheRoundTrip(t *testing.T) {
	f := FileCache{Path: filepath.Join(t.TempDir(), "nested", "update.json")}
	if s, err := f.Load(); err != nil || !s.Checked.IsZero() {
		t.Fatalf("missing file = %+v, %v", s, err)
	}
	want := Stamp{Checked: time.Unix(42, 0).UTC(), Channel: domain.ChannelPrerelease, Latest: "v1.0.0", Page: "p"}
	if err := f.Save(want); err != nil {
		t.Fatal(err)
	}
	got, err := f.Load()
	if err != nil || got != want {
		t.Fatalf("load = %+v, %v; want %+v", got, err, want)
	}
}
