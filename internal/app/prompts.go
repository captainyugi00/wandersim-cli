package app

import (
	"context"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/adapters/promptdir"
	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/control"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/sysprompt"
)

// editorEnv are the variables naming the user's editor, first wins.
var editorEnv = []string{"VISUAL", "EDITOR"}

// newBook opens the prompt library: the user's under the state dir, the
// project's under the workspace. Assignments are saved to settings.
func newBook(ctx context.Context, cfg config.Config, d dirs) (*sysprompt.Book, error) {
	lib := promptdir.New(
		filepath.Join(d.State, filepath.FromSlash(cfg.Prompts.Dir)),
		filepath.Join(d.Workspace, filepath.FromSlash(cfg.Prompts.ProjectDir)),
	)
	book := sysprompt.New(lib, config.File{Path: d.Settings}, cfg.Prompts)
	return book, book.Reload(ctx)
}

// promptBrowser sizes /prompts and names the library's directories as
// the user configured them.
func promptBrowser(cfg config.Config) commands.PromptBrowser {
	where := strings.Join([]string{cfg.State.Dir + "/" + cfg.Prompts.Dir, cfg.Prompts.ProjectDir}, ", ")
	return commands.PromptBrowser{Rows: cfg.UI.PickerRows, Preview: cfg.Prompts.PreviewLines, Where: where}
}

// editor is the command line that edits a file: $VISUAL or $EDITOR, else
// the configured one for this OS.
func editor(cfg config.Prompts, getenv func(string) string) []string {
	for _, key := range editorEnv {
		if argv := strings.Fields(getenv(key)); len(argv) > 0 {
			return argv
		}
	}
	return cfg.Editor.For(runtime.GOOS)
}

// promptHost is /prompts' host: the book, and the controller for the
// current model.
type promptHost struct {
	*sysprompt.Book
	ctl *control.Controller
}

// Model implements commands.PromptHost.
func (h promptHost) Model() domain.Model { return h.ctl.Model() }
