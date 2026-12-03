// Package mock is a deterministic, scripted model provider. It drives the
// full UI (thinking, text, tool calls, usage) while the wandersim API is
// not wired, and serves tests that need a predictable model.
package mock

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"iter"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// Asset paths.
const (
	ModelsFile = "fixtures/models.json"
	ScenesFile = "fixtures/mock.json"
)

// Scene is one scripted reply, chosen when the last user message
// contains any of Match (case-insensitive). The scene with no Match is
// the fallback.
type Scene struct {
	Name      string         `json:"name"`
	Match     []string       `json:"match"`
	Thinking  string         `json:"thinking"`
	Text      string         `json:"text"`
	ToolCalls []ScriptedCall `json:"tool_calls"`
	After     string         `json:"after_tools"`
}

// Note is something the model says at the start of its first reply when
// the system prompt contains When, as a real model would act on a
// runtime notice.
type Note struct {
	When string `json:"when"`
	Text string `json:"text"`
}

// ScriptedCall is a tool call a scene makes.
type ScriptedCall struct {
	Name domain.ToolName `json:"name"`
	Args json.RawMessage `json:"args"`
}

// Options configures the provider.
type Options struct {
	Models     []domain.Model
	Scenes     []Scene
	Notes      []Note
	TokenDelay time.Duration
	IDs        ports.IDSource
}

// Provider implements ports.Provider from a script.
type Provider struct {
	opts     Options
	fallback Scene
}

var _ ports.Provider = (*Provider)(nil)

// Load reads the catalogue and scenes from fsys.
func Load(fsys fs.FS) ([]domain.Model, []Scene, error) {
	var models struct {
		Models []domain.Model `json:"models"`
	}
	if err := readJSON(fsys, ModelsFile, &models); err != nil {
		return nil, nil, err
	}
	var scenes struct {
		Scenes []Scene `json:"scenes"`
	}
	if err := readJSON(fsys, ScenesFile, &scenes); err != nil {
		return nil, nil, err
	}
	return models.Models, scenes.Scenes, nil
}

// LoadNotes reads the notes from the scenes file.
func LoadNotes(fsys fs.FS) ([]Note, error) {
	var notes struct {
		Notes []Note `json:"notes"`
	}
	if err := readJSON(fsys, ScenesFile, &notes); err != nil {
		return nil, err
	}
	return notes.Notes, nil
}

func readJSON(fsys fs.FS, name string, v any) error {
	raw, err := fs.ReadFile(fsys, name)
	if err != nil {
		return fmt.Errorf("mock: %w", err)
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("mock: %s: %w", name, err)
	}
	return nil
}

// Script errors returned by [New].
var (
	ErrNoFallback  = errors.New("mock: no fallback scene (one scene must have no match words)")
	ErrNoIDs       = errors.New("mock: an ID source is required")
	ErrEmptyScene  = errors.New("mock: scene has neither text nor tool calls")
	ErrNoAfterText = errors.New("mock: scene with tool calls has no after_tools text")
)

// New validates the script and returns a provider.
func New(opts Options) (*Provider, error) {
	if opts.IDs == nil {
		return nil, ErrNoIDs
	}
	for _, s := range opts.Scenes {
		switch {
		case s.Text == "" && len(s.ToolCalls) == 0:
			return nil, fmt.Errorf("%w: %q", ErrEmptyScene, s.Name)
		case len(s.ToolCalls) > 0 && s.After == "":
			return nil, fmt.Errorf("%w: %q", ErrNoAfterText, s.Name)
		}
	}
	i := slices.IndexFunc(opts.Scenes, func(s Scene) bool { return len(s.Match) == 0 })
	if i < 0 {
		return nil, ErrNoFallback
	}
	return &Provider{opts: opts, fallback: opts.Scenes[i]}, nil
}

// Models returns the catalogue.
func (p *Provider) Models(context.Context) ([]domain.Model, error) {
	return slices.Clone(p.opts.Models), nil
}

