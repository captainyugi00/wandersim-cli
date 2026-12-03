package tools

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// Tab actions.
const (
	tabsList   = "list"
	tabsNew    = "new"
	tabsClose  = "close"
	tabsSwitch = "switch"
)

func (b *browsing) tabs(ctx context.Context, agent domain.AgentID, a tabsArgs) (string, error) {
	return b.run(ctx, func(ctx context.Context) (string, error) {
		switch a.Action {
		case tabsList, "":
			return b.listTabs(ctx, agent)
		case tabsNew:
			return b.open(ctx, agent, a.URL)
		case tabsClose:
			id, err := b.tab(agent, a.Tab)
			if err != nil {
				return "", err
			}
			if err := b.held(ctx, func(ctx context.Context) error { return b.o.Browser.CloseTab(ctx, id) }); err != nil {
				return "", err
			}
			b.mu.Lock()
			for ag, cur := range b.current {
				if cur == id {
					delete(b.current, ag)
				}
			}
			b.mu.Unlock()
			return "closed " + string(id), nil
		case tabsSwitch:
			if a.Tab == "" {
				return "", fmt.Errorf("%w: switch needs a tab", ErrBadArgs)
			}
			b.use(agent, a.Tab)
			return b.listTabs(ctx, agent)
		default:
			return "", fmt.Errorf("%w: action must be list, new, close or switch", ErrBadArgs)
		}
	})
}

func (b *browsing) listTabs(ctx context.Context, agent domain.AgentID) (string, error) {
	var tabs []ports.Tab
	err := b.held(ctx, func(ctx context.Context) (err error) {
		tabs, err = b.o.Browser.Tabs(ctx)
		return err
	})
	if err != nil {
		return "", err
	}
	if len(tabs) == 0 {
		return "(no tabs)", nil
	}
	cur, _ := b.tab(agent, "")
	var sb strings.Builder
	for _, t := range tabs {
		mark := " "
		if t.ID == cur {
			mark = "*"
		}
		fmt.Fprintf(&sb, "%s [%s] %s - %s\n", mark, t.ID, t.Title, t.URL)
	}
	return strings.TrimRight(sb.String(), "\n"), nil
}

// approveURL asks before an agent loads a URL: the site, and a download
// if the URL is one.
func (b *browsing) approveURL(ctx context.Context, agent domain.AgentID, raw string) error {
	site := siteOf(raw)
	if err := b.allow(ctx, agent, site); err != nil {
		return err
	}
	if b.download(raw) {
		return b.confirm(ctx, agent, site, b.o.Safety.Notes.Download)
	}
	return nil
}

// open loads a URL in a new tab, which becomes the agent's current one.
func (b *browsing) open(ctx context.Context, agent domain.AgentID, raw string) (string, error) {
	if err := b.approveURL(ctx, agent, raw); err != nil {
		return "", err
	}
	var t ports.Tab
	err := b.held(ctx, func(ctx context.Context) (err error) {
		t, err = b.o.Browser.NewTab(ctx, raw)
		return err
	})
	if t.ID != "" {
		b.use(agent, t.ID)
	}
	if err == nil {
		b.report(ctx, agent, t.ID, "open "+raw, nil, true)
	}
	return describe(t), err
}

func (b *browsing) navigate(ctx context.Context, agent domain.AgentID, a navigateArgs) (string, error) {
	if strings.TrimSpace(a.URL) == "" {
		return "", fmt.Errorf("%w: url is empty", ErrBadArgs)
	}
	return b.run(ctx, func(ctx context.Context) (string, error) {
		id, err := b.tab(agent, a.Tab)
		if a.NewTab || err != nil {
			return b.open(ctx, agent, a.URL)
		}
		if err := b.approveURL(ctx, agent, a.URL); err != nil {
			return "", err
		}
		var t ports.Tab
		err = b.held(ctx, func(ctx context.Context) (err error) {
			t, err = b.o.Browser.Navigate(ctx, id, a.URL)
			return err
		})
		if err == nil {
			b.report(ctx, agent, id, "navigate "+a.URL, nil, true)
		}
		return describe(t), err
	})
}

// pageRead is what the read_page script returns.
type pageRead struct {
	URL       string   `json:"url"`
	Title     string   `json:"title"`
	Lines     []string `json:"lines"`
	Truncated bool     `json:"truncated"`
}

// Read filters.
const (
	filterInteractive = "interactive"
	filterAll         = "all"
)

