package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/adapters/pyenv"
	"github.com/captainyugi00/wandersim-cli/internal/adapters/wreq"
	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/doctor"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/governor"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/internal/tui"
	"github.com/captainyugi00/wandersim-cli/sidecar"
)

// setupCommand is the `wandersim setup` subcommand.
const setupCommand = "setup"

// newPyEnv returns the sidecar's Python environment under stateDir.
func newPyEnv(cfg config.Transport, stateDir string) *pyenv.Env {
	// Only "~" paths need home; without one they resolve from the root.
	home, _ := os.UserHomeDir()
	return pyenv.New(pyenv.Options{
		Dir: cfg.Bootstrap.ResolveDir(home, stateDir), Python: cfg.Python,
		Requirements: sidecar.Requirements(), Bootstrap: cfg.Bootstrap,
	})
}

// newSidecar returns a wreq transport on the installed sidecar sources.
// It runs on the private Python environment once one is ready, even if
// that happens after the transport was made. No process starts until
// the first request.
func newSidecar(cfg config.Transport, stateDir string, env *pyenv.Env) (*wreq.Transport, error) {
	dir, err := wreq.Install(sidecar.FS(), filepath.Join(stateDir, sidecarCacheDir))
	if err != nil {
		return nil, err
	}
	opts := wreq.FromConfig(cfg, dir)
	opts.Interpreter = env.Python
	return wreq.New(opts), nil
}

// needsSetup reports whether env must be provisioned: bootstrap is on,
// no private environment is ready and the configured Python cannot run
// the sidecar. sys describes the configured Python when it can.
func needsSetup(ctx context.Context, env *pyenv.Env, python string) (sys pyenv.Info, need bool) {
	if _, ok := env.Ready(); ok {
		return pyenv.Info{}, false
	}
	if info, err := env.Probe(ctx, python); err == nil && env.Compatible(info.Package) {
		return info, false
	}
	return pyenv.Info{}, true
}

// browserStep is setup's obscura step: the kit, and how to reach the
// network for the download (the wreq sidecar).
type browserStep struct {
	kit browserKit
	// transport opens a transport; done releases it.
	transport    func() (tr ports.Transport, done func(), err error)
	maxRedirects int
}

// newBrowserStep is the obscura step for this machine.
func newBrowserStep(cfg config.Config, stateDir string, env *pyenv.Env) (browserStep, error) {
	kit, err := newBrowserKit(cfg.Browser, stateDir)
	if err != nil {
		return browserStep{}, err
	}
	return browserStep{
		kit: kit, maxRedirects: cfg.Update.MaxRedirects,
		transport: func() (ports.Transport, func(), error) {
			tr, err := newSidecar(cfg.Transport, stateDir, env)
			if err != nil {
				return nil, nil, err
			}
			return tr, func() { _ = tr.Close() }, nil
		},
	}, nil
}

// runSetup implements `wandersim setup [--force]`: it makes sure the
// sidecar has a Python with wreq, provisioning the private environment
// when needed, then that obscura is there, installing the pinned
// release when it is not. It prints each stage.
func runSetup(ctx context.Context, args []string, stdio IO, cfg config.Config, env *pyenv.Env, browser browserStep) ExitCode {
	fs := flag.NewFlagSet(Name+" "+setupCommand, flag.ContinueOnError)
	fs.SetOutput(stdio.Err)
	force := fs.Bool("force", false, "build the private environment even if Python already has wreq")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return ExitOK
		}
		return ExitUsage
	}
	text, err := doctor.LoadText(assets.FS())
	if err != nil {
		_, _ = fmt.Fprintf(stdio.Err, "%s: %v\n", Name, err)
		return ExitError
	}
	if code := setupPython(ctx, stdio, text, cfg, env, *force); code != ExitOK {
		return code
	}
	return setupBrowser(ctx, stdio, text, browser)
}

// setupPython is setup's sidecar step.
func setupPython(ctx context.Context, stdio IO, text doctor.Text, cfg config.Config, env *pyenv.Env, force bool) ExitCode {
	out := func(s string) { _, _ = fmt.Fprintln(stdio.Out, s) }
	b := cfg.Transport.Bootstrap
	if !b.Enabled {
		out(text.Msg(doctor.MsgSetupDisabled, cfg.Transport.Python))
		return ExitOK
	}
	if !force {
		if sys, need := needsSetup(ctx, env, cfg.Transport.Python); !need {
			if sys.Path != "" {
				out(text.Msg(doctor.MsgSetupSystem, sys.Path, b.Package, sys.Package))
			} else {
				out(text.Stage(domain.SetupDone, env.Python()))
			}
			return ExitOK
		}
	}
	py, err := env.Provision(ctx, func(s domain.SetupStage) {
		if s != domain.SetupDone {
			out(text.Stage(s))
		}
	})
	switch {
	case err == nil:
		out(text.Stage(domain.SetupDone, py))
		return ExitOK
	case ctx.Err() != nil:
		_, _ = fmt.Fprintln(stdio.Err, text.Msg(doctor.MsgSetupCancelled))
	case errors.Is(err, pyenv.ErrNoPython):
		_, _ = fmt.Fprintln(stdio.Err, text.Msg(doctor.MsgSetupFailed, err))
		_, _ = fmt.Fprintln(stdio.Err, text.PythonHint(runtime.GOOS, b.MinPython))
	default:
		_, _ = fmt.Fprintln(stdio.Err, text.Msg(doctor.MsgSetupFailed, err))
	}
	return ExitError
}

