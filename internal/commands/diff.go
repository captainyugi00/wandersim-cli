package commands

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// DiffName is the /diff command's name.
const DiffName Name = "diff"

// DiffTarget is one checkout the diff viewer lists: the user's
// workspace, an agent's worktree, or an orphan a dead session left.
type DiffTarget struct {
	ID        domain.WorktreeID
	Owner     domain.AgentID
	Branch    string
	Status    domain.WorktreeStatus
	Workspace bool
	Orphan    bool
	Stat      domain.DiffStat
	// Updated is when Stat was computed; zero while it is pending.
	Updated time.Time
	Err     string
}

// DiffHost reads worktrees and their diffs.
type DiffHost interface {
	// Targets lists the live checkouts with their latest stats. It must
	// be cheap: the viewer calls it every frame.
	Targets() []DiffTarget
	// Orphans lists worktrees left by sessions that ended.
	Orphans(ctx context.Context) []DiffTarget
	Reap(ctx context.Context, id domain.WorktreeID) error
	Refresh(ctx context.Context, id domain.WorktreeID) error
	Diff(ctx context.Context, id domain.WorktreeID, path string) (domain.FileDiff, error)
}

// DiffLayout sizes the diff viewer.
type DiffLayout struct {
	// Rows caps the worktree and file lists; DiffRows the diff body.
	Rows     int
	DiffRows int
	TabWidth int
	BarWidth int
}

// Diff opens the worktrees panel. From it, a worktree opens as a list
// of changed files, and a file as a unified diff with line numbers, all
// updating live as agents write.
func Diff(host DiffHost, lay DiffLayout) Command {
	return Func{N: DiffName, F: func(ctx context.Context, spec Spec, _ Invocation) Outcome {
		v := &diffView{host: host, spec: spec, lay: lay, ctx: ctx, orphans: host.Orphans(ctx)}
		v.trees.Rows, v.files.Rows = lay.Rows, lay.Rows
		v.reload()
		return Open{View: v}
	}}
}

// diffMode is the viewer's level.
type diffMode uint8

const (
	modeTrees diffMode = iota
	modeFiles
	modeFile
)

// Keys typed in the file view. They are controls, not copy.
const (
	keyNext     = "n"
	keyPrev     = "p"
	keyPageDown = " "
	keyPageUp   = "b"
)

type diffView struct {
	host DiffHost
	spec Spec
	lay  DiffLayout
	// ctx is the command's context, for the git work ticks trigger.
	ctx context.Context //nolint:containedctx // Tick has no context of its own

	mode    diffMode
	targets []DiffTarget
	orphans []DiffTarget
	trees   list
	files   list
	cur     domain.WorktreeID

	file   domain.FileDiff
	rows   []diffRow
	seen   time.Time
	scroll int
	// height is the rows the shell gives the view; zero until sized.
	height int
	status string
	tone   kit.Tone
}

// diffRow is one line of the rendered diff: a hunk header or a line.
type diffRow struct {
	header string
	line   domain.DiffLine
}

// reload rereads the live targets; the orphans were read on open.
func (v *diffView) reload() {
	v.targets = append(v.host.Targets(), v.orphans...)
	v.trees.N = len(v.targets)
	v.trees.Sel = min(v.trees.Sel, max(0, v.trees.N-1))
	if t, ok := v.current(); ok {
		v.files.N = len(t.Stat.Files)
		v.files.Sel = min(v.files.Sel, max(0, v.files.N-1))
	}
}

func (v *diffView) current() (DiffTarget, bool) {
	for _, t := range v.targets {
		if t.ID == v.cur {
			return t, true
		}
	}
	return DiffTarget{}, false
}

// Tick implements Ticker: stats are reread every frame, and an open
// file's diff is fetched again when its worktree's stats changed.
func (v *diffView) Tick(time.Time) {
	v.reload()
	if v.mode == modeTrees {
		return
	}
	t, ok := v.current()
	if !ok {
		v.mode, v.status = modeTrees, ""
		return
	}
	if v.mode == modeFile && t.Updated.After(v.seen) {
		v.openFile(v.ctx, v.files.Sel, false)
	}
}

