// Package config holds the typed configuration of the CLI. Defaults are
// embedded from defaults.json; user, project and environment layers
// override them field by field. See docs/adr/0003.
package config

import (
	_ "embed"
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/enum"
)

//go:embed defaults.json
var defaultsJSON []byte

// Config is the complete, validated configuration. Pass it by value: it
// is immutable after [Load] returns.
type Config struct {
	UI        UI        `json:"ui"`
	Runtime   Runtime   `json:"runtime"`
	Files     Files     `json:"files"`
	Bus       Bus       `json:"bus"`
	State     State     `json:"state"`
	Transport Transport `json:"transport"`
	Context   Context   `json:"context"`
	Loop      Loop      `json:"loop"`
	Swarm     Swarm     `json:"swarm"`
	Mock      Mock      `json:"mock"`
	// API configures the wandersim API and which provider answers.
	API   API   `json:"api"`
	Retry Retry `json:"retry"`
	Model Model `json:"model"`
	// Permissions are the consent rules for tool calls.
	Permissions Permissions `json:"permissions"`
	Tools       Tools       `json:"tools"`
	World       World       `json:"world"`
	Liveness    Liveness    `json:"liveness"`
	Browser     Browser     `json:"browser"`
	// Introspection bounds what agents can read about the CLI itself.
	Introspection Introspection `json:"introspection"`
	// Mailbox bounds agents' mailboxes.
	Mailbox Mailbox `json:"mailbox"`
	// Roster bounds what the agent views keep about each agent.
	Roster Roster `json:"roster"`
	// Processes bounds the registry of commands agents start.
	Processes Processes `json:"processes"`
	Worktree  Worktree  `json:"worktree"`
	Update    Update    `json:"update"`
	Prompts   Prompts   `json:"prompts"`
	MCP       MCP       `json:"mcp"`
	// Auth is where /login keeps the API key.
	Auth Auth `json:"auth"`
}

// Auth says where /login keeps the wandersim API key and where the
// sign-in copy points. The environment variable api.key_env wins over
// the key file. The key itself is never part of the configuration.
type Auth struct {
	// KeyFile is the file /login saves the key to, relative to the state
	// directory.
	KeyFile string `json:"key_file"`
	// KeyPrefix starts every key; /login refuses anything else.
	KeyPrefix string `json:"key_prefix"`
	// CheckTimeout bounds the request /login checks a key with.
	CheckTimeout Duration `json:"check_timeout"`
	Links        Links    `json:"links"`
}

// Links are the wandersim pages the sign-in and error copy point at.
type Links struct {
	Dashboard string `json:"dashboard"`
	Billing   string `json:"billing"`
	Support   string `json:"support"`
	SignUp    string `json:"sign_up"`
}

// MCP lists the Model Context Protocol servers /mcp manages, by name.
type MCP struct {
	Servers map[domain.MCPServerName]domain.MCPServer `json:"servers"`
}

// Introspection bounds the self-awareness tools.
type Introspection struct {
	// EventHistory is how many recent events the journal keeps.
	EventHistory int `json:"event_history"`
	// MaxEvents caps the events one read_events call returns.
	MaxEvents int `json:"max_events"`
	// MaxEventSize caps one event as the model sees it; larger events
	// are summarised.
	MaxEventSize ByteSize `json:"max_event_size"`
}

// Mailbox bounds every agent's mailbox.
type Mailbox struct {
	// Capacity is the most letters one box holds before its agent takes
	// them; a full box refuses new letters.
	Capacity int `json:"capacity"`
	// MaxLetter caps one letter's text.
	MaxLetter ByteSize `json:"max_letter"`
}

// Roster bounds the live state /agents shows for every agent.
type Roster struct {
	// History caps one agent's log of text, thinking, tool calls and
	// messages; the oldest text goes first.
	History ByteSize `json:"history"`
	// MaxAgents caps the agents kept; finished ones are forgotten first.
	MaxAgents int `json:"max_agents"`
	// MaxRuns caps the swarm runs kept; ended ones are forgotten first,
	// with their agents.
	MaxRuns int `json:"max_runs"`
	// PreviewRunes caps a tool call's argument preview, and an agent's
	// current activity line.
	PreviewRunes int `json:"preview_runes"`
}

