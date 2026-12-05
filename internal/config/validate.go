package config

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
)

// Validation bounds. They describe what the code can handle, not
// preferences, so they are constants rather than configuration.
const (
	minFPS   = 1
	maxFPS   = 120
	minRatio = 0
	maxRatio = 1
	minPort  = 1
	maxPort  = 65535
)

// FieldError is a validation failure on one config path.
type FieldError struct {
	Path   string
	Reason string
}

func (e FieldError) Error() string { return "config: " + e.Path + ": " + e.Reason }

// Validate checks every field and returns all failures joined.
func (c Config) Validate() error {
	var v validator
	v.between("ui.fps", float64(c.UI.FPS), minFPS, maxFPS)
	v.nonEmpty("ui.theme", c.UI.Theme)
	v.positiveDur("ui.caret_period", c.UI.CaretPeriod)
	v.positiveDur("ui.rise_duration", c.UI.RiseDuration)
	v.positive("ui.prompt_max_rows", c.UI.PromptMaxRows)
	v.positive("ui.scroll_step", c.UI.ScrollStep)
	v.positive("ui.history_size", c.UI.HistorySize)
	v.positive("ui.diff_rows", c.UI.DiffRows)
	v.positive("ui.tab_width", c.UI.TabWidth)
	v.between("ui.page.ratio", c.UI.Page.Ratio, minRatio, maxRatio)
	v.positive("ui.page.min_width", c.UI.Page.MinWidth)
	v.positive("ui.page.history", c.UI.Page.History)
	v.positive("ui.page.pending", c.UI.Page.Pending)
	v.notNegative("ui.page.log_rows", c.UI.Page.LogRows)
	v.positive("ui.page.shades", c.UI.Page.Shades)
	v.positive("ui.page.shot_width", c.UI.Page.ShotWidth)
	v.positive("ui.swarm_rows", c.UI.SwarmRows)
	v.positive("ui.queue.max", c.UI.Queue.Max)
	v.positive("ui.queue.rows", c.UI.Queue.Rows)
	if !c.UI.Queue.Drain.Valid() {
		v.fail("ui.queue.drain", "unknown drain policy")
	}
	v.statusBar("ui.status_bar", c.UI.StatusBar)
	v.statusBar("ui.mode_line", c.UI.ModeLine)
	v.barsApart("ui.mode_line", c.UI.StatusBar, c.UI.ModeLine)
	v.positive("ui.workflows.side_min_width", c.UI.Workflows.SideMinWidth)
	v.between("ui.workflows.list_ratio", c.UI.Workflows.ListRatio, minRatio, maxRatio)
	v.positive("ui.workflows.list_min_rows", c.UI.Workflows.ListMinRows)
	v.positive("ui.workflows.selector_width", c.UI.Workflows.SelectorWidth)
	v.notNegative("processes.max_finished", c.Processes.MaxFinished)
	v.positive("processes.max_command", c.Processes.MaxCommand)
	v.positiveSize("processes.tail", c.Processes.Tail)
	v.positiveDur("processes.long_after", c.Processes.LongAfter)
	v.positiveDur("processes.stale_after", c.Processes.StaleAfter)
	v.positive("ui.dock.max_rows", c.UI.Dock.MaxRows)
	v.positiveDur("ui.dock.refresh", c.UI.Dock.Refresh)
	v.positiveDur("ui.dock.linger", c.UI.Dock.Linger)
	v.positiveDur("ui.dock.linger_failed", c.UI.Dock.LingerFailed)
	v.notNegative("ui.layout.section_gap", c.UI.Layout.SectionGap)
	v.notNegative("ui.layout.entry_gap", c.UI.Layout.EntryGap)
	v.notNegative("ui.layout.block_gap", c.UI.Layout.BlockGap)
	v.positive("ui.layout.min_transcript_rows", c.UI.Layout.MinTranscriptRows)
	v.notNegative("ui.hero.rows", c.UI.Hero.Rows)
	v.positive("ui.hero.min_rows", c.UI.Hero.MinRows)
	v.notNegative("ui.hero.keep_rows", c.UI.Hero.KeepRows)
	v.positiveDur("ui.working.glyph_interval", c.UI.Working.GlyphInterval)
	v.positiveDur("ui.working.shimmer_interval", c.UI.Working.ShimmerInterval)
	v.positive("ui.working.shimmer_width", c.UI.Working.ShimmerWidth)
	v.positive("ui.working.count_frames", c.UI.Working.CountFrames)
	v.positive("ui.dock.tail_rows", c.UI.Dock.TailRows)
	v.positive("ui.dock.command_keep", c.UI.Dock.CommandKeep)
	v.positive("ui.output.preview_lines", c.UI.Output.PreviewLines)
	v.positive("ui.output.max_inline", c.UI.Output.MaxInline)
	v.positive("ui.output.max_lines", c.UI.Output.MaxLines)
	v.positiveSize("ui.output.max_bytes", c.UI.Output.MaxBytes)
	v.positive("ui.output.max_line_runes", c.UI.Output.MaxLineRunes)
	v.positive("ui.world_panel.rows", c.UI.WorldPanel.Rows)

	v.positive("runtime.workers", c.Runtime.Workers)
	v.positive("runtime.queue", c.Runtime.Queue)
	v.positiveDur("runtime.worker_idle", c.Runtime.WorkerIdle)
	v.positive("runtime.slots.cpu", c.Runtime.Slots.CPU)
	v.positive("runtime.slots.fs", c.Runtime.Slots.FS)
	v.positive("runtime.slots.net", c.Runtime.Slots.Net)
	v.positive("runtime.slots.model", c.Runtime.Slots.Model)
	v.positiveSize("runtime.memory_budget", c.Runtime.MemoryBudget)

	v.positiveSize("files.max_read_size", c.Files.MaxReadSize)
	v.positive("files.write_lock_stripes", c.Files.WriteLockStripes)
	v.positive("bus.subscriber_buffer", c.Bus.SubscriberBuffer)
	v.nonEmpty("state.dir", c.State.Dir)
	v.positive("state.preview_length", c.State.PreviewLength)

	v.nonEmpty("transport.python", c.Transport.Python)
	v.nonEmpty("transport.module", c.Transport.Module)
	v.nonEmpty("transport.emulation", c.Transport.Emulation)
	v.positiveDur("transport.start_timeout", c.Transport.StartTimeout)
	v.positiveDur("transport.idle_timeout", c.Transport.IdleTimeout)
	v.positiveDur("transport.request_timeout", c.Transport.RequestTimeout)
	v.positive("transport.stream_buffer", c.Transport.StreamBuffer)
	v.positiveDur("transport.shutdown_grace", c.Transport.ShutdownGrace)
	c.Transport.Bootstrap.validate(&v)

	v.positiveDur("loop.min_interval", c.Loop.MinInterval)
	v.positiveDur("loop.self_paced_gap", c.Loop.SelfPacedGap)
	v.positive("loop.max_runs", c.Loop.MaxRuns)
	v.between("context.auto_compact_at", float64(c.Context.AutoCompactAt), minRatio, maxRatio)
	v.notNegative("swarm.nesting", c.Swarm.Nesting)
	v.positiveDur("swarm.wait_timeout", c.Swarm.WaitTimeout)
	v.positive("swarm.answer_runes", c.Swarm.AnswerRunes)
	v.notNegative("swarm.max_agents", c.Swarm.MaxAgents)
	v.positive("swarm.max_runs", c.Swarm.MaxRuns)
	v.notNegative("swarm.retry_budget", c.Swarm.RetryBudget)
	v.positive("swarm.max_steps", c.Swarm.MaxSteps)
	v.positive("swarm.planner.attempts", c.Swarm.Planner.Attempts)
	v.positive("swarm.planner.proposed", c.Swarm.Planner.Proposed)
	v.positive("swarm.commit_subject", c.Swarm.CommitSubject)
	v.positiveDur("swarm.step_cooldown", c.Swarm.StepCooldown)
	if !c.Swarm.OnStepFailure.Valid() {
		v.fail("swarm.on_step_failure", "unknown step failure mode")
	}
	if !c.Swarm.Apply.Valid() {
		v.fail("swarm.apply", "unknown apply mode")
	}
	for _, cat := range c.Swarm.Worktrees {
		v.nonEmpty("swarm.worktrees", cat)
	}
	for name, cmd := range c.Swarm.Verify {
		v.nonEmpty("swarm.verify."+name, cmd)
	}
	v.positiveDur("mock.token_delay", c.Mock.TokenDelay)
	c.API.validate(&v)

	if !c.Model.Effort.Valid() {
		v.fail("model.effort", "unknown effort")
	}

	v.positive("tools.read_max_lines", c.Tools.ReadMaxLines)
	v.positive("tools.list_max_entries", c.Tools.ListMaxEntries)
	v.positive("tools.grep_max_matches", c.Tools.GrepMaxMatches)
	v.positiveSize("tools.grep_max_file_size", c.Tools.GrepMaxFileSize)
	v.positiveDur("tools.shell_timeout", c.Tools.ShellTimeout)
	v.positiveSize("tools.shell_max_output", c.Tools.ShellMaxOutput)
	v.positiveDur("tools.shell_stream", c.Tools.ShellStream)
	v.byOS("tools.shell", c.Tools.Shell)

	v.nonEmpty("prompts.dir", c.Prompts.Dir)
	v.nonEmpty("prompts.project_dir", c.Prompts.ProjectDir)
	v.byOS("prompts.editor", c.Prompts.Editor)
	v.positive("prompts.preview_lines", c.Prompts.PreviewLines)
	if c.Prompts.Default != "" && !c.Prompts.Default.Valid() {
		v.fail("prompts.default", "%q is not a prompt name", c.Prompts.Default)
	}
	for model, name := range c.Prompts.Assign {
		if !name.Valid() {
			v.fail("prompts.assign."+string(model), "%q is not a prompt name", name)
		}
	}

	v.positive("ui.palette_rows", c.UI.PaletteRows)
	v.positive("ui.picker_rows", c.UI.PickerRows)
	v.positive("ui.price_bar_width", c.UI.PriceBarWidth)
	v.positive("ui.panel_width", c.UI.PanelWidth)
	v.positive("ui.meter_bar_width", c.UI.MeterBarWidth)
	v.positiveDur("ui.meter_refresh", c.UI.MeterRefresh)
	v.positive("ui.context_grid.cols", c.UI.ContextGrid.Cols)
	v.positive("ui.context_grid.rows", c.UI.ContextGrid.Rows)

	v.positiveDur("liveness.sweep", c.Liveness.Sweep)
	v.positiveDur("liveness.stale_after", c.Liveness.StaleAfter)
	v.positiveDur("liveness.reap_after", c.Liveness.ReapAfter)
	if c.Liveness.Sweep > c.Liveness.StaleAfter {
		v.fail("liveness.sweep", "must not exceed liveness.stale_after")
	}

	v.port("browser.ports.first", c.Browser.Ports.First)
	v.port("browser.ports.last", c.Browser.Ports.Last)
	if c.Browser.Ports.Last < c.Browser.Ports.First {
		v.fail("browser.ports", "last must not be below first")
	}
	v.positiveDur("browser.start_timeout", c.Browser.StartTimeout)
	v.nonEmpty("browser.install_dir", c.Browser.InstallDir)
	v.positiveDur("browser.download_timeout", c.Browser.DownloadTimeout)
	v.positiveSize("browser.max_download", c.Browser.MaxDownload)
	if !c.Browser.Variant.Valid() {
		v.fail("browser.variant", "unknown variant")
	}
	v.positiveDur("browser.ready_poll", c.Browser.ReadyPoll)
	v.positiveDur("browser.idle_timeout", c.Browser.IdleTimeout)
	v.positiveSize("browser.max_message", c.Browser.MaxMessage)
	v.positive("browser.console_buffer", c.Browser.ConsoleBuffer)
	v.positive("browser.network_buffer", c.Browser.NetworkBuffer)
	v.positive("introspection.event_history", c.Introspection.EventHistory)
	v.positive("introspection.max_events", c.Introspection.MaxEvents)
	v.positiveSize("introspection.max_event_size", c.Introspection.MaxEventSize)
	v.positive("mailbox.capacity", c.Mailbox.Capacity)
	v.positiveSize("mailbox.max_letter", c.Mailbox.MaxLetter)
	v.positiveSize("roster.history", c.Roster.History)
	v.positive("roster.max_agents", c.Roster.MaxAgents)
	v.positive("roster.max_runs", c.Roster.MaxRuns)
	v.positive("roster.preview_runes", c.Roster.PreviewRunes)
	v.positiveDur("browser.call_timeout", c.Browser.CallTimeout)
	v.positiveSize("browser.max_result", c.Browser.MaxResult)
	v.positive("browser.read_max_nodes", c.Browser.ReadMaxNodes)
	v.positive("browser.read_max_text", c.Browser.ReadMaxText)
	v.positive("browser.read_max_depth", c.Browser.ReadMaxDepth)
	v.positive("browser.find_max_matches", c.Browser.FindMaxMatches)
	v.positive("browser.scroll_step", c.Browser.ScrollStep)
	v.sites("permissions.allow_sites", c.Permissions.AllowSites)
	v.sites("permissions.deny_sites", c.Permissions.DenySites)

	if !c.Update.Policy.Valid() {
		v.fail("update.policy", "unknown policy")
	}
	if !c.Update.Channel.Valid() {
		v.fail("update.channel", "unknown channel")
	}
	if owner, name, ok := strings.Cut(c.Update.Repo, "/"); !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		v.fail("update.repo", "must be owner/name")
	}
	v.nonEmpty("update.api", c.Update.API)
	v.positiveDur("update.check_interval", c.Update.CheckInterval)
	v.positiveDur("update.check_timeout", c.Update.CheckTimeout)
	v.positive("update.releases", c.Update.Releases)
	v.positiveSize("update.max_metadata", c.Update.MaxMetadata)
	v.notNegative("update.max_redirects", c.Update.MaxRedirects)
	v.nonEmpty("update.archive", c.Update.Archive)
	if _, ok := c.Update.Formats[DefaultFormat]; !ok {
		v.fail("update.formats", "needs a %q entry", DefaultFormat)
	}
	v.nonEmpty("update.binary", c.Update.Binary)
	v.nonEmpty("update.checksums", c.Update.Checksums)
	v.positiveSize("update.max_download", c.Update.MaxDownload)
	v.positiveDur("update.download_timeout", c.Update.DownloadTimeout)

	v.notNegative("retry.attempts", c.Retry.Attempts)
	v.positiveDur("retry.base_delay", c.Retry.BaseDelay)
	v.positiveDur("retry.max_delay", c.Retry.MaxDelay)
	v.positiveDur("retry.max_elapsed", c.Retry.MaxElapsed)
	v.positiveDur("retry.first_byte_timeout", c.Retry.FirstByteTimeout)
	v.positiveDur("retry.stall_timeout", c.Retry.StallTimeout)
	v.positive("retry.overlap_window", c.Retry.OverlapWindow)
	v.positive("retry.min_overlap", c.Retry.MinOverlap)
	if c.Retry.MinOverlap > c.Retry.OverlapWindow {
		v.fail("retry.min_overlap", "must not exceed retry.overlap_window")
	}
	c.World.validate(&v)

	v.nonEmpty("worktree.dir", c.Worktree.Dir)
	v.nonEmpty("worktree.branch_prefix", c.Worktree.BranchPrefix)
	v.nonEmpty("worktree.git", c.Worktree.Git)
	v.positiveDur("worktree.git_timeout", c.Worktree.GitTimeout)
	if floor := max(minActiveWorktrees, c.Swarm.MaxRuns+1); c.Worktree.MaxActive < floor {
		v.fail("worktree.max_active",
			"must be at least %d (swarm.max_runs + 1): every swarm run holds one worktree for its merged work "+
				"until it ends, so with fewer the runs could hold them all and their writing agents would wait "+
				"for a free worktree forever", floor)
	}
	v.nonEmpty("worktree.author_name", c.Worktree.AuthorName)
	v.nonEmpty("worktree.author_email", c.Worktree.AuthorEmail)
	v.positiveDur("worktree.diff_debounce", c.Worktree.DiffDebounce)
	v.positiveSize("worktree.diff_max_size", c.Worktree.DiffMaxSize)
	if !c.Worktree.Cleanup.Valid() {
		v.fail("worktree.cleanup", "unknown cleanup policy")
	}
	for name, srv := range c.MCP.Servers {
		if err := cmp.Or(name.Validate(), srv.Validate()); err != nil {
			v.fail("mcp.servers."+string(name), "%v", err)
		}
	}
	c.Auth.validate(&v)
	return errors.Join(v.errs...)
}

