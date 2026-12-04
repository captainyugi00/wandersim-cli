package tui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"reflect"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
)

// TextFile is the UI copy, relative to the asset root.
const TextFile = "text.json"

// Text is every user-facing string the shell shows. Fields ending in a
// format verb are fmt templates.
type Text struct {
	Brand       string `json:"brand"`
	Name        string `json:"name"`
	Placeholder string `json:"placeholder"`
	// PlaceholderBusy is the prompt's hint while a turn runs: the keys
	// that queue, send now and interrupt.
	PlaceholderBusy string `json:"placeholder_busy"`
	Untitled        string `json:"untitled"`
	HeaderGoal      string `json:"header_goal"`
	NoModel         string `json:"no_model"`
	StatusEffort    string `json:"status_effort"`
	StatusTokens    string `json:"status_tokens"`
	StatusContext   string `json:"status_context"`
	StatusUpdate    string `json:"status_update"`
	StatusUpdated   string `json:"status_updated"`
	// Status bar items; see config.StatusItem.
	StatusMock      string `json:"status_mock"`
	StatusKey       string `json:"status_key"`
	StatusNoKey     string `json:"status_no_key"`
	StatusAsks      string `json:"status_asks"`
	StatusAsksNone  string `json:"status_asks_none"`
	StatusListSep   string `json:"status_list_sep"`
	StatusTheme     string `json:"status_theme"`
	StatusWorkspace string `json:"status_workspace"`
	StatusBranch    string `json:"status_branch"`
	StatusQueue     string `json:"status_queue"`
	StatusSwarms    string `json:"status_swarms"`
	StatusAgents    string `json:"status_agents"`
	StatusCommands  string `json:"status_commands"`
	// StatusSetup is shown while the sidecar's Python environment is
	// provisioned; StatusSetupFailed when that fails.
	StatusSetup       string `json:"status_setup"`
	StatusSetupFailed string `json:"status_setup_failed"`
	// StatusBrowser is shown while obscura is installed in the
	// background; StatusBrowserFailed when that fails.
	StatusBrowser       string `json:"status_browser"`
	StatusBrowserFailed string `json:"status_browser_failed"`
	// ModeHint follows the permission mode on the mode line.
	ModeHint string `json:"mode_hint"`
	// The thread list under the mode line.
	DockMain        string `json:"dock_main"`
	DockMore        string `json:"dock_more"`
	DockHint        string `json:"dock_hint"`
	DockFocusedHint string `json:"dock_focused_hint"`
	DockConfirm     string `json:"dock_confirm"`
	DockKilled      string `json:"dock_killed"`
	DockRunDone     string `json:"dock_run_done"`
	DockRunActive   string `json:"dock_run_active"`
	DockRunFailed   string `json:"dock_run_failed"`
	DockRunStale    string `json:"dock_run_stale"`
	DockCommandID   string `json:"dock_command_id"`
	DockExit        string `json:"dock_exit"`
	DockStale       string `json:"dock_stale"`
	DockLong        string `json:"dock_long"`
	ScrollMore      string `json:"scroll_more"`
	Thinking        string `json:"thinking"`
	Welcome         string `json:"welcome"`
	// Streaming turns.
	ThinkingFolded string `json:"thinking_folded"`
	// Working is the working line's copy, shown while a turn runs.
	Working     kit.WorkingText `json:"working"`
	Failed      string          `json:"failed"`
	Interrupted string          `json:"interrupted"`
	ToolRunning string          `json:"tool_running"`
	// Output under tool calls: the hidden lines (count, key), the hint
	// that folds open output (key), no output, a failed command's exit
	// status; and the pager long output opens in: its keys (close key),
	// its position (first, last, total) and the lines it did not keep.
	OutputMore          string `json:"output_more"`
	OutputMoreOne       string `json:"output_more_one"`
	OutputCollapse      string `json:"output_collapse"`
	OutputEmpty         string `json:"output_empty"`
	OutputExit          string `json:"output_exit"`
	OutputPagerHint     string `json:"output_pager_hint"`
	OutputPagerPosition string `json:"output_pager_position"`
	OutputPagerCut      string `json:"output_pager_cut"`
	// ToolLines are the tools whose line shows a message, by tool name;
	// ToolTag sets off the message's tag, such as a reported state.
	ToolTag       string              `json:"tool_tag"`
	ToolLines     map[string]ToolLine `json:"tool_lines"`
	Compacted     string              `json:"compacted"`
	AutoCompacted string              `json:"auto_compacted"`
	// Loops.
	StatusLoop        string `json:"status_loop"`
	StatusLoopRunning string `json:"status_loop_running"`
	LoopTimeFormat    string `json:"loop_time_format"`
	LoopStopped       string `json:"loop_stopped"`
	LoopFinished      string `json:"loop_finished"`
	LoopHalted        string `json:"loop_halted"`
	LoopNone          string `json:"loop_none"`
	// Replayed history.
	HistoryCleared   string `json:"history_cleared"`
	HistoryCompacted string `json:"history_compacted"`
	HistoryRewound   string `json:"history_rewound"`
	// Permission cards.
	PermissionQuestion string `json:"permission_question"`
	// The live page view: following the newest frame, stepping through
	// (frame of frames), and a page without a title.
	PageLive     string `json:"page_live"`
	PageStep     string `json:"page_step"`
	PageUntitled string `json:"page_untitled"`
	// SiteQuestion asks whether a tool may act on a site; ConfirmQuestion
	// confirms one sensitive action there.
	SiteQuestion    string `json:"site_question"`
	ConfirmQuestion string `json:"confirm_question"`
	PermissionHint  string `json:"permission_hint"`
	AllowOnce       string `json:"allow_once"`
	AllowAlways     string `json:"allow_always"`
	Deny            string `json:"deny"`
	AllowedOnce     string `json:"allowed_once"`
	AllowedAlways   string `json:"allowed_always"`
	Denied          string `json:"denied"`
	Unanswered      string `json:"unanswered"`
	// Swarm consent cards and progress.
	ConsentQuestion string `json:"consent_question"`
	ConsentSwarm    string `json:"consent_swarm"`
	ConsentSingle   string `json:"consent_single"`
	ConsentHint     string `json:"consent_hint"`
	ConsentSwarmed  string `json:"consent_swarmed"`
	ConsentSingled  string `json:"consent_singled"`
	// The card offering a finished run's branch (swarm.apply).
	OfferQuestion  string `json:"offer_question"`
	OfferApply     string `json:"offer_apply"`
	OfferReview    string `json:"offer_review"`
	OfferKeep      string `json:"offer_keep"`
	OfferHint      string `json:"offer_hint"`
	OfferApplying  string `json:"offer_applying"`
	OfferReviewing string `json:"offer_reviewing"`
	OfferKept      string `json:"offer_kept"`
	SwarmLayer     string `json:"swarm_layer"`
	SwarmMore      string `json:"swarm_more"`
	// SwarmBackground hints at the key that sends a swarm to the
	// background; Backgrounded ends a turn sent there.
	SwarmBackground string `json:"swarm_background"`
	Backgrounded    string `json:"backgrounded"`
	// RunReported marks where a detached run's report joined the
	// conversation: the run's label, its status, its summary.
	RunReported string `json:"run_reported"`
	// WorldHint follows the world panel's title: the key that hides it.
	WorldHint string `json:"world_hint"`
	// Commands.
	PaletteTitle   string `json:"palette_title"`
	PaletteHint    string `json:"palette_hint"`
	PaletteEmpty   string `json:"palette_empty"`
	UnknownCommand string `json:"unknown_command"`
	CommandUsage   string `json:"command_usage"`
	Busy           string `json:"busy"`
	// WaitsForTurn tags a command that waits for the running turn, in
	// the palette and the queue.
	WaitsForTurn string `json:"waits_for_turn"`
	// The queue of prompts sent while a turn runs: its title (count),
	// its keys (edit, drop, clear), the overflow line, and the notice
	// when it is full (size, drop key).
	QueueTitle string `json:"queue_title"`
	QueueHint  string `json:"queue_hint"`
	QueueMore  string `json:"queue_more"`
	QueueFull  string `json:"queue_full"`
	// NoEditor says no editor is set for a command that opens one.
	NoEditor string `json:"no_editor"`
	// NoKey is the banner shown while no API key is set and so nothing
	// runs (the key variable); WelcomeLogin follows the welcome then
	// (the key variable, the sign-up page).
	NoKey        string `json:"no_key"`
	WelcomeLogin string `json:"welcome_login"`
	// HeaderMock marks the header while the scripted mock answers, so
	// nobody mistakes its answers for real ones.
	HeaderMock string `json:"header_mock"`
	// API is the guidance for errors from the wandersim API.
	API APIText `json:"api"`
}