// Processes bounds the registry of commands agents start (mw/procs).
type Processes struct {
	// MaxFinished caps the ended commands kept; running ones always are.
	MaxFinished int `json:"max_finished"`
	// MaxCommand caps a shown command line, in characters.
	MaxCommand int `json:"max_command"`
	// Tail caps the output kept per command; the newest stays.
	Tail ByteSize `json:"tail"`
	// LongAfter marks a command running longer as long-running.
	LongAfter Duration `json:"long_after"`
	// StaleAfter marks a running command silent longer (no output) as
	// stale.
	StaleAfter Duration `json:"stale_after"`
}

// Liveness configures how the middleware finds and reaps hung agents.
type Liveness struct {
	// Sweep is how often silences are checked while agents are tracked.
	Sweep Duration `json:"sweep"`
	// StaleAfter is the silence after which an agent is marked stale.
	StaleAfter Duration `json:"stale_after"`
	// ReapAfter is the further silence, once stale, after which the
	// agent is reaped: its context is cancelled and its resources freed.
	ReapAfter Duration `json:"reap_after"`
}

// Browser configures browsing through obscura (docs/adr/0005).
type Browser struct {
	// Obscura is the path to the obscura binary; empty searches PATH,
	// then the release `wandersim setup` installed.
	Obscura string `json:"obscura"`
	// Provision lets `wandersim setup`, and the shell in the background,
	// install the pinned obscura release when none is found. The CLI
	// never fetches a browser at call time.
	Provision bool `json:"provision"`
	// Variant is the obscura build setup installs.
	Variant domain.BrowserVariant `json:"variant"`
	// InstallDir is where installed releases go: relative to the state
	// directory, or "~"-based.
	InstallDir string `json:"install_dir"`
	// DownloadTimeout bounds downloading and unpacking a release;
	// MaxDownload caps the archive and each file in it.
	DownloadTimeout Duration `json:"download_timeout"`
	MaxDownload     ByteSize `json:"max_download"`
	// Ports bounds the loopback ports obscura may listen on.
	Ports PortRange `json:"ports"`
	// Stealth starts obscura with --stealth (anti-fingerprinting and
	// tracker blocking; needs a stealth build).
	Stealth bool `json:"stealth"`
	// AllowPrivateNetwork lets pages load loopback and LAN addresses,
	// such as a local dev server.
	AllowPrivateNetwork bool `json:"allow_private_network"`
	// StartTimeout bounds how long obscura gets to open its CDP port;
	// ReadyPoll is how often the port is tried meanwhile.
	StartTimeout Duration `json:"start_timeout"`
	ReadyPoll    Duration `json:"ready_poll"`
	// IdleTimeout stops obscura after this long without a browser call.
	IdleTimeout Duration `json:"idle_timeout"`
	// MaxMessage caps one CDP message; screenshots are the largest.
	MaxMessage ByteSize `json:"max_message"`
	// ConsoleBuffer and NetworkBuffer are how many console messages and
	// requests each tab keeps.
	ConsoleBuffer int `json:"console_buffer"`
	NetworkBuffer int `json:"network_buffer"`
	// CallTimeout bounds one browser tool call; MaxResult caps the text
	// it returns to the model.
	CallTimeout Duration `json:"call_timeout"`
	MaxResult   ByteSize `json:"max_result"`
	// ReadMaxNodes, ReadMaxText and ReadMaxDepth bound browser_read_page:
	// lines, characters per name, and indentation depth.
	ReadMaxNodes int `json:"read_max_nodes"`
	ReadMaxText  int `json:"read_max_text"`
	ReadMaxDepth int `json:"read_max_depth"`
	// FindMaxMatches caps browser_find's results.
	FindMaxMatches int `json:"find_max_matches"`
	// ScrollStep is how far browser_scroll moves without an amount, in
	// CSS pixels.
	ScrollStep int `json:"scroll_step"`
	// LiveView captures the page after every acting tool, for the live
	// page view.
	LiveView bool `json:"live_view"`
}

// PortRange is an inclusive range of TCP ports.
type PortRange struct {
	First int `json:"first"`
	Last  int `json:"last"`
}

