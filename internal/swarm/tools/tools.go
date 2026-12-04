// Package tools is the agents' coding toolset: reading, searching and
// changing files in the workspace and running shell commands. Each tool
// is a typed implementation; its description, JSON schema and effect
// come from the catalogue in internal/assets/data/tools.json. Every file
// access goes through mw/fsbroker, so it is confined to the workspace,
// rationed and recorded.
package tools

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"slices"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/registry"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/chat"
)

// CatalogueFile is the catalogue, relative to the asset root.
const CatalogueFile = "tools.json"

// Errors.
var (
	ErrNoEntry   = errors.New("tools: no catalogue entry")
	ErrNoImpl    = errors.New("tools: catalogue entry without an implementation")
	ErrBadArgs   = errors.New("invalid arguments")
	ErrUnknown   = errors.New("unknown tool")
	ErrOutside   = errors.New("path is outside the workspace")
	ErrBinary    = errors.New("file is not text")
	ErrNotFound  = errors.New("old text not found")
	ErrAmbiguous = errors.New("old text is not unique")
)

// Entry is a tool's catalogue entry.
type Entry struct {
	Effect      domain.ToolEffect `json:"effect"`
	Description string            `json:"description"`
	Schema      json.RawMessage   `json:"schema"`
	// PerSite tools are asked about per site, not per tool.
	PerSite bool `json:"per_site"`
}

// Catalogue maps tool names to their entries.
type Catalogue map[domain.ToolName]Entry

// LoadCatalogue reads the catalogue from the assets.
func LoadCatalogue(fsys fs.FS) (Catalogue, error) {
	raw, err := fs.ReadFile(fsys, CatalogueFile)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var c Catalogue
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("tools: %s: %w", CatalogueFile, err)
	}
	for name, e := range c {
		if e.Description == "" || len(e.Schema) == 0 {
			return nil, fmt.Errorf("tools: %s: %q needs a description and a schema", CatalogueFile, name)
		}
	}
	return c, nil
}

// Call is one invocation of a tool.
type Call struct {
	// ID is the model's ID for the call.
	ID domain.ToolCallID
	// Session is empty when the set was bound with For.
	Session domain.SessionID
	Agent   domain.AgentID
	Args    json.RawMessage
}

// Tool is one implementation. Run returns the text the model sees; an
// error is shown to the model as a failed call, with any text before it.
type Tool interface {
	Name() domain.ToolName
	Run(ctx context.Context, c Call) (string, error)
}

// Set is the registered toolset.
type Set struct {
	reg   *registry.Registry[domain.ToolName, Tool]
	specs []domain.ToolSpec
}

// NewSet pairs implementations with catalogue entries. Every tool needs
// an entry and every entry a tool.
func NewSet(cat Catalogue, impls ...Tool) (*Set, error) {
	s := &Set{reg: registry.New[domain.ToolName, Tool]("tool")}
	for _, t := range impls {
		e, ok := cat[t.Name()]
		if !ok {
			return nil, fmt.Errorf("%w: %q", ErrNoEntry, t.Name())
		}
		if err := s.reg.Register(t.Name(), t); err != nil {
			return nil, err
		}
		desc := e.Description
		if d, ok := t.(describer); ok {
			desc = d.describe(desc)
		}
		s.specs = append(s.specs, domain.ToolSpec{Name: t.Name(), Description: desc, Schema: e.Schema, Effect: e.Effect, PerSite: e.PerSite})
	}
	for name := range cat {
		if !s.reg.Has(name) {
			return nil, fmt.Errorf("%w: %q", ErrNoImpl, name)
		}
	}
	slices.SortFunc(s.specs, func(a, b domain.ToolSpec) int { return cmp.Compare(a.Name, b.Name) })
	return s, nil
}

// For returns the set as one agent's chat.Tools.
func (s *Set) For(agent domain.AgentID) chat.Tools { return s.In("", agent) }

// In returns the set as the chat.Tools of agent in session.
func (s *Set) In(session domain.SessionID, agent domain.AgentID) chat.Tools {
	return agentTools{set: s, session: session, agent: agent}
}

