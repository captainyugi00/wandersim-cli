package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/governor"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// fakeBrowser is a ports.Browser with scripted pages. Page scripts are
// answered by which script they run, recognised by its source.
type fakeBrowser struct {
	mu      sync.Mutex
	tabs    []ports.Tab
	actions []string
	scripts BrowserScripts
	// pages maps a script's source to the JSON it returns.
	pages map[string]string
	eval  string
}

func newFakeBrowser(s BrowserScripts) *fakeBrowser {
	return &fakeBrowser{scripts: s, pages: map[string]string{}}
}

func (f *fakeBrowser) log(format string, args ...any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.actions = append(f.actions, fmt.Sprintf(format, args...))
}

func (f *fakeBrowser) logged() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.actions...)
}

func (f *fakeBrowser) find(id domain.TabID) (int, error) {
	for i, t := range f.tabs {
		if t.ID == id {
			return i, nil
		}
	}
	return 0, ports.ErrNoTab
}

func (f *fakeBrowser) Tabs(context.Context) ([]ports.Tab, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]ports.Tab(nil), f.tabs...), nil
}

func (f *fakeBrowser) NewTab(_ context.Context, url string) (ports.Tab, error) {
	f.mu.Lock()
	t := ports.Tab{ID: domain.TabID(fmt.Sprintf("T%d", len(f.tabs)+1)), URL: url, Title: "Title of " + url}
	f.tabs = append(f.tabs, t)
	f.mu.Unlock()
	f.log("new %s", url)
	return t, nil
}

func (f *fakeBrowser) CloseTab(_ context.Context, id domain.TabID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	i, err := f.find(id)
	if err != nil {
		return err
	}
	f.tabs = append(f.tabs[:i], f.tabs[i+1:]...)
	return nil
}

func (f *fakeBrowser) Navigate(_ context.Context, id domain.TabID, url string) (ports.Tab, error) {
	f.mu.Lock()
	i, err := f.find(id)
	if err != nil {
		f.mu.Unlock()
		return ports.Tab{}, err
	}
	f.tabs[i].URL, f.tabs[i].Title = url, "Title of "+url
	t := f.tabs[i]
	f.mu.Unlock()
	f.log("navigate %s %s", id, url)
	return t, nil
}

func (f *fakeBrowser) Evaluate(_ context.Context, id domain.TabID, expr string) (json.RawMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	i, err := f.find(id)
	if err != nil {
		return nil, err
	}
	if expr == locationExpr {
		return json.Marshal(f.tabs[i].URL)
	}
	if expr == pageInfoExpr {
		return json.Marshal(map[string]string{"url": f.tabs[i].URL, "title": f.tabs[i].Title})
	}
	for src, out := range f.pages {
		if strings.HasPrefix(expr, "("+src+")(") {
			f.actions = append(f.actions, "script "+strings.TrimPrefix(expr, "("+src+")"))
			return json.RawMessage(out), nil
		}
	}
	if expr == viewportCenterExpr {
		return json.RawMessage(`{"x":400,"y":300}`), nil
	}
	f.actions = append(f.actions, "eval "+expr)
	if f.eval != "" {
		return json.RawMessage(f.eval), nil
	}
	return json.RawMessage(`null`), nil
}

func (f *fakeBrowser) Screenshot(_ context.Context, id domain.TabID) ([]byte, error) {
	f.log("screenshot %s", id)
	return []byte("\x89PNG...."), nil
}

func (f *fakeBrowser) Click(_ context.Context, id domain.TabID, p ports.Point) error {
	f.log("click %s %.0f,%.0f", id, p.X, p.Y)
	return nil
}

func (f *fakeBrowser) Type(_ context.Context, id domain.TabID, text string) error {
	f.log("type %s %q", id, text)
	return nil
}

func (f *fakeBrowser) Key(_ context.Context, id domain.TabID, key string) error {
	f.log("key %s %s", id, key)
	return nil
}