// Update configures checking GitHub Releases for new versions.
type Update struct {
	Policy  domain.UpdatePolicy  `json:"policy"`
	Channel domain.UpdateChannel `json:"channel"`
	// Repo is the GitHub repository releases come from, as owner/name.
	Repo string `json:"repo"`
	// API is the GitHub REST API base URL.
	API string `json:"api"`
	// CheckInterval is how long a check's answer is reused before the
	// CLI asks GitHub again.
	CheckInterval Duration `json:"check_interval"`
	// CheckTimeout bounds one check, so a slow network never lingers.
	CheckTimeout Duration `json:"check_timeout"`
	// Releases is how many recent releases one check reads.
	Releases int `json:"releases"`
	// MaxMetadata caps the release listing read from the API.
	MaxMetadata ByteSize `json:"max_metadata"`
	// MaxRedirects bounds the redirects one request follows.
	MaxRedirects int `json:"max_redirects"`
	// Archive names a release archive without its extension;
	// {version}, {os} and {arch} are filled in. It must match the
	// name_template in .goreleaser.yaml.
	Archive string `json:"archive"`
	// Formats is the archive format by GOOS, with "default" for the rest.
	Formats map[string]domain.ArchiveFormat `json:"formats"`
	// Binary is the executable's name inside the archive, without the
	// OS's executable suffix.
	Binary string `json:"binary"`
	// Checksums is the release's SHA-256 checksums asset.
	Checksums string `json:"checksums"`
	// MaxDownload caps an archive, and the binary unpacked from it.
	MaxDownload ByteSize `json:"max_download"`
	// DownloadTimeout bounds downloading and installing one update.
	DownloadTimeout Duration `json:"download_timeout"`
}

// DefaultFormat is the Formats key used when the OS has no entry.
const DefaultFormat = "default"

// FormatFor returns the archive format for goos.
func (u Update) FormatFor(goos string) domain.ArchiveFormat {
	if f, ok := u.Formats[goos]; ok {
		return f
	}
	return u.Formats[DefaultFormat]
}

// Tools bounds what the coding tools return and run.
type Tools struct {
	ReadMaxLines    int      `json:"read_max_lines"`
	ListMaxEntries  int      `json:"list_max_entries"`
	GrepMaxMatches  int      `json:"grep_max_matches"`
	GrepMaxFileSize ByteSize `json:"grep_max_file_size"`
	// SkipDirs are directory names that listing and search never enter.
	SkipDirs       []string `json:"skip_dirs"`
	ShellTimeout   Duration `json:"shell_timeout"`
	ShellMaxOutput ByteSize `json:"shell_max_output"`
	// ShellStream is how often a running command's new output is shown
	// in its turn: output is batched over this interval.
	ShellStream Duration `json:"shell_stream"`
	// Shell is the command line that runs a shell command, by GOOS; the
	// command is appended as the last argument.
	Shell ByOS `json:"shell"`
}

// ShellFor returns the shell command line for goos.
func (t Tools) ShellFor(goos string) []string { return t.Shell.For(goos) }

// ByOS is a command line per GOOS, with "default" for the rest.
type ByOS map[string][]string

// For returns the command line for goos.
func (b ByOS) For(goos string) []string {
	if s, ok := b[goos]; ok {
		return s
	}
	return b[DefaultShell]
}

// DefaultShell is the ByOS key used when the OS has no entry.
const DefaultShell = "default"

// Prompts configure the system prompt library and which prompt each
// model runs with.
type Prompts struct {
	// Dir is the user's library, relative to the state directory.
	Dir string `json:"dir"`
	// ProjectDir is the project's library, relative to the workspace. Its
	// prompts win over the user's of the same name.
	ProjectDir string `json:"project_dir"`
	// Default is the user prompt of models without one of their own;
	// empty means none. Every model also runs the built-in prompt.
	Default domain.PromptName `json:"default"`
	// Assign maps a model to its prompt.
	Assign map[domain.ModelID]domain.PromptName `json:"assign"`
	// Editor edits a prompt file, by GOOS; the file is appended. $VISUAL
	// or $EDITOR win when set.
	Editor ByOS `json:"editor"`
	// PreviewLines caps the prompt text /prompts previews.
	PreviewLines int `json:"preview_lines"`
}

// Permissions decide which tool calls run without asking. Deny wins over
// allow; anything neither names asks when its effect is in Ask.
type Permissions struct {
	Ask   []domain.ToolEffect `json:"ask"`
	Allow []domain.ToolName   `json:"allow"`
	Deny  []domain.ToolName   `json:"deny"`
	// AllowSites and DenySites are sites the browser tools may act on
	// without asking, or never. A site covers its subdomains.
	AllowSites []string `json:"allow_sites"`
	DenySites  []string `json:"deny_sites"`
}

