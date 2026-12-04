package router

import (
	"encoding/json"
	"unicode/utf8"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/executor"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/plan"
)

// report is what the spawn tools return to the model: compact JSON with
// the plan's shape, each step's answer and checks, the branch holding
// the merged work, and what the steps spent.
type report struct {
	Run     domain.RunID `json:"run"`
	Label   string       `json:"label"`
	Status  string       `json:"status"`
	Summary string       `json:"summary,omitempty"`
	Note    string       `json:"note,omitempty"`
	Branch  string       `json:"branch,omitempty"`
	Changed bool         `json:"changed,omitempty"`
	// Next is what became of the branch: applied, kept or in review.
	Next string `json:"next,omitempty"`
	// Plan is a started run's shape, before any step has answered.
	Plan   []planLayer   `json:"plan,omitempty"`
	Layers []layerReport `json:"layers,omitempty"`
	Usage  *domain.Usage `json:"usage,omitempty"`
	Cost   string        `json:"cost,omitempty"`
}

type layerReport struct {
	Layer domain.LayerID `json:"layer"`
	Steps []stepReport   `json:"steps"`
}

type stepReport struct {
	Step     domain.StepID  `json:"step"`
	Category string         `json:"category"`
	Agent    domain.AgentID `json:"agent"`
	Passed   bool           `json:"passed"`
	Attempts int            `json:"attempts"`
	Answer   string         `json:"answer,omitempty"`
	Checks   []checkReport  `json:"checks,omitempty"`
	Error    string         `json:"error,omitempty"`
}

type checkReport struct {
	Verifier plan.VerifierName `json:"verifier"`
	Passed   bool              `json:"passed"`
	Detail   string            `json:"detail,omitempty"`
}

// report renders a finished run's report, each answer cut to runes;
// next says what became of its branch.
func (r *Router) report(run domain.RunID, label string, status domain.RunStatus, summary string, res executor.Result, runes int, next string) string {
	out := report{
		Run: run, Label: label, Status: status.String(), Summary: summary,
		Branch: res.Work.Branch, Changed: res.Work.Changed, Next: next,
	}
	var usage domain.Usage
	var cost domain.Micros
	for _, l := range res.Layers {
		lr := layerReport{Layer: l.Layer, Steps: make([]stepReport, 0, len(l.Steps))}
		for _, s := range l.Steps {
			sr := stepReport{
				Step: s.Step.ID, Category: s.Step.Category.String(), Agent: s.Agent,
				Passed: s.Err == nil, Attempts: s.Attempts, Answer: truncateRunes(s.Answer, runes),
			}
			for _, v := range s.Report.Verdicts {
				sr.Checks = append(sr.Checks, checkReport{Verifier: v.Verifier, Passed: v.Passed, Detail: truncateRunes(v.Detail, runes)})
			}
			if s.Err != nil {
				sr.Error = s.Err.Error()
			}
			usage, cost = usage.Add(s.Usage), cost+s.Cost
			lr.Steps = append(lr.Steps, sr)
		}
		out.Layers = append(out.Layers, lr)
	}
	if usage.Total() > 0 {
		out.Usage, out.Cost = &usage, cost.String()
	}
	return encode(out)
}

// encode marshals a report; a report always marshals.
func encode(r report) string {
	b, err := json.Marshal(r)
	if err != nil {
		return err.Error()
	}
	return string(b)
}

// ellipsis ends text that was cut.
const ellipsis = "…"

// truncateRunes cuts s to at most n runes, marking the cut.
func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	if n <= 0 {
		return ""
	}
	return string([]rune(s)[:n]) + ellipsis
}

// truncateBytes cuts s to at most n bytes on a rune boundary; n <= 0
// keeps it whole.
func truncateBytes(s string, n int) string {
	if n <= 0 || len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
