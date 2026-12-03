package app

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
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
	"github.com/captainyugi00/wandersim-cli/internal/update"
)

// fakeReleases is a release source with assets held in memory.
type fakeReleases struct {
	rels   []ports.Release
	files  map[string][]byte
	err    error
	opened int
}

func (f *fakeReleases) Releases(context.Context) ([]ports.Release, error) { return f.rels, f.err }

func (f *fakeReleases) Open(_ context.Context, a ports.ReleaseAsset) (io.ReadCloser, error) {
	b, ok := f.files[a.URL]
	if !ok {
		return nil, fmt.Errorf("no asset %s", a.URL)
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

func (f *fakeReleases) open(config.Config, string) (ports.ReleaseSource, func(), error) {
	f.opened++
	return f, func() {}, nil
}

const (
	oldExe = "wandersim v0.1.0"
	newExe = "wandersim v0.2.0"
)

// testUpdates is an updater for a binary at version, on goos, whose
// executable is a temp file holding oldExe.
func testUpdates(t *testing.T, src *fakeReleases, version string, released bool, goos string) updates {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "wandersim")
	if err := os.WriteFile(exe, []byte(oldExe), 0o755); err != nil {
		t.Fatal(err)
	}
	return updates{
		cfg: config.Defaults(), stateDir: t.TempDir(), open: src.open, clock: ports.SystemClock{},
		info: buildinfo.Info{Version: version, Released: released},
		exe:  func() (string, error) { return exe, nil }, goos: goos, goarch: "amd64",
	}
}

// publish adds v0.2.0 with an archive for u's platform holding newExe;
// corrupt makes checksums.txt disagree with the archive.
func publish(t *testing.T, src *fakeReleases, u updates, corrupt bool) {
	t.Helper()
	l := u.layout()
	v, _ := update.ParseVersion("v0.2.0")
	name := l.ArchiveName(v)
	var archive []byte
	switch l.Format {
	case domain.ArchiveZip:
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		w, _ := zw.Create(l.Binary)
		_, _ = w.Write([]byte(newExe))
		_ = zw.Close()
		archive = buf.Bytes()
	case domain.ArchiveTarGz:
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		_ = tw.WriteHeader(&tar.Header{Name: l.Binary, Mode: 0o755, Size: int64(len(newExe)), Typeflag: tar.TypeReg})
		_, _ = tw.Write([]byte(newExe))
		_ = tw.Close()
		_ = gz.Close()
		archive = buf.Bytes()
	}
	sumOf := archive
	if corrupt {
		sumOf = []byte("tampered")
	}
	sum := sha256.Sum256(sumOf)
	src.rels = []ports.Release{{Tag: "v0.2.0", Page: "https://x/v0.2.0", Assets: []ports.ReleaseAsset{
		{Name: name, URL: "dl/" + name, Size: int64(len(archive))},
		{Name: l.Checksums, URL: "dl/sums"},
	}}}
	src.files = map[string][]byte{"dl/" + name: archive, "dl/sums": []byte(hex.EncodeToString(sum[:]) + "  " + name + "\n")}
}

func runUpdateCmd(u updates, args ...string) (ExitCode, string, string) {
	var out, errOut bytes.Buffer
	code := runUpdate(context.Background(), args, IO{In: strings.NewReader(""), Out: &out, Err: &errOut}, u)
	return code, out.String(), errOut.String()
}

func exeContent(t *testing.T, u updates) string {
	t.Helper()
	exe, _ := u.exe()
	b, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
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
			code, out, errOut := runUpdateCmd(testUpdates(t, c.src, c.version, c.released, "linux"), "--check")
			if code != c.code || !strings.Contains(out+errOut, c.want) {
				t.Fatalf("exit %d, out %q, err %q; want %d and %q", code, out, errOut, c.code, c.want)
			}
		})
	}
}

func TestUpdateBadFlags(t *testing.T) {
	u := testUpdates(t, &fakeReleases{}, "v0.1.0", true, "linux")
	for _, args := range [][]string{{"--nope"}, {"--check", "--rollback"}} {
		if code, _, _ := runUpdateCmd(u, args...); code != ExitUsage {
			t.Fatalf("%v: exit = %d, want %d", args, code, ExitUsage)
		}
	}
}

