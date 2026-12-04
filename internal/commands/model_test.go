package commands

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/kittest"
)

type host struct {
	models  []domain.Model
	current domain.ModelID
	effort  domain.Effort
}

func (h *host) Effort() domain.Effort { return h.effort }

func (h *host) SetEffort(_ context.Context, e domain.Effort) error {
	h.effort = e
	return nil
}

func (h *host) Models() []domain.Model { return h.models }

func (h *host) Model() domain.Model {
	i := slices.IndexFunc(h.models, func(m domain.Model) bool { return m.ID == h.current })
	return h.models[i]
}

func (h *host) SetModel(_ context.Context, id domain.ModelID) (domain.Model, error) {
	i := slices.IndexFunc(h.models, func(m domain.Model) bool { return m.ID == id })
	if i < 0 {
		return domain.Model{}, errors.New("unknown model: " + string(id))
	}
	h.current = id
	return h.models[i], nil
}

func price(out domain.Micros) domain.Pricing { return domain.Pricing{OutputPerM: out} }

func testHost() *host {
	return &host{current: "glm-5.3-abliterated", models: []domain.Model{
		{ID: "glm-5.3-abliterated", Family: "GLM", Tags: []domain.ModelTag{domain.TagAbliterated}, Pricing: price(1_600_000)},
		{ID: "deepseek-v4.1-flash-abliterated", Family: "DeepSeek", Tags: []domain.ModelTag{domain.TagAbliterated}, Pricing: price(75_000)},
		{ID: "deepseek-v4.1-uncensored", Family: "DeepSeek", Tags: []domain.ModelTag{domain.TagUncensored}, Pricing: price(400_000)},
		{ID: "qwen-4-coder", Family: "Qwen", Pricing: price(800_000)},
	}}
}

func modelSet(t *testing.T, h *host, rows int) *Set {
	t.Helper()
	return modelSetKeyed(t, h, rows, nil)
}

