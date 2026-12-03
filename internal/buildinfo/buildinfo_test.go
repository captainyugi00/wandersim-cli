package buildinfo

import "testing"

func TestGetReturnsStampedValues(t *testing.T) {
	got := Get()
	if got.Version != version || got.Commit != commit || got.Date != date || got.Released != (release == releaseStamp) {
		t.Fatalf("Get() = %+v, want stamped package values", got)
	}
}

func TestDevBuildIsNotReleased(t *testing.T) {
	// Tests are never linked by the release pipeline.
	if Get().Released {
		t.Fatal("a test binary claims to be a release build")
	}
}

func TestInfoString(t *testing.T) {
	info := Info{Version: "1.2.3", Commit: "abc", Date: "2026-12-03"}
	if got, want := info.String(), "1.2.3 (abc, 2026-12-03)"; got != want {
		t.Fatalf("String() = %q, want %q", got, want)
	}
}
