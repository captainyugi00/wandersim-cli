package commands

import (
	"context"
	"iter"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// Outcome is what a command asks the shell to do. It is a sealed sum.
type Outcome interface{ isOutcome() }

// Notice shows a line in the transcript.
type Notice struct {
	Text string
	Tone kit.Tone
}

// Listing shows rows of key and value, like /help.
type Listing struct {
	Rows []Row
}

// Row is one listing row.
type Row struct {
	Key   string
	Value string
}

// Submit sends text to the agent as if the user typed it.
type Submit struct{ Text string }

// Quit leaves the shell.
type Quit struct{}

// None changes nothing visible.
type None struct{}

// Open shows an interactive view above the prompt until it closes.
type Open struct{ View View }

// Restyle repaints the shell with another kit, for a theme change.
type Restyle struct{ Kit *kit.Kit }

// Stream runs like a turn: its chunks stream into the transcript, esc
// interrupts it, and a failure can be retried.
type Stream struct {
	Run func(ctx context.Context) iter.Seq2[domain.Chunk, error]
	// Aside marks a stream that leaves the conversation alone, such as
	// a side question: while a turn runs it streams beside the turn
	// instead of waiting, and nothing queued waits for it.
	Aside bool
}

// Replay replaces the transcript on screen with a stored one, as when a
// session is resumed.
type Replay struct {
	Messages []domain.Message
}

// Loop runs Prompt now and again until stopped: every Every from the
// start of the previous run, or, with Every zero, Gap after each run
// ends. It stops after MaxRuns runs, or when a run fails or is
// interrupted.
type Loop struct {
	Prompt  string
	Every   time.Duration
	Gap     time.Duration
	MaxRuns int
}

// LoopStop ends the running loop.
type LoopStop struct{}

// Reset empties the transcript on screen and shows the welcome again.
type Reset struct{}

// Batch applies several outcomes in order.
type Batch []Outcome

// Edit hands the terminal to the user's editor on Path. When the editor
// exits, the shell applies Then with its error, if any.
type Edit struct {
	Path string
	Then func(ctx context.Context, err error) Outcome
}

// Task runs Run off the update loop, for work that waits on the
// network, and applies the outcome it returns. ctx ends when the shell
// does.
type Task struct {
	Run func(ctx context.Context) Outcome
}

// Failure shows Err in the transcript. An error from the wandersim API
// gets the shell's guidance card for its code, as a failed turn does.
type Failure struct{ Err error }

func (Task) isOutcome()     {}
func (Failure) isOutcome()  {}
func (Notice) isOutcome()   {}
func (Listing) isOutcome()  {}
func (Submit) isOutcome()   {}
func (Quit) isOutcome()     {}
func (None) isOutcome()     {}
func (Open) isOutcome()     {}
func (Restyle) isOutcome()  {}
func (Batch) isOutcome()    {}
func (Reset) isOutcome()    {}
func (Stream) isOutcome()   {}
func (Replay) isOutcome()   {}
func (Loop) isOutcome()     {}
func (LoopStop) isOutcome() {}
func (Edit) isOutcome()     {}
