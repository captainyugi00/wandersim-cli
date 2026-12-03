package kit

import "strconv"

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
