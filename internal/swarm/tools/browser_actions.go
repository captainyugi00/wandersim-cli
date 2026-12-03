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
			t, err := b.o.Browser.NewTab(ctx, a.URL)
			if err != nil {
				return "", err
			}
			b.use(agent, t.ID)
			return describe(t), nil
		case tabsClose:
			id, err := b.tab(agent, a.Tab)
			if err != nil {
				return "", err
			}
			if err := b.o.Browser.CloseTab(ctx, id); err != nil {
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
	tabs, err := b.o.Browser.Tabs(ctx)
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

func (b *browsing) navigate(ctx context.Context, agent domain.AgentID, a navigateArgs) (string, error) {
	if strings.TrimSpace(a.URL) == "" {
		return "", fmt.Errorf("%w: url is empty", ErrBadArgs)
	}
	return b.run(ctx, func(ctx context.Context) (string, error) {
		id, err := b.tab(agent, a.Tab)
		if a.NewTab || err != nil {
			t, err := b.o.Browser.NewTab(ctx, a.URL)
			if t.ID != "" {
				b.use(agent, t.ID)
			}
			return describe(t), err
		}
		t, err := b.o.Browser.Navigate(ctx, id, a.URL)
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
		id, err := b.tab(agent, a.Tab)
		if err != nil {
			return "", err
		}
		var page pageRead
		args := map[string]any{
			argAttr: refAttr, "filter": filter, "maxNodes": b.o.Config.ReadMaxNodes,
			"maxText": b.o.Config.ReadMaxText, "maxDepth": b.o.Config.ReadMaxDepth,
		}
		if err := b.script(ctx, id, b.o.Scripts.ReadPage, args, &page); err != nil {
			return "", err
		}
		var sb strings.Builder
		fmt.Fprintf(&sb, "%s\n%s\n\n", page.Title, page.URL)
		sb.WriteString(strings.Join(page.Lines, "\n"))
		if page.Truncated {
			fmt.Fprintf(&sb, "\n(page cut at %d nodes; use browser_find to look for something specific)", b.o.Config.ReadMaxNodes)
		}
		return sb.String(), nil
	})
}

func (b *browsing) find(ctx context.Context, agent domain.AgentID, a findArgs) (string, error) {
	if strings.TrimSpace(a.Query) == "" {
		return "", fmt.Errorf("%w: query is empty", ErrBadArgs)
	}
	return b.run(ctx, func(ctx context.Context) (string, error) {
		id, err := b.tab(agent, a.Tab)
		if err != nil {
			return "", err
		}
		var res struct {
			Matches []string `json:"matches"`
			Total   int      `json:"total"`
		}
		args := map[string]any{argAttr: refAttr, "query": a.Query, "max": b.o.Config.FindMaxMatches, "maxText": b.o.Config.ReadMaxText}
		if err := b.script(ctx, id, b.o.Scripts.Find, args, &res); err != nil {
			return "", err
		}
		if len(res.Matches) == 0 {
			return "no matches", nil
		}
		out := strings.Join(res.Matches, "\n")
		if res.Total > len(res.Matches) {
			out += fmt.Sprintf("\n(%d of %d matches)", len(res.Matches), res.Total)
		}
		return out, nil
	})
}

// element is what the locate script reports about a ref.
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
	Download     bool    `json:"download"`
	Href         string  `json:"href"`
}

// locate scrolls a ref into view (focusing it if asked) and reports it.
func (b *browsing) locate(ctx context.Context, id domain.TabID, ref string, focus bool) (element, error) {
	var el element
	if err := b.script(ctx, id, b.o.Scripts.Locate, map[string]any{argAttr: refAttr, "ref": ref, "focus": focus}, &el); err != nil {
		return el, err
	}
	if !el.Found {
		return el, fmt.Errorf("%w: %s", ErrNoRef, ref)
	}
	return el, nil
}

func (b *browsing) click(ctx context.Context, agent domain.AgentID, a pointArgs) (string, error) {
	if a.Ref == "" && (a.X == nil || a.Y == nil) {
		return "", fmt.Errorf("%w: %w", ErrBadArgs, ErrNoTarget)
	}
	return b.run(ctx, func(ctx context.Context) (string, error) {
		id, err := b.tab(agent, a.Tab)
		if err != nil {
			return "", err
		}
		var p ports.Point
		what := ""
		if a.Ref != "" {
			el, err := b.locate(ctx, id, a.Ref, false)
			if err != nil {
				return "", err
			}
			p, what = ports.Point{X: el.X, Y: el.Y}, fmt.Sprintf(" %s %q", el.Tag, el.Label)
		} else {
			p = ports.Point{X: *a.X, Y: *a.Y}
		}
		if err := b.o.Browser.Click(ctx, id, p); err != nil {
			return "", err
		}
		return fmt.Sprintf("clicked%s at (%.0f, %.0f)", what, p.X, p.Y), nil
	})
}

