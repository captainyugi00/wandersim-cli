package app

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/buildinfo"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/governor"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/internal/tui"
)

type fakeReleases struct {
	rels   []ports.Release
	err    error
	opened int
}

func (f *fakeReleases) Releases(context.Context) ([]ports.Release, error) { return f.rels, f.err }

func (f *fakeReleases) open(config.Config, string) (ports.ReleaseSource, func(), error) {
	f.opened++
	return f, func() {}, nil
}

func testUpdates(t *testing.T, src *fakeReleases, version string, released bool) updates {
	t.Helper()
	return updates{
		cfg: config.Defaults(), stateDir: t.TempDir(), open: src.open, clock: ports.SystemClock{},
		info: buildinfo.Info{Version: version, Released: released},
	}
}

func runUpdateCmd(u updates, args ...string) (ExitCode, string, string) {
	var out, errOut bytes.Buffer
	code := runUpdate(context.Background(), args, IO{In: strings.NewReader(""), Out: &out, Err: &errOut}, u)
	return code, out.String(), errOut.String()
}

func TestUpdateCheckCommand(t *testing.T) {
	rels := []ports.Release{{Tag: "v0.2.0", Page: "https://x/v0.2.0"}, {Tag: "v0.3.0-rc.1", Prerelease: true}}
	cases := []struct {
		name     string
		src      *fakeReleases
		version  string
		released bool
		code     ExitCode
		want     string
	}{
		{"newer", &fakeReleases{rels: rels}, "v0.1.0", true, ExitOK, "v0.2.0 is available (you have v0.1.0) · https://x/v0.2.0"},
		{"current", &fakeReleases{rels: rels}, "v0.2.0", true, ExitOK, "v0.2.0 is up to date"},
		{"none", &fakeReleases{}, "v0.2.0", true, ExitOK, "no releases on the stable channel"},
		{"dev", &fakeReleases{rels: rels}, "dev", false, ExitOK, "development build (dev)"},
		{"offline", &fakeReleases{err: errors.New("sidecar unavailable")}, "v0.1.0", true, ExitError, "update check failed: sidecar unavailable"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code, out, errOut := runUpdateCmd(testUpdates(t, c.src, c.version, c.released), "--check")
			if code != c.code || !strings.Contains(out+errOut, c.want) {
				t.Fatalf("exit %d, out %q, err %q; want %d and %q", code, out, errOut, c.code, c.want)
			}
		})
	}
}

func TestUpdateBadFlag(t *testing.T) {
	if code, _, _ := runUpdateCmd(testUpdates(t, &fakeReleases{}, "v0.1.0", true), "--nope"); code != ExitUsage {
		t.Fatalf("exit = %d, want %d", code, ExitUsage)
	}
}

func TestWatchHintsOnlyReleasedBuilds(t *testing.T) {
	rels := []ports.Release{{Tag: "v0.2.0"}}
	cases := []struct {
		name     string
		released bool
		policy   domain.UpdatePolicy
		want     string
	}{
		{"released", true, domain.PolicyNotify, "v0.2.0"},
		{"dev build", false, domain.PolicyNotify, ""},
		{"policy off", true, domain.PolicyOff, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			src := &fakeReleases{rels: rels}
			u := testUpdates(t, src, "v0.1.0", c.released)
			u.cfg.Update.Policy = c.policy
			gov := governor.New(context.Background(), u.cfg.Runtime, nil)
			got := make(chan string, 1)
			u.watch(context.Background(), gov, func(msg tea.Msg) {
				if m, ok := msg.(tui.UpdateMsg); ok {
					got <- m.Version
				}
			})
			var version string
			if c.want != "" {
				select {
				case version = <-got:
				case <-time.After(10 * time.Second):
				}
			}
			gov.Close()
			if version != c.want {
				t.Fatalf("hint = %q, want %q", version, c.want)
			}
			if c.want == "" && src.opened != 0 {
				t.Fatal("checked without need")
			}
		})
	}
}
