package app

import (
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/mailbox"
	"github.com/captainyugi00/wandersim-cli/internal/mw/roster"
	"github.com/captainyugi00/wandersim-cli/internal/mw/worktree"
)

// agentsHost is /agents' host: the roster's live state, the mailboxes
// the user writes into, and each agent's worktree diff.
type agentsHost struct {
	*roster.Roster
	mail  *mailbox.Mailboxes
	trees *agentTrees
}

// Post implements commands.AgentsHost: the user writes to an agent.
func (h agentsHost) Post(to domain.AgentID, text string) error {
	return h.mail.Post(domain.You, to, text)
}

// Diff implements commands.AgentsHost: the change in the worktree the
// agent owns, if it has one.
func (h agentsHost) Diff(id domain.AgentID) (domain.DiffStat, bool) {
	if h.trees == nil {
		return domain.DiffStat{}, false
	}
	for _, t := range h.trees.diffs.Targets() {
		if t.ID != worktree.WorkspaceID && t.Owner == id {
			return t.Stat, true
		}
	}
	return domain.DiffStat{}, false
}
