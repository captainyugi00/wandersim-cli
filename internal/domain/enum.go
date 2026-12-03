package domain

import "fmt"

// enum is the shared machinery behind every typed enum in this package:
// one table of names per type, so String, Parse and the text codecs are
// written once.
type enum[T ~uint8] struct {
	kind  string
	names []string
}

func newEnum[T ~uint8](kind string, names ...string) enum[T] {
	return enum[T]{kind: kind, names: names}
}

// ErrUnknownEnum is wrapped by every Parse failure.
var ErrUnknownEnum = fmt.Errorf("unknown value")

func (e enum[T]) name(v T) string {
	if int(v) < len(e.names) {
		return e.names[v]
	}
	return fmt.Sprintf("%s(%d)", e.kind, uint8(v))
}

func (e enum[T]) parse(s string) (T, error) {
	for i, n := range e.names {
		if n == s {
			return T(i), nil
		}
	}
	return 0, fmt.Errorf("%s %q: %w (want one of %v)", e.kind, s, ErrUnknownEnum, e.names)
}

func (e enum[T]) valid(v T) bool { return int(v) < len(e.names) }

func (e enum[T]) all() []T {
	out := make([]T, len(e.names))
	for i := range out {
		out[i] = T(i)
	}
	return out
}

func (e enum[T]) unmarshal(dst *T, b []byte) error {
	v, err := e.parse(string(b))
	if err != nil {
		return err
	}
	*dst = v
	return nil
}
