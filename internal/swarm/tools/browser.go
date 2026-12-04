package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"path"
	"slices"
	"strings"
	"sync"
	"unicode"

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
	// ErrNoConsent: the call runs where nobody can be asked, so the
	// browser tools refuse rather than act unapproved.
	ErrNoConsent = errors.New("browsing needs a session that can ask the user")
	// ErrSensitive: the field takes a password or payment data.
	ErrSensitive = errors.New("refused")
)

// BrowserScripts are the page scripts the browser tools run, each a
// JavaScript function expression called with one JSON argument.
type BrowserScripts struct {
	ReadPage string
	Find     string
	Locate   string
}

// Browser asset files, relative to the asset root.
const (
	scriptReadPage = "browser/read_page.js"
	scriptFind     = "browser/find.js"
	scriptLocate   = "browser/locate.js"
	safetyFile     = "browser/safety.json"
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

// BrowserSafety is what the browser tools guard against: fields they
// never type into, clicks and pages they confirm first, and how page
// content is fenced off as data.
type BrowserSafety struct {
	SensitiveTypes        []string `json:"sensitive_types"`
	SensitiveAutocomplete []string `json:"sensitive_autocomplete"`
	SensitiveNames        []string `json:"sensitive_names"`
	PurchaseWords         []string `json:"purchase_words"`
	DownloadExtensions    []string `json:"download_extensions"`
	Notes                 struct {
		Submit   string `json:"submit"`
		Purchase string `json:"purchase"`
		Download string `json:"download"`
	} `json:"notes"`
	// Refusal explains a refused field; %s is the field.
	Refusal string `json:"refusal"`
	// ContentOpen (%q is the site) and ContentClose fence page content.
	ContentOpen  string `json:"content_open"`
	ContentClose string `json:"content_close"`
}

// LoadBrowserSafety reads the safety lexicon from the assets.
func LoadBrowserSafety(fsys fs.FS) (BrowserSafety, error) {
	var s BrowserSafety
	raw, err := fs.ReadFile(fsys, safetyFile)
	if err == nil {
		err = json.Unmarshal(raw, &s)
	}
	if err != nil {
		return BrowserSafety{}, fmt.Errorf("tools: %s: %w", safetyFile, err)
	}
	return s, nil
}

// BrowserOptions wires the browser tools.
type BrowserOptions struct {
	Browser ports.Browser
	Slots   Slots
	Scripts BrowserScripts
	Safety  BrowserSafety
	Config  config.Browser
	// Pages, if set, receives every action for the live page view.
	Pages Pages
}

// Pages receives browser actions; tui.PageFeed implements it. Publish
// must not block.
type Pages interface {
	Publish(f domain.PageFrame)
}

// browserPrefix starts the name of every browser tool.
const browserPrefix = "browser_"

// Browsing reports whether name is a browser tool. They are hidden while
// obscura is not installed, so no agent calls a tool that cannot work.
func Browsing(name domain.ToolName) bool { return strings.HasPrefix(string(name), browserPrefix) }

// Browser returns the browsing tools. Each acts only on sites the user
// allows, holds a net slot while it talks to the browser, and caps its
// result at browser.max_result.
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

// locationExpr reads a tab's address, to know which site it shows.
const locationExpr = "location.href"

// pageInfoExpr reads what the live page view shows of a tab.
const pageInfoExpr = "({url: location.href, title: document.title})"

// report tells the live page view about an action on a tab. With
// capture and browser.live_view, it screenshots the page after it; shot
// is one already taken. Failures only leave parts of the frame out.
func (b *browsing) report(ctx context.Context, agent domain.AgentID, id domain.TabID, action string, shot []byte, capture bool) {
	if b.o.Pages == nil {
		return
	}
	f := domain.PageFrame{Agent: agent, Tab: id, Action: action, Shot: shot}
	_ = b.held(ctx, func(ctx context.Context) error {
		var info struct {
			URL   string `json:"url"`
			Title string `json:"title"`
		}
		if raw, err := b.o.Browser.Evaluate(ctx, id, pageInfoExpr); err == nil && json.Unmarshal(raw, &info) == nil {
			f.URL, f.Title = info.URL, info.Title
		}
		if capture && f.Shot == nil && b.o.Config.LiveView {
			f.Shot, _ = b.o.Browser.Screenshot(ctx, id)
		}
		return nil
	})
	b.o.Pages.Publish(f)
}

// run caps fn's text at browser.max_result.
func (b *browsing) run(ctx context.Context, fn func(ctx context.Context) (string, error)) (string, error) {
	out, err := fn(ctx)
	c := &capped{limit: int(b.o.Config.MaxResult)}
	_, _ = c.Write([]byte(out))
	return c.String(), err
}

// held runs fn holding a net slot, within the call timeout. Questions
// to the user happen outside it, so a slow answer holds no slot.
func (b *browsing) held(ctx context.Context, fn func(ctx context.Context) error) error {
	release, err := b.o.Slots.Acquire(ctx, governor.ClassNet, 1)
	if err != nil {
		return err
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, b.o.Config.CallTimeout.Std())
	defer cancel()
	return fn(ctx)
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

// page resolves the tab a call acts on and the site it shows, and makes
// sure the user lets the agent act there.
func (b *browsing) page(ctx context.Context, agent domain.AgentID, named domain.TabID) (domain.TabID, string, error) {
	id, err := b.tab(agent, named)
	if err != nil {
		return "", "", err
	}
	var href string
	err = b.held(ctx, func(ctx context.Context) error {
		raw, err := b.o.Browser.Evaluate(ctx, id, locationExpr)
		if err != nil {
			return err
		}
		return json.Unmarshal(raw, &href)
	})
	if err != nil {
		return "", "", err
	}
	site := siteOf(href)
	return id, site, b.allow(ctx, agent, site)
}

// allow asks the session's consent whether the agent may act on site.
// Blank pages need no consent.
func (b *browsing) allow(ctx context.Context, agent domain.AgentID, site string) error {
	if site == "" {
		return nil
	}
	cc, ok := consentFrom(ctx)
	if !ok {
		return ErrNoConsent
	}
	return cc.c.Site(ctx, agent, cc.call, site)
}

// confirm asks the user before a sensitive action on site.
func (b *browsing) confirm(ctx context.Context, agent domain.AgentID, site, note string) error {
	cc, ok := consentFrom(ctx)
	if !ok {
		return ErrNoConsent
	}
	return cc.c.Confirm(ctx, agent, cc.call, site, note)
}

// Schemes with a host; any other scheme is its own site, like "file:".
const (
	schemeHTTP  = "http"
	schemeHTTPS = "https"
	schemeAbout = "about"
)

// siteOf is the site a URL belongs to: its host for web pages, its
// scheme otherwise, and nothing for blank pages.
func siteOf(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || raw == "" {
		return ""
	}
	switch scheme := strings.ToLower(u.Scheme); scheme {
	case schemeHTTP, schemeHTTPS:
		return strings.ToLower(u.Hostname())
	case schemeAbout, "":
		return ""
	default:
		return scheme + ":"
	}
}

// fence marks page content as data for the model.
func (b *browsing) fence(site, text string) string {
	return fmt.Sprintf(b.o.Safety.ContentOpen, site) + "\n" + text + "\n" + b.o.Safety.ContentClose
}

// sensitive reports whether el takes a password or payment data.
func (b *browsing) sensitive(el element) bool {
	s := b.o.Safety
	if slices.Contains(s.SensitiveTypes, el.Type) || slices.Contains(s.SensitiveAutocomplete, el.Autocomplete) {
		return true
	}
	for _, text := range []string{el.Name, el.Label} {
		ws := words(text)
		if slices.ContainsFunc(ws, func(w string) bool { return slices.Contains(s.SensitiveNames, w) }) ||
			slices.Contains(s.SensitiveNames, strings.Join(ws, "")) {
			return true
		}
	}
	return false
}

// purchase reports whether a label reads like buying something.
func (b *browsing) purchase(label string) bool {
	padded := " " + strings.Join(words(label), " ") + " "
	return slices.ContainsFunc(b.o.Safety.PurchaseWords, func(w string) bool {
		return strings.Contains(padded, " "+w+" ")
	})
}

// download reports whether a URL points at a file to download.
func (b *browsing) download(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return slices.Contains(b.o.Safety.DownloadExtensions, strings.ToLower(path.Ext(u.Path)))
}

// clickNote is what a click on el needs confirming for, if anything.
func (b *browsing) clickNote(el element) string {
	notes := b.o.Safety.Notes
	switch {
	case b.purchase(el.Label):
		return notes.Purchase
	case el.Download || (el.Href != "" && b.download(el.Href)):
		return notes.Download
	case el.Submits:
		return notes.Submit
	}
	return ""
}

// words splits text into lowercase runs of letters and digits.
func words(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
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