func (v *diffView) Type(text string) {
	if v.mode != modeFile {
		return
	}
	switch text {
	case keyNext:
		v.openFile(v.ctx, (v.files.Sel+1)%max(1, v.files.N), true)
	case keyPrev:
		v.openFile(v.ctx, (v.files.Sel+v.files.N-1)%max(1, v.files.N), true)
	case keyPageDown:
		v.Page(PageDown)
	case keyPageUp:
		v.Page(PageUp)
	}
}

func (v *diffView) scrollBy(n int) {
	v.scroll = max(0, min(v.scroll+n, len(v.rows)-v.visible()))
}

// fileChrome is the rows the file view draws around the diff body: the
// window's top, title, rule and bottom, the position line and a status
// line.
const fileChrome = 6

// visible is how many diff rows show: diff_rows, or fewer when the
// shell has less room. A page is this many rows.
func (v *diffView) visible() int {
	if v.height <= 0 {
		return max(1, v.lay.DiffRows)
	}
	return max(1, min(v.lay.DiffRows, v.height-fileChrome))
}

// Resize implements Sizer: the diff body fits the rows the shell gives.
func (v *diffView) Resize(_, height int) {
	v.height = height
	v.scrollBy(0)
}

// Page implements Pager: in a file, page by the rows that show or jump
// to its top or bottom; in a list, move the cursor the same way.
func (v *diffView) Page(p Page) {
	switch v.mode {
	case modeFile:
		switch p {
		case PageUp:
			v.scrollBy(-v.visible())
		case PageDown:
			v.scrollBy(v.visible())
		case PageTop:
			v.scroll = 0
		case PageBottom:
			v.scrollBy(len(v.rows))
		}
	case modeFiles:
		v.files.Page(p)
	case modeTrees:
		v.trees.Page(p)
		v.status = ""
	}
}

// Scroll implements Scroller: the wheel scrolls an open file's diff.
func (v *diffView) Scroll(lines int) bool {
	if v.mode != modeFile {
		return false
	}
	v.scrollBy(lines)
	return true
}

func (v *diffView) Nav(ctx context.Context, n Nav) (Outcome, bool) {
	switch v.mode {
	case modeFile:
		switch n {
		case NavCancel, NavErase:
			v.mode = modeFiles
		case NavUp:
			v.scrollBy(-1)
		case NavDown:
			v.scrollBy(1)
		case NavSelect:
			v.Page(PageDown)
		}
	case modeFiles:
		switch n {
		case NavCancel, NavErase:
			v.mode, v.status = modeTrees, ""
		case NavUp, NavDown:
			v.files.move(n)
		case NavSelect:
			v.openFile(ctx, v.files.Sel, true)
		}
	case modeTrees:
		switch n {
		case NavCancel:
			return None{}, true
		case NavUp, NavDown:
			v.trees.move(n)
			v.status = ""
		case NavSelect:
			v.openTree(ctx, v.trees.Sel)
		case NavErase:
			v.reap(ctx)
		}
	}
	return nil, false
}

// Click implements Clicker: a click on a worktree or a file opens it.
func (v *diffView) Click(ctx context.Context, line int) (Outcome, bool) {
	switch v.mode {
	case modeTrees:
		first, last := v.trees.window()
		if i := first + line - 1; line >= 1 && i < last {
			v.trees.Sel = i
			v.openTree(ctx, i)
		}
	case modeFiles:
		first, last := v.files.window()
		if i := first + line - filesHead; line >= filesHead && i < last {
			v.files.Sel = i
			v.openFile(ctx, i, true)
		}
	case modeFile:
	}
	return nil, false
}

// filesHead is the title and summary lines above the file list.
const filesHead = 2

func (v *diffView) openTree(ctx context.Context, i int) {
	if i >= len(v.targets) {
		return
	}
	t := v.targets[i]
	if t.Orphan {
		v.status, v.tone = v.spec.Msg("orphan_open", t.Branch), kit.ToneMuted
		return
	}
	if err := v.host.Refresh(ctx, t.ID); err != nil {
		v.status, v.tone = err.Error(), kit.ToneDanger
	}
	v.cur, v.mode, v.status = t.ID, modeFiles, ""
	v.files.Sel = 0
	v.reload()
}