func TestUpdateInstallsAndRollsBackOnEveryOS(t *testing.T) {
	for _, goos := range []string{"linux", "darwin", windows} {
		t.Run(goos, func(t *testing.T) {
			src := &fakeReleases{}
			u := testUpdates(t, src, "v0.1.0", true, goos)
			publish(t, src, u, false)
			code, out, errOut := runUpdateCmd(u)
			if code != ExitOK || !strings.Contains(out, "updated to v0.2.0") || exeContent(t, u) != newExe {
				t.Fatalf("exit %d out %q err %q exe %q", code, out, errOut, exeContent(t, u))
			}
			for _, step := range []string{"checking", "downloading wandersim_0.2.0_" + goos + "_amd64", "verifying", "installing"} {
				if !strings.Contains(out, step) {
					t.Errorf("output lacks %q:\n%s", step, out)
				}
			}
			code, out, _ = runUpdateCmd(u, "--rollback")
			if code != ExitOK || !strings.Contains(out, "restored the previous version") || exeContent(t, u) != oldExe {
				t.Fatalf("rollback: exit %d out %q exe %q", code, out, exeContent(t, u))
			}
		})
	}
}

func TestUpdateChecksumMismatchKeepsTheOldBinary(t *testing.T) {
	src := &fakeReleases{}
	u := testUpdates(t, src, "v0.1.0", true, "linux")
	publish(t, src, u, true)
	code, _, errOut := runUpdateCmd(u)
	if code != ExitError || !strings.Contains(errOut, "checksum mismatch") || exeContent(t, u) != oldExe {
		t.Fatalf("exit %d err %q exe %q", code, errOut, exeContent(t, u))
	}
	if code, _, errOut := runUpdateCmd(u, "--rollback"); code != ExitError || !strings.Contains(errOut, "nothing to roll back") {
		t.Fatalf("rollback with no backup: exit %d err %q", code, errOut)
	}
}

func TestUpdateWhenNothingToDo(t *testing.T) {
	src := &fakeReleases{}
	current := testUpdates(t, src, "v0.2.0", true, "linux")
	publish(t, src, current, false)
	if code, out, _ := runUpdateCmd(current); code != ExitOK || !strings.Contains(out, "up to date") {
		t.Fatalf("exit %d out %q", code, out)
	}
	dev := testUpdates(t, src, "dev", false, "linux")
	if code, out, _ := runUpdateCmd(dev); code != ExitOK || !strings.Contains(out, "development build") || exeContent(t, dev) != oldExe {
		t.Fatalf("exit %d out %q", code, out)
	}
}

func TestWatchByPolicy(t *testing.T) {
	cases := []struct {
		name      string
		released  bool
		policy    domain.UpdatePolicy
		want      tui.UpdateMsg
		installed bool
	}{
		{"notify", true, domain.PolicyNotify, tui.UpdateMsg{Version: "v0.2.0"}, false},
		{"auto", true, domain.PolicyAuto, tui.UpdateMsg{Version: "v0.2.0", Installed: true}, true},
		{"dev build", false, domain.PolicyAuto, tui.UpdateMsg{}, false},
		{"policy off", true, domain.PolicyOff, tui.UpdateMsg{}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			src := &fakeReleases{}
			u := testUpdates(t, src, "v0.1.0", c.released, "linux")
			publish(t, src, u, false)
			u.cfg.Update.Policy = c.policy
			gov := governor.New(context.Background(), u.cfg.Runtime, nil)
			got := make(chan tui.UpdateMsg, 1)
			u.watch(context.Background(), gov, func(msg tea.Msg) {
				if m, ok := msg.(tui.UpdateMsg); ok {
					got <- m
				}
			})
			var msg tui.UpdateMsg
			if c.want.Version != "" {
				select {
				case msg = <-got:
				case <-time.After(10 * time.Second):
				}
			}
			gov.Close()
			if msg != c.want {
				t.Fatalf("hint = %+v, want %+v", msg, c.want)
			}
			if (exeContent(t, u) == newExe) != c.installed {
				t.Fatalf("installed = %v, want %v", exeContent(t, u) == newExe, c.installed)
			}
			if c.want.Version == "" && src.opened != 0 {
				t.Fatal("checked without need")
			}
		})
	}
}

func TestUpdateHostRunsInBackground(t *testing.T) {
	src := &fakeReleases{}
	u := testUpdates(t, src, "v0.1.0", true, windows)
	publish(t, src, u, false)
	gov := governor.New(context.Background(), u.cfg.Runtime, nil)
	defer gov.Close()
	r := &updateRun{u: u, gov: gov}
	r.StartUpdate()
	deadline := time.Now().Add(10 * time.Second)
	for !r.UpdateStatus().Done && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	s := r.UpdateStatus()
	if !s.Done || s.Err != nil || s.Version != "v0.2.0" || s.Progress.Stage != update.StageDone || exeContent(t, u) != newExe {
		t.Fatalf("status = %+v", s)
	}
}
