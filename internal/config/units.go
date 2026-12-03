package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Duration is a time.Duration that encodes as a Go duration string
// ("150ms", "5m") in JSON.
type Duration time.Duration

// Std returns the value as a time.Duration.
func (d Duration) Std() time.Duration { return time.Duration(d) }

// String renders the duration the way settings are written: "3m", not
// "3m0s"; "1h30m", not "1h30m0s".
func (d Duration) String() string {
	s := time.Duration(d).String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

// MarshalJSON implements json.Marshaler.
func (d Duration) MarshalJSON() ([]byte, error) { return json.Marshal(d.String()) }

// UnmarshalJSON implements json.Unmarshaler.
func (d *Duration) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("duration must be a string like \"150ms\": %w", err)
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return err
	}
	*d = Duration(v)
	return nil
}

// ByteSize is a size in bytes that encodes with binary units ("64MiB").
type ByteSize int64

// Binary size units.
const (
	Byte ByteSize = 1
	KiB           = Byte << 10
	MiB           = KiB << 10
	GiB           = MiB << 10
)

var sizeUnits = []struct {
	suffix string
	size   ByteSize
}{{"GiB", GiB}, {"MiB", MiB}, {"KiB", KiB}, {"B", Byte}}

// Int64 returns the size as an int64 byte count.
func (s ByteSize) Int64() int64 { return int64(s) }

// String renders the size with the largest exact binary unit.
func (s ByteSize) String() string {
	for _, u := range sizeUnits {
		if s != 0 && s%u.size == 0 {
			return strconv.FormatInt(int64(s/u.size), 10) + u.suffix
		}
	}
	return "0B"
}

// MarshalJSON implements json.Marshaler.
func (s ByteSize) MarshalJSON() ([]byte, error) { return json.Marshal(s.String()) }

// ErrBadSize reports an unparsable size string.
var ErrBadSize = errors.New("size must look like \"64MiB\", \"512KiB\" or \"1024B\"")

// UnmarshalJSON implements json.Unmarshaler.
func (s *ByteSize) UnmarshalJSON(b []byte) error {
	var str string
	if err := json.Unmarshal(b, &str); err != nil {
		return ErrBadSize
	}
	for _, u := range sizeUnits {
		if num, ok := strings.CutSuffix(str, u.suffix); ok {
			n, err := strconv.ParseInt(strings.TrimSpace(num), 10, 64)
			if err != nil {
				return fmt.Errorf("%w: %q", ErrBadSize, str)
			}
			*s = ByteSize(n) * u.size
			return nil
		}
	}
	return fmt.Errorf("%w: %q", ErrBadSize, str)
}

// Ratio is a fraction in [0, 1], e.g. the context usage that triggers
// automatic compaction.
type Ratio float64