func (v *diffView) openFile(ctx context.Context, i int, fromTop bool) {
	t, ok := v.current()
	if !ok || i >= len(t.Stat.Files) {
		return
	}
	fd, err := v.host.Diff(ctx, t.ID, t.Stat.Files[i].Path)
	v.seen = t.Updated
	if err != nil {
		v.status, v.tone = err.Error(), kit.ToneDanger
		return
	}
	v.files.Sel, v.file, v.mode, v.status = i, fd, modeFile, ""
	v.rows = v.rows[:0]
	for _, h := range fd.Hunks {
		v.rows = append(v.rows, diffRow{header: hunkHeader(h)})
		for _, l := range h.Lines {
			v.rows = append(v.rows, diffRow{line: l})
		}
	}
	if fromTop {
		v.scroll = 0
	}
	v.scrollBy(0)
}

func hunkHeader(h domain.Hunk) string {
	s := fmt.Sprintf("@@ -%d,%d +%d,%d @@", h.OldStart, h.OldLines, h.NewStart, h.NewLines)
	if h.Section != "" {
		s += " " + h.Section
	}
	return s
}

func (v *diffView) reap(ctx context.Context) {
	if v.trees.Sel >= len(v.targets) || !v.targets[v.trees.Sel].Orphan {
		return
	}
	t := v.targets[v.trees.Sel]
	if err := v.host.Reap(ctx, t.ID); err != nil {
		v.status, v.tone = err.Error(), kit.ToneDanger
		return
	}
	v.orphans = v.host.Orphans(ctx)
	v.reload()
	v.status, v.tone = v.spec.Msg("reaped", t.Branch), kit.ToneSuccess
}

func (v *diffView) Lines(k *kit.Kit, width int) []string {
	var out []string
	switch v.mode {
	case modeTrees:
		out = v.treeLines(k, width)
	case modeFiles:
		out = v.fileListLines(k, width)
	case modeFile:
		out = v.diffLines(k, width)
	}
	if v.status != "" {
		out = append(out, k.Truncate(k.Paint(v.tone, "  "+v.status), width))
	}
	return out
}

// label names a target: the workspace, or the agent that owns it.
func (v *diffView) label(t DiffTarget) string {
	if t.Workspace {
		return v.spec.Msg("workspace")
	}
	return string(t.Owner)
}

func (v *diffView) treeLines(k *kit.Kit, width int) []string {
	out := []string{panelHead(k, v.spec, width)}
	if len(v.targets) == 0 {
		return append(out, k.Paint(kit.ToneMuted, "  "+v.spec.Msg("empty")))
	}
	rows := make([][]cell, len(v.targets))
	for i, t := range v.targets {
		label := v.label(t)
		status := t.Status.String()
		rows[i] = append([]cell{
			// A chip pads its label with a space on each side.
			{label, k.Paint(kit.ToneStrong, label)},
			{" " + status + " ", k.Chip(status, chipVariant(t.Status))},
			{t.Branch, k.Paint(kit.ToneMuted, t.Branch)},
		}, v.stat(k, t.Stat.Added, t.Stat.Deleted, t.Orphan)...)
		note := v.treeNote(t)
		rows[i] = append(rows[i], cell{note, k.Paint(kit.ToneMuted, note)})
	}
	return append(out, table(k, rows, &v.trees, width)...)
}

// cell is one table cell, as plain text for the selection bar and
// styled for the other rows.
type cell struct{ plain, styled string }

// table lays rows out in aligned columns, showing the list's window
// with its selected row on the selection bar.
func table(k *kit.Kit, rows [][]cell, l *list, width int) []string {
	widths := widthsOf(rows)
	first, last := l.window()
	return grid(k, rows[first:last], widths, l.Sel-first, width)
}

