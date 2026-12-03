package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/adapters/github"
	"github.com/captainyugi00/wandersim-cli/internal/adapters/wreq"
	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/buildinfo"
	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/governor"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/internal/tui"
	"github.com/captainyugi00/wandersim-cli/internal/update"
	"github.com/captainyugi00/wandersim-cli/sidecar"
)

// updateCommand is the `wandersim update` subcommand.
const updateCommand = "update"

// Files under the state directory.
const (
	// updateStampFile remembers the last check, for throttling.
	updateStampFile = "update.json"
	// sidecarCacheDir holds the installed sidecar sources.
	sidecarCacheDir = "sidecar"
)

// windows is the GOOS whose running executables cannot be overwritten,
// only renamed, and whose executables end in exeSuffix.
const (
	windows   = "windows"
	exeSuffix = ".exe"
)

// releaseSourceFunc opens the release source; close releases it.
type releaseSourceFunc func(cfg config.Config, stateDir string) (src ports.ReleaseSource, close func(), err error)

// githubReleases reads GitHub Releases through a fresh wreq transport.
// The sidecar process starts on the first request only.
func githubReleases(cfg config.Config, stateDir string) (ports.ReleaseSource, func(), error) {
	dir, err := wreq.Install(sidecar.FS(), filepath.Join(stateDir, sidecarCacheDir))
	if err != nil {
		return nil, nil, err
	}
	tr := wreq.New(wreq.FromConfig(cfg.Transport, dir))
	src := github.New(github.Options{
		Transport: tr, API: cfg.Update.API, Repo: cfg.Update.Repo, PerPage: cfg.Update.Releases,
		MaxBody: int64(cfg.Update.MaxMetadata), MaxRedirects: cfg.Update.MaxRedirects,
	})
	return src, func() { _ = tr.Close() }, nil
}

// runningExe is the path of the running binary, symlinks resolved.
func runningExe() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}

// updates checks for and installs releases of one binary.
type updates struct {
	cfg      config.Config
	stateDir string
	info     buildinfo.Info
	open     releaseSourceFunc
	clock    ports.Clock
	// exe finds the binary to replace; goos and goarch pick its asset.
	exe          func() (string, error)
	goos, goarch string
}

// newUpdates returns the updater for the running binary.
func newUpdates(cfg config.Config, stateDir string) updates {
	return updates{
		cfg: cfg, stateDir: stateDir, info: buildinfo.Get(), open: githubReleases, clock: ports.SystemClock{},
		exe: runningExe, goos: runtime.GOOS, goarch: runtime.GOARCH,
	}
}

// check asks for the newest release, within the configured timeout.
// Development builds return update.ErrDevBuild without touching the
// network.
func (u updates) check(ctx context.Context, force bool) (update.Result, error) {
	if !u.info.Released {
		return update.Result{}, update.ErrDevBuild
	}
	src, closeSrc, err := u.open(u.cfg, u.stateDir)
	if err != nil {
		return update.Result{}, err
	}
	defer closeSrc()
	ctx, cancel := context.WithTimeout(ctx, u.cfg.Update.CheckTimeout.Std())
	defer cancel()
	return update.NewChecker(update.Options{
		Source: src, Clock: u.clock, Cache: update.FileCache{Path: filepath.Join(u.stateDir, updateStampFile)},
		Current: u.info.Version, Released: u.info.Released,
		Channel: u.cfg.Update.Channel, Interval: u.cfg.Update.CheckInterval.Std(),
	}).Check(ctx, force)
}

// install downloads, verifies and installs the newest release.
// progress hears about every step, the release's version included.
func (u updates) install(ctx context.Context, progress func(update.Progress)) error {
	if !u.info.Released {
		return update.ErrDevBuild
	}
	src, closeSrc, err := u.open(u.cfg, u.stateDir)
	if err != nil {
		return err
	}
	defer closeSrc()
	ctx, cancel := context.WithTimeout(ctx, u.cfg.Update.DownloadTimeout.Std())
	defer cancel()
	progress(update.Progress{Stage: update.StageCheck})
	rel, v, err := update.Newest(ctx, src, u.cfg.Update.Channel, u.info.Version)
	if err != nil {
		return err
	}
	exe, err := u.exe()
	if err != nil {
		return err
	}
	in := update.Installer{
		Source: src, Layout: u.layout(), Exe: exe, Progress: progress, RenameAside: u.goos == windows,
		MaxDownload: int64(u.cfg.Update.MaxDownload), MaxMetadata: int64(u.cfg.Update.MaxMetadata),
	}
	return in.Install(ctx, rel, v)
}

// layout describes this platform's release assets.
func (u updates) layout() update.Layout {
	bin := u.cfg.Update.Binary
	if u.goos == windows {
		bin += exeSuffix
	}
	return update.Layout{
		Archive: u.cfg.Update.Archive, Format: u.cfg.Update.FormatFor(u.goos), Binary: bin,
		Checksums: u.cfg.Update.Checksums, GOOS: u.goos, GOARCH: u.goarch,
	}
}

