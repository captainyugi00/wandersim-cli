package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/adapters/github"
	"github.com/captainyugi00/wandersim-cli/internal/adapters/wreq"
	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/buildinfo"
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

// updates runs update checks for one binary.
type updates struct {
	cfg      config.Config
	stateDir string
	info     buildinfo.Info
	open     releaseSourceFunc
	clock    ports.Clock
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

// watch checks once in the background, on the governor's pool and net
// rations, and sends a hint when a newer release exists. It never
// blocks startup, and failures (offline, no sidecar) stay silent.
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
			if err == nil && res.Newer {
				send(tui.UpdateMsg{Version: res.Latest.String()})
			}
			return nil
		})
	})
}

// runUpdate implements `wandersim update [--check]`: a forced check that
// reports what it found.
func runUpdate(ctx context.Context, args []string, stdio IO, u updates) ExitCode {
	fs := flag.NewFlagSet(Name+" "+updateCommand, flag.ContinueOnError)
	fs.SetOutput(stdio.Err)
	fs.Bool("check", false, "check for a newer release and exit")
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
	res, err := u.check(ctx, true)
	return report(stdio, text, u, res, err)
}

// report prints a check's outcome.
func report(stdio IO, text update.Text, u updates, res update.Result, err error) ExitCode {
	line := func(w io.Writer, key string, args ...any) { _, _ = fmt.Fprintln(w, text.Msg(key, args...)) }
	switch {
	case errors.Is(err, update.ErrDevBuild):
		line(stdio.Out, update.MsgDevBuild, u.info.Version)
	case err != nil:
		line(stdio.Err, update.MsgFailed, err)
		return ExitError
	case !res.Found:
		line(stdio.Out, update.MsgNone, u.cfg.Update.Channel)
	case res.Newer:
		line(stdio.Out, update.MsgNewer, res.Latest, res.Current, res.Page)
	default:
		line(stdio.Out, update.MsgCurrent, res.Current)
	}
	return ExitOK
}