// grid lays rows out in columns of the given widths, row sel on the
// selection bar (none when sel is out of range).
func grid(k *kit.Kit, rows [][]cell, widths []int, sel, width int) []string {
	out := make([]string, 0, len(rows))
	indent := strings.Repeat(" ", kit.Width(k.Glyphs().Select)+1)
	for i, r := range rows {
		plain, styled := make([]string, len(r)), make([]string, len(r))
		for c, x := range r {
			plain[c], styled[c] = pad(x.plain, widths[c]), pad(x.styled, widths[c])
		}
		if i == sel {
			out = append(out, k.Truncate(k.Row(strings.TrimRight(strings.Join(plain, colGap), " "), true, width), width))
			continue
		}
		out = append(out, k.Truncate(indent+strings.Join(styled, colGap), width))
	}
	return out
}

// widthsOf is each column's widest plain cell over rows.
func widthsOf(rows [][]cell) []int {
	var widths []int
	for _, r := range rows {
		for c, x := range r {
			if c == len(widths) {
				widths = append(widths, 0)
			}
			widths[c] = max(widths[c], kit.Width(x.plain))
		}
	}
	return widths
}

// colGap separates table columns.
const colGap = "  "

// stat is the bar and counts cells of a change; hidden is blank.
func (v *diffView) stat(k *kit.Kit, added, deleted int, hidden bool) []cell {
	if hidden {
		return []cell{{}, {}}
	}
	return []cell{
		{k.PlainDiffBar(added, deleted, v.lay.BarWidth), k.DiffBar(added, deleted, v.lay.BarWidth)},
		{counts(k, added, deleted, true), counts(k, added, deleted, false)},
	}
}

// treeNote is the middle column of a worktree row.
func (v *diffView) treeNote(t DiffTarget) string {
	switch {
	case t.Orphan:
		return v.spec.Msg("orphan")
	case t.Err != "":
		return t.Err
	case t.Updated.IsZero():
		return v.spec.Msg("pending")
	case len(t.Stat.Files) == 0:
		return v.spec.Msg("no_changes")
	}
	return v.spec.Msg("files", len(t.Stat.Files))
}

func chipVariant(s domain.WorktreeStatus) kit.Variant {
	if s == domain.WorktreeActive {
		return kit.Filled
	}
	return kit.Outline
}

// counts renders "+a -d", in the diff tones unless plain (text that
// sits on a selection bar).
func counts(k *kit.Kit, added, deleted int, plain bool) string {
	g := k.Glyphs().Diff
	plus, minus := g.Added+strconv.Itoa(added), g.Removed+strconv.Itoa(deleted)
	if plain {
		return plus + " " + minus
	}
	return k.Paint(kit.ToneAdded, plus) + " " + k.Paint(kit.ToneRemoved, minus)
}

func (v *diffView) fileListLines(k *kit.Kit, width int) []string {
	t, _ := v.current()
	head := k.Paint(kit.TonePrimary, k.Glyphs().Section) + " " + k.Paint(kit.ToneStrong, v.label(t)) + " " +
		k.Paint(kit.ToneMuted, t.Branch+" ("+v.spec.Msg("files_hint")+")")
	summary := "  " + k.Paint(kit.ToneMuted, v.spec.Msg("summary", len(t.Stat.Files), short(t.Stat.Base))) + "  " +
		counts(k, t.Stat.Added, t.Stat.Deleted, false)
	if t.Updated.IsZero() {
		summary = "  " + k.Paint(kit.ToneMuted, v.spec.Msg("pending"))
	}
	out := make([]string, 0, filesHead+len(t.Stat.Files))
	out = append(out, k.Truncate(head, width), k.Truncate(summary, width))
	rows := make([][]cell, len(t.Stat.Files))
	for i, f := range t.Stat.Files {
		mark, path, note := v.spec.Msg("change_"+f.Change.String()), v.path(k, f), v.fileNote(f)
		rows[i] = append([]cell{{mark, k.Paint(changeTone(f.Change), mark)}, {path, k.Paint(kit.ToneText, path)}},
			v.stat(k, f.Added, f.Deleted, f.Binary || f.Large)...)
		rows[i] = append(rows[i], cell{note, k.Paint(kit.ToneMuted, note)})
	}
	return append(out, table(k, rows, &v.files, width)...)
}

