package app

import (
	"encoding/json"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// Keys whose choices come from content rather than the settings list.
const (
	modelKey  = "model.default"
	effortKey = "model.effort"
	applyKey  = "swarm.apply"
	failKey   = "swarm.on_step_failure"
)

// settingsHost is /config's host: it reads the effective configuration
// from the same sources the shell started with, and writes the settings
// file.
type settingsHost struct {
	file    config.File
	sources []config.Source
	models  []domain.Model
}

func newSettingsHost(file config.File, models []domain.Model) *settingsHost {
	return &settingsHost{file: file, sources: []config.Source{file, config.Env{}}, models: models}
}

// Value implements commands.ConfigHost.
func (h *settingsHost) Value(key string) (string, error) {
	cfg, err := config.Load(h.sources...)
	if err != nil {
		return "", err
	}
	raw, err := config.Lookup(cfg, key)
	if err != nil {
		return "", err
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, nil
	}
	return string(raw), nil
}

// Choices implements commands.ConfigHost.
func (h *settingsHost) Choices(key string) []string {
	var out []string
	switch key {
	case modelKey:
		for _, m := range h.models {
			out = append(out, string(m.ID))
		}
	case effortKey:
		for _, e := range domain.Efforts() {
			out = append(out, e.String())
		}
	case applyKey:
		for _, a := range config.ApplyModes() {
			out = append(out, a.String())
		}
	case failKey:
		for _, f := range config.StepFailures() {
			out = append(out, f.String())
		}
	}
	return out
}

// Set implements commands.ConfigHost. raw that reads as JSON (true, 60,
// 0.85) is stored as that; anything else is stored as text ("2m").
func (h *settingsHost) Set(key, raw string) error {
	var v any
	if json.Unmarshal([]byte(raw), &v) != nil {
		v = raw
	}
	return h.file.Patch(key, v)
}

// Path implements commands.ConfigHost.
func (h *settingsHost) Path() string { return h.file.Path }
