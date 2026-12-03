package obscura

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// helperEnv turns the test binary into a stand-in process.
const helperEnv = "WANDERSIM_OBSCURA_HELPER"

// TestHelperProcess is not a test: it is the child that execStarter
// starts below. It writes to stderr, then either exits or hangs.
func TestHelperProcess(*testing.T) {
	mode := os.Getenv(helperEnv)
	if mode == "" {
		return
	}
	fmt.Fprint(os.Stderr, "helper says hi")
	if mode == "exit" {
		os.Exit(3)
	}
	time.Sleep(time.Minute)
	os.Exit(0)
}

func startHelper(t *testing.T, mode string) Process {
	t.Helper()
	p, err := execStarter{}.Start(context.Background(), Command{
		Path: os.Args[0], Args: []string{"-test.run=^TestHelperProcess$"}, Env: []string{helperEnv + "=" + mode},
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestExecStarterReportsExit(t *testing.T) {
	p := startHelper(t, "exit")
	select {
	case <-p.Done():
	case <-time.After(10 * time.Second):
		p.Kill()
		t.Fatal("helper did not exit")
	}
	if err := p.Err(); err == nil || !strings.Contains(err.Error(), "helper says hi") {
		t.Fatalf("err = %v, want the stderr tail", err)
	}
}

func TestExecStarterKill(t *testing.T) {
	p := startHelper(t, "hang")
	p.Kill()
	select {
	case <-p.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("killed helper still running")
	}
}
