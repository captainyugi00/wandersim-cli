package executor

import (
	"context"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/plan"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/verify"
)

func TestShorten(t *testing.T) {
	tests := []struct {
		in   string
		n    int
		want string
	}{
		{"fix Add in calc.go", 60, "fix Add in calc.go"},
		{"fix Add in calc.go so TestAdd passes", 20, "fix Add in calc.go"},
		{"fix Add in calc.go so TestAdd passes", 18, "fix Add in calc.go"},
		{"fix Add in calc.go so TestAdd passes", 17, "fix Add in"},
		{"rename, then test everything", 10, "rename"},
		{"supercalifragilistic word", 5, "super"},
		{"ünïcödé wörds hère", 13, "ünïcödé wörds"},
		{"anything", 0, "anything"},
	}
	for _, tt := range tests {
		if got := Shorten(tt.in, tt.n); got != tt.want {
			t.Errorf("Shorten(%q, %d) = %q, want %q", tt.in, tt.n, got, tt.want)
		}
	}
}

func TestCommitMessages(t *testing.T) {
	c := text(t).Commit
	s := plan.Step{
		ID: "fix", Category: plan.Implement,
		Brief: "Fix Add in calc.go so that TestAdd passes:\nit subtracts instead of adding, which the test catches.",
	}
	report := verify.Report{Verdicts: []verify.Verdict{{Verifier: "build", Passed: true}, {Verifier: "test", Passed: true}, {Verifier: "scope"}}}
	got := c.Step(s, "01J9ZRUN/fix", "fix bug calc.go", report, 42)
	want := "swarm(fix): Fix Add in calc.go so that TestAdd passes\n\n" +
		"Fix Add in calc.go so that TestAdd passes: it subtracts instead of adding, which the test catches.\n\n" +
		"Role: implement\nRun: fix bug calc.go\nChecks: build passed, test passed, scope failed\n\n" +
		"Agent: 01J9ZRUN/fix"
	if got != want {
		t.Fatalf("step commit:\n%s\nwant:\n%s", got, want)
	}
	if got := c.Step(plan.Step{ID: "doc", Category: plan.Document, Brief: "write it up"}, "r/doc", "docs", verify.Report{}, 40); got !=
		"swarm(doc): write it up\n\nwrite it up\n\nRole: document\nRun: docs\nChecks: none\n\nAgent: r/doc" {
		t.Fatalf("step commit without checks:\n%s", got)
	}
	if got := c.MergeStep("fix", "fix bug calc.go"); got != "merge step fix into fix bug calc.go" {
		t.Fatalf("merge into the run: %q", got)
	}
	if got := c.ApplyRun("fix bug calc.go", []string{"swarm(survey): read the code", "swarm(fix): fix Add"}); got !=
		"merge swarm run fix bug calc.go\n\n- swarm(survey): read the code\n- swarm(fix): fix Add" {
		t.Fatalf("apply: %q", got)
	}
	if got := c.ApplyRun("x", nil); got != "merge swarm run x" {
		t.Fatalf("apply without commits: %q", got)
	}
}

// TestStepCommitsNameTheStep runs a writer through the executor: its
// commit and its merge into the run get messages of their own, with the
// run's label and the step's checks.
func TestStepCommitsNameTheStep(t *testing.T) {
	sp := newSpaces(2)
	e := spaceRig(t, newWorld(), sp, &recorder{})
	e.o.Run, e.o.Label, e.o.SubjectRunes = "run7", "fix the bug", 60
	if _, err := e.Run(context.Background(), buildPlan(t, step("a"))); err != nil {
		t.Fatal(err)
	}
	if len(sp.messages) != 2 {
		t.Fatalf("messages %q", sp.messages)
	}
	want := text(t).Commit.Step(step("a"), domain.AgentID("run7/a"), "fix the bug",
		verify.Report{Verdicts: []verify.Verdict{{Verifier: "test", Passed: true}}}, 60)
	if sp.messages[0] != want || sp.messages[1] != "merge step a into fix the bug" {
		t.Fatalf("messages %q", sp.messages)
	}
}
