package wordmark

// splitmix64 constants (Steele, Lea, Flood 2014).
const (
	smGamma                      = 0x9e3779b97f4a7c15
	smMul1                       = 0xbf58476d1ce4e5b9
	smMul2                       = 0x94d049bb133111eb
	smShift1, smShift2, smShift3 = 30, 27, 31
	// coordinate mixing primes
	primeX = 0x8da6b343
	primeY = 0xd8163841
	primeS = 0xcb1ab31f
)

// hash mixes a seed, a salt and a cell position into 64 well-distributed
// bits. It replaces random state: the same inputs always give the same
// glyph, so frames are pure functions of the frame number.
func hash(seed, salt uint64, x, y int) uint64 {
	z := seed + salt*primeS + uint64(x)*primeX + uint64(y)*primeY + smGamma //nolint:gosec // wrapping is intended
	z = (z ^ (z >> smShift1)) * smMul1
	z = (z ^ (z >> smShift2)) * smMul2
	return z ^ (z >> smShift3)
}

// hashBits is the width of a hash; unitBits of them make a uniform
// float in [0, 1).
const hashBits = 64

// unitBits is how many hash bits make a uniform float in [0, 1).
const unitBits = 53

// unit maps a hash to [0, 1).
func unit(h uint64) float64 { return float64(h>>(hashBits-unitBits)) / float64(uint64(1)<<unitBits) }

// pickIndex maps a hash onto [0, n). n must be positive; a non-positive n
// yields 0 so callers never index out of range.
func pickIndex(h uint64, n int) int {
	if n <= 0 {
		return 0
	}
	return int(h % uint64(n)) //nolint:gosec // h % n < n, which fits in int
}
