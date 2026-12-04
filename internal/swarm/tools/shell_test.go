package tools

import (
	"context"
	"encoding/json"
	"errors"
	"runtime"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/procs"
)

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
