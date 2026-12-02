package buildinfo

import "testing"

func TestGetReturnsStampedValues(t *testing.T) {
	got := Get()
	if got.Version != version || got.Commit != commit || got.Date != date {
		t.Fatalf("Get() = %+v, want stamped package values", got)
	}
}

func TestInfoString(t *testing.T) {
	info := Info{Version: "1.2.3", Commit: "abc", Date: "2026-12-03"}
	if got, want := info.String(), "1.2.3 (abc, 2026-12-03)"; got != want {
		t.Fatalf("String() = %q, want %q", got, want)
	}
}
