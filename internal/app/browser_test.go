package app

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/adapters/obscura"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/chat"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/manual"
	"github.com/captainyugi00/wandersim-cli/internal/tui"
)

// Where the fake release lives: GitHub's download URL redirects to the
// object store, as the real one does.
const (
	fakeReleaseURL = "https://github.com/h4ckf0r0day/obscura/releases/download/v9.9.9/obscura-x86_64-windows.zip"
	fakeObjectURL  = "https://objects.example.test/obscura-x86_64-windows.zip"
	fakeVersion    = "v9.9.9"
)

// releaseServer is a fake transport serving the release: a redirect,
// then the archive's bytes.
type releaseServer struct {
	archive []byte
	gets    atomic.Int32
}

func (s *releaseServer) Do(_ context.Context, req ports.HTTPRequest) (*ports.HTTPResponse, error) {
	switch req.URL {
	case fakeReleaseURL:
		h := http.Header{}
		h.Set("Location", fakeObjectURL)
		return &ports.HTTPResponse{Status: http.StatusFound, Header: h, Body: io.NopCloser(strings.NewReader(""))}, nil
	case fakeObjectURL:
		s.gets.Add(1)
		return &ports.HTTPResponse{Status: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(s.archive))}, nil
	default:
		return &ports.HTTPResponse{Status: http.StatusNotFound, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
	}
}

func (*releaseServer) Close() error { return nil }

