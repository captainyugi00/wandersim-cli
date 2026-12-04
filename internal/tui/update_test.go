package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

// wideWidth leaves the status bar room for its middle part.
const wideWidth = 100

func TestUpdateHintInStatusBar(t *testing.T) {
	m := testModel(t, nil)
	m.Update(tea.WindowSizeMsg{Width: wideWidth, Height: testHeight})
	if strings.Contains(screen(m), "available") {
		t.Fatal("hint shown before any update was reported")
	}
	m.Update(UpdateMsg{Version: "v0.2.0"})
	golden.Assert(t, "status_update", screen(m))
	m.Update(UpdateMsg{Version: "v0.2.0", Installed: true})
	if !strings.Contains(screen(m), "v0.2.0 installed") {
		t.Fatalf("installed hint missing:\n%s", screen(m))
	}
}

func TestSetupHintInStatusBar(t *testing.T) {
	m := testModel(t, nil)
	m.Update(tea.WindowSizeMsg{Width: wideWidth, Height: testHeight})
	m.Update(SetupMsg{Stage: domain.SetupInstall})
	golden.Assert(t, "status_setup", screen(m))
	m.Update(SetupMsg{Failed: true})
	if !strings.Contains(screen(m), "setup failed") {
		t.Fatalf("failure hint missing:\n%s", screen(m))
	}
	m.Update(SetupMsg{Stage: domain.SetupInstall})
	m.Update(SetupMsg{Stage: domain.SetupDone})
	if strings.Contains(screen(m), "sidecar") {
		t.Fatalf("hint kept after setup finished:\n%s", screen(m))
	}
}
