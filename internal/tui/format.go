package tui

import (
	"strconv"
)

// Token counts above these thresholds are shown as 12.3k and 4.5M.
const (
	thousand = 1_000
	million  = 1_000_000
	// shortPrecision is the decimals in a shortened count.
	shortPrecision = 1
	percent        = 100
)

// shortCount renders n compactly: 950, 12.3k, 4.5M.
func shortCount(n int64) string {
	switch {
	case n >= million:
		return strconv.FormatFloat(float64(n)/million, 'f', shortPrecision, 64) + "M"
	case n >= thousand:
		return strconv.FormatFloat(float64(n)/thousand, 'f', shortPrecision, 64) + "k"
	default:
		return strconv.FormatInt(n, 10)
	}
}