// Model configures which model answers and how hard it thinks.
type Model struct {
	// Default is the model a new session uses; it must be in the
	// catalogue. Empty picks the catalogue's first model.
	Default domain.ModelID `json:"default"`
	Effort  domain.Effort  `json:"effort"`
}

// UI configures rendering and motion.
type UI struct {
	Theme        string   `json:"theme"`
	FPS          int      `json:"fps"`
	Animations   bool     `json:"animations"`
	ShowThinking bool     `json:"show_thinking"`
	CaretPeriod  Duration `json:"caret_period"`
	RiseDuration Duration `json:"rise_duration"`
	// Mouse enables wheel scrolling and clickable cards. Terminals then
	// need shift+drag to select text.
	Mouse bool `json:"mouse"`
	// PromptMaxRows caps how tall the prompt grows before it scrolls.
	PromptMaxRows int `json:"prompt_max_rows"`
	// ScrollStep is how many lines one wheel notch or arrow scroll moves.
	ScrollStep int `json:"scroll_step"`
	// PaletteRows caps how many commands the palette lists.
	PaletteRows int `json:"palette_rows"`
	// PickerRows caps how many items a picker view lists at once.
	PickerRows int `json:"picker_rows"`
	// PriceBarWidth is the width of price bars in model lists.
	PriceBarWidth int `json:"price_bar_width"`
	// PanelWidth caps receipt-style panels such as /usage.
	PanelWidth int `json:"panel_width"`
	// MeterBarWidth is the width of resource bars.
	MeterBarWidth int `json:"meter_bar_width"`
	// MeterRefresh is how often live panels reread the meters.
	MeterRefresh Duration `json:"meter_refresh"`
	// ContextGrid sizes /context's grid of the context window.
	ContextGrid GridSize `json:"context_grid"`
	// HistorySize is how many submitted prompts up/down can recall.
	HistorySize int `json:"history_size"`
	// DiffRows is how many diff lines the diff viewer shows at once.
	DiffRows int `json:"diff_rows"`
	// TabWidth is how many columns a tab expands to in the diff viewer
	// and in answers' code blocks.
	TabWidth int `json:"tab_width"`
	// SwarmRows caps how many steps of one layer a swarm turn lists.
	SwarmRows int `json:"swarm_rows"`
	// Page is the live page view beside the transcript.
	Page PageView `json:"page"`
	// Queue holds prompts sent while a turn runs.
	Queue Queue `json:"queue"`
	// StatusBar is what the status bar under the prompt shows, in order,
	// and which items a narrow terminal drops first.
	StatusBar []StatusSlot `json:"status_bar"`
	// ModeLine is what the mode line under the prompt shows after the
	// permission mode, in the same terms. An item shows on one of the
	// two, never both.
	ModeLine []StatusSlot `json:"mode_line"`
	// Workflows lays out the /workflows screen.
	Workflows Workflows `json:"workflows"`
	// Dock is the thread list under the mode line: the main thread, the
	// agents of every listed swarm and the commands they started.
	Dock Dock `json:"dock"`
	// Layout is the screen's vertical rhythm.
	Layout Layout `json:"layout"`
	// Hero is the site's animated wordmark on the welcome screen.
	Hero Hero `json:"hero"`
	// Output is the output shown under tool calls.
	Output Output `json:"output"`
	// Working paces the working line shown while a turn runs.
	Working Working `json:"working"`
	// WorldPanel is the running swarm's world, shown above the prompt.
	WorldPanel WorldPanel `json:"world_panel"`
}

// Working paces the working line above the prompt: its spinner, the
// shimmer across its verb, and how its token counts catch up.
type Working struct {
	// GlyphInterval is how long each spinner glyph shows; the spinner
	// follows wall time, not frames, so it keeps its pace at any FPS.
	GlyphInterval Duration `json:"glyph_interval"`
	// ShimmerInterval is how long the bright band rests on each letter
	// of the verb; ShimmerWidth is how many letters it spans.
	ShimmerInterval Duration `json:"shimmer_interval"`
	ShimmerWidth    int      `json:"shimmer_width"`
	// CountFrames is about how many frames a token count takes to reach
	// a new value, so it counts up instead of jumping.
	CountFrames int `json:"count_frames"`
}

