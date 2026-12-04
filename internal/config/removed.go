package config

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// removedJSON maps settings that older versions read, and this one no
// longer does, to what became of them. A layer that still sets one
// loads with a warning instead of failing on an unknown field; any other
// unknown field is still rejected.
//
//go:embed removed.json
var removedJSON []byte

// removedSetting is one entry of removed.json.
type removedSetting struct {
	key  string
	path []string
	why  string
}

// removedSettings is the decoded removed.json, sorted by key so
// warnings come out in a stable order.
var removedSettings = decodeRemoved(removedJSON)

func decodeRemoved(raw []byte) []removedSetting {
	var m map[string]string
	if err := json.Unmarshal(raw, &m); err != nil {
		// The embedded file is checked by tests; failure is a build bug.
		panic(fmt.Errorf("config: embedded removed settings: %w", err))
	}
	out := make([]removedSetting, 0, len(m))
	for k, why := range m {
		out = append(out, removedSetting{key: k, path: strings.Split(k, keySep), why: why})
	}
	slices.SortFunc(out, func(a, b removedSetting) int { return strings.Compare(a.key, b.key) })
	return out
}

// Warning is a setting a layer sets that Load ignored because this
// version no longer has it.
type Warning struct {
	// Source names the layer, such as the settings file's path.
	Source string
	// Key is the setting, such as "ui.splash_duration".
	Key string
	// Why says what became of it.
	Why string
}

// String is the warning as one line.
func (w Warning) String() string {
	return "config: " + w.Source + ": " + w.Key + " was removed and is ignored (" + w.Why + ")"
}

// dropRemoved deletes every removed setting from root and returns the
// ones it deleted.
func dropRemoved(root map[string]any) []removedSetting {
	var dropped []removedSetting
	for _, r := range removedSettings {
		node := root
		for _, seg := range r.path[:len(r.path)-1] {
			child, ok := node[seg].(map[string]any)
			if !ok {
				node = nil
				break
			}
			node = child
		}
		leaf := r.path[len(r.path)-1]
		if _, ok := node[leaf]; ok {
			delete(node, leaf)
			dropped = append(dropped, r)
		}
	}
	return dropped
}

// stripRemoved returns raw without the removed settings it sets, and a
// warning for each. Input that is not a JSON object is returned as it
// is, for the strict decoder to report.
func stripRemoved(source string, raw []byte) ([]byte, []Warning) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber() // keep large integers exact through the round trip
	var root map[string]any
	if dec.Decode(&root) != nil {
		return raw, nil
	}
	dropped := dropRemoved(root)
	if len(dropped) == 0 {
		return raw, nil
	}
	out, err := json.Marshal(root)
	if err != nil {
		return raw, nil
	}
	warns := make([]Warning, 0, len(dropped))
	for _, r := range dropped {
		warns = append(warns, Warning{Source: source, Key: r.key, Why: r.why})
	}
	return out, warns
}
