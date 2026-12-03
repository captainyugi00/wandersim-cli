package config

import (
	"testing"
	"time"
)

func TestDurationString(t *testing.T) {
	tests := map[time.Duration]string{
		3 * time.Minute: "3m", 90 * time.Minute: "1h30m", time.Hour: "1h", 1100 * time.Millisecond: "1.1s",
		500 * time.Millisecond: "500ms", 0: "0s", 2*time.Minute + 5*time.Second: "2m5s",
	}
	for d, want := range tests {
		if got := Duration(d).String(); got != want {
			t.Errorf("%v = %q, want %q", d, got, want)
		}
	}
}