// Output sizes the output shown under tool calls, such as a command's,
// and bounds what is kept of it.
type Output struct {
	// PreviewLines is how many lines a collapsed command shows: its
	// last ones. Tools that show their first lines say how many in
	// output.json, or show this many.
	PreviewLines int `json:"preview_lines"`
	// MaxInline is the most lines expanded output shows in the
	// transcript; longer output opens in a pager instead.
	MaxInline int `json:"max_inline"`
	// MaxLines caps the lines output keeps for showing; the rest are
	// counted, not shown.
	MaxLines int `json:"max_lines"`
	// MaxBytes caps the streamed output kept per running call; the
	// newest stays.
	MaxBytes ByteSize `json:"max_bytes"`
	// MaxLineRunes cuts longer lines, ending them with an ellipsis.
	MaxLineRunes int `json:"max_line_runes"`
}

// WorldPanel is the live world of a running swarm, shown between the
// transcript and the prompt while a run is active. Show is whether it
// shows by default (a key toggles it); Rows is its height. A terminal
// too short to keep layout.min_transcript_rows with it hides it.
type WorldPanel struct {
	Show bool `json:"show"`
	Rows int  `json:"rows"`
}

// Hero sizes the animated wordmark above the welcome lines. It spans the
// transcript's width and is Rows tall, less on short terminals, which
// keep KeepRows of transcript under it; below MinRows it is hidden.
type Hero struct {
	Rows     int `json:"rows"`
	MinRows  int `json:"min_rows"`
	KeepRows int `json:"keep_rows"`
}

// Layout is the screen's vertical rhythm: the blank rows between its
// blocks and between a turn's parts.
type Layout struct {
	// SectionGap is the blank rows between the transcript, the prompt,
	// the mode line, the thread list and the status bar.
	SectionGap int `json:"section_gap"`
	// EntryGap is the blank rows between transcript entries.
	EntryGap int `json:"entry_gap"`
	// BlockGap is the blank rows between a turn's thinking, text and
	// tool groups; consecutive tool lines stay together.
	BlockGap int `json:"block_gap"`
	// MinTranscriptRows is the transcript a short terminal keeps before
	// the section gaps collapse: spacing goes before content does.
	MinTranscriptRows int `json:"min_transcript_rows"`
}

// Workflows lays out /workflows: the selected swarm's world and the
// list of its agents, beside it on wide terminals and under it on
// narrow ones.
type Workflows struct {
	// SideMinWidth is the narrowest terminal that puts the list beside
	// the world; narrower ones put it below.
	SideMinWidth int `json:"side_min_width"`
	// ListRatio is the list's share of the width beside the world.
	ListRatio float64 `json:"list_ratio"`
	// ListMinRows is the least rows the list keeps under the world.
	ListMinRows int `json:"list_min_rows"`
	// SelectorWidth caps the swarm selector's width.
	SelectorWidth int `json:"selector_width"`
}

// Dock configures the thread list under the mode line.
type Dock struct {
	// MaxRows caps the rows the list takes, its "+N more" line included.
	MaxRows int `json:"max_rows"`
	// Refresh is how often the list rereads its sources while something
	// runs, to move elapsed times and stale marks; idle, it waits.
	Refresh Duration `json:"refresh"`
	// Linger keeps ended swarms and commands listed this long, dim and
	// with their exit status, before they drop.
	Linger Duration `json:"linger"`
	// LingerFailed keeps failed or killed commands and failed swarms
	// listed this long instead, in the error style.
	LingerFailed Duration `json:"linger_failed"`
	// TailRows is how many output lines an opened command shows.
	TailRows int `json:"tail_rows"`
	// CommandKeep is the least cells of a long command a list line
	// keeps before its state and elapsed time give way.
	CommandKeep int `json:"command_keep"`
}

// Queue configures the prompts queued while a turn runs. The queue is
// shell state only: a message reaches the transcript when it is sent,
// and the queue does not outlive the process.
type Queue struct {
	// Max caps how many messages wait.
	Max int `json:"max"`
	// Rows caps how many queued messages show above the prompt.
	Rows int `json:"rows"`
	// Drain says which turn endings send the next queued message.
	Drain QueueDrain `json:"drain"`
}

// QueueDrain is when the queue sends its next message.
type QueueDrain uint8

// Drain policies. DrainSuccess sends the next message only after a turn
// that finished; a failed or interrupted turn keeps the rest queued.
// DrainAlways sends it after any turn.
const (
	DrainSuccess QueueDrain = iota
	DrainAlways
)

