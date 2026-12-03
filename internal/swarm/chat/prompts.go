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
	// Goal states the session's goal in the system prompt; %s is the goal.
	Goal string `json:"goal"`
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
	if p.Compact == "" || p.Btw == "" || p.Goal == "" {
		return Prompts{}, fmt.Errorf("chat: %s: compact, btw and goal are required", PromptsFile)
	}
	return p, nil
}

// system is the system prompt for settings s: the configured prompt, then
// the goal if one is set.
func (c *Conversation) system(s Settings) string {
	if s.Goal == "" {
		return s.System
	}
	goal := fmt.Sprintf(c.Prompts.Goal, s.Goal)
	if s.System == "" {
		return goal
	}
	return s.System + "\n\n" + goal
}
