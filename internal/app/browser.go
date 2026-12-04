package app

import (
	"context"
	"os"
	"runtime"
	"sync/atomic"

	"github.com/captainyugi00/wandersim-cli/internal/adapters/github"
	"github.com/captainyugi00/wandersim-cli/internal/adapters/obscura"
	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/chat"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/manual"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/tools"
)

// browserKit is obscura on this machine (docs/adr/0005): the pinned
// release's build for this platform and variant, where setup installs
// it, and how the binary is found.
type browserKit struct {
	cfg config.Browser
	// build is the pinned build for this platform; buildErr says why
	// there is none (obscura.ErrUnsupported).
	build    obscura.Build
	buildErr error
	// root is browser.install_dir, resolved.
	root string
	// lookPath, in tests, replaces exec.LookPath.
	lookPath func(string) (string, error)
}

// newBrowserKit loads the pinned release and picks the build for this
// platform.
func newBrowserKit(cfg config.Browser, stateDir string) (browserKit, error) {
	rel, err := obscura.LoadRelease(assets.FS())
	if err != nil {
		return browserKit{}, err
	}
	// Only "~" paths need home; without one they resolve from the root.
	home, _ := os.UserHomeDir()
	k := browserKit{cfg: cfg, root: cfg.ResolveInstallDir(home, stateDir)}
	k.build, k.buildErr = rel.Build(runtime.GOOS, runtime.GOARCH, cfg.Variant)
	return k, nil
}

// installed is the executable setup installs, or "" on a platform the
// release does not cover.
func (k browserKit) installed() string {
	if k.buildErr != nil {
		return ""
	}
	return k.build.Exe(k.root)
}

// options configures the obscura manager.
func (k browserKit) options(handles obscura.Handles) obscura.Options {
	o := obscura.FromConfig(k.cfg, k.installed(), handles)
	o.LookPath = k.lookPath
	return o
}

// locate finds obscura: browser.obscura, PATH, then the installed
// release. It only looks at the file system.
func (k browserKit) locate() (string, error) { return obscura.Locate(k.options(nil)) }

// version is what the environment says of the binary at path: the
// pinned version for the release setup installed, else nothing (only
// doctor runs a binary to ask).
func (k browserKit) version(path string) string {
	if path != "" && path == k.installed() {
		return k.build.Version
	}
	return ""
}

// install downloads, verifies and installs the pinned build through tr
// (the wreq sidecar), within browser.download_timeout.
func (k browserKit) install(ctx context.Context, tr ports.Transport, maxRedirects int, progress func(domain.BrowserStage)) (string, error) {
	if k.buildErr != nil {
		return "", k.buildErr
	}
	ctx, cancel := context.WithTimeout(ctx, k.cfg.DownloadTimeout.Std())
	defer cancel()
	in := obscura.Installer{
		Source:      github.New(github.Options{Transport: tr, MaxRedirects: maxRedirects}),
		Root:        k.root,
		MaxDownload: int64(k.cfg.MaxDownload),
		Progress:    progress,
	}
	return in.Install(ctx, k.build)
}

// browserState is whether agents can browse: decided at session start
// from the file system, and again when setup finishes in the
// background. While it is off the browser tools are hidden from every
// agent, the manual leaves browsing out and the environment block says
// how the user turns it on.
type browserState struct {
	kit     browserKit
	on      atomic.Bool
	version atomic.Pointer[string]
}

// newBrowserState decides availability now.
func newBrowserState(kit browserKit) *browserState {
	s := &browserState{kit: kit}
	s.refresh()
	return s
}

// refresh looks for obscura again and reports whether it is there.
func (s *browserState) refresh() bool {
	path, err := s.kit.locate()
	v := s.kit.version(path)
	s.version.Store(&v)
	s.on.Store(err == nil)
	return err == nil
}

// available reports whether obscura was found.
func (s *browserState) available() bool { return s.on.Load() }

// off reports whether the browser tools are hidden.
func (s *browserState) off() bool { return !s.on.Load() }

// facts is what the environment block says about the browser.
func (s *browserState) facts() manual.Browser {
	b := manual.Browser{Available: s.available()}
	if v := s.version.Load(); v != nil && b.Available {
		b.Version = *v
	}
	return b
}

// visible is t without the browser tools while obscura is missing; the
// check runs on every call, so they come back once setup installs it.
func (s *browserState) visible(t chat.Tools) chat.Tools {
	return tools.HideWhile(t, tools.Browsing, s.off)
}
