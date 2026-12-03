package registry

import (
	"errors"
	"slices"
	"testing"
)

type key string

func TestRegisterAndGet(t *testing.T) {
	r := New[key, int]("thing")
	if err := r.Register("a", 1); err != nil {
		t.Fatal(err)
	}
	if v, ok := r.Get("a"); !ok || v != 1 {
		t.Fatalf("Get(a) = %d, %v", v, ok)
	}
	if _, ok := r.Get("missing"); ok {
		t.Fatal("Get(missing) found a value")
	}
	if !r.Has("a") || r.Has("b") {
		t.Fatal("Has mismatch")
	}
}

func TestRegisterErrors(t *testing.T) {
	r := New[key, int]("thing")
	r.MustRegister("a", 1)
	tests := []struct {
		name string
		key  key
		want error
	}{
		{"duplicate", "a", ErrDuplicate},
		{"empty", "", ErrEmptyKey},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := r.Register(tt.key, 2); !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestMustRegisterPanicsOnDuplicate(t *testing.T) {
	r := New[key, int]("thing")
	r.MustRegister("a", 1)
	defer func() {
		if recover() == nil {
			t.Fatal("expected panic")
		}
	}()
	r.MustRegister("a", 2)
}

func TestOrderAndCopies(t *testing.T) {
	r := New[key, int]("thing")
	for i, k := range []key{"c", "a", "b"} {
		r.MustRegister(k, i)
	}
	if got := r.Keys(); !slices.Equal(got, []key{"c", "a", "b"}) {
		t.Fatalf("Keys = %v", got)
	}
	if got := r.Values(); !slices.Equal(got, []int{0, 1, 2}) {
		t.Fatalf("Values = %v", got)
	}
	entries := r.Entries()
	entries[0].Value = 99
	if v, _ := r.Get("c"); v != 0 {
		t.Fatal("Entries must return a copy")
	}
	if r.Len() != 3 {
		t.Fatalf("Len = %d", r.Len())
	}
}