func (b *browsing) readPage(ctx context.Context, agent domain.AgentID, a readPageArgs) (string, error) {
	filter := a.Filter
	switch filter {
	case "":
		filter = filterAll
	case filterAll, filterInteractive:
	default:
		return "", fmt.Errorf("%w: filter must be all or interactive", ErrBadArgs)
	}
	return b.run(ctx, func(ctx context.Context) (string, error) {
		id, site, err := b.page(ctx, agent, a.Tab)
		if err != nil {
			return "", err
		}
		var page pageRead
		args := map[string]any{
			argAttr: refAttr, "filter": filter, "maxNodes": b.o.Config.ReadMaxNodes,
			"maxText": b.o.Config.ReadMaxText, "maxDepth": b.o.Config.ReadMaxDepth,
		}
		if err := b.held(ctx, func(ctx context.Context) error { return b.script(ctx, id, b.o.Scripts.ReadPage, args, &page) }); err != nil {
			return "", err
		}
		var sb strings.Builder
		fmt.Fprintf(&sb, "%s\n%s\n\n", page.Title, page.URL)
		sb.WriteString(strings.Join(page.Lines, "\n"))
		b.report(ctx, agent, id, "read page", nil, false)
		out := b.fence(site, sb.String())
		if page.Truncated {
			out += fmt.Sprintf("\n(page cut at %d nodes; use browser_find to look for something specific)", b.o.Config.ReadMaxNodes)
		}
		return out, nil
	})
}

func (b *browsing) find(ctx context.Context, agent domain.AgentID, a findArgs) (string, error) {
	if strings.TrimSpace(a.Query) == "" {
		return "", fmt.Errorf("%w: query is empty", ErrBadArgs)
	}
	return b.run(ctx, func(ctx context.Context) (string, error) {
		id, site, err := b.page(ctx, agent, a.Tab)
		if err != nil {
			return "", err
		}
		var res struct {
			Matches []string `json:"matches"`
			Total   int      `json:"total"`
		}
		args := map[string]any{argAttr: refAttr, "query": a.Query, "max": b.o.Config.FindMaxMatches, "maxText": b.o.Config.ReadMaxText}
		if err := b.held(ctx, func(ctx context.Context) error { return b.script(ctx, id, b.o.Scripts.Find, args, &res) }); err != nil {
			return "", err
		}
		b.report(ctx, agent, id, fmt.Sprintf("find %q", a.Query), nil, false)
		if len(res.Matches) == 0 {
			return "no matches", nil
		}
		out := b.fence(site, strings.Join(res.Matches, "\n"))
		if res.Total > len(res.Matches) {
			out += fmt.Sprintf("\n(%d of %d matches)", len(res.Matches), res.Total)
		}
		return out, nil
	})
}

// element is what the locate script reports about an element.
type element struct {
	Found        bool    `json:"found"`
	X            float64 `json:"x"`
	Y            float64 `json:"y"`
	Tag          string  `json:"tag"`
	Type         string  `json:"type"`
	Autocomplete string  `json:"autocomplete"`
	Name         string  `json:"name"`
	Label        string  `json:"label"`
	Submits      bool    `json:"submits"`
	InForm       bool    `json:"in_form"`
	Download     bool    `json:"download"`
	Href         string  `json:"href"`
}

// target says which element locate looks at: a ref (scrolled into
// view), the element at a point, or with neither the focused element.
type target struct {
	ref   string
	point *ports.Point
	focus bool
}

// locate reports the element a target names. A missing ref is an error;
// a point or focus with no element is just not found.
func (b *browsing) locate(ctx context.Context, id domain.TabID, t target) (element, error) {
	var el element
	args := map[string]any{argAttr: refAttr, "ref": t.ref, "focus": t.focus}
	if t.point != nil {
		args["point"] = t.point
	}
	err := b.held(ctx, func(ctx context.Context) error { return b.script(ctx, id, b.o.Scripts.Locate, args, &el) })
	if err != nil {
		return el, err
	}
	if !el.Found && t.ref != "" {
		return el, fmt.Errorf("%w: %s", ErrNoRef, t.ref)
	}
	return el, nil
}

