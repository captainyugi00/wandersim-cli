package commands

import (
	"context"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// PromptsName is the /prompts command's name.
const PromptsName Name = "prompts"

// PromptHost is the prompt library and which prompt each model runs with.
type PromptHost interface {
	// Reload rereads the library from disk.
	Reload(ctx context.Context) error
	Prompts() []domain.Prompt
	Find(name domain.PromptName) (domain.Prompt, bool)
	// For is the prompt a model runs with: its own or the default.
	For(model domain.ModelID) (domain.Prompt, bool)
	Assigned(model domain.ModelID) domain.PromptName
	Default() domain.PromptName
	// Assign gives a model a prompt; empty takes it away.
	Assign(model domain.ModelID, name domain.PromptName) error
	// SetDefault sets the default prompt; empty clears it.
	SetDefault(name domain.PromptName) error
	Create(ctx context.Context, name domain.PromptName, body string) (domain.Prompt, error)
	Delete(ctx context.Context, name domain.PromptName) error
	// Dismiss turns off the missing-prompt warning for a model.
	Dismiss(model domain.ModelID) error
	// Model is the current model.
	Model() domain.Model
}

// PromptBrowser sizes /prompts' view.
type PromptBrowser struct {
	// Rows caps the listed prompts.
	Rows int
	// Preview caps the lines of prompt text shown.
	Preview int
	// Where names the library directories, for the legend.
	Where string
}

// Prompts browses the prompt library and assigns prompts to models. With
// an action it creates, edits or deletes a prompt, assigns one to the
// current model, or sets the default. New and edit open the prompt in
// the user's editor.
func Prompts(host PromptHost, b PromptBrowser) Command {
	return Func{N: PromptsName, F: func(ctx context.Context, spec Spec, inv Invocation) Outcome {
		if err := host.Reload(ctx); err != nil {
			return failed(err)
		}
		action, name := inv.Arg(spec, "action"), domain.PromptName(strings.TrimSpace(inv.Arg(spec, "name")))
		switch action {
		case "":
			v := &promptsView{host: host, spec: spec, browse: b}
			v.refilter()
			return Open{View: v}
		case "assign":
			return assignPrompt(host, spec, name)
		case "dismiss":
			model := host.Model().ID
			if err := host.Dismiss(model); err != nil {
				return failed(err)
			}
			return Notice{Text: spec.Msg("dismissed", model), Tone: kit.ToneMuted}
		case "default":
			if err := host.SetDefault(name); err != nil {
				return failed(err)
			}
			if name == "" {
				return Notice{Text: spec.Msg("default_cleared"), Tone: kit.ToneMuted}
			}
			return Notice{Text: spec.Msg("default_set", name), Tone: kit.ToneSuccess}
		}
		if name == "" {
			return Notice{Text: spec.Msg("need_name", action), Tone: kit.ToneDanger}
		}
		switch action {
		case "new":
			p, err := host.Create(ctx, name, spec.Msg("template"))
			if err != nil {
				return failed(err)
			}
			return editPrompt(host, spec, p)
		case "edit":
			p, ok := host.Find(name)
			if !ok {
				return Notice{Text: spec.Msg("unknown", name), Tone: kit.ToneDanger}
			}
			return editPrompt(host, spec, p)
		}
		if err := host.Delete(ctx, name); err != nil {
			return failed(err)
		}
		return Notice{Text: spec.Msg("deleted", name), Tone: kit.ToneMuted}
	}}
}

// failed words an error as a notice.
func failed(err error) Outcome { return Notice{Text: err.Error(), Tone: kit.ToneDanger} }

// editPrompt opens p in the editor and rereads the library afterwards.
func editPrompt(host PromptHost, spec Spec, p domain.Prompt) Outcome {
	return Edit{Path: p.Path, Then: func(ctx context.Context, err error) Outcome {
		if err != nil {
			return failed(err)
		}
		if err := host.Reload(ctx); err != nil {
			return failed(err)
		}
		return Notice{Text: spec.Msg("saved", p.Name, p.Name), Tone: kit.ToneSuccess}
	}}
}

// assignPrompt gives the current model name, or takes its prompt away.
func assignPrompt(host PromptHost, spec Spec, name domain.PromptName) Notice {
	model := host.Model().ID
	if err := host.Assign(model, name); err != nil {
		return Notice{Text: err.Error(), Tone: kit.ToneDanger}
	}
	if name == "" {
		return Notice{Text: spec.Msg("cleared", model), Tone: kit.ToneMuted}
	}
	return Notice{Text: spec.Msg("set", model, name), Tone: kit.ToneSuccess}
}

type promptsView struct {
	host   PromptHost
	spec   Spec
	browse PromptBrowser
	list   list
	shown  []domain.Prompt
	status Notice
}

func (v *promptsView) refilter() {
	v.shown = v.shown[:0]
	for _, p := range v.host.Prompts() {
		if _, ok := Match(v.list.filter, string(p.Name)); ok {
			v.shown = append(v.shown, p)
		}
	}
	v.list.n, v.list.rows = len(v.shown), v.browse.Rows
	v.list.sel = min(v.list.sel, max(0, len(v.shown)-1))
}

func (v *promptsView) Type(text string) {
	v.list.typed(text)
	v.refilter()
}

func (v *promptsView) Nav(_ context.Context, n Nav) (Outcome, bool) {
	switch n {
	case NavCancel:
		return None{}, true
	case NavSelect:
		if len(v.shown) == 0 {
			break
		}
		name := v.shown[v.list.sel].Name
		if v.host.Assigned(v.host.Model().ID) == name {
			name = ""
		}
		v.status = assignPrompt(v.host, v.spec, name)
	case NavErase:
		v.list.erase()
		v.refilter()
	case NavUp, NavDown:
		v.list.move(n)
		v.status = Notice{}
	}
	return nil, false
}

func (v *promptsView) Lines(k *kit.Kit, width int) []string {
	out := []string{panelHead(k, v.spec, width), k.Truncate("  "+v.current(k), width)}
	switch {
	case len(v.host.Prompts()) == 0:
		out = append(out, k.Paint(kit.ToneMuted, "  "+v.spec.Msg("empty")))
	case len(v.shown) == 0:
		out = append(out, k.Paint(kit.ToneMuted, "  "+v.spec.Msg("no_match", v.list.filter)))
	}
	model := v.host.Model().ID
	own, def := v.host.Assigned(model), v.host.Default()
	nameWidth := 0
	for _, p := range v.shown {
		nameWidth = max(nameWidth, kit.Width(string(p.Name)))
	}
	first, last := v.list.window()
	for i := first; i < last; i++ {
		p := v.shown[i]
		mark := " "
		if p.Name == own {
			mark = k.Glyphs().Check
		}
		cells := []string{mark, pad(string(p.Name), nameWidth), pad(p.Scope.String(), scopeWidth)}
		if p.Name == def {
			cells = append(cells, v.spec.Msg("default"), k.Glyphs().Separator)
		}
		cells = append(cells, p.Description)
		out = append(out, k.Truncate(k.Row(strings.Join(cells, " "), i == v.list.sel, width), width))
	}
	if len(v.shown) > 0 {
		out = append(out, v.preview(k, v.shown[v.list.sel], width)...)
	}
	foot := k.Paint(kit.ToneMuted, "  "+v.spec.Msg("legend", v.browse.Where))
	if v.status.Text != "" {
		foot = k.Paint(v.status.Tone, "  "+v.status.Text)
	}
	return append(out, k.Truncate(foot, width))
}

// current says which prompt the current model runs with.
func (v *promptsView) current(k *kit.Kit) string {
	model := v.host.Model().ID
	p, ok := v.host.For(model)
	switch {
	case !ok:
		return k.Paint(kit.ToneDanger, v.spec.Msg("model_none", model))
	case v.host.Assigned(model) == "":
		return k.Paint(kit.ToneMuted, v.spec.Msg("model_default", model, p.Name))
	}
	return k.Paint(kit.ToneMuted, v.spec.Msg("model", model, p.Name))
}

// preview shows the first lines of p's text under a rule.
func (v *promptsView) preview(k *kit.Kit, p domain.Prompt, width int) []string {
	out := []string{"  " + k.Rule(max(0, width-2))}
	lines := splitLines(p.Body)
	for i, l := range lines {
		if i == v.browse.Preview {
			out = append(out, k.Paint(kit.ToneDim, "  "+k.Glyphs().Ellipsis))
			break
		}
		out = append(out, k.Truncate(k.Paint(kit.ToneDim, "  "+l), width))
	}
	return out
}

// scopeWidth fits the longest scope name, "project".
const scopeWidth = 7
