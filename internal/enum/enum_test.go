package enum

import (
	"errors"
	"slices"
	"testing"
)

type color uint8

var colors = New[color]("color", "red", "green")

func TestSet(t *testing.T) {
	if colors.Name(1) != "green" || colors.Name(9) != "color(9)" {
		t.Fatal("Name")
	}
	if v, err := colors.Parse("red"); err != nil || v != 0 {
		t.Fatalf("Parse = %v %v", v, err)
	}
	if _, err := colors.Parse("blue"); !errors.Is(err, ErrUnknown) {
		t.Fatalf("err = %v", err)
	}
	if !colors.Valid(1) || colors.Valid(2) || colors.Len() != 2 {
		t.Fatal("Valid/Len")
	}
	if !slices.Equal(colors.All(), []color{0, 1}) {
		t.Fatal("All")
	}
	var c color
	if err := colors.Unmarshal(&c, []byte("green")); err != nil || c != 1 {
		t.Fatalf("Unmarshal = %v %v", c, err)
	}
}