func (b *browsing) click(ctx context.Context, agent domain.AgentID, a pointArgs) (string, error) {
	if a.Ref == "" && (a.X == nil || a.Y == nil) {
		return "", fmt.Errorf("%w: %w", ErrBadArgs, ErrNoTarget)
	}
	return b.run(ctx, func(ctx context.Context) (string, error) {
		id, site, err := b.page(ctx, agent, a.Tab)
		if err != nil {
			return "", err
		}
		t := target{ref: a.Ref}
		if a.Ref == "" {
			t.point = &ports.Point{X: *a.X, Y: *a.Y}
		}
		el, err := b.locate(ctx, id, t)
		if err != nil {
			return "", err
		}
		if note := b.clickNote(el); note != "" {
			if err := b.confirm(ctx, agent, site, note); err != nil {
				return "", err
			}
		}
		p, what := ports.Point{X: el.X, Y: el.Y}, fmt.Sprintf(" %s %q", el.Tag, el.Label)
		if t.point != nil {
			p = *t.point
		}
		if !el.Found {
			what = ""
		}
		if err := b.held(ctx, func(ctx context.Context) error { return b.o.Browser.Click(ctx, id, p) }); err != nil {
			return "", err
		}
		out := fmt.Sprintf("clicked%s at (%.0f, %.0f)", what, p.X, p.Y)
		b.report(ctx, agent, id, out, nil, true)
		return out, nil
	})
}

func (b *browsing) typeText(ctx context.Context, agent domain.AgentID, a typeArgs) (string, error) {
	return b.run(ctx, func(ctx context.Context) (string, error) {
		id, _, err := b.page(ctx, agent, a.Tab)
		if err != nil {
			return "", err
		}
		el, err := b.locate(ctx, id, target{ref: a.Ref, focus: a.Ref != ""})
		if err != nil {
			return "", err
		}
		if el.Found && b.sensitive(el) {
			field := fmt.Sprintf("%q", cmp.Or(el.Label, el.Name, el.Tag))
			return "", fmt.Errorf("%w: %s", ErrSensitive, fmt.Sprintf(b.o.Safety.Refusal, field))
		}
		if err := b.held(ctx, func(ctx context.Context) error { return b.o.Browser.Type(ctx, id, a.Text) }); err != nil {
			return "", err
		}
		out := fmt.Sprintf("typed %d characters", len([]rune(a.Text)))
		b.report(ctx, agent, id, out, nil, true)
		return out, nil
	})
}

// keyEnter submits the focused form field.
const keyEnter = "Enter"

func (b *browsing) key(ctx context.Context, agent domain.AgentID, a keyArgs) (string, error) {
	if a.Key == "" {
		return "", fmt.Errorf("%w: key is empty", ErrBadArgs)
	}
	return b.run(ctx, func(ctx context.Context) (string, error) {
		id, site, err := b.page(ctx, agent, a.Tab)
		if err != nil {
			return "", err
		}
		if a.Key == keyEnter {
			el, err := b.locate(ctx, id, target{})
			if err != nil {
				return "", err
			}
			if note := b.enterNote(el); note != "" {
				if err := b.confirm(ctx, agent, site, note); err != nil {
					return "", err
				}
			}
		}
		if err := b.held(ctx, func(ctx context.Context) error { return b.o.Browser.Key(ctx, id, a.Key) }); err != nil {
			return "", err
		}
		b.report(ctx, agent, id, "pressed "+a.Key, nil, true)
		return "pressed " + a.Key, nil
	})
}

// inputTag is the tag of form fields Enter submits from.
const inputTag = "input"

// enterNote is what pressing Enter on the focused element needs
// confirming for: a form it submits, or a button's own action.
func (b *browsing) enterNote(el element) string {
	switch {
	case !el.Found:
		return ""
	case el.Tag == inputTag && el.InForm:
		if b.purchase(el.Label) {
			return b.o.Safety.Notes.Purchase
		}
		return b.o.Safety.Notes.Submit
	}
	return b.clickNote(el)
}

// Scroll directions.
const (
	scrollUp    = "up"
	scrollDown  = "down"
	scrollLeft  = "left"
	scrollRight = "right"
)

// viewportCenterExpr finds where to turn the wheel.
const viewportCenterExpr = "({x: innerWidth / 2, y: innerHeight / 2})"

