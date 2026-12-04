package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

// Source is one configuration layer. Read returns nil, nil when the layer
// is absent (a missing settings file is not an error).
type Source interface {
	Name() string
	Read() ([]byte, error)
}

// Defaults returns the embedded default configuration.
func Defaults() Config {
	var c Config
	if err := decodeStrict(defaultsJSON, &c); err != nil {
		// The embedded file is validated by tests; failure is a build bug.
		panic(fmt.Errorf("config: embedded defaults: %w", err))
	}
	return c
}

// Load applies sources over the defaults in order and validates the result.
// Removed settings are ignored; [LoadWarn] also reports them.
func Load(sources ...Source) (Config, error) {
	c, _, err := LoadWarn(sources...)
	return c, err
}

// LoadWarn is [Load], also returning a warning for every removed setting
// a source still sets (see removed.json). Unknown settings fail.
func LoadWarn(sources ...Source) (Config, []Warning, error) {
	c := Defaults()
	var warns []Warning
	for _, src := range sources {
		raw, err := src.Read()
		if err != nil {
			return Config{}, nil, fmt.Errorf("config: %s: %w", src.Name(), err)
		}
		if len(raw) == 0 {
			continue
		}
		if err := checkRemovedValues(src.Name(), raw); err != nil {
			return Config{}, nil, err
		}
		raw, ws := stripRemoved(src.Name(), raw)
		warns = append(warns, ws...)
		if err := decodeStrict(raw, &c); err != nil {
			return Config{}, nil, fmt.Errorf("config: %s: %w", src.Name(), err)
		}
	}
	if err := c.Validate(); err != nil {
		return Config{}, nil, err
	}
	return c, warns, nil
}

// decodeStrict decodes JSON onto dst, overriding only present fields and
// rejecting unknown ones so typos surface immediately.
func decodeStrict(raw []byte, dst *Config) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return dec.Decode(dst)
}

// File is a JSON settings file layer.
type File struct{ Path string }

// Name implements Source.
func (f File) Name() string { return f.Path }

// Read implements Source.
func (f File) Read() ([]byte, error) {
	b, err := os.ReadFile(f.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return b, err
}

// Bytes is an in-memory layer, used for flags and tests.
type Bytes struct {
	Label string
	Data  []byte
}

// Name implements Source.
func (b Bytes) Name() string { return b.Label }

// Read implements Source.
func (b Bytes) Read() ([]byte, error) { return b.Data, nil }

// EnvPrefix prefixes every environment override.
const EnvPrefix = "WANDERSIM_"

// envPathSep separates nesting levels in an environment key:
// WANDERSIM_UI__THEME=forest sets ui.theme.
const envPathSep = "__"

// LiveTestEnv opts in to the tests that call the real wandersim API. It
// shares the prefix but is not configuration, so Env skips it.
const LiveTestEnv = "WANDERSIM_API_IT"

// Env maps prefixed environment variables onto config paths. Values that
// parse as JSON (numbers, booleans, quoted strings) are used as-is;
// anything else is treated as a string. The API key variable
// (api.key_env) and [LiveTestEnv] are skipped: the key is a secret read
// only by the key source, never part of the config.
type Env struct {
	Environ func() []string
}

// Name implements Source.
func (Env) Name() string { return "environment" }

// Read implements Source.
func (e Env) Read() ([]byte, error) {
	environ := e.Environ
	if environ == nil {
		environ = os.Environ
	}
	root := map[string]any{}
	secret := Defaults().API.KeyEnv
	for _, kv := range environ() {
		key, val, ok := strings.Cut(kv, "=")
		if !ok || key == secret || key == LiveTestEnv {
			continue
		}
		path, ok := strings.CutPrefix(key, EnvPrefix)
		if !ok || path == "" {
			continue
		}
		if err := setPath(root, strings.Split(strings.ToLower(path), envPathSep), envValue(val), false); err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
	}
	if len(root) == 0 {
		return nil, nil
	}
	return json.Marshal(root)
}

func envValue(v string) json.RawMessage {
	if json.Valid([]byte(v)) {
		return json.RawMessage(v)
	}
	quoted, _ := json.Marshal(v)
	return quoted
}

// ErrEnvConflict reports two environment keys that disagree on whether a
// path is an object or a value.
var ErrEnvConflict = errors.New("conflicts with another variable")

// setPath sets path in node to val. A value already there conflicts
// unless replace is set.
func setPath(node map[string]any, path []string, val json.RawMessage, replace bool) error {
	for _, seg := range path[:len(path)-1] {
		next, ok := node[seg]
		if !ok {
			child := map[string]any{}
			node[seg] = child
			node = child
			continue
		}
		child, ok := next.(map[string]any)
		if !ok {
			return ErrEnvConflict
		}
		node = child
	}
	leaf := path[len(path)-1]
	if _, exists := node[leaf]; exists && !replace {
		return ErrEnvConflict
	}
	node[leaf] = val
	return nil
}
