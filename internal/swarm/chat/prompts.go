package chat

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
)

// PromptsFile is the embedded file of built-in prompts.
const PromptsFile = "prompts.json"

// Prompts are the built-in instructions the CLI sends on its own behalf.
type Prompts struct {
	// Compact asks the model for a summary that replaces the context.
	Compact string `json:"compact"`
	// Btw frames a side question that stays out of the conversation.
	Btw string `json:"btw"`
}

// LoadPrompts reads the built-in prompts. Every prompt is required.
func LoadPrompts(fsys fs.FS) (Prompts, error) {
	raw, err := fs.ReadFile(fsys, PromptsFile)
	if err != nil {
		return Prompts{}, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var p Prompts
	if err := dec.Decode(&p); err != nil {
		return Prompts{}, fmt.Errorf("chat: %s: %w", PromptsFile, err)
	}
	if p.Compact == "" || p.Btw == "" {
		return Prompts{}, fmt.Errorf("chat: %s: compact and btw are required", PromptsFile)
	}
	return p, nil
}
