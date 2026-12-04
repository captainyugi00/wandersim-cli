package executor

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/plan"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/verify"
)

// CommitText formats the commits a run writes (executor.json "commit"):
// an agent's commit of its step, the merge of that commit into the
// run's branch, and the merge that applies the run to the user's
// checkout.
type CommitText struct {
	// Subject takes the step's ID, then its brief cut to
	// swarm.commit_subject runes on a word boundary.
	Subject string `json:"subject"`
	// Body takes the whole brief, the step's category, the run's label,
	// the verifier results and the agent's ID (a trailer).
	Body string `json:"body"`
	// Verdict takes a verifier's name, then Passed or Failed; verdicts
	// are joined with Join, and None stands for a step with no checks.
	Verdict string `json:"verdict"`
	Passed  string `json:"passed"`
	Failed  string `json:"failed"`
	Join    string `json:"join"`
	None    string `json:"none"`
	// Merge is the merge into the run's branch: it takes the step's ID,
	// then the run's label.
	Merge string `json:"merge"`
	// Apply is the subject of the merge into the user's checkout: it
	// takes the run's label. Each of the run's commits is a body line in
	// ApplyStep.
	Apply     string `json:"apply"`
	ApplyStep string `json:"apply_step"`
}

func (c CommitText) complete() bool {
	for _, s := range []string{c.Subject, c.Body, c.Verdict, c.Passed, c.Failed, c.Join, c.None, c.Merge, c.Apply, c.ApplyStep} {
		if s == "" {
			return false
		}
	}
	return true
}

// paragraph separates a commit message's subject, body and trailers.
const paragraph = "\n\n"

// Step is the message of agent's commit of step s in the run labelled
// label, checked by report; the brief in the subject is cut to runes.
func (c CommitText) Step(s plan.Step, agent domain.AgentID, label string, report verify.Report, runes int) string {
	brief := strings.Join(strings.Fields(s.Brief), " ")
	subject := fmt.Sprintf(c.Subject, s.ID, Shorten(brief, runes))
	return subject + paragraph + fmt.Sprintf(c.Body, brief, s.Category, label, c.verdicts(report), agent)
}

func (c CommitText) verdicts(r verify.Report) string {
	if len(r.Verdicts) == 0 {
		return c.None
	}
	out := make([]string, 0, len(r.Verdicts))
	for _, v := range r.Verdicts {
		result := c.Failed
		if v.Passed {
			result = c.Passed
		}
		out = append(out, fmt.Sprintf(c.Verdict, v.Verifier, result))
	}
	return strings.Join(out, c.Join)
}

// MergeStep is the message of the merge of step into the run labelled
// label.
func (c CommitText) MergeStep(step domain.StepID, label string) string {
	return fmt.Sprintf(c.Merge, step, label)
}

// ApplyRun is the message of the merge that applies the run labelled
// label to the user's checkout, listing commits, the run's own.
func (c CommitText) ApplyRun(label string, commits []string) string {
	msg := fmt.Sprintf(c.Apply, label)
	if len(commits) == 0 {
		return msg
	}
	lines := make([]string, 0, len(commits))
	for _, s := range commits {
		lines = append(lines, fmt.Sprintf(c.ApplyStep, s))
	}
	return msg + paragraph + strings.Join(lines, "\n")
}

// dangling is punctuation a cut subject does not end on.
const dangling = ",;:-"

// Shorten cuts s to at most n runes, at the last word boundary that
// fits; a first word longer than n is cut mid-word. n <= 0 keeps s.
func Shorten(s string, n int) string {
	r := []rune(s)
	if n <= 0 || len(r) <= n {
		return s
	}
	cut := n
	if !unicode.IsSpace(r[n]) {
		for cut > 0 && !unicode.IsSpace(r[cut-1]) {
			cut--
		}
		if cut == 0 {
			cut = n
		}
	}
	return strings.TrimRightFunc(string(r[:cut]), func(c rune) bool {
		return unicode.IsSpace(c) || strings.ContainsRune(dangling, c)
	})
}
