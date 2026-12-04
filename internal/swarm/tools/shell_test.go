package tools

import (
	"context"
	"encoding/json"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/procs"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/chat"
)

// TestShellStreamsOutput checks that a command's output reaches the
// turn while it runs, stdout and stderr apart, and that the result
// says where stderr's output is and how the command exited.
func TestShellStreamsOutput(t *testing.T) {
	dir, br := workspace(t, tree)
	s := set(t, dir, br, config.Defaults().Tools)
	command := "echo out; echo err 1>&2; exit 3"
	if runtime.GOOS == "windows" {
		command = "Write-Output out; [Console]::Error.WriteLine('err'); exit 3"
	}
	raw, err := json.Marshal(obj{"command": command})
	if err != nil {
		t.Fatal(err)
	}
	var shown []domain.ToolOutputChunk
	ctx := chat.WithShow(context.Background(), func(c domain.Chunk) bool {
		if o, ok := c.(domain.ToolOutputChunk); ok {
			shown = append(shown, o)
		}
		return true
	})
	res := s.For("main").Run(ctx, domain.ToolCall{ID: "c9", Name: "shell", Args: raw})
	if !res.IsError || res.Output == nil || res.Output.Exit != 3 {
		t.Fatalf("a failed command reports its exit status: %+v", res)
	}
	output := res.Content[:res.Output.Len]
	if len(res.Output.Stderr) != 1 {
		t.Fatalf("one stderr span: %+v in %q", res.Output.Stderr, output)
	}
	sp := res.Output.Stderr[0]
	if got := strings.TrimSpace(output[sp.From:sp.To]); got != "err" {
		t.Fatalf("stderr span holds %q", got)
	}
	var out, errs strings.Builder
	for _, c := range shown {
		if c.Call != "c9" {
			t.Fatalf("chunk for another call: %+v", c)
		}
		if c.Stderr {
			errs.WriteString(c.Text)
		} else {
			out.WriteString(c.Text)
		}
	}
	if strings.TrimSpace(out.String()) != "out" || strings.TrimSpace(errs.String()) != "err" {
		t.Fatalf("streamed stdout %q, stderr %q", out.String(), errs.String())
	}
}

func TestShellRegistersItsCall(t *testing.T) {
	reg := procs.New(procs.OptionsFrom(config.Defaults().Processes))
	sh := Shell(t.TempDir(), free{}, config.Defaults().Tools, reg, nativeHost(t, config.Defaults().Tools))
	raw, err := json.Marshal(obj{"command": "echo hi"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sh.Run(context.Background(), Call{ID: "c1", Agent: "a1", Args: raw}); err != nil {
		t.Fatal(err)
	}
	if list := reg.List(); len(list) != 1 || list[0].Call != "c1" {
		t.Fatalf("the process names its call: %+v", list)
	}
}

func TestCappedSince(t *testing.T) {
	c := &capped{limit: 100}
	_, _ = c.stream(false).Write([]byte("ab"))
	_, _ = c.stream(true).Write([]byte("cd"))
	parts, end := c.since(1)
	if end != 4 || len(parts) != 2 || parts[0] != (part{text: "b"}) || parts[1] != (part{text: "cd", stderr: true}) {
		t.Fatalf("since 1: %+v, %d", parts, end)
	}
	_, _ = c.stream(true).Write([]byte("e"))
	_, _ = c.stream(false).Write([]byte("f"))
	parts, end = c.since(3)
	if end != 6 || len(parts) != 2 || parts[0] != (part{text: "de", stderr: true}) || parts[1] != (part{text: "f"}) {
		t.Fatalf("since 3: %+v, %d", parts, end)
	}
	if _, spans := c.output(); len(spans) != 1 || spans[0] != (domain.Span{From: 2, To: 5}) {
		t.Fatalf("adjacent stderr writes merge: %+v", spans)
	}
}

func runShell(t *testing.T, sh Tool, command string) (string, error) {
	t.Helper()
	raw, err := json.Marshal(obj{"command": command})
	if err != nil {
		t.Fatal(err)
	}
	return sh.Run(context.Background(), Call{Agent: "a1", Args: raw})
}

func TestShellRegistersCommands(t *testing.T) {
	reg := procs.New(procs.OptionsFrom(config.Defaults().Processes))
	sh := Shell(t.TempDir(), free{}, config.Defaults().Tools, reg, nativeHost(t, config.Defaults().Tools))
	if _, err := runShell(t, sh, "echo hello"); err != nil {
		t.Fatal(err)
	}
	if _, err := runShell(t, sh, "exit 3"); err == nil {
		t.Fatal("exit 3 fails")
	}
	list := reg.List()
	if len(list) != 2 {
		t.Fatalf("both commands registered: %d", len(list))
	}
	if p := list[0]; p.State != domain.ProcessDone || p.Exit != 0 || p.Agent != "a1" || p.Command != "echo hello" {
		t.Fatalf("echo: %+v", p)
	}
	if p := list[1]; p.State != domain.ProcessFailed || p.Exit != 3 {
		t.Fatalf("exit 3: %+v", p)
	}
	if list[0].Tail == "" {
		t.Fatal("output is kept for the tail view")
	}

	sleep := "sleep 30"
	if runtime.GOOS == "windows" {
		sleep = "Start-Sleep -Seconds 30"
	}
	done := make(chan error, 1)
	go func() {
		_, err := runShell(t, sh, sleep)
		done <- err
	}()
	var id domain.ProcessID
	for deadline := time.Now().Add(10 * time.Second); id == "" && time.Now().Before(deadline); {
		for _, p := range reg.List() {
			if !p.State.Ended() {
				id = p.ID
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := reg.Kill(id); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, ErrStopped) {
			t.Fatalf("a stopped command tells the model so: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("kill did not stop the command")
	}
	if p, _ := reg.Get(id); p.State != domain.ProcessKilled {
		t.Fatalf("killed: %+v", p)
	}
}
