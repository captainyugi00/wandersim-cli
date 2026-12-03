package commands

import (
	"context"
	"errors"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/update"
)

// UpdateName is the /update command's name.
const UpdateName Name = "update"

// UpdateStatus is a snapshot of a running or finished update.
type UpdateStatus struct {
	Progress update.Progress
	// Version is the release being installed, once known.
	Version string
	// Done is set when the update ended; Err says how.
	Done bool
	Err  error
}

// UpdateHost runs self-updates in the background.
type UpdateHost interface {
	// StartUpdate begins an update unless one is already running.
	StartUpdate()
	UpdateStatus() UpdateStatus
}

// Update downloads, verifies and installs the newest release, showing
// its progress in a live panel. The update keeps running if the panel
// is closed.
func Update(host UpdateHost, p Panel) Command {
	return Func{N: UpdateName, F: func(_ context.Context, spec Spec, _ Invocation) Outcome {
		host.StartUpdate()
		return Open{View: &updateView{host: host, spec: spec, panel: p, status: host.UpdateStatus()}}
	}}
}

type updateView struct {
	readOnly
	host   UpdateHost
	spec   Spec
	panel  Panel
	status UpdateStatus
	last   time.Time
}

// Tick implements Ticker.
func (v *updateView) Tick(now time.Time) {
	if now.Sub(v.last) < v.panel.Refresh {
		return
	}
	v.last, v.status = now, v.host.UpdateStatus()
}

func (v *updateView) Lines(k *kit.Kit, width int) []string {
	w := min(width, v.panel.Width)
	s := v.status
	m := v.spec.Msg
	rows := make([]kit.ReceiptRow, 0, len(update.Stages())+1)
	if s.Version != "" {
		rows = append(rows, kit.ReceiptRow{Key: m("version"), Value: s.Version, Strong: true})
	}
	for _, st := range update.Stages() {
		if st == update.StageDone {
			continue
		}
		rows = append(rows, kit.ReceiptRow{Key: m("stage_" + st.String()), Value: v.stageValue(k, st)})
	}
	lines := append([]string{panelHead(k, v.spec, width)}, splitLines(k.Receipt(rows, w))...)
	if s.Done {
		for _, l := range v.outcome(k) {
			lines = append(lines, k.Truncate(l, width))
		}
	}
	return lines
}

// stageValue shows a stage as waiting, running (with a bar while
// downloading), done or failed.
func (v *updateView) stageValue(k *kit.Kit, st update.Stage) string {
	s := v.status
	cur := s.Progress.Stage
	switch {
	case st < cur || (s.Done && s.Err == nil):
		return k.Paint(kit.ToneSuccess, v.spec.Msg("done"))
	case st > cur:
		return k.Paint(kit.ToneDim, v.spec.Msg("waiting"))
	case s.Done && settled(s.Err):
		return k.Paint(kit.ToneSuccess, v.spec.Msg("done"))
	case s.Done:
		return k.Paint(kit.ToneDanger, v.spec.Msg("failed"))
	case st == update.StageDownload && s.Progress.Total > 0:
		frac := float64(s.Progress.Done) / float64(s.Progress.Total)
		return k.Bar(frac, v.panel.BarWidth) + " " + v.spec.Msg("bytes",
			kit.Bytes(uint64(max(0, s.Progress.Done))), kit.Bytes(uint64(s.Progress.Total)))
	default:
		return k.Paint(kit.TonePrimary, v.spec.Msg("running"))
	}
}

// settled reports whether err ended an update that had nothing to do.
func settled(err error) bool {
	return errors.Is(err, update.ErrUpToDate) || errors.Is(err, update.ErrDevBuild)
}

func (v *updateView) outcome(k *kit.Kit) []string {
	s := v.status
	m := v.spec.Msg
	switch {
	case s.Err == nil:
		return []string{k.Paint(kit.ToneSuccess, m("installed", s.Version)), k.Paint(kit.ToneMuted, m("rollback_hint"))}
	case errors.Is(s.Err, update.ErrUpToDate):
		return []string{k.Paint(kit.ToneMuted, m("up_to_date"))}
	case errors.Is(s.Err, update.ErrDevBuild):
		return []string{k.Paint(kit.ToneMuted, m("dev_build"))}
	default:
		return []string{k.Paint(kit.ToneDanger, m("error", s.Err))}
	}
}
