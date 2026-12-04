package kit

import (
	"testing"
	"time"
)

func TestNumbers(t *testing.T) {
	counts := map[int64]string{0: "0", 950: "950", 12_345: "12.3k", 4_500_000: "4.5M"}
	for n, want := range counts {
		if got := Count(n); got != want {
			t.Errorf("Count(%d) = %q, want %q", n, got, want)
		}
	}
	sizes := map[uint64]string{512: "512B", 3 << 19: "1.5MiB", 1 << 30: "1.0GiB", 2048: "2.0KiB"}
	for n, want := range sizes {
		if got := Bytes(n); got != want {
			t.Errorf("Bytes(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestAgo(t *testing.T) {
	tests := map[time.Duration]string{
		-time.Second: "0s", 45 * time.Second: "45s", 12 * time.Minute: "12m", 3*time.Hour + 59*time.Minute: "3h", 50 * time.Hour: "2d",
	}
	for d, want := range tests {
		if got := Ago(d); got != want {
			t.Errorf("Ago(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestSpan(t *testing.T) {
	tests := map[time.Duration]string{
		-time.Second: "0s", 12 * time.Second: "12s", 98 * time.Second: "1m 38s", 2 * time.Minute: "2m",
		2*time.Hour + 5*time.Minute + 30*time.Second: "2h 5m", 76 * time.Hour: "3d 4h",
	}
	for d, want := range tests {
		if got := Span(d); got != want {
			t.Errorf("Span(%v) = %q, want %q", d, got, want)
		}
	}
}