// fakeArchive is a release zip holding files.
func fakeArchive(t *testing.T, files ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, f := range files {
		fw, err := w.Create(f)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write([]byte("bytes of " + f)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// notOnPath finds nothing, so only the installed release counts.
func notOnPath(string) (string, error) { return "", exec.ErrNotFound }

// fakeKit is a browser kit pinned to archive, installing under a fresh
// root, with nothing on PATH.
func fakeKit(t *testing.T, archive []byte) browserKit {
	t.Helper()
	sum := sha256.Sum256(archive)
	return browserKit{
		cfg: config.Defaults().Browser, root: t.TempDir(), lookPath: notOnPath,
		build: obscura.Build{
			Platform: obscura.Platform{
				OS: "windows", Arch: "x86_64", Format: domain.ArchiveZip, Binary: "obscura.exe",
				Files: []string{"obscura.exe", "obscura-worker.exe"},
			},
			Version: fakeVersion, Variant: domain.VariantPlain, Asset: "obscura-x86_64-windows.zip",
			URL: fakeReleaseURL, Sum: sum[:],
		},
	}
}

func fakeStep(kit browserKit, srv *releaseServer) browserStep {
	return browserStep{
		kit: kit, maxRedirects: config.Defaults().Update.MaxRedirects,
		transport: func() (ports.Transport, func(), error) { return srv, func() {}, nil },
	}
}

// onPathBrowser is a browser step that finds obscura on PATH, so setup
// downloads nothing.
func onPathBrowser(t *testing.T) browserStep {
	t.Helper()
	kit := fakeKit(t, nil)
	kit.lookPath = func(string) (string, error) { return "/usr/bin/obscura", nil }
	return browserStep{kit: kit, transport: func() (ports.Transport, func(), error) {
		t.Error("setup opened the network for a browser on PATH")
		return nil, nil, errors.New("no network")
	}}
}

// pythonReady is the setup the sidecar step leaves alone.
func pythonReady(t *testing.T, cfg config.Config) fakePython {
	t.Helper()
	return fakePython{"python": newPyEnv(cfg.Transport, t.TempDir()).Pinned()}
}

func TestSetupInstallsBrowser(t *testing.T) {
	cfg := config.Defaults()
	srv := &releaseServer{archive: fakeArchive(t, "obscura.exe", "obscura-worker.exe", "vcruntime140.dll")}
	kit := fakeKit(t, srv.archive)
	env := pythonReady(t, cfg).env(t, cfg)
	run := func() string {
		t.Helper()
		var out, errOut bytes.Buffer
		if code := runSetup(context.Background(), nil, IO{Out: &out, Err: &errOut}, cfg, env, fakeStep(kit, srv)); code != ExitOK {
			t.Fatalf("exit %d:\n%s%s", code, out.String(), errOut.String())
		}
		return out.String()
	}
	got := run()
	exe := filepath.Join(kit.root, "obscura-"+fakeVersion+"-plain", "obscura.exe")
	for _, want := range []string{"downloading obscura " + fakeVersion, "SHA-256", "unpacking", "browser ready: " + exe} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if _, err := os.Stat(exe); err != nil {
		t.Fatal(err)
	}
	// Only the expected files were unpacked.
	if _, err := os.Stat(filepath.Join(filepath.Dir(exe), "vcruntime140.dll")); err == nil {
		t.Fatal("unpacked a file the platform does not list")
	}
	// A second run finds it and downloads nothing.
	again := run()
	if !strings.Contains(again, "browser ready: "+exe) || strings.Contains(again, "downloading") || srv.gets.Load() != 1 {
		t.Fatalf("re-run downloaded %d times:\n%s", srv.gets.Load(), again)
	}
}

func TestSetupBrowserRefusals(t *testing.T) {
	cfg := config.Defaults()
	good := fakeArchive(t, "obscura.exe", "obscura-worker.exe")
	tests := map[string]struct {
		edit func(*browserKit, *releaseServer)
		code ExitCode
		want string
	}{
		"hash mismatch": {
			edit: func(_ *browserKit, s *releaseServer) {
				s.archive = fakeArchive(t, "obscura.exe", "obscura-worker.exe", "evil.dll")
			},
			code: ExitError, want: "checksum mismatch",
		},
		"unsupported platform": {
			edit: func(k *browserKit, _ *releaseServer) {
				k.buildErr = obscura.ErrUnsupported
			},
			code: ExitOK, want: "no pinned build",
		},
		"provisioning off": {
			edit: func(k *browserKit, _ *releaseServer) { k.cfg.Provision = false },
			code: ExitOK, want: "browser.provision is off",
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			srv := &releaseServer{archive: good}
			kit := fakeKit(t, good)
			tc.edit(&kit, srv)
			var out, errOut bytes.Buffer
			code := runSetup(context.Background(), nil, IO{Out: &out, Err: &errOut}, cfg, pythonReady(t, cfg).env(t, cfg), fakeStep(kit, srv))
			all := out.String() + errOut.String()
			if code != tc.code || !strings.Contains(all, tc.want) {
				t.Fatalf("exit %d, want %d; output:\n%s", code, tc.code, all)
			}
			if left, _ := os.ReadDir(kit.root); len(left) != 0 {
				t.Fatalf("left behind %v", left)
			}
		})
	}
}

// specTools offers a fixed list of tools.
type specTools []domain.ToolName

func (s specTools) Specs() []domain.ToolSpec {
	out := make([]domain.ToolSpec, 0, len(s))
	for _, n := range s {
		out = append(out, domain.ToolSpec{Name: n})
	}
	return out
}

func (specTools) Run(_ context.Context, c domain.ToolCall) domain.ToolResult {
	return domain.ToolResult{CallID: c.ID, Content: "ran"}
}

var _ chat.Tools = specTools{}

func names(t chat.Tools) []domain.ToolName {
	out := make([]domain.ToolName, 0, len(t.Specs()))
	for _, s := range t.Specs() {
		out = append(out, s.Name)
	}
	return out
}

// TestBrowserStateFollowsTheInstall: without obscura the browser tools
// are hidden and the environment says how to get it; once the release
// is installed (as setup does in the background) a refresh offers them
// on the same toolset, with the pinned version.
func TestBrowserStateFollowsTheInstall(t *testing.T) {
	srv := &releaseServer{archive: fakeArchive(t, "obscura.exe", "obscura-worker.exe")}
	kit := fakeKit(t, srv.archive)
	state := newBrowserState(kit)
	tools := state.visible(specTools{"read_file", "browser_navigate", "browser_read_page"})
	if state.available() || !slices.Equal(names(tools), []domain.ToolName{"read_file"}) {
		t.Fatalf("without obscura: available %v, tools %v", state.available(), names(tools))
	}
	if res := tools.Run(context.Background(), domain.ToolCall{Name: "browser_navigate"}); !res.IsError {
		t.Fatalf("a hidden browser tool ran: %+v", res)
	}
	if f := state.facts(); f.Available {
		t.Fatalf("facts = %+v", f)
	}

	var mu sync.Mutex
	var msgs []tea.Msg
	send := func(m tea.Msg) { mu.Lock(); msgs = append(msgs, m); mu.Unlock() }
	readied := false
	bg := backgroundBrowser{kit: kit, state: state, tr: srv, maxRedirects: 3, ready: func() { readied = true }}
	if !bg.wanted() {
		t.Fatal("nothing to install")
	}
	bg.install(context.Background(), send)
	if !readied || !state.available() || len(names(tools)) != 3 {
		t.Fatalf("after install: ready %v, available %v, tools %v", readied, state.available(), names(tools))
	}
	if f := state.facts(); f != (manual.Browser{Available: true, Version: fakeVersion}) {
		t.Fatalf("facts = %+v", f)
	}
	want := []tea.Msg{
		tui.BrowserSetupMsg{Stage: domain.BrowserDownload},
		tui.BrowserSetupMsg{Stage: domain.BrowserVerify},
		tui.BrowserSetupMsg{Stage: domain.BrowserUnpack},
		tui.BrowserSetupMsg{Stage: domain.BrowserDone},
	}
	if !slices.Equal(msgs, want) {
		t.Fatalf("status messages %v", msgs)
	}
	if bg.wanted() {
		t.Fatal("still wants to install after installing")
	}
}

func TestBackgroundBrowserFailureShows(t *testing.T) {
	srv := &releaseServer{archive: fakeArchive(t, "obscura.exe")}
	kit := fakeKit(t, fakeArchive(t, "obscura.exe", "obscura-worker.exe"))
	state := newBrowserState(kit)
	var last tea.Msg
	backgroundBrowser{kit: kit, state: state, tr: srv, maxRedirects: 3}.install(context.Background(), func(m tea.Msg) { last = m })
	if last != (tui.BrowserSetupMsg{Failed: true}) || state.available() {
		t.Fatalf("last message %v, available %v", last, state.available())
	}
}

// TestManualBrowsingSection: the browsing section is there only when
// the agent has browser tools; without them the manual says how the
// user gets them.
func TestManualBrowsingSection(t *testing.T) {
	cfg := config.Defaults()
	with, err := runtimeManual(cfg, mainAgent, specTools{"read_file", "browser_navigate"}.Specs(), nil)
	if err != nil {
		t.Fatal(err)
	}
	without, err := runtimeManual(cfg, mainAgent, specTools{"read_file"}.Specs(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(with, "`browser_navigate`") || !strings.Contains(with, "## Browsing") || strings.Contains(with, "No browser is installed") {
		t.Fatalf("with a browser:\n%s", with)
	}
	if !strings.Contains(without, "No browser is installed") || !strings.Contains(without, "`wandersim setup`") {
		t.Fatalf("without a browser:\n%s", without)
	}
}

// TestEnvironmentBrowserLine covers both browser lines.
func TestEnvironmentBrowserLine(t *testing.T) {
	e := testEnvironment(t, "linux", "/w")
	tests := []struct {
		b    *manual.Browser
		want string
	}{
		{nil, "- Browser: not installed (the user can run `wandersim setup`)"},
		{&manual.Browser{}, "- Browser: not installed (the user can run `wandersim setup`)"},
		{&manual.Browser{Available: true, Version: "v0.2.8"}, "- Browser: obscura v0.2.8 available"},
		{&manual.Browser{Available: true}, "- Browser: obscura available"},
	}
	for _, tt := range tests {
		e.browser = nil
		if tt.b != nil {
			b := *tt.b
			e.browser = func() manual.Browser { return b }
		}
		out, err := e.tmpl.Render(e.facts(context.Background(), "", "m"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, tt.want) {
			t.Errorf("%+v: no %q in\n%s", tt.b, tt.want, out)
		}
	}
}

// TestDoctorObscura: doctor finds obscura as the shell does and runs it
// for its version.
func TestDoctorObscura(t *testing.T) {
	tests := map[string]struct {
		path    string
		version error
		want    string
	}{
		"installed": {path: `C:\state\bin\obscura-v0.2.8-plain\obscura.exe`, want: `  ok  obscura    obscura 0.2.8 · C:\state\bin\obscura-v0.2.8-plain\obscura.exe`},
		"missing":   {want: "warn  obscura    not found · browser tools are off; run wandersim setup"},
		"broken":    {path: "/x/obscura", version: errors.New("exec format error"), want: "warn  obscura    /x/obscura · does not run: exec format error · run wandersim setup"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			rig := testRig(t, fakePython{}, nil, fakeKeys{})
			rig.obscura = func() (string, error) {
				if tc.path == "" {
					return "", obscura.ErrNotInstalled
				}
				return tc.path, nil
			}
			rig.obscuraVersion = func(context.Context, string) (string, error) { return "obscura 0.2.8", tc.version }
			var out bytes.Buffer
			_ = rig.run(context.Background(), IO{Out: &out, Err: io.Discard})
			if !strings.Contains(out.String(), tc.want) {
				t.Fatalf("no %q in\n%s", tc.want, out.String())
			}
		})
	}
}
