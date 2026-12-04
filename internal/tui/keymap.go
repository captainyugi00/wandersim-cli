package tui

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/commands"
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
	// ActDockKill stops the command selected in the thread list, after
	// a second press.
	ActDockKill
	// ActPermissions opens /permissions, which changes the mode the
	// mode line shows.
	ActPermissions
	// ActToggleOutput opens or folds a tool call's output: the
	// selected command's, or the latest call's.
	ActToggleOutput
	// ActWorld shows or hides the running swarm's world above the
	// prompt.
	ActWorld
)

var actions = enum.New[Action]("action",
	"submit", "newline", "quit", "interrupt", "up", "down", "left", "right",
	"word_left", "word_right", "home", "end", "backspace", "delete", "delete_word",
	"clear", "scroll_up", "scroll_down", "page_up", "page_down", "top", "bottom",
	"toggle_thinking", "retry", "complete", "toggle_page", "page_prev", "page_next", "agents",
	"send_now", "unqueue", "clear_queue", "status", "background", "dock_kill", "permissions", "toggle_output", "world")

func (a Action) String() string                { return actions.Name(a) }
func (a *Action) UnmarshalText(b []byte) error { return actions.Unmarshal(a, b) }

// Keymap resolves key strings ("ctrl+c", "shift+enter") to actions, and
// to the actions open views bind for themselves (the file's "views").
type Keymap struct {
	byKey  map[string]Action
	keys   map[Action][]string
	byView map[string]commands.ViewAction
	views  map[commands.ViewAction][]string
}

// viewsKey is the keymap section of keys views bind for themselves.
const viewsKey = "views"

// ErrKeyConflict is returned when one key is bound to two actions.
var ErrKeyConflict = errors.New("tui: key bound twice")

// LoadKeymap decodes the bindings. Every action must have a key, and no
// key may serve two actions.
func LoadKeymap(fsys fs.FS) (Keymap, error) {
	var raw map[string]json.RawMessage
	if err := decodeStrict(fsys, KeymapFile, &raw); err != nil {
		return Keymap{}, err
	}
	var views map[commands.ViewAction][]string
	if v, ok := raw[viewsKey]; ok {
		if err := strictJSON(v, &views); err != nil {
			return Keymap{}, fmt.Errorf("tui: %s: %s: %w", KeymapFile, viewsKey, err)
		}
		delete(raw, viewsKey)
	}
	rest, err := json.Marshal(raw)
	if err != nil {
		return Keymap{}, err
	}
	var bindings map[Action][]string
	if err := strictJSON(rest, &bindings); err != nil {
		return Keymap{}, fmt.Errorf("tui: %s: %w", KeymapFile, err)
	}
	km, err := NewKeymap(bindings)
	if err != nil {
		return Keymap{}, err
	}
	return km, km.bindViews(views)
}

// bindViews adds the keys views bind. Every view action needs a key,
// and no key serves two view actions; a view key may shadow a shell
// key, since it applies only while a view that uses it is open.
func (km *Keymap) bindViews(views map[commands.ViewAction][]string) error {
	km.byView, km.views = map[string]commands.ViewAction{}, views
	for _, a := range commands.ViewActions() {
		if len(views[a]) == 0 {
			return fmt.Errorf("tui: %s: view action %q has no key", KeymapFile, a)
		}
		for _, k := range views[a] {
			k = strings.ToLower(k)
			if prev, dup := km.byView[k]; dup {
				return fmt.Errorf("%w: %q for %s and %s", ErrKeyConflict, k, prev, a)
			}
			km.byView[k] = a
		}
	}
	return nil
}

// ResolveView returns the view action bound to key.
func (km Keymap) ResolveView(key string) (commands.ViewAction, bool) {
	a, ok := km.byView[key]
	return a, ok
}

// ViewKeys returns the keys bound to view action a, for hints.
func (km Keymap) ViewKeys(a commands.ViewAction) []string { return km.views[a] }

func strictJSON(raw []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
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
