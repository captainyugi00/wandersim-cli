package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"sync"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/governor"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// Browser tool errors.
var (
	ErrNoTab    = errors.New("no tab is open; navigate to a page first")
	ErrNoRef    = errors.New("no element with that ref; read the page again for fresh refs")
	ErrNoTarget = errors.New("give either a ref or x and y")
)

// BrowserScripts are the page scripts the browser tools run, each a
// JavaScript function expression called with one JSON argument.
type BrowserScripts struct {
	ReadPage string
	Find     string
	Locate   string
}

// Browser script files, relative to the asset root.
const (
	scriptReadPage = "browser/read_page.js"
	scriptFind     = "browser/find.js"
	scriptLocate   = "browser/locate.js"
)

// LoadBrowserScripts reads the page scripts from the assets.
func LoadBrowserScripts(fsys fs.FS) (BrowserScripts, error) {
	var s BrowserScripts
	for path, dst := range map[string]*string{scriptReadPage: &s.ReadPage, scriptFind: &s.Find, scriptLocate: &s.Locate} {
		raw, err := fs.ReadFile(fsys, path)
		if err != nil {
			return BrowserScripts{}, fmt.Errorf("tools: %w", err)
		}
		*dst = strings.TrimSpace(string(raw))
	}
	return s, nil
}

// BrowserOptions wires the browser tools.
type BrowserOptions struct {
	Browser ports.Browser
	Slots   Slots
	Scripts BrowserScripts
	Config  config.Browser
}

// Browser returns the browsing tools. Every call holds a net slot and
// its result is capped at browser.max_result.
func Browser(o BrowserOptions) []Tool {
	b := &browsing{o: o, current: map[domain.AgentID]domain.TabID{}}
	return []Tool{
		tool[tabsArgs]{"browser_tabs", b.tabs},
		tool[navigateArgs]{"browser_navigate", b.navigate},
		tool[readPageArgs]{"browser_read_page", b.readPage},
		tool[findArgs]{"browser_find", b.find},
		tool[pointArgs]{"browser_click", b.click},
		tool[typeArgs]{"browser_type", b.typeText},
		tool[keyArgs]{"browser_key", b.key},
		tool[scrollArgs]{"browser_scroll", b.scroll},
		tool[tabArgs]{"browser_screenshot", b.screenshot},
		tool[evalArgs]{"browser_eval", b.eval},
		tool[tabArgs]{"browser_console", b.console},
		tool[tabArgs]{"browser_network", b.network},
	}
}

// browsing is the shared state of the browser tools: which tab each
// agent works in.
type browsing struct {
	o       BrowserOptions
	mu      sync.Mutex
	current map[domain.AgentID]domain.TabID
}

// refAttr is the attribute page scripts mark elements with.
const refAttr = "data-wandersim-ref"

// argAttr is the script argument naming the ref attribute.
const argAttr = "attr"

// run holds a net slot and the call timeout around fn, and caps its text.
func (b *browsing) run(ctx context.Context, fn func(ctx context.Context) (string, error)) (string, error) {
	release, err := b.o.Slots.Acquire(ctx, governor.ClassNet, 1)
	if err != nil {
		return "", err
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, b.o.Config.CallTimeout.Std())
	defer cancel()
	out, err := fn(ctx)
	c := &capped{limit: int(b.o.Config.MaxResult)}
	_, _ = c.Write([]byte(out))
	return c.String(), err
}

// tab picks the tab a call acts on: the one named, else the agent's
// current tab.
func (b *browsing) tab(agent domain.AgentID, named domain.TabID) (domain.TabID, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if named != "" {
		b.current[agent] = named
		return named, nil
	}
	id, ok := b.current[agent]
	if !ok {
		return "", ErrNoTab
	}
	return id, nil
}

func (b *browsing) use(agent domain.AgentID, id domain.TabID) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.current[agent] = id
}

// script runs a page script with args and decodes its result into out.
func (b *browsing) script(ctx context.Context, id domain.TabID, fn string, args, out any) error {
	raw, err := json.Marshal(args)
	if err != nil {
		return err
	}
	v, err := b.o.Browser.Evaluate(ctx, id, "("+fn+")("+string(raw)+")")
	if err != nil {
		return err
	}
	return json.Unmarshal(v, out)
}

func describe(t ports.Tab) string {
	return fmt.Sprintf("[%s] %s\n%s", t.ID, t.Title, t.URL)
}

// Arguments.
type (
	tabArgs struct {
		Tab domain.TabID `json:"tab"`
	}
	tabsArgs struct {
		Action string       `json:"action"`
		Tab    domain.TabID `json:"tab"`
		URL    string       `json:"url"`
	}
	navigateArgs struct {
		Tab    domain.TabID `json:"tab"`
		URL    string       `json:"url"`
		NewTab bool         `json:"new_tab"`
	}
	readPageArgs struct {
		Tab    domain.TabID `json:"tab"`
		Filter string       `json:"filter"`
	}
	findArgs struct {
		Tab   domain.TabID `json:"tab"`
		Query string       `json:"query"`
	}
	pointArgs struct {
		Tab domain.TabID `json:"tab"`
		Ref string       `json:"ref"`
		X   *float64     `json:"x"`
		Y   *float64     `json:"y"`
	}
	typeArgs struct {
		Tab  domain.TabID `json:"tab"`
		Ref  string       `json:"ref"`
		Text string       `json:"text"`
	}
	keyArgs struct {
		Tab domain.TabID `json:"tab"`
		Key string       `json:"key"`
	}
	scrollArgs struct {
		Tab       domain.TabID `json:"tab"`
		Ref       string       `json:"ref"`
		Direction string       `json:"direction"`
		Amount    float64      `json:"amount"`
	}
	evalArgs struct {
		Tab        domain.TabID `json:"tab"`
		Expression string       `json:"expression"`
	}
)