var queueDrains = enum.New[QueueDrain]("queue drain", "success", "always")

func (d QueueDrain) String() string                { return queueDrains.Name(d) }
func (d QueueDrain) Valid() bool                   { return queueDrains.Valid(d) }
func (d QueueDrain) MarshalText() ([]byte, error)  { return []byte(d.String()), nil }
func (d *QueueDrain) UnmarshalText(b []byte) error { return queueDrains.Unmarshal(d, b) }

// PageView configures the live page view: what the browser tools see,
// beside the transcript.
type PageView struct {
	// Ratio is the share of the width the pane takes.
	Ratio float64 `json:"ratio"`
	// MinWidth is the narrowest terminal that shows the pane.
	MinWidth int `json:"min_width"`
	// History is how many frames step-through keeps; Pending is how many
	// unread frames wait for the screen before the oldest drop.
	History int `json:"history"`
	Pending int `json:"pending"`
	// LogRows is how many recent actions the pane lists.
	LogRows int `json:"log_rows"`
	// Shades is how many theme shades a screenshot is drawn in, and
	// ShotWidth how many pixels across it is reduced to.
	Shades    int        `json:"shades"`
	ShotWidth int        `json:"shot_width"`
	Colors    ColorDepth `json:"colors"`
}

// GridSize is a grid's columns and rows.
type GridSize struct {
	Cols int `json:"cols"`
	Rows int `json:"rows"`
}

// Runtime configures the middleware governor.
type Runtime struct {
	// Workers caps the pool; workers start on demand and exit when idle.
	Workers int `json:"workers"`
	// Queue bounds tasks waiting for a worker; a full queue applies
	// backpressure to submitters.
	Queue int `json:"queue"`
	// WorkerIdle is how long an idle worker waits before exiting.
	WorkerIdle   Duration `json:"worker_idle"`
	Slots        Slots    `json:"slots"`
	MemoryBudget ByteSize `json:"memory_budget"`
}

// Slots is the concurrency allowance per resource class.
type Slots struct {
	CPU int `json:"cpu"`
	FS  int `json:"fs"`
	Net int `json:"net"`
	// Model bounds concurrent agent turns. API requests in flight are
	// bounded separately, account-wide, by api.max_concurrent.
	Model int `json:"model"`
}

// Files configures the file broker.
type Files struct {
	MaxReadSize      ByteSize `json:"max_read_size"`
	WriteLockStripes int      `json:"write_lock_stripes"`
}

// Bus configures the event bus.
type Bus struct {
	SubscriberBuffer int `json:"subscriber_buffer"`
}

// State configures where sessions and settings live.
type State struct {
	Dir string `json:"dir"`
	// PreviewLength is how many characters of the first prompt a session
	// listing shows.
	PreviewLength int `json:"preview_length"`
}

// Transport configures the wreq-python sidecar.
type Transport struct {
	Python         string   `json:"python"`
	Module         string   `json:"module"`
	Emulation      string   `json:"emulation"`
	StartTimeout   Duration `json:"start_timeout"`
	IdleTimeout    Duration `json:"idle_timeout"`
	RequestTimeout Duration `json:"request_timeout"`
	// StreamBuffer is how many frames one response may queue before the
	// sidecar reader waits for its consumer.
	StreamBuffer int `json:"stream_buffer"`
	// ShutdownGrace is how long the sidecar gets to exit before it is
	// killed.
	ShutdownGrace Duration `json:"shutdown_grace"`
	// Bootstrap provisions a private Python environment for the sidecar
	// when Python lacks wreq.
	Bootstrap Bootstrap `json:"bootstrap"`
}

// Bootstrap configures how the CLI provisions the sidecar's Python
// environment (`wandersim setup`, docs/adr/0007).
type Bootstrap struct {
	// Enabled lets the CLI create and use its private environment. Off,
	// the sidecar always runs on Python as is.
	Enabled bool `json:"enabled"`
	// Dir holds the environments, relative to the state directory.
	Dir string `json:"dir"`
	// Candidates are the interpreters tried, in order, to build the
	// environment on when uv is not available; Python itself comes
	// first.
	Candidates []string `json:"candidates"`
	// MinPython is the oldest Python the sidecar runs on, "3.12".
	MinPython string `json:"min_python"`
	// UV is the uv command preferred for creating the environment; it
	// can fetch a Python of its own. Empty disables uv.
	UV string `json:"uv"`
	// UVPython is the Python request uv creates the environment with, a
	// version or a specifier such as ">=3.12".
	UVPython string `json:"uv_python"`
	// Package is the module the environment must import.
	Package string `json:"package"`
	// ProbeTimeout bounds one interpreter probe.
	ProbeTimeout Duration `json:"probe_timeout"`
	// InstallTimeout bounds the whole provisioning.
	InstallTimeout Duration `json:"install_timeout"`
}