func (a API) validate(v *validator) {
	if !a.Provider.Valid() {
		v.fail("api.provider", "unknown provider")
	}
	if u, err := url.Parse(a.BaseURL); err != nil || u.Scheme == "" || u.Host == "" || strings.HasSuffix(a.BaseURL, "/") {
		v.fail("api.base_url", "must be an absolute URL without a trailing slash")
	}
	v.nonEmpty("api.key_env", a.KeyEnv)
	v.notNegative("api.max_tokens", a.MaxTokens)
	v.positive("api.max_concurrent", a.MaxConcurrent)
	v.positive("api.adaptive.min", a.Adaptive.Min)
	if a.Adaptive.Min > a.MaxConcurrent {
		v.fail("api.adaptive.min", "must not exceed api.max_concurrent")
	}
	v.positive("api.adaptive.grow_after", a.Adaptive.GrowAfter)
	if a.Adaptive.Shrink <= 0 || a.Adaptive.Shrink >= 1 {
		v.fail("api.adaptive.shrink", "must be between 0 and 1, exclusive")
	}
	v.positiveDur("api.adaptive.shrink_every", a.Adaptive.ShrinkEvery)
	if a.DefaultContext <= 0 {
		v.fail("api.default_context", "must be > 0")
	}
	v.positiveSize("api.max_event", a.MaxEvent)
	v.positiveSize("api.max_response", a.MaxResponse)
	for effort, val := range a.Effort.Values {
		if !json.Valid(val) {
			v.fail("api.effort.values."+effort.String(), "must be JSON")
		}
	}
}