func (b *browsing) typeText(ctx context.Context, agent domain.AgentID, a typeArgs) (string, error) {
	return b.run(ctx, func(ctx context.Context) (string, error) {
		id, err := b.tab(agent, a.Tab)
		if err != nil {
			return "", err
		}
		if a.Ref != "" {
			if _, err := b.locate(ctx, id, a.Ref, true); err != nil {
				return "", err
			}
		}
		if err := b.o.Browser.Type(ctx, id, a.Text); err != nil {
			return "", err
		}
		return fmt.Sprintf("typed %d characters", len([]rune(a.Text))), nil
	})
}

func (b *browsing) key(ctx context.Context, agent domain.AgentID, a keyArgs) (string, error) {
	if a.Key == "" {
		return "", fmt.Errorf("%w: key is empty", ErrBadArgs)
	}
	return b.run(ctx, func(ctx context.Context) (string, error) {
		id, err := b.tab(agent, a.Tab)
		if err != nil {
			return "", err
		}
		if err := b.o.Browser.Key(ctx, id, a.Key); err != nil {
			return "", err
		}
		return "pressed " + a.Key, nil
	})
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
	return b.run(ctx, func(ctx context.Context) (string, error) {
		id, err := b.tab(agent, a.Tab)
		if err != nil {
			return "", err
		}
		if a.Ref != "" {
			el, err := b.locate(ctx, id, a.Ref, false)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("scrolled %s %q into view", el.Tag, el.Label), nil
		}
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
		var center ports.Point
		raw, err := b.o.Browser.Evaluate(ctx, id, viewportCenterExpr)
		if err != nil {
			return "", err
		}
		if err := json.Unmarshal(raw, &center); err != nil {
			return "", err
		}
		if err := b.o.Browser.Scroll(ctx, id, center, delta); err != nil {
			return "", err
		}
		return fmt.Sprintf("scrolled %s by %.0f px", cmp.Or(a.Direction, scrollDown), amount), nil
	})
}

func (b *browsing) screenshot(ctx context.Context, agent domain.AgentID, a tabArgs) (string, error) {
	return b.run(ctx, func(ctx context.Context) (string, error) {
		id, err := b.tab(agent, a.Tab)
		if err != nil {
			return "", err
		}
		png, err := b.o.Browser.Screenshot(ctx, id)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("captured a %d-byte screenshot of %s; it shows in the live page view", len(png), id), nil
	})
}

func (b *browsing) eval(ctx context.Context, agent domain.AgentID, a evalArgs) (string, error) {
	if strings.TrimSpace(a.Expression) == "" {
		return "", fmt.Errorf("%w: expression is empty", ErrBadArgs)
	}
	return b.run(ctx, func(ctx context.Context) (string, error) {
		id, err := b.tab(agent, a.Tab)
		if err != nil {
			return "", err
		}
		v, err := b.o.Browser.Evaluate(ctx, id, a.Expression)
		return string(v), err
	})
}

func (b *browsing) console(ctx context.Context, agent domain.AgentID, a tabArgs) (string, error) {
	return b.run(ctx, func(ctx context.Context) (string, error) {
		id, err := b.tab(agent, a.Tab)
		if err != nil {
			return "", err
		}
		entries, err := b.o.Browser.Console(ctx, id)
		if err != nil || len(entries) == 0 {
			return "(no console messages)", err
		}
		lines := make([]string, 0, len(entries))
		for _, e := range entries {
			lines = append(lines, e.Level+": "+e.Text)
		}
		return strings.Join(lines, "\n"), nil
	})
}

func (b *browsing) network(ctx context.Context, agent domain.AgentID, a tabArgs) (string, error) {
	return b.run(ctx, func(ctx context.Context) (string, error) {
		id, err := b.tab(agent, a.Tab)
		if err != nil {
			return "", err
		}
		entries, err := b.o.Browser.Network(ctx, id)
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
		return strings.Join(lines, "\n"), nil
	})
}