// modelSetKeyed is modelSet whose catalogue is unverified while
// unverified reports true.
func modelSetKeyed(t *testing.T, h *host, rows int, unverified func() bool) *Set {
	t.Helper()
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	var s *Set
	s, err = NewSet(subset(cat, HelpName, ModelName, EffortName), Help(func() []Spec { return s.Specs() }),
		Model(h, Picker{Rows: rows, BarWidth: 6}, unverified), Effort(h))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func openPicker(t *testing.T, s *Set) *modelPicker {
	t.Helper()
	out := mustRun(t, s, "/model")
	o, ok := out.(Open)
	if !ok {
		t.Fatalf("/model opens a picker: %+v", out)
	}
	v, ok := o.View.(*modelPicker)
	if !ok {
		t.Fatalf("view %T", o.View)
	}
	return v
}

func render(t *testing.T, v View) string {
	t.Helper()
	return ansi.Strip(strings.Join(v.Lines(kittest.New(t, "mono"), 72), "\n"))
}

func TestModelDirect(t *testing.T) {
	h := testHost()
	s := modelSet(t, h, 12)
	if n, ok := mustRun(t, s, "/model qwen-4-coder").(Notice); !ok || n.Tone != kit.ToneSuccess || n.Text != "model · qwen-4-coder" || h.current != "qwen-4-coder" {
		t.Fatalf("%+v current %s", n, h.current)
	}
	if n, ok := mustRun(t, s, "/model nope").(Notice); !ok || n.Tone != kit.ToneDanger {
		t.Fatalf("unknown model is a danger notice: %+v", n)
	}
}

func TestModelPicker(t *testing.T) {
	h := testHost()
	v := openPicker(t, modelSet(t, h, 12))
	if v.shown[v.Sel].ID != h.current {
		t.Fatal("the picker opens on the current model")
	}
	golden.Assert(t, "model_picker", render(t, v))

	v.Type("seek")
	if len(v.shown) != 2 || v.Sel != 0 {
		t.Fatalf("filter: %+v", v.shown)
	}
	v.Nav(context.Background(), NavDown)
	golden.Assert(t, "model_picker_filtered", render(t, v))
	for range len("seek") {
		v.Nav(context.Background(), NavErase)
	}
	if len(v.shown) != len(h.models) {
		t.Fatalf("erasing the filter shows every model: %d", len(v.shown))
	}
	v.Type("zzz")
	if !strings.Contains(render(t, v), `no model matches "zzz"`) {
		t.Fatal(render(t, v))
	}
	if out, done := v.Nav(context.Background(), NavSelect); done || out != nil {
		t.Fatal("selecting nothing keeps the picker open")
	}
	v.filter = ""
	v.refilter()
	v.Sel = 0
	out, done := v.Nav(context.Background(), NavSelect)
	if !done || h.current != v.shown[0].ID {
		t.Fatalf("select sets the model: %+v %s", out, h.current)
	}
	if out, done := openPicker(t, modelSet(t, h, 12)).Nav(context.Background(), NavCancel); !done || out != (None{}) {
		t.Fatal("esc closes without a change")
	}
}

func TestModelPickerClickAndWindow(t *testing.T) {
	h := testHost()
	v := openPicker(t, modelSet(t, h, 2))
	s := render(t, v)
	if !strings.Contains(s, "2 more · type to filter") {
		t.Fatalf("a small window says how many are hidden:\n%s", s)
	}
	var line int
	for l, i := range v.items {
		if v.shown[i].ID != h.current {
			line = l
		}
	}
	want := v.shown[v.items[line]].ID
	if _, done := v.Click(context.Background(), line); !done || h.current != want {
		t.Fatalf("click picks %s, current %s", want, h.current)
	}
	if _, done := v.Click(context.Background(), 0); done {
		t.Fatal("the title is not an item")
	}
}

// TestModelPickerUnverified: without an API key the picker still lists
// the built-in catalogue, says it is unverified, and still picks.
func TestModelPickerUnverified(t *testing.T) {
	h := testHost()
	noKey := true
	v := openPicker(t, modelSetKeyed(t, h, 12, func() bool { return noKey }))
	golden.Assert(t, "model_picker_unverified", render(t, v))
	if len(v.shown) != len(h.models) {
		t.Fatalf("the catalogue is listed in full: %d", len(v.shown))
	}
	line := -1
	for l, i := range v.items {
		if v.shown[i].ID == "qwen-4-coder" {
			line = l
		}
	}
	if _, done := v.Click(context.Background(), line); !done || h.current != "qwen-4-coder" {
		t.Fatalf("clicks still map to models below the note: %s", h.current)
	}
	noKey = false
	if strings.Contains(render(t, openPicker(t, modelSetKeyed(t, h, 12, func() bool { return noKey }))), "unverified") {
		t.Fatal("with a key the note goes")
	}
}

func TestModelPickerThemes(t *testing.T) {
	v := openPicker(t, modelSet(t, testHost(), 12))
	seen := map[string]bool{}
	for _, th := range kittest.Themes {
		seen[strings.Join(v.Lines(kittest.New(t, th), 72), "\n")] = true
	}
	if len(seen) != len(kittest.Themes) {
		t.Fatal("each theme must paint the picker its own way")
	}
}

func TestCatalogueMessages(t *testing.T) {
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	want := map[Name][]string{
		ModelName:       {"title", "hint", "set", "empty", "more", "price", "unverified"},
		EffortName:      {"title", "hint", "set", "detail_low", "detail_medium", "detail_high", "detail_max"},
		ColorName:       {"title", "hint", "set"},
		RenameName:      {"set", "empty"},
		ClearName:       {"done"},
		ConfigName:      {"title", "hint", "saved", "unknown", "on", "off", "unset"},
		BtwName:         {"aside"},
		PermissionsName: {"title", "hint", "rule_default", "rule_allow", "rule_deny", "asks", "auto", "granted", "saved", "revoked", "unknown", "legend"},
		RewindName:      {"title", "hint", "detail", "none", "done", "done_files"},
		GoalName:        {"set", "current", "none", "cleared", "clear_word"},
		PromptsName: {
			"title", "hint", "model", "model_default", "model_none", "default", "empty", "no_match", "legend",
			"need_name", "unknown", "template", "saved", "deleted", "set", "cleared", "default_set", "default_cleared", "dismissed",
		},
		LoopName:    {"stop", "too_fast", "empty"},
		ContextName: {"title", "hint", "system", "tools", "messages", "free", "window"},
		UsageName:   {"title", "hint", "input", "cached", "output", "thinking", "total", "cost", "heap", "memory", "budget", "goroutines", "handles"},
		MCPName: {
			"title", "hint", "status_off", "status_ready", "status_missing", "status_remote", "env", "empty", "legend",
			"added", "removed", "enabled", "disabled", "confirm", "exists", "unknown", "need_name", "extra",
		},
	}
	for name, keys := range want {
		for _, k := range keys {
			if _, ok := cat[name].Messages[k]; !ok {
				t.Errorf("%s: message %q missing", name, k)
			}
		}
	}
}

// subset picks the named entries, so a test set can pair only the
// commands it registers.
func subset(cat Catalogue, names ...Name) Catalogue {
	out := Catalogue{}
	for _, n := range names {
		out[n] = cat[n]
	}
	return out
}
