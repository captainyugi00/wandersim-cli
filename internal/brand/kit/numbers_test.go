package kit

import "testing"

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
