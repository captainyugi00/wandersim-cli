package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/enum"
)

// Origin is the layer a setting's effective value came from.
type Origin uint8

// Origins, from the lowest layer to the highest.
const (
	// OriginDefault is the embedded defaults.json.
	OriginDefault Origin = iota
	// OriginUser is the user's settings file.
	OriginUser
	// OriginProject is the project's settings file.
	OriginProject
	// OriginEnv is a WANDERSIM_* environment variable.
	OriginEnv
	// OriginFlag is a command-line flag.
	OriginFlag
)

var origins = enum.New[Origin]("origin", "default", "user", "project", "env", "flag")

func (o Origin) String() string                { return origins.Name(o) }
func (o Origin) MarshalText() ([]byte, error)  { return []byte(o.String()), nil }
func (o *Origin) UnmarshalText(b []byte) error { return origins.Unmarshal(o, b) }

// file reports whether the origin is a settings file, whose path is
// worth showing.
func (o Origin) file() bool { return o == OriginUser || o == OriginProject }

// Layer is a source with the origin it stands for.
type Layer struct {
	Origin Origin
	Source Source
}

// Traced is one effective setting: its key ("ui.fps"), its value as
// compact JSON, where it came from and, for a file layer, which file.
type Traced struct {
	Key    string
	Value  string
	Origin Origin
	From   string
}

// Trace lists every setting of c, a leaf at a time in the order the
// config declares them, with the highest layer that sets it. Arrays and
// empty objects are single settings. Values are as c holds them, so a
// type that redacts itself when encoded (domain.APIKey) stays redacted;
// hiding other secrets is the caller's job.
func Trace(c Config, layers ...Layer) ([]Traced, error) {
	raw, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	var out []Traced
	if err := flatten(raw, func(key, val string) {
		out = append(out, Traced{Key: key, Value: val, Origin: OriginDefault})
	}); err != nil {
		return nil, err
	}
	for _, l := range layers {
		data, err := l.Source.Read()
		if err != nil {
			return nil, fmt.Errorf("config: %s: %w", l.Source.Name(), err)
		}
		if len(data) == 0 {
			continue
		}
		data, _ = stripRemoved(l.Source.Name(), data)
		set := map[string]bool{}
		if err := flatten(data, func(key, _ string) { set[key] = true }); err != nil {
			return nil, fmt.Errorf("config: %s: %w", l.Source.Name(), err)
		}
		for i := range out {
			if setBy(set, out[i].Key) {
				out[i].Origin, out[i].From = l.Origin, ""
				if l.Origin.file() {
					out[i].From = l.Source.Name()
				}
			}
		}
	}
	return out, nil
}

// setBy reports whether a layer that sets keys sets key: the key
// itself, or an object or array around it.
func setBy(keys map[string]bool, key string) bool {
	for {
		if keys[key] {
			return true
		}
		i := strings.LastIndex(key, keySep)
		if i < 0 {
			return false
		}
		key = key[:i]
	}
}

// emptyObject is an object without members, which is a leaf.
const emptyObject = "{}"

// flatten calls leaf for every leaf of the JSON object raw, in document
// order, with its dotted key and compact value.
func flatten(raw []byte, leaf func(key, val string)) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	return walk(dec, "", leaf)
}

func walk(dec *json.Decoder, prefix string, leaf func(key, val string)) error {
	start, err := dec.Token()
	if err != nil {
		return err
	}
	if d, ok := start.(json.Delim); !ok || d != '{' {
		return fmt.Errorf("%s: not an object", prefix)
	}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		name, ok := tok.(string)
		if !ok {
			return fmt.Errorf("%s: bad key", prefix)
		}
		key := name
		if prefix != "" {
			key = prefix + keySep + name
		}
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return err
		}
		var buf bytes.Buffer
		if err := json.Compact(&buf, val); err != nil {
			return err
		}
		if compact := buf.Bytes(); len(compact) > len(emptyObject) && compact[0] == '{' {
			if err := walk(json.NewDecoder(bytes.NewReader(compact)), key, leaf); err != nil {
				return err
			}
			continue
		}
		leaf(key, buf.String())
	}
	if _, err := dec.Token(); err != nil && err != io.EOF {
		return err
	}
	return nil
}
