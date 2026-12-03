// Package sse decodes a text/event-stream incrementally. [Reader.Next]
// returns each event the moment the blank line that ends it arrives; it
// never waits for more input than that, so streamed model tokens reach
// the UI as the upstream sends them.
package sse

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// ErrEventTooLarge is returned when one event exceeds the reader's limit.
var ErrEventTooLarge = errors.New("sse: event too large")

// Event is one dispatched server-sent event.
type Event struct {
	// Name is the event type; empty means the default "message".
	Name string
	Data string
	// ID is the last event ID seen on the stream, as the spec defines.
	ID string
	// Retry is the reconnection time the server asked for, if any.
	Retry time.Duration
}

// Reader decodes events from an underlying stream.
type Reader struct {
	br     *bufio.Reader
	max    int
	lastID string
}

// NewReader returns a Reader that fails any event larger than maxEvent
// bytes.
func NewReader(r io.Reader, maxEvent int) *Reader {
	return &Reader{br: bufio.NewReader(r), max: maxEvent}
}

// Field names and syntax from the WHATWG server-sent events spec.
const (
	fieldData  = "data"
	fieldEvent = "event"
	fieldID    = "id"
	fieldRetry = "retry"
	colon      = ':'
)

// Next returns the next event. At the end of the stream it returns
// io.EOF; a final event without its blank line is discarded, as the
// spec requires.
func (r *Reader) Next() (Event, error) {
	var (
		ev      Event
		data    strings.Builder
		hasData bool
		size    int
	)
	for {
		line, err := r.line()
		if err != nil {
			return Event{}, err
		}
		if len(line) == 0 {
			if !hasData {
				ev, size = Event{}, 0 // a blank line with no data dispatches nothing
				continue
			}
			ev.Data, ev.ID = data.String(), r.lastID
			return ev, nil
		}
		if size += len(line); size > r.max {
			return Event{}, fmt.Errorf("%w: over %d bytes", ErrEventTooLarge, r.max)
		}
		name, value := split(line)
		switch name {
		case fieldData:
			if hasData {
				data.WriteByte('\n')
			}
			data.WriteString(value)
			hasData = true
		case fieldEvent:
			ev.Name = value
		case fieldID:
			if !strings.ContainsRune(value, 0) {
				r.lastID = value
			}
		case fieldRetry:
			if ms, err := strconv.ParseUint(value, 10, 63); err == nil {
				ev.Retry = time.Duration(ms) * time.Millisecond
			}
		}
	}
}

// line reads one line without its terminator (LF or CRLF), however
// long, within the event limit. Lone-CR endings are not supported: no
// model API sends them.
func (r *Reader) line() (string, error) {
	var long []byte
	for {
		chunk, err := r.br.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			if len(long)+len(chunk) > r.max {
				return "", fmt.Errorf("%w: over %d bytes", ErrEventTooLarge, r.max)
			}
			long = append(long, chunk...)
			continue
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return "", io.EOF
			}
			return "", err
		}
		if long != nil {
			chunk = append(long, chunk...)
		}
		chunk = bytes.TrimSuffix(bytes.TrimSuffix(chunk, []byte{'\n'}), []byte{'\r'})
		return string(chunk), nil
	}
}

// split parses "name: value"; a line starting with a colon is a comment
// and yields an empty name.
func split(line string) (name, value string) {
	name, value, found := strings.Cut(line, string(colon))
	if !found {
		return line, ""
	}
	return name, strings.TrimPrefix(value, " ")
}
