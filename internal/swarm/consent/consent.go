// Package consent holds the questions a swarm puts to the user: before
// a swarm the model asked for starts (swarm.ask_first), run it, and with
// how many agents, or decline; after a run with changes (swarm.apply),
// apply its branch, review it or keep it. The shell's prompt bridge
// answers both.
package consent

import "context"

// Question asks whether a task runs as a swarm.
type Question struct {
	Task string
	// Agents is the size the planner proposed.
	Agents int
}

// Answer is the user's choice. Swarm false means the user declined;
// Agents is the size they chose.
type Answer struct {
	Swarm  bool
	Agents int
}

// Asker puts the question to the user.
type Asker interface {
	Consent(ctx context.Context, q Question) (Answer, error)
}
