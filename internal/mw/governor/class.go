package governor

import (
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/enum"
)

// Class is a kind of resource the governor rations.
type Class uint8

// Resource classes.
const (
	ClassCPU Class = iota
	ClassFS
	ClassNet
	ClassModel
)

var classes = enum.New[Class]("resource class", "cpu", "fs", "net", "model")

// String names the class.
func (c Class) String() string { return classes.Name(c) }

// Classes lists every class in order.
func Classes() []Class { return classes.All() }

// slots returns the configured concurrency for c.
func slots(s config.Slots, c Class) int {
	switch c {
	case ClassCPU:
		return s.CPU
	case ClassFS:
		return s.FS
	case ClassNet:
		return s.Net
	case ClassModel:
		return s.Model
	default:
		return 0
	}
}
