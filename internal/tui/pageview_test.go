package tui

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

// Wide enough for the page pane beside the transcript.
const (
	pageWidth  = 120
	pageHeight = 24
)

// shot is a PNG page: a dark band across the top over white.
func shot(t testing.TB) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 320, 200))
	for y := range 200 {
		for x := range 320 {
			c := color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
			if y < 50 {
				c = color.NRGBA{R: 0x10, G: 0x10, B: 0x10, A: 0xff}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func frame(i int, png []byte) domain.PageFrame {
	return domain.PageFrame{
		Agent: "main", Tab: "T1", URL: fmt.Sprintf("https://example.com/%d", i),
		Title: fmt.Sprintf("Page %d", i), Action: fmt.Sprintf("click %d", i), Shot: png,
	}
}

// pageModel is a shell at pageWidth with a page feed.
func pageModel(t *testing.T) (*Model, *PageFeed) {
	t.Helper()
	m := testModel(t, nil)
	feed := NewPageFeed(m.opts.UI.Page.Pending)
	m.opts.Pages = feed
	m.Update(tea.WindowSizeMsg{Width: pageWidth, Height: pageHeight})
	return m, feed
}

// deliver publishes frames and runs the feed's listen command once, as
// Bubble Tea would.
func deliver(t *testing.T, m *Model, feed *PageFeed, frames ...domain.PageFrame) tea.Cmd {
	t.Helper()
	for _, f := range frames {
		feed.Publish(f)
	}
	msg := m.listenPages()()
	_, cmd := m.Update(msg)
	return cmd
}

func TestPagePaneBesideTheTranscript(t *testing.T) {
	m, feed := pageModel(t)
	if strings.Contains(screen(m), "example.com") {
		t.Fatal("no pane before the first action")
	}
	png := shot(t)
	cmd := deliver(t, m, feed, frame(1, png), frame(2, nil))
	if cmd == nil {
		t.Fatal("the model keeps listening")
	}
	golden.Assert(t, "page_pane", screen(m))
	s := ansi.Strip(screen(m))
	for _, want := range []string{"Page 2", "https://example.com/2", "live", "main → click 1", "main → click 2"} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q:\n%s", want, s)
		}
	}
	assertFits(t, m, pageWidth, pageHeight)
}

func TestPagePaneStepsAndHides(t *testing.T) {
	m, feed := pageModel(t)
	deliver(t, m, feed, frame(1, shot(t)), frame(2, nil), frame(3, nil))
	press(m, "ctrl+pgup")
	s := ansi.Strip(screen(m))
	if !strings.Contains(s, "2 of 3") || !strings.Contains(s, "https://example.com/2") {
		t.Fatalf("stepped back:\n%s", s)
	}
	// New frames while stepping do not move the view.
	deliver(t, m, feed, frame(4, nil))
	if s := ansi.Strip(screen(m)); !strings.Contains(s, "2 of 4") {
		t.Fatalf("held while stepping:\n%s", s)
	}
	press(m, "ctrl+pgdown", "ctrl+pgdown")
	if s := ansi.Strip(screen(m)); !strings.Contains(s, "live") || !strings.Contains(s, "https://example.com/4") {
		t.Fatalf("back to live:\n%s", s)
	}
	press(m, "ctrl+o")
	if strings.Contains(screen(m), "example.com") {
		t.Fatal("ctrl+o hides the pane")
	}
	press(m, "ctrl+o")
	if !strings.Contains(screen(m), "example.com") {
		t.Fatal("ctrl+o shows it again")
	}
}

func TestPagePaneNeedsRoom(t *testing.T) {
	m, feed := pageModel(t)
	deliver(t, m, feed, frame(1, shot(t)))
	m.Update(tea.WindowSizeMsg{Width: m.opts.UI.Page.MinWidth - 1, Height: pageHeight})
	if strings.Contains(screen(m), "example.com") {
		t.Fatal("a narrow terminal keeps the whole width for the transcript")
	}
}

func TestPageViewIsPure(t *testing.T) {
	m, feed := pageModel(t)
	deliver(t, m, feed, frame(1, shot(t)))
	if a, b := screen(m), screen(m); a != b {
		t.Fatal("View changed between two calls")
	}
	if m.ticking {
		t.Fatal("a page frame starts no animation")
	}
}

func TestPageFeedDropsTheOldest(t *testing.T) {
	feed := NewPageFeed(2)
	for i := range 5 {
		feed.Publish(frame(i, nil))
	}
	got := feed.take()
	if len(got) != 2 || got[0].Title != "Page 3" || got[1].Title != "Page 4" {
		t.Fatalf("kept %+v", got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if msg := feed.listen(ctx, 10)(); msg != nil {
		t.Fatalf("a cancelled listen ends: %v", msg)
	}
}

func TestBrokenScreenshotsAreLeftOut(t *testing.T) {
	f := prepare(frame(1, []byte("not a png")), 100)
	if f.shot.W != 0 || f.title != "Page 1" {
		t.Fatalf("%+v", f)
	}
	if f := prepare(frame(1, shot(t)), 100); f.shot.W != 100 || f.shot.H != 62 {
		t.Fatalf("reduced to %dx%d", f.shot.W, f.shot.H)
	}
}

// BenchmarkPagePane is the update-loop cost of a browser action: add
// a prepared frame, render the pane and draw the screen.
func BenchmarkPagePane(b *testing.B) {
	m := testModel(b, nil)
	m.Update(tea.WindowSizeMsg{Width: pageWidth, Height: 40})
	f := prepare(frame(1, shot(b)), m.opts.UI.Page.ShotWidth)
	b.ReportAllocs()
	for b.Loop() {
		m.Update(pageMsg{frames: []pageFrame{f}})
		_ = m.View()
	}
}

// BenchmarkPrepareShot is the off-loop cost: decode and reduce one
// screenshot.
func BenchmarkPrepareShot(b *testing.B) {
	png := shot(b)
	b.ReportAllocs()
	for b.Loop() {
		prepare(frame(1, png), 240)
	}
}