func (f *fakeBrowser) Scroll(_ context.Context, id domain.TabID, p, d ports.Point) error {
	f.log("scroll %s %.0f,%.0f by %.0f,%.0f", id, p.X, p.Y, d.X, d.Y)
	return nil
}

func (f *fakeBrowser) Console(context.Context, domain.TabID) ([]ports.ConsoleEntry, error) {
	return []ports.ConsoleEntry{{Level: "log", Text: "hello"}, {Level: "error", Text: "TypeError: x"}}, nil
}

func (f *fakeBrowser) Network(context.Context, domain.TabID) ([]ports.NetworkEntry, error) {
	return []ports.NetworkEntry{
		{Method: "GET", URL: "https://a/", Status: 200, Type: "Document"},
		{Method: "GET", URL: "https://b/", Type: "XHR"},
		{Method: "GET", URL: "https://c/", Type: "Image", Failed: "blocked"},
	}, nil
}

func (f *fakeBrowser) Close() error { return nil }

// countSlots records net slots taken.
type countSlots struct {
	mu   sync.Mutex
	took map[governor.Class]int
}

func (s *countSlots) Acquire(_ context.Context, c governor.Class, n int64) (governor.Release, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.took == nil {
		s.took = map[governor.Class]int{}
	}
	s.took[c] += int(n)
	return func() {}, nil
}

// fakeConsent answers site questions and confirmations.
type fakeConsent struct {
	mu       sync.Mutex
	deny     map[string]bool
	refuse   bool
	sites    []string
	confirms []string
}

var errNo = errors.New("the user said no")

func (c *fakeConsent) Site(_ context.Context, _ domain.AgentID, _ domain.ToolCall, site string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sites = append(c.sites, site)
	if c.deny[site] {
		return errNo
	}
	return nil
}

func (c *fakeConsent) Confirm(_ context.Context, _ domain.AgentID, call domain.ToolCall, site, note string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.confirms = append(c.confirms, string(call.Name)+" "+site+" "+note)
	if c.refuse {
		return errNo
	}
	return nil
}

// browserTools are the tools by name, run under a consent.
type browserTools struct {
	byName  map[domain.ToolName]Tool
	consent *fakeConsent
}

func browserSet(t *testing.T) (*fakeBrowser, *countSlots, browserTools) {
	t.Helper()
	return browserSetWith(t, nil)
}

