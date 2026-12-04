package config

import (
	"errors"
	"slices"
	"testing"
)

func TestTraceOrigins(t *testing.T) {
	user := Bytes{Label: "user.json", Data: []byte(`{"ui": {"fps": 60}, "swarm": {"verify": {"build": "make"}}}`)}
	env := Env{Environ: func() []string { return []string{"WANDERSIM_UI__THEME=forest", "WANDERSIM_TOOLS__SKIP_DIRS=[\"x\"]"} }}
	layers := []Layer{{Origin: OriginUser, Source: user}, {Origin: OriginEnv, Source: env}}
	srcs := []Source{user, env}
	c, err := Load(srcs...)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Trace(c, layers...)
	if err != nil {
		t.Fatal(err)
	}
	byKey := map[string]Traced{}
	for i, s := range got {
		if _, dup := byKey[s.Key]; dup {
			t.Fatalf("%s listed twice", s.Key)
		}
		byKey[s.Key] = s
		if i == 0 && s.Key != "ui.theme" {
			t.Fatalf("first key %q, want the config's order", s.Key)
		}
	}
	cases := []struct {
		key, value string
		origin     Origin
		from       string
	}{
		{"ui.fps", "60", OriginUser, "user.json"},
		{"ui.theme", `"forest"`, OriginEnv, ""},
		{"ui.animations", "true", OriginDefault, ""},
		{"swarm.verify.build", `"make"`, OriginUser, "user.json"},
		{"swarm.verify.test", `"go test ./..."`, OriginDefault, ""},
		{"tools.skip_dirs", `["x"]`, OriginEnv, ""},
		{"ui.context_grid.cols", "20", OriginDefault, ""},
	}
	for _, tc := range cases {
		s, ok := byKey[tc.key]
		if !ok {
			t.Fatalf("%s missing", tc.key)
		}
		if s.Value != tc.value || s.Origin != tc.origin || s.From != tc.from {
			t.Errorf("%s = %s from %s (%q), want %s from %s (%q)", tc.key, s.Value, s.Origin, s.From, tc.value, tc.origin, tc.from)
		}
	}
	if _, ok := byKey["ui.context_grid"]; ok {
		t.Fatal("objects are not leaves")
	}
}

func TestTraceEmptyObjectIsALeaf(t *testing.T) {
	c := Defaults()
	c.Prompts.Assign = nil
	got, err := Trace(c)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range got {
		if s.Key == "mcp.servers" && s.Value != emptyObject {
			t.Fatalf("mcp.servers = %s", s.Value)
		}
	}
}

var errRead = errors.New("unreadable")

type failing struct{}

func (failing) Name() string          { return "broken" }
func (failing) Read() ([]byte, error) { return nil, errRead }

func TestTraceReadError(t *testing.T) {
	if _, err := Trace(Defaults(), Layer{Origin: OriginUser, Source: failing{}}); !errors.Is(err, errRead) {
		t.Fatalf("err = %v", err)
	}
}

func TestStatusBarValidates(t *testing.T) {
	c := Defaults()
	// The defaults keep the bar calm: these are left for users to add
	// back, and /status and /usage show them anyway.
	optIn := map[StatusItem]bool{StatusKey: true, StatusTheme: true, StatusWorkspace: true, StatusTokens: true}
	for _, s := range append(slices.Clone(c.UI.StatusBar), c.UI.ModeLine...) {
		if optIn[s.Item] {
			t.Fatalf("%s is opt-in, yet the defaults place it", s.Item)
		}
	}
	if n := len(c.UI.StatusBar) + len(c.UI.ModeLine) + len(optIn); n != statusItems.Len() {
		t.Fatalf("defaults place or leave out %d of %d status items", n, statusItems.Len())
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	twice := Defaults()
	twice.UI.StatusBar = append(twice.UI.StatusBar, StatusSlot{Item: StatusModel})
	if err := twice.Validate(); err == nil {
		t.Fatal("a repeated item must fail")
	}
	both := Defaults()
	both.UI.ModeLine = append(both.UI.ModeLine, StatusSlot{Item: StatusModel})
	if err := both.Validate(); err == nil {
		t.Fatal("an item on both bars must fail")
	}
}
