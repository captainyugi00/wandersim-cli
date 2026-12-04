package domain

import "time"

// You is the sender of letters the person at the keyboard writes to an
// agent when they join its conversation.
const You AgentID = "you"

// Runs is the sender of the letters that carry a swarm run's report to
// the agent that started it.
const Runs AgentID = "runs"

// Letter is a message waiting in an agent's mailbox: from a peer
// (send_message) or from the user (You).
type Letter struct {
	From AgentID
	Text string
	At   time.Time
}

// MailDelivered reports a letter injected into an agent's conversation
// at a turn boundary and recorded in its transcript. Meta.Agent is the
// recipient.
type MailDelivered struct {
	Meta
	From AgentID
	Text string
}

func (MailDelivered) isEvent() {}
