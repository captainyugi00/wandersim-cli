package ports

import (
	"crypto/rand"
	"time"
)

// SystemClock is the wall clock.
type SystemClock struct{}

// Now implements Clock.
func (SystemClock) Now() time.Time { return time.Now() }

// RandomIDs mints random, URL-safe identifiers (crypto/rand.Text: 26
// base32 characters, 130 bits).
type RandomIDs struct{}

// NewID implements IDSource.
func (RandomIDs) NewID() string { return rand.Text() }