// Loop bounds /loop.
type Loop struct {
	// MinInterval is the shortest interval a loop may run at.
	MinInterval Duration `json:"min_interval"`
	// SelfPacedGap is the pause after each run of a loop without an
	// interval.
	SelfPacedGap Duration `json:"self_paced_gap"`
	// MaxRuns ends a loop after this many runs.
	MaxRuns int `json:"max_runs"`
}

// Context configures context-window management.
type Context struct {
	AutoCompactAt Ratio `json:"auto_compact_at"`
}

// Swarm configures agentic coding.
type Swarm struct {
	// AskFirst puts a consent card up before a swarm or sub-agent the
	// model asked for starts.
	AskFirst bool `json:"ask_first"`
	// Nesting is how many levels below the main agent may start swarms
	// themselves: 0 keeps the swarm and agent tools to the main agent.
	Nesting int `json:"nesting"`
	// AnswerRunes caps each step's answer in the report the swarm and
	// agent tools return to the model.
	AnswerRunes int `json:"answer_runes"`
	// MaxAgents caps agents per swarm; 0 means unlimited.
	MaxAgents int `json:"max_agents"`
	// MaxRuns caps swarm runs live at once in a session, each with its
	// own plan, agents and worktrees. worktree.max_active must exceed
	// it: every run holds one worktree for its merged work.
	MaxRuns int `json:"max_runs"`
	// RetryBudget is how many times a step is tried again after it
	// failed verification or lost the upstream for longer than
	// retry.max_elapsed.
	RetryBudget int `json:"retry_budget"`
	// StepCooldown is the pause before a step whose model calls ran out
	// of retry budget is tried again.
	StepCooldown Duration `json:"step_cooldown"`
	// OnStepFailure says what a run does when a step fails for good:
	// continue (siblings finish, dependants are skipped, the run ends
	// partial) or halt (the layer is cancelled, the run stops).
	OnStepFailure StepFailure `json:"on_step_failure"`
	// MaxSteps caps model calls in one agent turn (each tool round trip
	// is a step), so a looping model cannot run forever.
	MaxSteps int `json:"max_steps"`
	// Worktrees names the step categories whose agents write and so get
	// a git worktree of their own; the others read the run's merged work.
	Worktrees []string `json:"worktrees"`
	// Verify is the shell command each command verifier (build, test,
	// lint) runs in the workspace; it passes when the command exits 0.
	Verify map[string]string `json:"verify"`
	// Planner bounds the model-backed planner.
	Planner SwarmPlanner `json:"planner"`
	// Apply says what happens to a finished run's branch when the caller
	// followed the run: ask (offer apply, review or keep), auto (merge
	// when every verifier passed and the tree is clean, else ask) or
	// never (keep it; /merge applies it).
	Apply ApplyMode `json:"apply"`
	// DeleteMergedBranch deletes a run's branch and worktree once /merge
	// (or an apply from the card) merged it into the workspace.
	DeleteMergedBranch bool `json:"delete_merged_branch"`
	// CommitSubject caps the step brief in an agent commit's subject, in
	// runes, cut on a word boundary; the body keeps the whole brief.
	CommitSubject int `json:"commit_subject"`
	// WakeOnReport gives the main agent a turn as soon as a run it
	// started ends while it is idle, so it acts on the report; false
	// holds the report for the user's next message.
	WakeOnReport bool `json:"wake_on_report"`
	// WaitTimeout caps how long wait_run blocks the model's turn on a
	// run, and is its timeout when the model names none.
	WaitTimeout Duration `json:"wait_timeout"`
}

// SwarmPlanner bounds how the model plans a swarm.
type SwarmPlanner struct {
	// Attempts is how many answers the model gets to write a valid plan;
	// each retry is told what was wrong with the last. Then the run fails.
	Attempts int `json:"attempts"`
	// Proposed caps the steps of a plan whose size the user did not
	// choose (and swarm.max_agents, when set, caps every plan).
	Proposed int `json:"proposed"`
}

