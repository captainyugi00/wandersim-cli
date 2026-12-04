package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// PromptsFile is the embedded file of built-in prompts.
const PromptsFile = "prompts.json"

// DefaultFile is the built-in system prompt every agent starts with.
const DefaultFile = "system.md"

// Prompts are the built-in instructions the CLI sends on its own behalf.
type Prompts struct {
	// Default is the built-in system prompt, read from DefaultFile. It
	// comes first; the user's prompt adds to it.
	Default string `json:"-"`
	// Compact asks the model for a summary that replaces the context.
	Compact string `json:"compact"`
	// Btw frames a side question that stays out of the conversation.
	Btw string `json:"btw"`
	// Goal states the session's goal in the system prompt; %s is the goal.
	Goal string `json:"goal"`
	// MailUser frames a letter the user sent while joining the agent's
	// conversation; %s is the text.
	MailUser string `json:"mail_user"`
	// MailPeer frames a letter from another agent; %s is the sender,
	// then the text.
	MailPeer string `json:"mail_peer"`
	// MailRun frames a run's report, which arrives when the run ends;
	// %s is the report.
	MailRun string `json:"mail_run"`
}

// letter frames l as the text the model reads.
func (p Prompts) letter(l domain.Letter) string {
	switch l.From {
	case domain.You:
		return fmt.Sprintf(p.MailUser, l.Text)
	case domain.Runs:
		return fmt.Sprintf(p.MailRun, l.Text)
	}
	return fmt.Sprintf(p.MailPeer, l.From, l.Text)
}

// LoadPrompts reads the built-in prompts and the default system prompt.
// Every prompt is required.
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
	if p.Compact == "" || p.Btw == "" || p.Goal == "" || p.MailUser == "" || p.MailPeer == "" || p.MailRun == "" {
		return Prompts{}, fmt.Errorf("chat: %s: compact, btw, goal, mail_user, mail_peer and mail_run are required", PromptsFile)
	}
	def, err := fs.ReadFile(fsys, DefaultFile)
	if err != nil {
		return Prompts{}, err
	}
	if p.Default = strings.TrimSpace(string(def)); p.Default == "" {
		return Prompts{}, fmt.Errorf("chat: %s is empty", DefaultFile)
	}
	return p, nil
}

// partSep separates the parts of a system prompt.
const partSep = "\n\n"

// system is the system prompt for settings s, in a fixed order: the
// built-in prompt, the user's prompt as written, the CLI's runtime
// manual, the environment, and the goal if one is set. What changes
// least comes first, so a cached prefix survives most turns.
func (c *Conversation) system(s Settings) string {
	parts := make([]string, 0, systemParts)
	for _, p := range []string{c.Prompts.Default, s.Prompt, s.System, s.Env} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	if s.Goal != "" {
		parts = append(parts, fmt.Sprintf(c.Prompts.Goal, s.Goal))
	}
	return strings.Join(parts, partSep)
}

// systemParts is the most parts a system prompt has.
const systemParts = 5

// current is s with the environment as it is now.
func (c *Conversation) current(ctx context.Context, s Settings) Settings {
	if c.Env != nil {
		s.Env = c.Env(ctx, s.Model.ID)
	}
	return s
}