// Stream plays the scene that matches the conversation.
func (p *Provider) Stream(ctx context.Context, req domain.Request) iter.Seq2[domain.Chunk, error] {
	return func(yield func(domain.Chunk, error) bool) {
		scene := p.pick(req.Messages)
		afterTools := len(req.Messages) > 0 && req.Messages[len(req.Messages)-1].Role == domain.RoleTool
		play := player{ctx: ctx, delay: p.opts.TokenDelay, yield: yield}
		usage := domain.Usage{InputTokens: inputTokens(req)}

		if !afterTools && req.Effort > domain.EffortLow && scene.Thinking != "" {
			if !play.tokens(scene.Thinking, func(s string) domain.Chunk { return domain.ThinkingDelta{Text: s} }) {
				return
			}
			usage.ThinkingTokens = domain.EstimateTokens(scene.Thinking)
		}
		text, stop := scene.Text, domain.StopEnd
		switch {
		case afterTools:
			text = scene.After
		case len(scene.ToolCalls) > 0:
			text = ""
			stop = domain.StopToolUse
		}
		if note := p.note(req); note != "" {
			text = strings.TrimSpace(note + "\n\n" + text)
		}
		if text != "" {
			if !play.tokens(text, func(s string) domain.Chunk { return domain.TextDelta{Text: s} }) {
				return
			}
			usage.OutputTokens = domain.EstimateTokens(text)
		}
		if stop == domain.StopToolUse {
			for _, c := range scene.ToolCalls {
				call := domain.ToolCall{ID: domain.NewID[domain.ToolCallID](p.opts.IDs.NewID()), Name: c.Name, Args: c.Args}
				if !yield(domain.ToolCallChunk{Call: call}, nil) {
					return
				}
				usage.OutputTokens += domain.EstimateTokens(string(c.Args))
			}
		}
		if yield(domain.UsageChunk{Usage: usage}, nil) {
			yield(domain.DoneChunk{Reason: stop}, nil)
		}
	}
}

// note is what the first reply opens with: the text of every note whose
// trigger is in the system prompt. Later replies say nothing extra.
func (p *Provider) note(req domain.Request) string {
	if slices.ContainsFunc(req.Messages, func(m domain.Message) bool { return m.Role == domain.RoleAssistant }) {
		return ""
	}
	var out []string
	for _, n := range p.opts.Notes {
		if n.When != "" && strings.Contains(req.System, n.When) {
			out = append(out, n.Text)
		}
	}
	return strings.Join(out, "\n\n")
}

// pick returns the scene for the last user message.
func (p *Provider) pick(msgs []domain.Message) Scene {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role != domain.RoleUser {
			continue
		}
		words := strings.FieldsFunc(strings.ToLower(msgs[i].Text), func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r)
		})
		for _, s := range p.opts.Scenes {
			for _, w := range s.Match {
				if slices.Contains(words, w) {
					return s
				}
			}
		}
		break
	}
	return p.fallback
}

func inputTokens(req domain.Request) int64 { return req.Footprint().Total() }

// player paces tokens and stops on cancellation.
type player struct {
	ctx   context.Context
	delay time.Duration
	yield func(domain.Chunk, error) bool
}

func (pl player) tokens(text string, wrap func(string) domain.Chunk) bool {
	for tok := range Tokens(text) {
		if pl.delay > 0 {
			t := time.NewTimer(pl.delay)
			select {
			case <-pl.ctx.Done():
				t.Stop()
				pl.yield(nil, pl.ctx.Err())
				return false
			case <-t.C:
			}
		} else if err := pl.ctx.Err(); err != nil {
			pl.yield(nil, err)
			return false
		}
		if !pl.yield(wrap(tok), nil) {
			return false
		}
	}
	return true
}

// Tokens splits text into word-sized pieces, each word carrying its
// leading whitespace, the way model tokenizers stream it.
func Tokens(text string) iter.Seq[string] {
	return func(yield func(string) bool) {
		start := 0
		inWord := false
		for i, r := range text {
			space := unicode.IsSpace(r)
			if inWord && space {
				if !yield(text[start:i]) {
					return
				}
				start = i
			}
			inWord = !space
		}
		if start < len(text) {
			yield(text[start:])
		}
	}
}
