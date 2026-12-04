package tui

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/enum"
)

// KeymapFile is the key bindings, relative to the asset root.
const KeymapFile = "keymap.json"

// Action is what a key does in the shell.
type Action uint8

// Actions.
const (
	ActSubmit Action = iota
	ActNewline
	ActQuit
	ActInterrupt
	ActUp
	ActDown
	ActLeft
	ActRight
	ActWordLeft
	ActWordRight
	ActHome
	ActEnd
	ActBackspace
	ActDelete
	ActDeleteWord
	ActClear
	ActScrollUp
	ActScrollDown
	ActPageUp
	ActPageDown
	ActTop
	ActBottom
	ActToggleThinking
	ActRetry
	ActComplete
	ActTogglePage
	ActPagePrev
	ActPageNext
	// ActAgents opens the live agents panel.
	ActAgents
	// ActSendNow interrupts the running turn and sends the prompt ahead
	// of the queue; with nothing running it is ActSubmit.
	ActSendNow
	// ActUnqueue drops the last queued message.
	ActUnqueue
	// ActClearQueue drops every queued message.
	ActClearQueue
	// ActStatus opens the effective configuration.
	ActStatus
	// ActBackground lets a running swarm go on in the background and
	// ends its turn.
	ActBackground
)

var actions = enum.New[Action]("action",
	"submit", "newline", "quit", "interrupt", "up", "down", "left", "right",
	"word_left", "word_right", "home", "end", "backspace", "delete", "delete_word",
	"clear", "scroll_up", "scroll_down", "page_up", "page_down", "top", "bottom",
	"toggle_thinking", "retry", "complete", "toggle_page", "page_prev", "page_next", "agents",
	"send_now", "unqueue", "clear_queue", "status", "background")

func (a Action) String() string                { return actions.Name(a) }
func (a *Action) UnmarshalText(b []byte) error { return actions.Unmarshal(a, b) }

// Keymap resolves key strings ("ctrl+c", "shift+enter") to actions.
type Keymap struct {
	byKey map[string]Action
	keys  map[Action][]string
}

// ErrKeyConflict is returned when one key is bound to two actions.
var ErrKeyConflict = errors.New("tui: key bound twice")

// LoadKeymap decodes the bindings. Every action must have a key, and no
// key may serve two actions.
func LoadKeymap(fsys fs.FS) (Keymap, error) {
	var raw map[Action][]string
	if err := decodeStrict(fsys, KeymapFile, &raw); err != nil {
		return Keymap{}, err
	}
	return NewKeymap(raw)
}

// NewKeymap builds a keymap from bindings.
func NewKeymap(bindings map[Action][]string) (Keymap, error) {
	km := Keymap{byKey: map[string]Action{}, keys: bindings}
	for _, a := range actions.All() {
		if len(bindings[a]) == 0 {
			return Keymap{}, fmt.Errorf("tui: %s: action %q has no key", KeymapFile, a)
		}
		for _, k := range bindings[a] {
			k = strings.ToLower(k)
			if prev, dup := km.byKey[k]; dup {
				return Keymap{}, fmt.Errorf("%w: %q for %s and %s", ErrKeyConflict, k, prev, a)
			}
			km.byKey[k] = a
		}
	}
	return km, nil
}

// Resolve returns the action bound to key.
func (km Keymap) Resolve(key string) (Action, bool) {
	a, ok := km.byKey[key]
	return a, ok
}

// Keys returns the keys bound to a, for help text.
func (km Keymap) Keys(a Action) []string { return km.keys[a] }