// watch checks once in the background, on the governor's pool and net
// rations. With policy notify a newer release becomes a status-bar
// hint; with auto it is also installed, to run from the next start. It
// never blocks startup, and failures (offline, no sidecar) stay silent.
func (u updates) watch(ctx context.Context, gov *governor.Governor, send func(msg tea.Msg)) {
	if u.cfg.Update.Policy == domain.PolicyOff || !u.info.Released {
		return
	}
	_ = gov.Submit(ctx, func(pool context.Context) {
		// Stop when either the shell or the pool ends.
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		defer context.AfterFunc(pool, cancel)()
		_ = gov.Do(ctx, governor.ClassNet, func(ctx context.Context) error {
			res, err := u.check(ctx, false)
			if err != nil || !res.Newer {
				return nil
			}
			msg := tui.UpdateMsg{Version: res.Latest.String()}
			if u.cfg.Update.Policy == domain.PolicyAuto {
				msg.Installed = u.install(ctx, func(update.Progress) {}) == nil
			}
			send(msg)
			return nil
		})
	})
}

// runUpdate implements `wandersim update [--check | --rollback]`.
func runUpdate(ctx context.Context, args []string, stdio IO, u updates) ExitCode {
	fs := flag.NewFlagSet(Name+" "+updateCommand, flag.ContinueOnError)
	fs.SetOutput(stdio.Err)
	checkOnly := fs.Bool("check", false, "check for a newer release and exit")
	rollback := fs.Bool("rollback", false, "restore the version the last update replaced")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return ExitOK
		}
		return ExitUsage
	}
	text, err := update.LoadText(assets.FS())
	if err != nil {
		_, _ = fmt.Fprintf(stdio.Err, "%s: %v\n", Name, err)
		return ExitError
	}
	p := printer{stdio: stdio, text: text}
	switch {
	case *checkOnly && *rollback:
		p.err(update.MsgFlags)
		return ExitUsage
	case *checkOnly:
		res, err := u.check(ctx, true)
		return p.check(u, res, err)
	case *rollback:
		return p.rollback(u)
	default:
		return p.install(ctx, u)
	}
}

// printer writes the CLI's update messages.
type printer struct {
	stdio IO
	text  update.Text
}

func (p printer) line(w io.Writer, key string, args ...any) {
	_, _ = fmt.Fprintln(w, p.text.Msg(key, args...))
}

func (p printer) out(key string, args ...any) { p.line(p.stdio.Out, key, args...) }
func (p printer) err(key string, args ...any) { p.line(p.stdio.Err, key, args...) }

// check prints a check's outcome.
func (p printer) check(u updates, res update.Result, err error) ExitCode {
	switch {
	case errors.Is(err, update.ErrDevBuild):
		p.out(update.MsgDevBuild, u.info.Version)
	case err != nil:
		p.err(update.MsgFailed, err)
		return ExitError
	case !res.Found:
		p.out(update.MsgNone, u.cfg.Update.Channel)
	case res.Newer:
		p.out(update.MsgNewer, res.Latest, res.Current, res.Page)
	default:
		p.out(update.MsgCurrent, res.Current)
	}
	return ExitOK
}

// install runs an update, printing each stage as it starts.
func (p printer) install(ctx context.Context, u updates) ExitCode {
	last, started := update.StageCheck, false
	err := u.install(ctx, func(pr update.Progress) {
		if started && pr.Stage == last {
			return
		}
		last, started = pr.Stage, true
		switch pr.Stage {
		case update.StageDownload:
			p.out(update.StageMsg(pr.Stage), pr.Asset)
		case update.StageDone:
			p.out(update.StageMsg(pr.Stage), pr.Version)
		case update.StageCheck, update.StageVerify, update.StageInstall:
			p.out(update.StageMsg(pr.Stage))
		}
	})
	switch {
	case errors.Is(err, update.ErrDevBuild):
		p.out(update.MsgDevBuild, u.info.Version)
	case errors.Is(err, update.ErrUpToDate):
		p.out(update.MsgCurrent, u.info.Version)
	case errors.Is(err, update.ErrNoRelease):
		p.out(update.MsgNone, u.cfg.Update.Channel)
	case err != nil:
		p.err(update.MsgInstallFailed, err)
		return ExitError
	}
	return ExitOK
}

// rollback restores the previous binary.
func (p printer) rollback(u updates) ExitCode {
	exe, err := u.exe()
	if err == nil {
		err = update.Rollback(exe)
	}
	switch {
	case errors.Is(err, update.ErrNoBackup):
		p.err(update.MsgNoBackup, exe)
		return ExitError
	case err != nil:
		p.err(update.MsgRollbackFailed, err)
		return ExitError
	default:
		p.out(update.MsgRolledBack, exe)
		return ExitOK
	}
}

// updateRun is /update's host: one background update at a time, whose
// progress the panel polls. It runs on the governor's pool, so it ends
// when the shell closes the stack.
type updateRun struct {
	u   updates
	gov *governor.Governor

	mu      sync.Mutex
	running bool
	status  commands.UpdateStatus
}

var _ commands.UpdateHost = (*updateRun)(nil)

// StartUpdate implements commands.UpdateHost.
func (r *updateRun) StartUpdate() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.running {
		return
	}
	r.running = true
	r.status = commands.UpdateStatus{}
	err := r.gov.Submit(context.Background(), func(pool context.Context) {
		r.finish(r.u.install(pool, r.progress))
	})
	if err != nil {
		r.running = false
		r.status = commands.UpdateStatus{Done: true, Err: err}
	}
}

func (r *updateRun) progress(p update.Progress) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.status.Progress = p
	if p.Asset != "" { // the installer knows its release
		r.status.Version = p.Version.String()
	}
}

func (r *updateRun) finish(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.running = false
	r.status.Done, r.status.Err = true, err
}

// UpdateStatus implements commands.UpdateHost.
func (r *updateRun) UpdateStatus() commands.UpdateStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.status
}
