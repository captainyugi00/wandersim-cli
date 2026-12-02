package app

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

type result struct {
	code   ExitCode
	stdout string
	stderr string
}

func run(t *testing.T, ctx context.Context, args ...string) result {
	t.Helper()
	var out, errOut bytes.Buffer
	code := Run(ctx, args, IO{In: strings.NewReader(""), Out: &out, Err: &errOut})
	return result{code: code, stdout: out.String(), stderr: errOut.String()}
}

func TestRunVersion(t *testing.T) {
	r := run(t, context.Background(), "--version")
	if r.code != ExitOK {
		t.Fatalf("exit = %d, want %d", r.code, ExitOK)
	}
	if !strings.HasPrefix(r.stdout, Name+" ") {
		t.Fatalf("stdout = %q, want prefix %q", r.stdout, Name+" ")
	}
}

func TestRunUnknownFlag(t *testing.T) {
	r := run(t, context.Background(), "--nope")
	if r.code != ExitUsage {
		t.Fatalf("exit = %d, want %d", r.code, ExitUsage)
	}
	if !strings.Contains(r.stderr, "nope") {
		t.Fatalf("stderr = %q, want it to name the bad flag", r.stderr)
	}
}

func TestRunCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if r := run(t, ctx); r.code != ExitError {
		t.Fatalf("exit = %d, want %d", r.code, ExitError)
	}
}
