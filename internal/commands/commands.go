// Package commands is the slash-command framework: a catalogue of
// command specs (content, in internal/assets/data/commands.json), typed
// implementations paired with them in a Set, input parsing and argument
// validation, fuzzy matching for the palette, and the outcomes a command
// hands back to the shell. Commands never touch the UI directly: they
// return an Outcome and the shell applies it.
package commands

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strconv"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/enum"
	"github.com/captainyugi00/wandersim-cli/internal/registry"
)

// CatalogueFile is the command catalogue, relative to the asset root.
const CatalogueFile = "commands.json"

// Prefix starts every command.
const Prefix = "/"

// Errors. The shell turns them into notices.
var (
	ErrNoEntry      = errors.New("commands: no catalogue entry")
	ErrNoImpl       = errors.New("commands: catalogue entry without an implementation")
	ErrNotCommand   = errors.New("not a command")
	ErrUnknown      = errors.New("unknown command")
	ErrMissingArg   = errors.New("missing argument")
	ErrTooManyArgs  = errors.New("too many arguments")
	ErrBadChoice    = errors.New("not one of the choices")
	ErrBadNumber    = errors.New("not a number")
	ErrUnterminated = errors.New("unterminated quote")
)

// Name is a command's name, without the prefix.
type Name string

// ArgKind is what an argument accepts.
type ArgKind uint8

// Argument kinds. Text is free text; the last text argument also takes
// the rest of the line.
const (
	ArgText ArgKind = iota
	ArgChoice
	ArgNumber
)

var argKinds = enum.New[ArgKind]("argument kind", "text", "choice", "number")

func (k ArgKind) String() string                { return argKinds.Name(k) }
func (k *ArgKind) UnmarshalText(b []byte) error { return argKinds.Unmarshal(k, b) }

// Arg describes one argument.
type Arg struct {
	Name        string   `json:"name"`
	Kind        ArgKind  `json:"kind"`
	Required    bool     `json:"required"`
	Choices     []string `json:"choices"`
	Description string   `json:"description"`
}

// Entry is a command's catalogue entry.
type Entry struct {
	Description string `json:"description"`
	Args        []Arg  `json:"args"`
	// Messages are the command's own copy, by key, as format strings.
	Messages map[string]string `json:"messages"`
	// Class says whether the command runs at once while a turn runs or
	// waits for it. Every catalogue entry sets it.
	Class Class `json:"class"`
}

// Class is when a command typed while a turn runs gets to run.
type Class uint8

// Command classes. The zero value waits, so a command nobody classed
// never cuts into a turn.
const (
	// ClassAfterTurn waits in the shell's queue for the turn to end and
	// runs in order with the queued prompts: it sends to the
	// conversation or changes its history.
	ClassAfterTurn Class = iota
	// ClassInstant runs at once, any time: it neither sends to the
	// conversation nor changes its history or the running turn's
	// settings, such as a view or a theme change.
	ClassInstant
)

var classes = enum.New[Class]("command class", "after_turn", "instant")

func (c Class) String() string                { return classes.Name(c) }
func (c *Class) UnmarshalText(b []byte) error { return classes.Unmarshal(c, b) }

// Waits reports whether a command of class c, typed while a turn runs,
// waits for the turn to end.
func (c Class) Waits() bool {
	switch c {
	case ClassInstant:
		return false
	case ClassAfterTurn:
	}
	return true
}

// Msg formats the message key. A missing key renders as the key itself,
// which the catalogue tests catch.
func (e Entry) Msg(key string, args ...any) string {
	f, ok := e.Messages[key]
	if !ok {
		return key
	}
	return fmt.Sprintf(f, args...)
}

// Catalogue maps names to entries.
type Catalogue map[Name]Entry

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
		return nil, fmt.Errorf("commands: %s: %w", CatalogueFile, err)
	}
	// Every command decides its class: the zero value is the safe one,
	// but a command left out of the decision is a mistake.
	var classed map[Name]struct {
		Class *Class `json:"class"`
	}
	if err := json.Unmarshal(raw, &classed); err != nil {
		return nil, fmt.Errorf("commands: %s: %w", CatalogueFile, err)
	}
	for name, e := range c {
		if e.Description == "" {
			return nil, fmt.Errorf("commands: %s: %q needs a description", CatalogueFile, name)
		}
		if classed[name].Class == nil {
			return nil, fmt.Errorf("commands: %s: %q needs a class (%s or %s)", CatalogueFile, name, ClassInstant, ClassAfterTurn)
		}
		for _, a := range e.Args {
			if (a.Kind == ArgChoice) != (len(a.Choices) > 0) {
				return nil, fmt.Errorf("commands: %s: %q: choices go with kind choice only", CatalogueFile, name)
			}
		}
	}
	return c, nil
}

