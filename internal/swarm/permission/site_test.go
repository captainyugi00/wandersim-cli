package permission

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

func TestPerSiteToolsSkipTheToolQuestion(t *testing.T) {
	a := &answers{d: domain.Deny}
	p := rules
	p.Ask = append(slices.Clone(p.Ask), domain.EffectNet)
	g := NewGate(NewRuleSet(p), a, nil, clock{}, "s")
	r := req("browser_click", domain.EffectNet)
	r.PerSite = true
	if d, _ := g.Decide(context.Background(), r); d != domain.AllowOnce || a.n != 0 {
		t.Fatalf("per-site tools ask when they act, not here: %v, %d questions", d, a.n)
	}
	p.Deny = append(slices.Clone(p.Deny), "browser_click")
	g = NewGate(NewRuleSet(p), a, nil, clock{}, "s")
	if d, _ := g.Decide(context.Background(), r); d != domain.Deny {
		t.Fatal("a deny rule still applies")
	}
}

func TestSite(t *testing.T) {
	p := rules
	p.AllowSites = []string{"example.com"}
	p.DenySites = []string{"bad.example.com", "evil.test"}
	call := domain.ToolCall{ID: "c", Name: "browser_navigate"}
	tests := []struct {
		site   string
		answer domain.Decision
		want   error
		asked  bool
	}{
		{"example.com", domain.Deny, nil, false},
		{"docs.example.com", domain.Deny, nil, false},
		{"bad.example.com", domain.AllowOnce, ErrSiteDenied, false},
		{"www.evil.test", domain.AllowOnce, ErrSiteDenied, false},
		{"notexample.com", domain.AllowOnce, nil, true},
		{"other.org", domain.Deny, ErrDenied, true},
	}
	for _, tt := range tests {
		t.Run(tt.site, func(t *testing.T) {
			a, ev := &answers{d: tt.answer}, &events{}
			g := NewGate(NewRuleSet(p), a, ev, clock{}, "s")
			err := g.Site(context.Background(), "main", call, tt.site)
			if (tt.want == nil && err != nil) || (tt.want != nil && !errors.Is(err, tt.want)) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			if (a.n == 1) != tt.asked || len(ev.got) != 1 {
				t.Fatalf("asked %d times, %d events", a.n, len(ev.got))
			}
		})
	}
}

func TestSiteAlwaysGrantsTheSiteOnly(t *testing.T) {
	a := &answers{d: domain.AllowAlways}
	g := NewGate(NewRuleSet(rules), a, nil, clock{}, "s")
	call := domain.ToolCall{Name: "browser_click"}
	for range 3 {
		if err := g.Site(context.Background(), "main", call, "shop.test"); err != nil {
			t.Fatal(err)
		}
	}
	if a.n != 1 || !g.SiteGranted("shop.test") || g.Granted("browser_click") {
		t.Fatalf("asked %d times; the grant is for the site, not the tool", a.n)
	}
	if err := g.Site(context.Background(), "main", call, "other.test"); err != nil || a.n != 2 {
		t.Fatal("another site asks again")
	}
}

func TestConfirmAsksEveryTime(t *testing.T) {
	a := &answers{d: domain.AllowAlways}
	g := NewGate(NewRuleSet(rules), a, nil, clock{}, "s")
	call := domain.ToolCall{Name: "browser_click"}
	for range 2 {
		if err := g.Confirm(context.Background(), "main", call, "shop.test", "submit a form"); err != nil {
			t.Fatal(err)
		}
	}
	if a.n != 2 || g.SiteGranted("shop.test") {
		t.Fatalf("asked %d times", a.n)
	}
	a.d = domain.Deny
	if err := g.Confirm(context.Background(), "main", call, "shop.test", "submit a form"); !errors.Is(err, ErrDenied) {
		t.Fatalf("err = %v", err)
	}
	a.err = context.Canceled
	if err := g.Confirm(context.Background(), "main", call, "shop.test", "pay"); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	r := Request{Note: "pay"}
	if got := r.Choices(); !slices.Equal(got, []domain.Decision{domain.AllowOnce, domain.Deny}) {
		t.Fatalf("a confirmation has no always: %v", got)
	}
}

func TestSiteRules(t *testing.T) {
	s := NewRuleSet(rules)
	s.SetSite("a.test", RuleAllow)
	got := s.SetSite("b.test", RuleDeny)
	if !slices.Equal(got.AllowSites, []string{"a.test"}) || !slices.Equal(got.DenySites, []string{"b.test"}) {
		t.Fatalf("%+v", got)
	}
	s.SetSite("a.test", RuleDeny)
	if s.SiteRule("x.a.test") != RuleDeny || len(s.Permissions().AllowSites) != 0 {
		t.Fatal("a site has one rule")
	}
	s.SetSite("a.test", RuleDefault)
	if s.SiteRule("a.test") != RuleDefault || len(s.SiteRules()) != 1 {
		t.Fatalf("default drops it: %v", s.SiteRules())
	}
}
