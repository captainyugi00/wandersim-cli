package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// keySep separates the segments of a settings key such as "ui.theme".
const keySep = "."

// File permissions for the settings file and its directory.
const (
	settingsPerm    = 0o600
	settingsDirPerm = 0o700
)

// Patch sets key (for example "ui.theme") to value in the settings file
// and keeps every other setting as it is. The result must load over the
// defaults and validate, or nothing is written. The file is replaced
// atomically.
func (f File) Patch(key string, value any) error {
	raw, err := f.Read()
	if err != nil {
		return fmt.Errorf("config: %s: %w", f.Path, err)
	}
	root := map[string]any{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &root); err != nil {
			return fmt.Errorf("config: %s: %w", f.Path, err)
		}
	}
	val, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("config: %s: %w", key, err)
	}
	if err := setPath(root, strings.Split(key, keySep), val, true); err != nil {
		return fmt.Errorf("config: %s: %w", key, err)
	}
	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	if _, err := Load(Bytes{Label: f.Path, Data: out}); err != nil {
		return err
	}
	return writeAtomic(f.Path, append(out, '\n'))
}

func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, settingsDirPerm); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".*")
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // gone after a successful rename
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("config: %w", err)
	}
	if err := tmp.Chmod(settingsPerm); err != nil && !os.IsPermission(err) {
		_ = tmp.Close()
		return fmt.Errorf("config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	return nil
}

// ErrNoSetting reports a key that names no setting.
var ErrNoSetting = errors.New("no such setting")

// Lookup returns the value of key (for example "ui.fps") in c, as JSON.
func Lookup(c Config, key string) (json.RawMessage, error) {
	raw, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	for _, seg := range strings.Split(key, keySep) {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(raw, &obj); err != nil {
			return nil, fmt.Errorf("%w: %s", ErrNoSetting, key)
		}
		next, ok := obj[seg]
		if !ok {
			return nil, fmt.Errorf("%w: %s", ErrNoSetting, key)
		}
		raw = next
	}
	return raw, nil
}