// Spec is a registered command's catalogue entry with its name.
type Spec struct {
	Name Name
	Entry
}

// Usage renders "/name <required> [optional]".
func (s Spec) Usage() string {
	parts := []string{Prefix + string(s.Name)}
	for _, a := range s.Args {
		if a.Required {
			parts = append(parts, "<"+a.Name+">")
		} else {
			parts = append(parts, "["+a.Name+"]")
		}
	}
	return strings.Join(parts, " ")
}

// Invocation is a parsed, validated call.
type Invocation struct {
	Name Name
	// Args are the values in spec order; missing optional ones are "".
	Args []string
}

// Arg returns the value of the named argument.
func (inv Invocation) Arg(spec Spec, name string) string {
	if i := slices.IndexFunc(spec.Args, func(a Arg) bool { return a.Name == name }); i >= 0 && i < len(inv.Args) {
		return inv.Args[i]
	}
	return ""
}

// Number returns a number argument; validation already checked it.
func (inv Invocation) Number(spec Spec, name string) int {
	n, _ := strconv.Atoi(inv.Arg(spec, name))
	return n
}

// Command is one implementation.
type Command interface {
	Name() Name
	Run(ctx context.Context, spec Spec, inv Invocation) Outcome
}

// Func adapts a function to Command.
type Func struct {
	N Name
	F func(ctx context.Context, spec Spec, inv Invocation) Outcome
}

// Name implements Command.
func (f Func) Name() Name { return f.N }

// Run implements Command.
func (f Func) Run(ctx context.Context, spec Spec, inv Invocation) Outcome { return f.F(ctx, spec, inv) }

// Set is the registered commands.
type Set struct {
	reg   *registry.Registry[Name, Command]
	specs []Spec
}

// NewSet pairs implementations with catalogue entries. Every command
// needs an entry and every entry a command.
func NewSet(cat Catalogue, cmds ...Command) (*Set, error) {
	s := &Set{reg: registry.New[Name, Command]("command")}
	for _, c := range cmds {
		e, ok := cat[c.Name()]
		if !ok {
			return nil, fmt.Errorf("%w: %q", ErrNoEntry, c.Name())
		}
		if err := s.reg.Register(c.Name(), c); err != nil {
			return nil, err
		}
		s.specs = append(s.specs, Spec{Name: c.Name(), Entry: e})
	}
	for name := range cat {
		if !s.reg.Has(name) {
			return nil, fmt.Errorf("%w: %q", ErrNoImpl, name)
		}
	}
	slices.SortFunc(s.specs, func(a, b Spec) int { return cmp.Compare(a.Name, b.Name) })
	return s, nil
}

// Specs returns every command, by name.
func (s *Set) Specs() []Spec { return s.specs }

// Spec returns the named command's spec.
func (s *Set) Spec(name Name) (Spec, bool) {
	i := slices.IndexFunc(s.specs, func(sp Spec) bool { return sp.Name == name })
	if i < 0 {
		return Spec{}, false
	}
	return s.specs[i], true
}

// Class is the class of the command line input. A line that does not
// name a known command is instant, so its error shows straight away.
func (s *Set) Class(input string) Class {
	name, _, err := Parse(input)
	if err != nil {
		return ClassInstant
	}
	spec, ok := s.Spec(name)
	if !ok {
		return ClassInstant
	}
	return spec.Class
}

// argSep separates a command's name from its arguments.
const argSep = " "

// Complete completes the argument typed after a command whose
// implementation is a Completer: the first value it offers that starts
// with what is typed, ignoring case. When what is typed already is one
// of them, the next one follows, so repeated tabs cycle. It reports
// false when there is nothing to complete.
func (s *Set) Complete(input string) (string, bool) {
	head, typed, ok := strings.Cut(strings.TrimLeft(input, " \t"), argSep)
	if !ok || !strings.HasPrefix(head, Prefix) {
		return "", false
	}
	c, found := s.reg.Get(Name(strings.ToLower(strings.TrimPrefix(head, Prefix))))
	comp, can := c.(Completer)
	if !found || !can {
		return "", false
	}
	values := comp.Complete()
	if len(values) == 0 {
		return "", false
	}
	line := func(v string) string { return head + argSep + v }
	if i := slices.Index(values, typed); i >= 0 {
		return line(values[(i+1)%len(values)]), true
	}
	for _, v := range values {
		if strings.HasPrefix(strings.ToLower(v), strings.ToLower(typed)) {
			return line(v), true
		}
	}
	return "", false
}

