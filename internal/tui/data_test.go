package tui

import (
	"errors"
	"testing"
	"testing/fstest"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
)

func TestEmbeddedDataLoads(t *testing.T) {
	if _, err := LoadText(assets.FS()); err != nil {
		t.Fatal(err)
	}
	km, err := LoadKeymap(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	if a, ok := km.Resolve("enter"); !ok || a != ActSubmit {
		t.Fatalf("enter → %v %v", a, ok)
	}
	if len(km.Keys(ActNewline)) == 0 {
		t.Fatal("newline needs a key")
	}
}

func TestDataValidation(t *testing.T) {
	bad := map[string]fstest.MapFS{
		"empty text":     {TextFile: {Data: []byte(`{"brand": ""}`)}},
		"unknown field":  {TextFile: {Data: []byte(`{"bogus": "x"}`)}},
		"unknown action": {KeymapFile: {Data: []byte(`{"fly": ["f"]}`)}},
		"missing action": {KeymapFile: {Data: []byte(`{"submit": ["enter"]}`)}},
	}
	for name, fsys := range bad {
		var err error
		if _, ok := fsys[TextFile]; ok {
			_, err = LoadText(fsys)
		} else {
			_, err = LoadKeymap(fsys)
		}
		if err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	all := map[Action][]string{}
	for _, a := range actions.All() {
		all[a] = []string{a.String()}
	}
	all[ActQuit] = []string{"enter"}
	all[ActSubmit] = []string{"enter"}
	if _, err := NewKeymap(all); !errors.Is(err, ErrKeyConflict) {
		t.Fatalf("conflict: %v", err)
	}
}