// validate checks where /login keeps the key: the key file must stay
// inside the state directory.
func (a Auth) validate(v *validator) {
	v.nonEmpty("auth.key_prefix", a.KeyPrefix)
	v.positiveDur("auth.check_timeout", a.CheckTimeout)
	if !filepath.IsLocal(filepath.FromSlash(a.KeyFile)) {
		v.fail("auth.key_file", "must be a path inside the state directory")
	}
	for path, link := range map[string]string{
		"auth.links.dashboard": a.Links.Dashboard, "auth.links.billing": a.Links.Billing,
		"auth.links.support": a.Links.Support, "auth.links.sign_up": a.Links.SignUp,
	} {
		v.nonEmpty(path, link)
	}
}

// minActiveWorktrees is the smallest worktree.max_active a swarm can
// run under: one worktree holds the run's merged work for the whole
// run, the rest are lent to writing agents in turn. With one, the
// first writing agent would queue behind the run's own worktree and
// never get one (the middleware alone works with one; the swarm does
// not).
const minActiveWorktrees = 2

type validator struct{ errs []error }

func (v *validator) fail(path, format string, args ...any) {
	v.errs = append(v.errs, FieldError{Path: path, Reason: fmt.Sprintf(format, args...)})
}

// sites checks site rules: lowercase hosts, without a scheme or path.
func (v *validator) sites(path string, sites []string) {
	for i, s := range sites {
		if s == "" || s != strings.ToLower(s) || strings.ContainsAny(s, "/ \t") {
			v.fail(fmt.Sprintf("%s[%d]", path, i), "must be a lowercase host, like example.com")
		}
	}
}

func (v *validator) positive(path string, n int) {
	if n <= 0 {
		v.fail(path, "must be > 0")
	}
}

func (v *validator) port(path string, n int) {
	if n < minPort || n > maxPort {
		v.fail(path, "must be a port between %d and %d", minPort, maxPort)
	}
}

func (v *validator) notNegative(path string, n int) {
	if n < 0 {
		v.fail(path, "must be >= 0")
	}
}

func (v *validator) positiveDur(path string, d Duration) {
	if d <= 0 {
		v.fail(path, "must be a positive duration")
	}
}

func (v *validator) positiveSize(path string, s ByteSize) {
	if s <= 0 {
		v.fail(path, "must be a positive size")
	}
}

func (v *validator) nonEmpty(path, s string) {
	if s == "" {
		v.fail(path, "must not be empty")
	}
}

func (v *validator) byOS(path string, b ByOS) {
	if len(b[DefaultShell]) == 0 {
		v.fail(path, "needs a %q entry", DefaultShell)
	}
}

func (v *validator) between(path string, x, lo, hi float64) {
	if x < lo || x > hi {
		v.fail(path, "must be between %g and %g", lo, hi)
	}
}
