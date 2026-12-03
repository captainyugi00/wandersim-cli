package permission

import (
	"slices"
	"sync"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/enum"
)

// Rule is what the user decided for one tool, ahead of any call.
type Rule uint8

// Rules for a tool.
const (
	// RuleDefault leaves the tool to its effect: asked about when the
	// effect is in permissions.ask, allowed otherwise.
	RuleDefault Rule = iota
	RuleAllow
	RuleDeny
)

var ruleNames = enum.New[Rule]("permission rule", "default", "allow", "deny")

func (r Rule) String() string                { return ruleNames.Name(r) }
func (r *Rule) UnmarshalText(b []byte) error { return ruleNames.Unmarshal(r, b) }

// Rules returns every rule, in order.
func Rules() []Rule { return ruleNames.All() }

// RuleSet holds the allow and deny rules every session's gate reads, so
// a change applies at once, in every session.
type RuleSet struct {
	mu sync.RWMutex
	p  config.Permissions
}

// NewRuleSet starts from the configured rules.
func NewRuleSet(p config.Permissions) *RuleSet {
	return &RuleSet{p: config.Permissions{
		Ask: slices.Clone(p.Ask), Allow: slices.Clone(p.Allow), Deny: slices.Clone(p.Deny),
	}}
}

// Permissions returns a copy of the current rules.
func (s *RuleSet) Permissions() config.Permissions {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return config.Permissions{Ask: slices.Clone(s.p.Ask), Allow: slices.Clone(s.p.Allow), Deny: slices.Clone(s.p.Deny)}
}

// Rule returns the rule for one tool.
func (s *RuleSet) Rule(name domain.ToolName) Rule {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return ruleOf(s.p, name)
}

// Asks reports whether calls with effect e are asked about by default.
func (s *RuleSet) Asks(e domain.ToolEffect) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.Contains(s.p.Ask, e)
}

// Set changes the rule for one tool and returns the rules as they now
// are, to be stored.
func (s *RuleSet) Set(name domain.ToolName, r Rule) config.Permissions {
	s.mu.Lock()
	s.p.Allow = slices.DeleteFunc(s.p.Allow, func(n domain.ToolName) bool { return n == name })
	s.p.Deny = slices.DeleteFunc(s.p.Deny, func(n domain.ToolName) bool { return n == name })
	switch r {
	case RuleAllow:
		s.p.Allow = append(s.p.Allow, name)
	case RuleDeny:
		s.p.Deny = append(s.p.Deny, name)
	case RuleDefault:
	}
	s.mu.Unlock()
	return s.Permissions()
}

func ruleOf(p config.Permissions, name domain.ToolName) Rule {
	switch {
	case slices.Contains(p.Deny, name):
		return RuleDeny
	case slices.Contains(p.Allow, name):
		return RuleAllow
	}
	return RuleDefault
}