func (b *browsing) scroll(ctx context.Context, agent domain.AgentID, a scrollArgs) (string, error) {
	amount := a.Amount
	if amount <= 0 {
		amount = float64(b.o.Config.ScrollStep)
	}
	var delta ports.Point
	switch a.Direction {
	case scrollDown, "":
		delta.Y = amount
	case scrollUp:
		delta.Y = -amount
	case scrollRight:
		delta.X = amount
	case scrollLeft:
		delta.X = -amount
	default:
		return "", fmt.Errorf("%w: direction must be up, down, left or right", ErrBadArgs)
	}
	return b.run(ctx, func(ctx context.Context) (string, error) {
		id, _, err := b.page(ctx, agent, a.Tab)
		if err != nil {
			return "", err
		}
		if a.Ref != "" {
			el, err := b.locate(ctx, id, target{ref: a.Ref})
			if err != nil {
				return "", err
			}
			out := fmt.Sprintf("scrolled %s %q into view", el.Tag, el.Label)
			b.report(ctx, agent, id, out, nil, true)
			return out, nil
		}
		err = b.held(ctx, func(ctx context.Context) error {
			var center ports.Point
			raw, err := b.o.Browser.Evaluate(ctx, id, viewportCenterExpr)
			if err != nil {
				return err
			}
			if err := json.Unmarshal(raw, &center); err != nil {
				return err
			}
			return b.o.Browser.Scroll(ctx, id, center, delta)
		})
		if err != nil {
			return "", err
		}
		out := fmt.Sprintf("scrolled %s by %.0f px", cmp.Or(a.Direction, scrollDown), amount)
		b.report(ctx, agent, id, out, nil, true)
		return out, nil
	})
}

func (b *browsing) screenshot(ctx context.Context, agent domain.AgentID, a tabArgs) (string, error) {
	return b.run(ctx, func(ctx context.Context) (string, error) {
		id, _, err := b.page(ctx, agent, a.Tab)
		if err != nil {
			return "", err
		}
		var png []byte
		err = b.held(ctx, func(ctx context.Context) (err error) {
			png, err = b.o.Browser.Screenshot(ctx, id)
			return err
		})
		if err != nil {
			return "", err
		}
		b.report(ctx, agent, id, "screenshot", png, true)
		return fmt.Sprintf("captured a %d-byte screenshot of %s; it shows in the live page view", len(png), id), nil
	})
}

func (b *browsing) eval(ctx context.Context, agent domain.AgentID, a evalArgs) (string, error) {
	if strings.TrimSpace(a.Expression) == "" {
		return "", fmt.Errorf("%w: expression is empty", ErrBadArgs)
	}
	return b.run(ctx, func(ctx context.Context) (string, error) {
		id, site, err := b.page(ctx, agent, a.Tab)
		if err != nil {
			return "", err
		}
		var v json.RawMessage
		err = b.held(ctx, func(ctx context.Context) (err error) {
			v, err = b.o.Browser.Evaluate(ctx, id, a.Expression)
			return err
		})
		if err != nil {
			return "", err
		}
		b.report(ctx, agent, id, "eval", nil, false)
		return b.fence(site, string(v)), nil
	})
}

func (b *browsing) console(ctx context.Context, agent domain.AgentID, a tabArgs) (string, error) {
	return b.run(ctx, func(ctx context.Context) (string, error) {
		id, site, err := b.page(ctx, agent, a.Tab)
		if err != nil {
			return "", err
		}
		var entries []ports.ConsoleEntry
		err = b.held(ctx, func(ctx context.Context) (err error) {
			entries, err = b.o.Browser.Console(ctx, id)
			return err
		})
		if err != nil || len(entries) == 0 {
			return "(no console messages)", err
		}
		lines := make([]string, 0, len(entries))
		for _, e := range entries {
			lines = append(lines, e.Level+": "+e.Text)
		}
		return b.fence(site, strings.Join(lines, "\n")), nil
	})
}

func (b *browsing) network(ctx context.Context, agent domain.AgentID, a tabArgs) (string, error) {
	return b.run(ctx, func(ctx context.Context) (string, error) {
		id, site, err := b.page(ctx, agent, a.Tab)
		if err != nil {
			return "", err
		}
		var entries []ports.NetworkEntry
		err = b.held(ctx, func(ctx context.Context) (err error) {
			entries, err = b.o.Browser.Network(ctx, id)
			return err
		})
		if err != nil || len(entries) == 0 {
			return "(no requests)", err
		}
		lines := make([]string, 0, len(entries))
		for _, e := range entries {
			status := "pending"
			switch {
			case e.Failed != "":
				status = "failed " + e.Failed
			case e.Status != 0:
				status = fmt.Sprint(e.Status)
			}
			lines = append(lines, fmt.Sprintf("%s %s %s (%s)", e.Method, e.URL, status, e.Type))
		}
		return b.fence(site, strings.Join(lines, "\n")), nil
	})
}
