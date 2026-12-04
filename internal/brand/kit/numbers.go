package kit

import (
	"strconv"
	"time"
)

// Counts above these thresholds are shown as 12.3k and 4.5M.
const (
	thousand = 1_000
	million  = 1_000_000
	// shortPrecision is the decimals in a shortened number.
	shortPrecision = 1
	// Percent scales a fraction to a percentage.
	Percent = 100
)

// Binary units for Bytes, largest first.
var byteUnits = []struct {
	suffix string
	size   uint64
}{{"GiB", 1 << 30}, {"MiB", 1 << 20}, {"KiB", 1 << 10}}

// Count renders n compactly: 950, 12.3k, 4.5M.
func Count(n int64) string {
	switch {
	case n >= million:
		return strconv.FormatFloat(float64(n)/million, 'f', shortPrecision, 64) + "M"
	case n >= thousand:
		return strconv.FormatFloat(float64(n)/thousand, 'f', shortPrecision, 64) + "k"
	default:
		return strconv.FormatInt(n, 10)
	}
}

// Bytes renders a size compactly in binary units: 512B, 3.4MiB, 1.2GiB.
func Bytes(n uint64) string {
	for _, u := range byteUnits {
		if n >= u.size {
			return strconv.FormatFloat(float64(n)/float64(u.size), 'f', shortPrecision, 64) + u.suffix
		}
	}
	return strconv.FormatUint(n, 10) + "B"
}

// Ago renders an elapsed time in its largest whole unit: 45s, 12m, 3h,
// 2d. Under a second is 0s.
func Ago(d time.Duration) string {
	switch {
	case d >= day:
		return strconv.FormatInt(int64(d/day), 10) + "d"
	case d >= time.Hour:
		return strconv.FormatInt(int64(d/time.Hour), 10) + "h"
	case d >= time.Minute:
		return strconv.FormatInt(int64(d/time.Minute), 10) + "m"
	default:
		return strconv.FormatInt(int64(max(0, d/time.Second)), 10) + "s"
	}
}

// day is the largest unit Ago uses.
const day = 24 * time.Hour

// spanUnits are the units Span reads a duration in, largest first.
var spanUnits = []struct {
	size   time.Duration
	suffix string
}{{day, "d"}, {time.Hour, "h"}, {time.Minute, "m"}, {time.Second, "s"}}

// Span renders an elapsed time in its two largest units: 1m 38s, 2h 5m,
// 3d 4h. Under a minute it is whole seconds, and a zero second unit is
// dropped: 12s, 2m.
func Span(d time.Duration) string {
	d = max(0, d)
	for i, u := range spanUnits[:len(spanUnits)-1] {
		if d < u.size {
			continue
		}
		out := strconv.FormatInt(int64(d/u.size), 10) + u.suffix
		next := spanUnits[i+1]
		if rest := (d % u.size) / next.size; rest > 0 {
			out += " " + strconv.FormatInt(int64(rest), 10) + next.suffix
		}
		return out
	}
	return Ago(d)
}
