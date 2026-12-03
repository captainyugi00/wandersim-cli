// Package registry provides the single generic registry type that backs
// every extensible set in the CLI: commands, themes, verifiers, providers.
// See docs/adr/0004-registries.md.
package registry

import (
	"errors"
	"fmt"
)

// ErrDuplicate is returned when a key is registered twice.
var ErrDuplicate = errors.New("registry: duplicate key")

// ErrEmptyKey is returned when a zero-value key is registered.
var ErrEmptyKey = errors.New("registry: empty key")

// Entry is a key/value pair in registration order.
type Entry[K comparable, V any] struct {
	Key   K
	Value V
}

// Registry maps typed keys to values and remembers registration order.
// It is not safe for concurrent writes; registries are filled once in the
// composition root and only read afterwards.
type Registry[K comparable, V any] struct {
	kind    string
	index   map[K]int
	entries []Entry[K, V]
}

// New returns an empty registry. kind names the set ("command", "theme")
// in error messages.
func New[K comparable, V any](kind string) *Registry[K, V] {
	return &Registry[K, V]{kind: kind, index: make(map[K]int)}
}

// Register adds value under key. It fails on an empty or duplicate key.
func (r *Registry[K, V]) Register(key K, value V) error {
	var zero K
	if key == zero {
		return fmt.Errorf("%w for %s", ErrEmptyKey, r.kind)
	}
	if _, ok := r.index[key]; ok {
		return fmt.Errorf("%w: %s %v", ErrDuplicate, r.kind, key)
	}
	r.index[key] = len(r.entries)
	r.entries = append(r.entries, Entry[K, V]{Key: key, Value: value})
	return nil
}

// MustRegister is Register for wiring code where a failure is a programming
// error; it panics with the registration error.
func (r *Registry[K, V]) MustRegister(key K, value V) {
	if err := r.Register(key, value); err != nil {
		panic(err)
	}
}

// Get returns the value for key.
func (r *Registry[K, V]) Get(key K) (V, bool) {
	i, ok := r.index[key]
	if !ok {
		var zero V
		return zero, false
	}
	return r.entries[i].Value, true
}

// Has reports whether key is registered.
func (r *Registry[K, V]) Has(key K) bool {
	_, ok := r.index[key]
	return ok
}

// Len returns the number of entries.
func (r *Registry[K, V]) Len() int { return len(r.entries) }

// Entries returns a copy of all entries in registration order.
func (r *Registry[K, V]) Entries() []Entry[K, V] {
	out := make([]Entry[K, V], len(r.entries))
	copy(out, r.entries)
	return out
}

// Keys returns all keys in registration order.
func (r *Registry[K, V]) Keys() []K {
	out := make([]K, len(r.entries))
	for i, e := range r.entries {
		out[i] = e.Key
	}
	return out
}

// Values returns all values in registration order.
func (r *Registry[K, V]) Values() []V {
	out := make([]V, len(r.entries))
	for i, e := range r.entries {
		out[i] = e.Value
	}
	return out
}