// setupBrowser is setup's obscura step. A binary that browser.obscura
// names, one on PATH, or one installed before is used as is; the pinned
// release is installed only when none is found and browser.provision
// allows it. PATH is never touched.
func setupBrowser(ctx context.Context, stdio IO, text doctor.Text, step browserStep) ExitCode {
	out := func(s string) { _, _ = fmt.Fprintln(stdio.Out, s) }
	if path, err := step.kit.locate(); err == nil {
		out(text.BrowserStage(domain.BrowserDone, path))
		return ExitOK
	}
	if !step.kit.cfg.Provision {
		out(text.Msg(doctor.MsgBrowserDisabled))
		return ExitOK
	}
	if step.kit.buildErr != nil {
		out(text.Msg(doctor.MsgBrowserUnsupported, step.kit.buildErr))
		return ExitOK
	}
	tr, done, err := step.transport()
	if err != nil {
		_, _ = fmt.Fprintln(stdio.Err, text.Msg(doctor.MsgBrowserFailed, err))
		return ExitError
	}
	defer done()
	b := step.kit.build
	path, err := step.kit.install(ctx, tr, step.maxRedirects, func(s domain.BrowserStage) {
		switch s {
		case domain.BrowserDownload:
			out(text.BrowserStage(s, b.Version, b.Asset))
		case domain.BrowserUnpack:
			out(text.BrowserStage(s, b.Dir(step.kit.root)))
		case domain.BrowserVerify:
			out(text.BrowserStage(s))
		case domain.BrowserDone:
		}
	})
	switch {
	case err == nil:
		out(text.BrowserStage(domain.BrowserDone, path))
		return ExitOK
	case ctx.Err() != nil:
		_, _ = fmt.Fprintln(stdio.Err, text.Msg(doctor.MsgSetupCancelled))
	default:
		_, _ = fmt.Fprintln(stdio.Err, text.Msg(doctor.MsgBrowserFailed, err))
	}
	return ExitError
}

// provisionInBackground provisions what the shell lacks while it runs,
// on the governor's pool and net rations: the sidecar's environment,
// then obscura through the sidecar. The status bar follows each stage;
// it never blocks the shell, and ends with ctx (the shell closing),
// which also removes a half-built environment or install.
func provisionInBackground(ctx context.Context, cfg config.Config, env *pyenv.Env, gov *governor.Governor, send func(tea.Msg), browser backgroundBrowser) {
	if !cfg.Transport.Bootstrap.Enabled && !browser.wanted() {
		return
	}
	_ = gov.Submit(ctx, func(pool context.Context) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		defer context.AfterFunc(pool, cancel)()
		_ = gov.Do(ctx, governor.ClassNet, func(ctx context.Context) error {
			if cfg.Transport.Bootstrap.Enabled {
				if _, need := needsSetup(ctx, env, cfg.Transport.Python); need {
					_, err := env.Provision(ctx, func(s domain.SetupStage) { send(tui.SetupMsg{Stage: s}) })
					if err != nil {
						if ctx.Err() == nil {
							send(tui.SetupMsg{Failed: true})
						}
						return nil
					}
				}
			}
			browser.install(ctx, send)
			return nil
		})
	})
}

// backgroundBrowser is the shell's obscura install: it runs only when
// obscura is missing, browser.provision allows it and the platform has
// a build.
type backgroundBrowser struct {
	kit   browserKit
	state *browserState
	// tr is the shell's transport (the wreq sidecar).
	tr           ports.Transport
	maxRedirects int
	// ready runs once obscura is installed, to offer the browser tools.
	ready func()
}

// wanted reports whether there is anything to install.
func (b backgroundBrowser) wanted() bool {
	return b.kit.cfg.Provision && b.kit.buildErr == nil && b.state != nil && !b.state.available()
}

func (b backgroundBrowser) install(ctx context.Context, send func(tea.Msg)) {
	if !b.wanted() || b.state.refresh() {
		return
	}
	_, err := b.kit.install(ctx, b.tr, b.maxRedirects, func(s domain.BrowserStage) { send(tui.BrowserSetupMsg{Stage: s}) })
	switch {
	case err == nil:
		if b.state.refresh() && b.ready != nil {
			b.ready()
		}
	case ctx.Err() == nil:
		send(tui.BrowserSetupMsg{Failed: true})
	}
}
