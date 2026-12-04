package commands

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
)

var testCat = Catalogue{
	"help":   {Description: "help", Args: []Arg{{Name: "command", Kind: ArgText}}},
	"effort": {Description: "set effort", Args: []Arg{{Name: "level", Kind: ArgChoice, Required: true, Choices: []string{"low", "medium", "high"}}}},
	"rename": {Description: "rename", Args: []Arg{{Name: "name", Kind: ArgText, Required: true}}},
	"loop":   {Description: "loop", Args: []Arg{{Name: "every", Kind: ArgNumber, Required: true}, {Name: "prompt", Kind: ArgText}}},
	"clear":  {Description: "clear"},
}

// echo returns its invocation's arguments as a listing.
func echo(name Name) Command {
	return Func{N: name, F: func(_ context.Context, _ Spec, inv Invocation) Outcome {
		rows := make([]Row, 0, len(inv.Args))
		for _, a := range inv.Args {
			rows = append(rows, Row{Value: a})
		}
		return Listing{Rows: rows}
	}}
}

func testSet(t *testing.T) *Set {
	t.Helper()
	var s *Set
	s, err := NewSet(testCat, Help(func() []Spec { return s.Specs() }), echo("effort"), echo("rename"), echo("loop"), echo("clear"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestParse(t *testing.T) {
	tests := []struct {
		in   string
		name Name
		args []string
		err  error
	}{
		{"/help", "help", nil, nil},
		{"  /Effort high ", "effort", []string{"high"}, nil},
		{`/rename "my session" x`, "rename", []string{"my session", "x"}, nil},
		{`/rename 'it''s'`, "rename", []string{"its"}, nil},
		{`/rename a\ b "c\"d"`, "rename", []string{"a b", `c"d`}, nil},
		{`/rename ""`, "rename", []string{""}, nil},
		{`/rename "open`, "", nil, ErrUnterminated},
		{"hello", "", nil, ErrNotCommand},
		{"/", "", nil, ErrNotCommand},
	}
	for _, tt := range tests {
		name, args, err := Parse(tt.in)
		if !errors.Is(err, tt.err) || name != tt.name || !slices.Equal(args, tt.args) {
			t.Errorf("Parse(%q) = %q %q %v", tt.in, name, args, err)
		}
	}
}

func TestRun(t *testing.T) {
	s := testSet(t)
	tests := []struct {
		in   string
		args []string
		err  error
	}{
		{"/effort high", []string{"high"}, nil},
		{"/effort extreme", nil, ErrBadChoice},
		{"/effort", nil, ErrMissingArg},
		{"/rename my new name", []string{"my new name"}, nil},
		{"/loop 5 check the build", []string{"5", "check the build"}, nil},
		{"/loop soon", nil, ErrBadNumber},
		{"/loop 5", []string{"5", ""}, nil},
		{"/clear now", nil, ErrTooManyArgs},
		{"/nope", nil, ErrUnknown},
	}
	for _, tt := range tests {
		out, err := s.Run(context.Background(), tt.in)
		if !errors.Is(err, tt.err) {
			t.Errorf("%q: err %v, want %v", tt.in, err, tt.err)
			continue
		}
		if err != nil {
			var ce *Error
			if !errors.As(err, &ce) {
				t.Errorf("%q: want *Error, got %T", tt.in, err)
			}
			continue
		}
		l, ok := out.(Listing)
		if !ok || len(l.Rows) != len(tt.args) {
			t.Errorf("%q: %+v", tt.in, out)
			continue
		}
		for i, r := range l.Rows {
			if r.Value != tt.args[i] {
				t.Errorf("%q arg %d = %q, want %q", tt.in, i, r.Value, tt.args[i])
			}
		}
	}
}

func TestErrorCarriesUsage(t *testing.T) {
	_, err := testSet(t).Run(context.Background(), "/loop")
	var ce *Error
	if !errors.As(err, &ce) || ce.Spec == nil || ce.Spec.Usage() != "/loop <every> [prompt]" || ce.Arg != "every" {
		t.Fatalf("%+v", ce)
	}
}

func TestHelp(t *testing.T) {
	s := testSet(t)
	out, err := s.Run(context.Background(), "/help")
	if l, ok := out.(Listing); err != nil || !ok || len(l.Rows) != len(testCat) || l.Rows[0].Key != "/clear" {
		t.Fatalf("help lists every command by name: %+v %v", out, err)
	}
	out, _ = s.Run(context.Background(), "/help loop")
	if l, ok := out.(Listing); !ok || len(l.Rows) != 3 || l.Rows[0].Key != "/loop <every> [prompt]" {
		t.Fatalf("help on one command shows its args: %+v", out)
	}
	if _, ok := mustRun(t, s, "/help nope").(Notice); !ok {
		t.Fatal("help on an unknown command is a notice")
	}
}

func mustRun(t *testing.T, s *Set, in string) Outcome {
	t.Helper()
	out, err := s.Run(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestMatchAndFilter(t *testing.T) {
	if _, ok := Match("xyz", "help"); ok {
		t.Fatal("not a subsequence")
	}
	prefix, _ := Match("re", "rename")
	gap, _ := Match("re", "resume")
	scattered, _ := Match("re", "permissions")
	if prefix != gap || gap <= scattered {
		t.Fatalf("prefix %d gap %d scattered %d", prefix, gap, scattered)
	}
	hits := testSet(t).Filter("l")
	names := make([]Name, 0, len(hits))
	for _, h := range hits {
		names = append(names, h.Spec.Name)
	}
	if !slices.Equal(names, []Name{"loop", "clear", "help"}) {
		t.Fatalf("prefix first, then by name: %v", names)
	}
	if len(testSet(t).Filter("")) != len(testCat) {
		t.Fatal("an empty query matches everything")
	}
}

func TestNewSetPairs(t *testing.T) {
	if _, err := NewSet(testCat); !errors.Is(err, ErrNoImpl) {
		t.Fatal(err)
	}
	if _, err := NewSet(Catalogue{}, echo("x")); !errors.Is(err, ErrNoEntry) {
		t.Fatal(err)
	}
}

func TestShippedCatalogue(t *testing.T) {
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cat[HelpName]; !ok {
		t.Fatal("help must be in the catalogue")
	}
}

// TestClass pins every built-in command's class: docs/commands.md has
// the reasons, one row each.
func TestClass(t *testing.T) {
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	cmds := make([]Command, 0, len(cat))
	for name := range cat {
		cmds = append(cmds, echo(name))
	}
	s, err := NewSet(cat, cmds...)
	if err != nil {
		t.Fatal(err)
	}
	afterTurn := []Name{"clear", "compact", "loop", "resume", "rewind"}
	for name := range cat {
		want := ClassInstant
		if slices.Contains(afterTurn, name) {
			want = ClassAfterTurn
		}
		if got := s.Class(Prefix + string(name)); got != want {
			t.Errorf("/%s is %s, want %s", name, got, want)
		}
	}
	for _, tt := range []struct {
		line string
		want Class
	}{
		{"/color forest", ClassInstant},
		{"/loop 5m check", ClassAfterTurn},
		{"/nope", ClassInstant},      // unknown: runs at once to show the error
		{"/rename 'x", ClassInstant}, // unparsable: the same
	} {
		if got := s.Class(tt.line); got != tt.want {
			t.Errorf("Class(%q) = %s, want %s", tt.line, got, tt.want)
		}
	}
}

func TestClassWaits(t *testing.T) {
	for _, tt := range []struct {
		class Class
		waits bool
	}{
		{ClassInstant, false},
		{ClassAfterTurn, true},
		{Class(9), true}, // anything unknown is the safe choice
	} {
		if got := tt.class.Waits(); got != tt.waits {
			t.Errorf("%s.Waits() = %v", tt.class, got)
		}
	}
}

func TestCatalogueNeedsClass(t *testing.T) {
	for _, tt := range []struct {
		json string
		ok   bool
	}{
		{`{"x": {"description": "x", "class": "instant"}}`, true},
		{`{"x": {"description": "x", "class": "after_turn"}}`, true},
		{`{"x": {"description": "x"}}`, false},
		{`{"x": {"description": "x", "class": "sometimes"}}`, false},
	} {
		_, err := LoadCatalogue(fstest.MapFS{CatalogueFile: {Data: []byte(tt.json)}})
		if (err == nil) != tt.ok {
			t.Errorf("%s: %v", tt.json, err)
		}
	}
}