// Consenting is In with the session's consent, which the browser tools
// ask before acting on a site or doing something sensitive. Without it
// they refuse to act.
func (s *Set) Consenting(session domain.SessionID, agent domain.AgentID, c Consent) chat.Tools {
	return agentTools{set: s, session: session, agent: agent, consent: c}
}

// Consent puts browser questions to the user; permission.Gate
// implements it. Each returns nil when the action may go ahead.
type Consent interface {
	// Site settles whether the agent may act on a site, asking the
	// first time unless a rule or an earlier answer decides.
	Site(ctx context.Context, agent domain.AgentID, call domain.ToolCall, site string) error
	// Confirm asks before a sensitive action, every time.
	Confirm(ctx context.Context, agent domain.AgentID, call domain.ToolCall, site, note string) error
}

type consentKey struct{}

// consentCall is the consent a call runs under, with the call itself
// for the question card.
type consentCall struct {
	c    Consent
	call domain.ToolCall
}

func withConsent(ctx context.Context, c Consent, call domain.ToolCall) context.Context {
	return context.WithValue(ctx, consentKey{}, consentCall{c: c, call: call})
}

func consentFrom(ctx context.Context) (consentCall, bool) {
	cc, ok := ctx.Value(consentKey{}).(consentCall)
	return cc, ok
}

type agentTools struct {
	set     *Set
	session domain.SessionID
	agent   domain.AgentID
	consent Consent
}

func (a agentTools) Specs() []domain.ToolSpec { return a.set.specs }

func (a agentTools) Run(ctx context.Context, call domain.ToolCall) domain.ToolResult {
	res := domain.ToolResult{CallID: call.ID}
	t, ok := a.set.reg.Get(call.Name)
	if !ok {
		res.Content, res.IsError = fmt.Sprintf("%v: %s", ErrUnknown, call.Name), true
		return res
	}
	if a.consent != nil {
		ctx = withConsent(ctx, a.consent, call)
	}
	c := Call{ID: call.ID, Session: a.session, Agent: a.agent, Args: call.Args}
	var out string
	var err error
	if o, ok := t.(outputTool); ok {
		out, res.Output, err = o.RunOutput(ctx, c)
	} else {
		out, err = t.Run(ctx, c)
	}
	res.Content = out
	if err != nil {
		res.IsError = true
		if out != "" {
			res.Content += "\n"
		}
		res.Content += err.Error()
	}
	return res
}

// decode reads strict arguments into v.
func decode(raw json.RawMessage, v any) error {
	if len(raw) == 0 {
		raw = json.RawMessage("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%w: %v", ErrBadArgs, err) //nolint:errorlint // the decode error is detail for the model
	}
	return nil
}

// tool adapts a typed function to Tool.
type tool[A any] struct {
	name domain.ToolName
	run  func(ctx context.Context, agent domain.AgentID, args A) (string, error)
}

func (t tool[A]) Name() domain.ToolName { return t.name }

func (t tool[A]) Run(ctx context.Context, c Call) (string, error) {
	return decoded(c, func(a A) (string, error) { return t.run(ctx, c.Agent, a) })
}

// callTool adapts a typed function that needs the whole call (its
// session as well as its agent) to Tool.
type callTool[A any] struct {
	name domain.ToolName
	run  func(ctx context.Context, c Call, args A) (string, error)
}

func (t callTool[A]) Name() domain.ToolName { return t.name }

func (t callTool[A]) Run(ctx context.Context, c Call) (string, error) {
	return decoded(c, func(a A) (string, error) { return t.run(ctx, c, a) })
}

// describer is a tool whose description depends on where it runs: its
// catalogue description is a format that describe fills.
type describer interface {
	describe(catalogue string) string
}

// outputTool is a tool that runs commands: its result also describes
// the command's output (domain.CommandOutput), for views.
type outputTool interface {
	RunOutput(ctx context.Context, c Call) (string, *domain.CommandOutput, error)
}

// decoded decodes c's arguments and passes them to fn.
func decoded[A any](c Call, fn func(A) (string, error)) (string, error) {
	var args A
	if err := decode(c.Args, &args); err != nil {
		return "", err
	}
	return fn(args)
}