// browserSetWith is browserSet with options changed by set.
func browserSetWith(t *testing.T, set func(*BrowserOptions)) (*fakeBrowser, *countSlots, browserTools) {
	t.Helper()
	scripts, err := LoadBrowserScripts(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	safety, err := LoadBrowserSafety(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	fb := newFakeBrowser(scripts)
	slots := &countSlots{}
	cfg := config.Defaults().Browser
	bt := browserTools{byName: map[domain.ToolName]Tool{}, consent: &fakeConsent{deny: map[string]bool{}}}
	o := BrowserOptions{Browser: fb, Slots: slots, Scripts: scripts, Safety: safety, Config: cfg}
	if set != nil {
		set(&o)
	}
	for _, tl := range Browser(o) {
		bt.byName[tl.Name()] = tl
	}
	return fb, slots, bt
}

func browse(t *testing.T, tools browserTools, agent domain.AgentID, name domain.ToolName, args string) (string, error) {
	t.Helper()
	tl, ok := tools.byName[name]
	if !ok {
		t.Fatalf("no tool %s", name)
	}
	ctx := withConsent(context.Background(), tools.consent, domain.ToolCall{ID: "c", Name: name, Args: json.RawMessage(args)})
	return tl.Run(ctx, Call{Agent: agent, Args: json.RawMessage(args)})
}

func TestBrowserToolsHaveCatalogueEntries(t *testing.T) {
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	_, _, tools := browserSet(t)
	for name := range tools.byName {
		e, ok := cat[name]
		if !ok {
			t.Errorf("%s has no catalogue entry", name)
			continue
		}
		if e.Effect != domain.EffectNet {
			t.Errorf("%s effect = %s, want net", name, e.Effect)
		}
		var schema struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(e.Schema, &schema); err != nil || schema.Type != "object" {
			t.Errorf("%s schema: %v", name, err)
		}
	}
}

func TestNavigateOpensATabThenReusesIt(t *testing.T) {
	fb, slots, tools := browserSet(t)
	out, err := browse(t, tools, "a1", "browser_navigate", `{"url":"https://example.com"}`)
	if err != nil || !strings.Contains(out, "[T1]") {
		t.Fatalf("out = %q, %v", out, err)
	}
	if _, err := browse(t, tools, "a1", "browser_navigate", `{"url":"https://example.org"}`); err != nil {
		t.Fatal(err)
	}
	// Another agent gets its own tab.
	if _, err := browse(t, tools, "a2", "browser_navigate", `{"url":"https://other.example"}`); err != nil {
		t.Fatal(err)
	}
	want := []string{"new https://example.com", "navigate T1 https://example.org", "new https://other.example"}
	if got := fb.logged(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("actions = %q, want %q", got, want)
	}
	if slots.took[governor.ClassNet] != 3 {
		t.Fatalf("net slots = %d, want 3", slots.took[governor.ClassNet])
	}
}

func TestTabs(t *testing.T) {
	_, _, tools := browserSet(t)
	if out, _ := browse(t, tools, "a", "browser_tabs", `{}`); out != "(no tabs)" {
		t.Fatalf("empty list = %q", out)
	}
	if _, err := browse(t, tools, "a", "browser_tabs", `{"action":"new","url":"https://one"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := browse(t, tools, "a", "browser_tabs", `{"action":"new","url":"https://two"}`); err != nil {
		t.Fatal(err)
	}
	out, err := browse(t, tools, "a", "browser_tabs", `{"action":"switch","tab":"T1"}`)
	if err != nil || !strings.Contains(out, "* [T1]") || !strings.Contains(out, "  [T2]") {
		t.Fatalf("list = %q, %v", out, err)
	}
	if _, err := browse(t, tools, "a", "browser_tabs", `{"action":"close"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := browse(t, tools, "a", "browser_screenshot", `{}`); !errors.Is(err, ErrNoTab) {
		t.Fatalf("closed current tab still current: %v", err)
	}
	if _, err := browse(t, tools, "a", "browser_tabs", `{"action":"explode"}`); !errors.Is(err, ErrBadArgs) {
		t.Fatalf("err = %v", err)
	}
}

func TestActionsNeedATab(t *testing.T) {
	_, _, tools := browserSet(t)
	for _, name := range []domain.ToolName{"browser_read_page", "browser_screenshot", "browser_console", "browser_network"} {
		if _, err := browse(t, tools, "a", name, `{}`); !errors.Is(err, ErrNoTab) {
			t.Errorf("%s: err = %v, want ErrNoTab", name, err)
		}
	}
}

func TestReadPageAndFind(t *testing.T) {
	fb, _, tools := browserSet(t)
	fb.pages[fb.scripts.ReadPage] = `{"url":"https://example.com/","title":"Example","lines":["heading1 \"Example\"","[1] link \"More\" -> https://iana.org"],"truncated":true}`
	fb.pages[fb.scripts.Find] = `{"matches":["[1] a \"More\""],"total":3}`
	if _, err := browse(t, tools, "a", "browser_navigate", `{"url":"https://example.com"}`); err != nil {
		t.Fatal(err)
	}
	out, err := browse(t, tools, "a", "browser_read_page", `{"filter":"interactive"}`)
	if err != nil || !strings.Contains(out, `[1] link "More"`) || !strings.Contains(out, "cut at") {
		t.Fatalf("read = %q, %v", out, err)
	}
	if _, err := browse(t, tools, "a", "browser_read_page", `{"filter":"some"}`); !errors.Is(err, ErrBadArgs) {
		t.Fatalf("bad filter: %v", err)
	}
	out, err = browse(t, tools, "a", "browser_find", `{"query":"more"}`)
	if err != nil || !strings.Contains(out, "(1 of 3 matches)") {
		t.Fatalf("find = %q, %v", out, err)
	}
	// Script arguments travel as JSON, never spliced into the source.
	logged := strings.Join(fb.logged(), "\n")
	if !strings.Contains(logged, `"query":"more"`) || !strings.Contains(logged, `"attr":"`+refAttr+`"`) {
		t.Fatalf("script args = %s", logged)
	}
}

func TestClickTypeKeyScroll(t *testing.T) {
	fb, _, tools := browserSet(t)
	fb.pages[fb.scripts.Locate] = `{"found":true,"x":120,"y":40,"tag":"button","label":"Go"}`
	if _, err := browse(t, tools, "a", "browser_navigate", `{"url":"https://example.com"}`); err != nil {
		t.Fatal(err)
	}
	steps := []struct {
		tool domain.ToolName
		args string
		want string
	}{
		{"browser_click", `{"ref":"3"}`, "click T1 120,40"},
		{"browser_click", `{"x":5,"y":6}`, "click T1 5,6"},
		{"browser_type", `{"ref":"3","text":"hello"}`, `type T1 "hello"`},
		{"browser_key", `{"key":"Enter"}`, "key T1 Enter"},
		{"browser_scroll", `{"direction":"up","amount":200}`, "scroll T1 400,300 by 0,-200"},
		{"browser_scroll", `{}`, "scroll T1 400,300 by 0,600"},
	}
	for _, s := range steps {
		if _, err := browse(t, tools, "a", s.tool, s.args); err != nil {
			t.Fatalf("%s %s: %v", s.tool, s.args, err)
		}
		got := fb.logged()
		if last := got[len(got)-1]; last != s.want {
			t.Fatalf("%s %s: last action %q, want %q", s.tool, s.args, last, s.want)
		}
	}
	if _, err := browse(t, tools, "a", "browser_click", `{}`); !errors.Is(err, ErrBadArgs) {
		t.Fatalf("click without target: %v", err)
	}
	fb.pages[fb.scripts.Locate] = `{"found":false}`
	if _, err := browse(t, tools, "a", "browser_click", `{"ref":"99"}`); !errors.Is(err, ErrNoRef) {
		t.Fatalf("stale ref: %v", err)
	}
}

func TestEvalConsoleNetworkScreenshot(t *testing.T) {
	fb, _, tools := browserSet(t)
	fb.eval = `{"answer":42}`
	if _, err := browse(t, tools, "a", "browser_navigate", `{"url":"https://example.com"}`); err != nil {
		t.Fatal(err)
	}
	if out, err := browse(t, tools, "a", "browser_eval", `{"expression":"window.answer"}`); err != nil || !strings.Contains(out, "\n{\"answer\":42}\n") {
		t.Fatalf("eval = %q, %v", out, err)
	}
	if out, _ := browse(t, tools, "a", "browser_console", `{}`); !strings.Contains(out, "error: TypeError: x") {
		t.Fatalf("console = %q", out)
	}
	out, _ := browse(t, tools, "a", "browser_network", `{}`)
	for _, want := range []string{"https://a/ 200", "https://b/ pending", "failed blocked"} {
		if !strings.Contains(out, want) {
			t.Fatalf("network = %q, missing %q", out, want)
		}
	}
	if out, err := browse(t, tools, "a", "browser_screenshot", `{}`); err != nil || !strings.Contains(out, "live page view") {
		t.Fatalf("screenshot = %q, %v", out, err)
	}
}

func TestResultsAreBounded(t *testing.T) {
	fb, _, tools := browserSet(t)
	limit := int(config.Defaults().Browser.MaxResult)
	fb.eval = `"` + strings.Repeat("x", 3*limit) + `"`
	if _, err := browse(t, tools, "a", "browser_navigate", `{"url":"https://example.com"}`); err != nil {
		t.Fatal(err)
	}
	out, err := browse(t, tools, "a", "browser_eval", `{"expression":"big"}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) > limit+100 || !strings.Contains(out, "dropped") {
		t.Fatalf("result is %d bytes, limit %d", len(out), limit)
	}
}
