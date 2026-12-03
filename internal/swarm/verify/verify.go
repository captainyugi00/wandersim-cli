// Package verify is the swarm's reusable verifier toolkit. A Verifier
// checks one step's work and returns a Verdict. A Suite composes them:
// each step category has default checks (configured in
// internal/assets/data/verifiers.json), a step can add its own, and the
// suite runs them in order. Verifiers are registered in the composition
// root, so modes and future skills reuse the same set.
package verify

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/registry"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/plan"
)

// Target is the work a verifier checks: a step, the agent that did it,
// and the workspace paths (slash-separated) that agent changed.
type Target struct {
	Step    plan.Step
	Agent   domain.AgentID
	Changed []string
	// Dir is the checkout the agent worked in; empty for the shared
	// workspace.
	Dir string
}

// Verdict is one verifier's answer.
type Verdict struct {
	Verifier plan.VerifierName
	Passed   bool
	// Detail says why a check failed, or what it saw; it is fed back to
	// the agent on a retry.
	Detail string
}

// Verifier checks a target. args are the check's arguments from the
// plan or the category defaults. Verify must return once ctx ends.
type Verifier interface {
	Name() plan.VerifierName
	Verify(ctx context.Context, t Target, args []string) Verdict
}

// Report is every verdict for one target.
type Report struct {
	Verdicts []Verdict
}

// Passed reports whether every check passed.
func (r Report) Passed() bool {
	return !slices.ContainsFunc(r.Verdicts, func(v Verdict) bool { return !v.Passed })
}

// Failures lists the failed verdicts.
func (r Report) Failures() []Verdict {
	var out []Verdict
	for _, v := range r.Verdicts {
		if !v.Passed {
			out = append(out, v)
		}
	}
	return out
}

// Summary is the failures as text, one per line: what a retrying agent
// is told.
func (r Report) Summary() string {
	var b strings.Builder
	for _, v := range r.Failures() {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(string(v.Verifier))
		if v.Detail != "" {
			b.WriteString(": " + v.Detail)
		}
	}
	return b.String()
}

// DefaultsFile maps step categories to their checks, relative to the
// asset root.
const DefaultsFile = "verifiers.json"

// Defaults are the checks every step of a category passes.
type Defaults map[plan.Category][]plan.Check

// LoadDefaults reads the per-category checks.
func LoadDefaults(fsys fs.FS) (Defaults, error) {
	var d Defaults
	if err := assets.Decode(fsys, DefaultsFile, &d); err != nil {
		return nil, fmt.Errorf("verify: %w", err)
	}
	return d, nil
}

// Errors.
var (
	ErrUnknown = errors.New("verify: unknown verifier")
	// ErrMissing heads a file-exists failure.
	ErrMissing = errors.New("missing")
	// ErrOutside heads a diff-scope failure.
	ErrOutside = errors.New("changed paths outside")
)

// Suite runs the checks a step needs.
type Suite struct {
	reg      *registry.Registry[plan.VerifierName, Verifier]
	defaults Defaults
}

// NewSuite registers verifiers and checks that every default names one.
func NewSuite(defaults Defaults, verifiers ...Verifier) (*Suite, error) {
	s := &Suite{reg: registry.New[plan.VerifierName, Verifier]("verifier"), defaults: defaults}
	for _, v := range verifiers {
		if err := s.reg.Register(v.Name(), v); err != nil {
			return nil, err
		}
	}
	for c, checks := range defaults {
		if err := s.known(checks); err != nil {
			return nil, fmt.Errorf("%w (default for %s)", err, c)
		}
	}
	return s, nil
}

func (s *Suite) known(checks []plan.Check) error {
	for _, c := range checks {
		if !s.reg.Has(c.Verifier) {
			return fmt.Errorf("%w: %q", ErrUnknown, c.Verifier)
		}
	}
	return nil
}

// Names lists the registered verifiers.
func (s *Suite) Names() []plan.VerifierName { return s.reg.Keys() }

// Checks returns the checks step must pass: its category's defaults,
// then its own, without repeats.
func (s *Suite) Checks(step plan.Step) []plan.Check {
	out := slices.Clone(s.defaults[step.Category])
	for _, c := range step.Checks {
		if !slices.ContainsFunc(out, func(o plan.Check) bool {
			return o.Verifier == c.Verifier && slices.Equal(o.Args, c.Args)
		}) {
			out = append(out, c)
		}
	}
	return out
}

// Validate checks that every step's own checks name a registered
// verifier, so a plan fails before it runs rather than mid-way.
func (s *Suite) Validate(p plan.Plan) error {
	for _, l := range p.Layers {
		for _, st := range l.Steps {
			if err := s.known(st.Checks); err != nil {
				return fmt.Errorf("%w in step %s", err, st.ID)
			}
		}
	}
	return nil
}

// Verify runs every check for t in order. It returns ctx's error if ctx
// ends, with the verdicts gathered so far.
func (s *Suite) Verify(ctx context.Context, t Target) (Report, error) {
	var r Report
	for _, c := range s.Checks(t.Step) {
		if err := ctx.Err(); err != nil {
			return r, err
		}
		v, ok := s.reg.Get(c.Verifier)
		if !ok {
			r.Verdicts = append(r.Verdicts, Verdict{Verifier: c.Verifier, Detail: ErrUnknown.Error()})
			continue
		}
		verdict := v.Verify(ctx, t, c.Args)
		verdict.Verifier = c.Verifier
		r.Verdicts = append(r.Verdicts, verdict)
	}
	return r, ctx.Err()
}
