package glyph

import (
	"reflect"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
)

// Every string field of both sets must be set, so a glyph added to the
// struct but not to the data fails here rather than rendering blank.
func TestSetsAreComplete(t *testing.T) {
	sets, err := Load(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	for name, set := range map[string]Set{"unicode": sets.Unicode, "ascii": sets.ASCII} {
		checkFilled(t, name, reflect.ValueOf(set))
	}
}

func checkFilled(t *testing.T, path string, v reflect.Value) {
	t.Helper()
	for i := range v.NumField() {
		f, name := v.Field(i), path+"."+v.Type().Field(i).Name
		switch f.Kind() {
		case reflect.Struct:
			checkFilled(t, name, f)
		case reflect.String:
			if f.String() == "" {
				t.Errorf("%s is empty", name)
			}
		case reflect.Slice:
			if f.Len() == 0 {
				t.Errorf("%s is empty", name)
			}
			for j := range f.Len() {
				if f.Index(j).String() == "" {
					t.Errorf("%s[%d] is empty", name, j)
				}
			}
		default:
			t.Errorf("%s: unexpected kind %s", name, f.Kind())
		}
	}
}

func TestPick(t *testing.T) {
	s := Sets{Unicode: Set{Caret: "u"}, ASCII: Set{Caret: "a"}}
	if s.Pick(true).Caret != "u" || s.Pick(false).Caret != "a" {
		t.Fatal("Pick returned the wrong set")
	}
}