// API configures the wandersim API (OpenAI Chat Completions format).
type API struct {
	// Provider picks the model backend: wandersim (the default), which
	// fails loudly without a key, or the scripted mock, only ever when
	// set explicitly.
	Provider domain.ProviderMode `json:"provider"`
	// BaseURL is the API root, without a trailing slash.
	BaseURL string `json:"base_url"`
	// KeyEnv is the environment variable that holds the API key. The key
	// is a secret, never configuration: the environment layer skips it.
	KeyEnv string `json:"key_env"`
	// MaxTokens caps one answer; 0 sends no cap and the API applies its
	// own. The API lowers values above a model's maximum.
	MaxTokens int `json:"max_tokens"`
	// MaxConcurrent is how many API requests may be in flight at once,
	// across every agent and session: the account-wide limit.
	MaxConcurrent int `json:"max_concurrent"`
	// Adaptive shrinks that limit while the upstream is overloaded and
	// grows it back as calls succeed.
	Adaptive APIAdaptive `json:"adaptive"`
	// DefaultContext is the context window assumed for a model the API
	// lists but the embedded catalogue does not know.
	DefaultContext int64 `json:"default_context"`
	// MaxEvent caps one server-sent event of a streamed answer;
	// MaxResponse caps a whole non-streamed body (model list, error).
	MaxEvent    ByteSize `json:"max_event"`
	MaxResponse ByteSize `json:"max_response"`
	// Effort maps the reasoning effort onto the request.
	Effort APIEffort `json:"effort"`
}

// APIAdaptive tunes the account gate's additive-increase,
// multiplicative-decrease limit: a 429, 502 or 503 multiplies the limit
// by Shrink (at most once per ShrinkEvery, never below Min); GrowAfter
// successes in a row add one, up to api.max_concurrent.
type APIAdaptive struct {
	Min         int      `json:"min"`
	GrowAfter   int      `json:"grow_after"`
	Shrink      float64  `json:"shrink"`
	ShrinkEvery Duration `json:"shrink_every"`
}

// APIEffort maps a reasoning effort to a request field. The API does not
// document one yet, so the default Field is empty and nothing is sent.
type APIEffort struct {
	// Field is the top-level request field to set; empty sends nothing.
	Field string `json:"field"`
	// Values is the JSON value Field gets at each effort; an effort
	// without an entry sends nothing.
	Values map[domain.Effort]json.RawMessage `json:"values"`
}

// Mock configures the scripted provider, which answers only with
// api.provider "mock" (tests, demos, screenshots).
type Mock struct {
	// TokenDelay paces streamed tokens like a real model.
	TokenDelay Duration `json:"token_delay"`
}

// Retry configures how model calls survive an unreliable upstream.
type Retry struct {
	// Attempts caps the tries, the first included; 0 leaves the cap to
	// MaxElapsed alone, so an outage is ridden out by time, not count.
	Attempts int `json:"attempts"`
	// BaseDelay and MaxDelay bound exponential backoff with full jitter.
	// A Retry-After the upstream sends is honoured even past MaxDelay.
	BaseDelay Duration `json:"base_delay"`
	MaxDelay  Duration `json:"max_delay"`
	// MaxElapsed caps the time spent on one call across all tries: the
	// longest upstream outage a call rides out.
	MaxElapsed Duration `json:"max_elapsed"`
	// FirstByteTimeout and StallTimeout abandon a try that sends nothing
	// at first, or stops sending mid-stream.
	FirstByteTimeout Duration `json:"first_byte_timeout"`
	StallTimeout     Duration `json:"stall_timeout"`
	// OverlapWindow is how many trailing characters of a broken answer a
	// resumed stream is compared against; MinOverlap is the shortest
	// repeat treated as a duplicate rather than a coincidence.
	OverlapWindow int `json:"overlap_window"`
	MinOverlap    int `json:"min_overlap"`
}

// homePrefix marks a path relative to the user's home directory.
const homePrefix = "~"

// ResolveDir expands a leading "~" in the state dir against home.
func (s State) ResolveDir(home string) string {
	rest, ok := strings.CutPrefix(s.Dir, homePrefix)
	if !ok {
		return filepath.Clean(s.Dir)
	}
	return filepath.Join(home, filepath.FromSlash(strings.TrimLeft(rest, `/\`)))
}
