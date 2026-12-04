package tools

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// fakeSpawner records requests and answers with a fixed report.
type fakeSpawner struct {
	got   []SpawnRequest
	waits []WaitRequest
	err   error
}

func (f *fakeSpawner) Spawn(_ context.Context, r SpawnRequest) (string, error) {
	f.got = append(f.got, r)
	return "report", f.err
}

func (f *fakeSpawner) Wait(_ context.Context, r WaitRequest) (string, error) {
	f.waits = append(f.waits, r)
	return "waited", f.err
}

// TestWaitRunTool: wait_run passes the run and the timeout it asks for;
// a negative timeout is the default.
func TestWaitRunTool(t *testing.T) {
	sp := &fakeSpawner{}
	set, err := NewSet(Catalogue{
		SwarmTool: {Description: "s", Schema: []byte(`{}`)}, AgentTool: {Description: "a", Schema: []byte(`{}`)},
		WaitRunTool: {Description: "w", Schema: []byte(`{}`)},
	}, Spawn(sp)...)
	if err != nil {
		t.Fatal(err)
	}
	tools := set.For("main")
	for _, tc := range []struct {
		args string
		want WaitRequest
	}{
		{`{"run":"r1","seconds":30}`, WaitRequest{Caller: "main", Call: "c", Run: "r1", Timeout: 30 * time.Second}},
		{`{"seconds":-4}`, WaitRequest{Caller: "main", Call: "c"}},
		{``, WaitRequest{Caller: "main", Call: "c"}},
	} {
		sp.waits = nil
		res := tools.Run(context.Background(), domain.ToolCall{ID: "c", Name: WaitRunTool, Args: []byte(tc.args)})
		if res.IsError || res.Content != "waited" || len(sp.waits) != 1 || sp.waits[0] != tc.want {
			t.Errorf("%s: %+v, got %+v", tc.args, res, sp.waits)
		}
	}
	if res := tools.Run(context.Background(), domain.ToolCall{ID: "c", Name: WaitRunTool, Args: []byte(`{"background":true}`)}); !res.IsError {
		t.Fatalf("an unknown argument must fail: %+v", res)
	}
}

func TestSpawnTools(t *testing.T) {
	sp := &fakeSpawner{}
	set, err := NewSet(Catalogue{
		SwarmTool:   {Description: "s", Schema: []byte(`{}`)},
		AgentTool:   {Description: "a", Schema: []byte(`{}`)},
		WaitRunTool: {Description: "w", Schema: []byte(`{}`)},
	}, Spawn(sp)...)
	if err != nil {
		t.Fatal(err)
	}
	tools := set.For("main")
	for _, tc := range []struct {
		name domain.ToolName
		args string
		want SpawnRequest
		fail string
	}{
		{
			name: SwarmTool, args: `{"task":"map the repo","agents":4}`,
			want: SpawnRequest{Caller: "main", Call: "c", Task: "map the repo", Agents: 4},
		},
		{name: SwarmTool, args: `{"task":"x","background":true}`, fail: "background"},
		{name: SwarmTool, args: `{"task":"x","agents":-3}`, want: SpawnRequest{Caller: "main", Call: "c", Task: "x"}},
		{name: SwarmTool, args: `{}`, fail: "task is required"},
		{
			name: AgentTool, args: `{"brief":"read it","category":"explore","scope":["a/**"]}`,
			want: SpawnRequest{Caller: "main", Call: "c", Task: "read it", Single: true, Category: "explore", Scope: []string{"a/**"}},
		},
		{name: AgentTool, args: `{"brief":"read it"}`, fail: "category is required"},
		{name: AgentTool, args: `{"category":"explore"}`, fail: "brief is required"},
	} {
		sp.got = nil
		res := tools.Run(context.Background(), domain.ToolCall{ID: "c", Name: tc.name, Args: []byte(tc.args)})
		if tc.fail != "" {
			if !res.IsError || !strings.Contains(res.Content, tc.fail) || len(sp.got) != 0 {
				t.Errorf("%s %s: %+v", tc.name, tc.args, res)
			}
			continue
		}
		if res.IsError || res.Content != "report" || len(sp.got) != 1 || !reflect.DeepEqual(sp.got[0], tc.want) {
			t.Errorf("%s %s: %+v, got %+v", tc.name, tc.args, res, sp.got)
		}
	}
	sp.err = errors.New("refused")
	if res := tools.Run(context.Background(), domain.ToolCall{ID: "c", Name: SwarmTool, Args: []byte(`{"task":"x"}`)}); !res.IsError {
		t.Fatalf("a spawner error must fail the call: %+v", res)
	}
}

// TestHideBrowserWhileOff: while obscura is missing the browser tools
// are neither offered nor run; once it is there they come back, on the
// same toolset.
func TestHideBrowserWhileOff(t *testing.T) {
	dir, br := workspace(t, tree)
	all := set(t, dir, br, config.Defaults().Tools).For("main")
	var off atomic.Bool
	off.Store(true)
	tools := HideWhile(all, Browsing, off.Load)
	browsers := 0
	for _, s := range all.Specs() {
		if Browsing(s.Name) {
			browsers++
		}
	}
	if browsers == 0 {
		t.Fatal("the full set offers no browser tools")
	}
	if slices.ContainsFunc(tools.Specs(), func(s domain.ToolSpec) bool { return Browsing(s.Name) }) ||
		len(tools.Specs()) != len(all.Specs())-browsers {
		t.Fatalf("hidden specs %d of %d", len(tools.Specs()), len(all.Specs()))
	}
	res := tools.Run(context.Background(), domain.ToolCall{ID: "c", Name: "browser_navigate", Args: []byte(`{"url":"https://example.com"}`)})
	if !res.IsError || !strings.Contains(res.Content, ErrUnknown.Error()) {
		t.Fatalf("a hidden tool must fail as unknown: %+v", res)
	}
	off.Store(false)
	if len(tools.Specs()) != len(all.Specs()) {
		t.Fatalf("after install %d of %d specs", len(tools.Specs()), len(all.Specs()))
	}
}

// TestHideSpawnTools: hidden tools are neither offered nor run.
func TestHideSpawnTools(t *testing.T) {
	dir, br := workspace(t, tree)
	set := set(t, dir, br, config.Defaults().Tools)
	all := set.For("r/step")
	hidden := Hide(all, Spawning)
	if !slices.ContainsFunc(all.Specs(), func(s domain.ToolSpec) bool { return s.Name == SwarmTool }) {
		t.Fatal("the full set offers the spawn tools")
	}
	if slices.ContainsFunc(hidden.Specs(), func(s domain.ToolSpec) bool { return Spawning(s.Name) }) ||
		len(hidden.Specs()) != len(all.Specs())-3 {
		t.Fatalf("hidden specs %d of %d", len(hidden.Specs()), len(all.Specs()))
	}
	res := hidden.Run(context.Background(), domain.ToolCall{ID: "c", Name: SwarmTool, Args: []byte(`{"task":"x"}`)})
	if !res.IsError || !strings.Contains(res.Content, ErrUnknown.Error()) {
		t.Fatalf("a hidden tool must fail as unknown: %+v", res)
	}
	if res := hidden.Run(context.Background(), domain.ToolCall{ID: "c", Name: "list_dir", Args: []byte(`{}`)}); res.IsError {
		t.Fatalf("other tools still run: %+v", res)
	}
}