// LoadText decodes the UI copy. Unknown or empty fields are errors, so a
// typo in the data file cannot blank part of the screen.
func LoadText(fsys fs.FS) (Text, error) {
	var t Text
	if err := decodeStrict(fsys, TextFile, &t); err != nil {
		return Text{}, err
	}
	if err := nonEmpty(reflect.ValueOf(t), ""); err != nil {
		return Text{}, err
	}
	return t, nil
}

// nonEmpty fails on the first empty string field of v, nested structs
// included; path names the struct for the error.
func nonEmpty(v reflect.Value, path string) error {
	for i := range v.NumField() {
		name := path + v.Type().Field(i).Tag.Get("json")
		if err := nonEmptyValue(v.Field(i), name); err != nil {
			return err
		}
	}
	return nil
}

// nonEmptyValue fails on an empty string in f: a string, a struct, or
// a map or list of them.
func nonEmptyValue(f reflect.Value, name string) error {
	switch f.Kind() {
	case reflect.Struct:
		return nonEmpty(f, name+".")
	case reflect.Map:
		for _, key := range f.MapKeys() {
			if err := nonEmptyValue(f.MapIndex(key), name+"."+key.String()); err != nil {
				return err
			}
		}
		return nil
	case reflect.Slice:
		for j := range f.Len() {
			if err := nonEmptyValue(f.Index(j), fmt.Sprintf("%s[%d]", name, j)); err != nil {
				return err
			}
		}
		return nil
	default:
		if f.String() == "" {
			return fmt.Errorf("tui: %s: %q is empty", TextFile, name)
		}
		return nil
	}
}

// ToolLine says how a tool's transcript line reads, for tools whose
// arguments are a message rather than a target: the argument that is
// the message, and those that make its dim tag, joined.
type ToolLine struct {
	Message string   `json:"message"`
	Tag     []string `json:"tag"`
}

func decodeStrict(fsys fs.FS, name string, v any) error {
	raw, err := fs.ReadFile(fsys, name)
	if err != nil {
		return fmt.Errorf("tui: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("tui: %s: %w", name, err)
	}
	return nil
}