func changeTone(c domain.FileChange) kit.Tone {
	switch c {
	case domain.FileAdded:
		return kit.ToneAdded
	case domain.FileDeleted:
		return kit.ToneRemoved
	case domain.FileModified, domain.FileRenamed:
		return kit.ToneMuted
	default:
		return kit.ToneText
	}
}

// path shows a file, or a rename as "old → new".
func (v *diffView) path(k *kit.Kit, f domain.FileStat) string {
	if f.OldPath != "" {
		return f.OldPath + " " + k.Glyphs().Arrow + " " + f.Path
	}
	return f.Path
}

func (v *diffView) fileNote(f domain.FileStat) string {
	switch {
	case f.Binary:
		return v.spec.Msg("binary")
	case f.Large:
		return v.spec.Msg("large")
	case f.Untracked:
		return v.spec.Msg("untracked")
	}
	return ""
}

// shortSHA is how many characters of a commit the viewer shows.
const shortSHA = 7

func short(sha string) string { return sha[:min(len(sha), shortSHA)] }

// diffLines renders the open file in the site's window chrome: a header
// with the path and counts, then numbered, signed lines.
func (v *diffView) diffLines(k *kit.Kit, width int) []string {
	f := v.file
	title := v.path(k, f.FileStat) + "  " + counts(k, f.Added, f.Deleted, true)
	inner := max(1, width-windowFrame)
	var body []string
	switch {
	case f.Binary:
		body = []string{k.Paint(kit.ToneMuted, v.spec.Msg("binary"))}
	case f.Large:
		body = []string{k.Paint(kit.ToneMuted, v.spec.Msg("large"))}
	case len(v.rows) == 0:
		body = []string{k.Paint(kit.ToneMuted, v.spec.Msg("empty_file"))}
	default:
		body = v.body(k, inner)
	}
	out := strings.Split(k.Window(title, strings.Join(body, "\n"), width), "\n")
	pos := v.spec.Msg("position", v.files.Sel+1, v.files.N, v.scroll+1, min(len(v.rows), v.scroll+v.visible()), len(v.rows))
	return append(out, k.Truncate(k.Paint(kit.ToneMuted, "  "+pos+" · "+v.spec.Msg("file_hint")), width))
}

// windowFrame is the cells a window's frame and body margin take.
const windowFrame = 3

// body renders the visible diff rows within inner cells.
func (v *diffView) body(k *kit.Kit, inner int) []string {
	numW := 1
	for _, r := range v.rows {
		numW = max(numW, len(strconv.Itoa(max(r.line.Old, r.line.New))))
	}
	marks := k.Glyphs().Diff
	end := min(len(v.rows), v.scroll+v.visible())
	out := make([]string, 0, end-v.scroll)
	for _, r := range v.rows[v.scroll:end] {
		if r.header != "" {
			out = append(out, k.Truncate(k.Paint(kit.ToneMuted, r.header), inner))
			continue
		}
		l := r.line
		nums := lineNo(l.Old, numW) + " " + lineNo(l.New, numW)
		mark, tone := marks.Context, kit.ToneText
		switch l.Kind {
		case domain.LineAdded:
			mark, tone = marks.Added, kit.ToneAdded
		case domain.LineDeleted:
			mark, tone = marks.Removed, kit.ToneRemoved
		case domain.LineContext:
		}
		text := strings.ReplaceAll(l.Text, "\t", strings.Repeat(" ", v.lay.TabWidth))
		out = append(out, k.Truncate(k.Paint(kit.ToneDim, nums)+" "+k.Paint(tone, mark+" "+text), inner))
	}
	return out
}

// lineNo right-aligns a line number in w cells; zero is blank.
func lineNo(n, w int) string {
	if n == 0 {
		return strings.Repeat(" ", w)
	}
	s := strconv.Itoa(n)
	return strings.Repeat(" ", max(0, w-len(s))) + s
}
