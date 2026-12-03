// Package enum is the shared machinery behind every typed enum in the
// module: one table of names per type, so String, Parse and the text
// codecs are written once. It imports nothing from the module and may be
// used from any ring.
package enum

import (
	"errors"
	"fmt"
)

// ErrUnknown is wrapped by every Parse failure.
var ErrUnknown = errors.New("unknown value")

// Set describes the values of one enum type T: value i is named names[i].
type Set[T ~uint8] struct {
	kind  string
	names []string
}

// New declares an enum. kind names the type in errors ("effort").
func New[T ~uint8](kind string, names ...string) Set[T] {
	return Set[T]{kind: kind, names: names}
}

// Name returns the name of v, or "kind(n)" when v is out of range.
func (s Set[T]) Name(v T) string {
	if int(v) < len(s.names) {
		return s.names[v]
	}
	return fmt.Sprintf("%s(%d)", s.kind, uint8(v))
}

// Parse returns the value named name.
func (s Set[T]) Parse(name string) (T, error) {
	for i, n := range s.names {
		if n == name {
			return T(i), nil
		}
	}
	return 0, fmt.Errorf("%s %q: %w (want one of %v)", s.kind, name, ErrUnknown, s.names)
}

// Valid reports whether v is a declared value.
func (s Set[T]) Valid(v T) bool { return int(v) < len(s.names) }

// All returns every declared value in order.
func (s Set[T]) All() []T {
	out := make([]T, len(s.names))
	for i := range out {
		out[i] = T(i)
	}
	return out
}

// Len is the number of declared values.
func (s Set[T]) Len() int { return len(s.names) }

// Unmarshal parses text into dst; use it to implement UnmarshalText.
func (s Set[T]) Unmarshal(dst *T, text []byte) error {
	v, err := s.Parse(string(text))
	if err != nil {
		return err
	}
	*dst = v
	return nil
}
