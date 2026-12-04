package domain

import "github.com/captainyugi00/wandersim-cli/internal/enum"

// SetupStage is one step of provisioning the sidecar's Python
// environment (`wandersim setup`, or the shell's first start).
type SetupStage uint8

// Setup stages, in order.
const (
	// SetupFind looks for uv or a Python interpreter to build on.
	SetupFind SetupStage = iota
	// SetupCreate creates the private virtual environment.
	SetupCreate
	// SetupInstall installs the pinned sidecar dependencies into it.
	SetupInstall
	// SetupVerify imports them with the new interpreter.
	SetupVerify
	// SetupDone means the environment is ready.
	SetupDone
)

var setupStages = enum.New[SetupStage]("setup stage", "find", "create", "install", "verify", "done")

func (s SetupStage) String() string { return setupStages.Name(s) }

// Valid reports whether s is a declared stage.
func (s SetupStage) Valid() bool { return setupStages.Valid(s) }

// SetupStages lists every stage in order.
func SetupStages() []SetupStage { return setupStages.All() }
