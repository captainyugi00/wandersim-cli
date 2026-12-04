package consent

import "context"

// Next is what the user does with a finished run's branch.
type Next uint8

// The choices, in the order the card shows them.
const (
	// NextApply merges the branch into the workspace's current branch.
	NextApply Next = iota
	// NextReview opens /diff and keeps the branch for /merge.
	NextReview
	// NextKeep keeps the branch for /merge.
	NextKeep
)

// Applied is how an apply went, in words for the user.
type Applied struct {
	Text string
	OK   bool
}

// Offer asks what to do with a finished run's branch (swarm.apply).
type Offer struct {
	Label  string
	Branch string
	// Apply merges the branch. The shell runs it when the user picks
	// NextApply and shows what it says.
	Apply func(ctx context.Context) Applied
	// Done, when set, is an apply that already happened (swarm.apply
	// auto): the card shows it and asks nothing.
	Done *Applied
}

// Reply is the user's choice and, for NextApply, how the apply went.
type Reply struct {
	Next    Next
	Applied Applied
}

// Offerer puts the offer to the user.
type Offerer interface {
	Offer(ctx context.Context, o Offer) (Reply, error)
}