// IsCommand reports whether input is meant as a command.
func IsCommand(input string) bool { return strings.HasPrefix(strings.TrimSpace(input), Prefix) }

// Run parses input, validates it and runs the command. Errors wrap the
// sentinels above; a validation error carries the spec for its usage.
func (s *Set) Run(ctx context.Context, input string) (Outcome, error) {
	name, args, err := Parse(input)
	if err != nil {
		return nil, err
	}
	spec, ok := s.Spec(name)
	if !ok {
		return nil, &Error{Name: name, Err: ErrUnknown}
	}
	inv, err := Validate(spec, args)
	if err != nil {
		return nil, err
	}
	c, _ := s.reg.Get(name)
	return c.Run(ctx, spec, inv), nil
}

// Error is a failure tied to one command.
type Error struct {
	Name Name
	Spec *Spec // set for argument errors, for the usage line
	Arg  string
	Err  error
}

func (e *Error) Error() string {
	if e.Arg != "" {
		return fmt.Sprintf("%s%s: %s: %v", Prefix, e.Name, e.Arg, e.Err)
	}
	return fmt.Sprintf("%s%s: %v", Prefix, e.Name, e.Err)
}

func (e *Error) Unwrap() error { return e.Err }

// Validate checks args against spec. Extra words join the last text
// argument, so "/rename my new name" works without quotes.
func Validate(spec Spec, args []string) (Invocation, error) {
	fail := func(arg string, err error) (Invocation, error) {
		return Invocation{}, &Error{Name: spec.Name, Spec: &spec, Arg: arg, Err: err}
	}
	n := len(spec.Args)
	if len(args) > n {
		if n == 0 || spec.Args[n-1].Kind != ArgText {
			return fail("", ErrTooManyArgs)
		}
		args = append(args[:n-1:n-1], strings.Join(args[n-1:], " "))
	}
	inv := Invocation{Name: spec.Name, Args: make([]string, n)}
	for i, a := range spec.Args {
		if i >= len(args) {
			if a.Required {
				return fail(a.Name, ErrMissingArg)
			}
			continue
		}
		v := args[i]
		switch a.Kind {
		case ArgChoice:
			if !slices.Contains(a.Choices, v) {
				return fail(a.Name, ErrBadChoice)
			}
		case ArgNumber:
			if _, err := strconv.Atoi(v); err != nil {
				return fail(a.Name, ErrBadNumber)
			}
		case ArgText:
		}
		inv.Args[i] = v
	}
	return inv, nil
}

// Parse splits "/name arg 'quoted arg'" into the name and arguments.
// Single and double quotes group words; a backslash escapes the next
// character inside double quotes and outside quotes.
func Parse(input string) (Name, []string, error) {
	input = strings.TrimSpace(input)
	if !strings.HasPrefix(input, Prefix) {
		return "", nil, ErrNotCommand
	}
	words, err := split(strings.TrimPrefix(input, Prefix))
	if err != nil {
		return "", nil, err
	}
	if len(words) == 0 || words[0] == "" {
		return "", nil, ErrNotCommand
	}
	return Name(strings.ToLower(words[0])), words[1:], nil
}

func split(s string) ([]string, error) {
	var (
		words []string
		cur   strings.Builder
		in    bool // inside a word
		quote rune
		esc   bool
	)
	for _, r := range s {
		switch {
		case esc:
			cur.WriteRune(r)
			esc = false
		case r == '\\' && quote != '\'':
			esc, in = true, true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote, in = r, true
		case r == ' ' || r == '\t':
			if in {
				words = append(words, cur.String())
				cur.Reset()
				in = false
			}
		default:
			cur.WriteRune(r)
			in = true
		}
	}
	if quote != 0 {
		return nil, ErrUnterminated
	}
	if in {
		words = append(words, cur.String())
	}
	return words, nil
}
