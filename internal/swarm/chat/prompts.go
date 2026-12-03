package chat

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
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
	// NoPrompt tells the model the user chose no system prompt for it, so
	// it says so in its first reply; %s is the model.
	NoPrompt string `json:"no_prompt"`
	// MailUser frames a letter the user sent while joining the agent's
	// conversation; %s is the text.
	MailUser string `json:"mail_user"`
	// MailPeer frames a letter from another agent; %s is the sender,
	// then the text.
	MailPeer string `json:"mail_peer"`
}

// letter frames l as the text the model reads.
func (p Prompts) letter(l domain.Letter) string {
	if l.From == domain.You {
		return fmt.Sprintf(p.MailUser, l.Text)
	}
	return fmt.Sprintf(p.MailPeer, l.From, l.Text)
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
	if p.Compact == "" || p.Btw == "" || p.Goal == "" || p.NoPrompt == "" || p.MailUser == "" || p.MailPeer == "" {
		return Prompts{}, fmt.Errorf("chat: %s: compact, btw, goal, no_prompt, mail_user and mail_peer are required", PromptsFile)
	}
	return p, nil
}

// partSep separates the parts of a system prompt.
const partSep = "\n\n"

// system is the system prompt for settings s: the user's prompt as
// written, then the CLI's runtime manual, the notice that there is none
// when the settings ask for it, and the goal if one is set.
func (c *Conversation) system(s Settings) string {
	parts := make([]string, 0, systemParts)
	for _, p := range []string{s.Prompt, s.System} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	if s.Warn && c.Prompts.NoPrompt != "" {
		parts = append(parts, fmt.Sprintf(c.Prompts.NoPrompt, s.Model.ID))
	}
	if s.Goal != "" {
		parts = append(parts, fmt.Sprintf(c.Prompts.Goal, s.Goal))
	}
	return strings.Join(parts, partSep)
}

// systemParts is the most parts a system prompt has.
const systemParts = 4
