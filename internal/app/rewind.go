package app

import (
	"context"
	"path/filepath"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/checkpoint"
	"github.com/captainyugi00/wandersim-cli/internal/mw/fsbroker"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/control"
)

// checkpointDir holds the checkpoint logs under the state directory.
const checkpointDir = "checkpoints"

// rewinder is /rewind's host and the controller's file restorer: it
// reads checkpoints and writes them back through the broker.
type rewinder struct {
	cps    *checkpoint.Store
	broker *fsbroker.Broker
	clock  ports.Clock
	ctl    *control.Controller
}

// restore puts back every file the session changed at or after since.
// Files that did not exist then are removed.
func (r *rewinder) restore(ctx context.Context, since time.Time) ([]string, error) {
	recs, err := r.cps.Since(since)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(recs))
	for _, rec := range recs {
		if rec.Existed {
			err = r.broker.Write(ctx, mainAgent, rec.Path, rec.Prev)
		} else {
			err = r.broker.Remove(ctx, mainAgent, rec.Path)
		}
		if err != nil {
			return paths, err
		}
		paths = append(paths, filepath.ToSlash(rec.Path))
	}
	return paths, nil
}

// Turns implements commands.RewindHost.
func (r *rewinder) Turns(ctx context.Context) ([]commands.Turn, error) {
	msgs, err := r.ctl.Turns(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]commands.Turn, 0, len(msgs))
	for _, m := range msgs {
		recs, err := r.cps.Since(m.At)
		if err != nil {
			return nil, err
		}
		out = append(out, commands.Turn{ID: m.ID, Text: m.Text, At: m.At, Files: len(recs)})
	}
	return out, nil
}

// Rewind implements commands.RewindHost.
func (r *rewinder) Rewind(ctx context.Context, id domain.MessageID) ([]domain.Message, []string, error) {
	return r.ctl.Rewind(ctx, id)
}

// Now implements commands.RewindHost.
func (r *rewinder) Now() time.Time { return r.clock.Now() }
