// Package doctor runs `wandersim doctor`: a list of checks on the
// machine the CLI runs on, printed one per line, with a non-zero exit
// when a required one fails. The checks themselves are wired in
// internal/app, which owns the concrete adapters; this package only
// runs and reports them, so it is tested with fakes.
package doctor

import (
	"context"
	"fmt"
	"io"

	"github.com/captainyugi00/wandersim-cli/internal/enum"
	"github.com/captainyugi00/wandersim-cli/internal/registry"
)

// Status is a check's outcome.
type Status uint8

// Statuses, from best to worst.
const (
	StatusOK Status = iota
	// StatusWarn is a problem that does not stop the CLI from working.
	StatusWarn
	// StatusFail is a problem with a required check.
	StatusFail
)

var statuses = enum.New[Status]("check status", "ok", "warn", "fail")

func (s Status) String() string { return statuses.Name(s) }

// Statuses lists every status in order.
func Statuses() []Status { return statuses.All() }

// Name names a check; its label in the copy is check_<name>.
type Name string

// Result is what a check found.
type Result struct {
	Status Status
	// Detail is one line for the user: a version, a path, a hint.
	Detail string
}

// OK, Warn and Fail build results.
func OK(detail string) Result   { return Result{Status: StatusOK, Detail: detail} }
func Warn(detail string) Result { return Result{Status: StatusWarn, Detail: detail} }
func Fail(detail string) Result { return Result{Status: StatusFail, Detail: detail} }

// Check is one item of the list.
type Check struct {
	// Required checks fail the run; a failing optional check is
	// reported as a warning.
	Required bool
	Run      func(ctx context.Context) Result
}

// Suite is the ordered set of checks.
type Suite struct {
	reg *registry.Registry[Name, Check]
}

// NewSuite returns an empty suite.
func NewSuite() *Suite { return &Suite{reg: registry.New[Name, Check]("check")} }

// Register adds a check; checks run in registration order.
func (s *Suite) Register(name Name, c Check) error { return s.reg.Register(name, c) }

// Line is one reported check.
type Line struct {
	Name   Name
	Result Result
}

// Report is a finished run.
type Report struct {
	Lines []Line
	// Failed counts required checks that failed.
	Failed int
}

// Run runs every check in order. A cancelled ctx stops the run; the
// checks not run are not reported.
func (s *Suite) Run(ctx context.Context) Report {
	var r Report
	for _, e := range s.reg.Entries() {
		if ctx.Err() != nil {
			break
		}
		res := e.Value.Run(ctx)
		if res.Status == StatusFail {
			if e.Value.Required {
				r.Failed++
			} else {
				res.Status = StatusWarn
			}
		}
		r.Lines = append(r.Lines, Line{Name: e.Key, Result: res})
	}
	return r
}

// Write prints the report: one aligned line per check, then a summary.
func (r Report) Write(w io.Writer, t Text) error {
	width := 0
	for _, l := range r.Lines {
		width = max(width, len(t.Label(l.Name)))
	}
	for _, l := range r.Lines {
		if _, err := fmt.Fprintf(w, "%s  %-*s  %s\n", t.Mark(l.Result.Status), width, t.Label(l.Name), l.Result.Detail); err != nil {
			return err
		}
	}
	summary := t.Msg(MsgSummaryOK)
	if r.Failed > 0 {
		summary = t.Msg(MsgSummaryFail, r.Failed)
	}
	_, err := fmt.Fprintln(w, summary)
	return err
}
