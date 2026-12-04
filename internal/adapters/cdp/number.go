package cdp

import "encoding/json"

// integralNumbers rewrites every number in a JSON value that is written
// with a zero fraction and no exponent ("42.0", "-3.00") to its integer
// form ("42", "-3"). obscura serializes all JavaScript numbers as floats,
// where Chrome writes integers bare; without this a script result could
// not be decoded into a Go int. Strings are left alone, and raw is
// returned as is when no number needs rewriting.
func integralNumbers(raw json.RawMessage) json.RawMessage {
	var out []byte // nil until the first rewrite
	last := 0      // raw[last:] has not been copied to out yet
	for i := 0; i < len(raw); {
		switch c := raw[i]; {
		case c == '"':
			i = skipString(raw, i)
		case c == '-' || isDigit(c):
			if c == '-' {
				i++
			}
			for i < len(raw) && isDigit(raw[i]) {
				i++
			}
			if i >= len(raw) || raw[i] != '.' {
				i = skipNumberTail(raw, i)
				continue
			}
			dot := i
			i++
			zeros := true
			for i < len(raw) && isDigit(raw[i]) {
				zeros = zeros && raw[i] == '0'
				i++
			}
			end := i
			i = skipNumberTail(raw, i)
			if !zeros || i != end {
				continue // a real fraction, or an exponent
			}
			out = append(out, raw[last:dot]...)
			last = end
		default:
			i++
		}
	}
	if out == nil {
		return raw
	}
	return append(out, raw[last:]...)
}

// skipString returns the index just past the string starting at raw[i].
func skipString(raw []byte, i int) int {
	for i++; i < len(raw); i++ {
		switch raw[i] {
		case '\\':
			i++
		case '"':
			return i + 1
		}
	}
	return i
}

// skipNumberTail skips an exponent, if any, from raw[i].
func skipNumberTail(raw []byte, i int) int {
	if i < len(raw) && (raw[i] == 'e' || raw[i] == 'E') {
		i++
		for i < len(raw) && (raw[i] == '+' || raw[i] == '-' || isDigit(raw[i])) {
			i++
		}
	}
	return i
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }
