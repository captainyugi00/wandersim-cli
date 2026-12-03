package wreq

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/captainyugi00/wandersim-cli/internal/enum"
)

// Wire format, mirrored by sidecar/wreq_sidecar/protocol.py:
//
//	u32 length (big endian, of everything after it) | u8 type | u32 stream | payload
const (
	protocolVersion = 1
	lenSize         = 4
	headSize        = 5
	maxFrame        = 16 << 20
)

type frameType uint8

const (
	_ frameType = iota
	frameHello
	frameRequest
	frameCancel
	frameHead
	frameData
	frameEnd
	frameError
)

var frameTypes = enum.New[frameType]("frame", "invalid", "hello", "request", "cancel", "head", "data", "end", "error")

func (t frameType) String() string { return frameTypes.Name(t) }

var errFrame = errors.New("wreq: malformed frame")

type frame struct {
	typ     frameType
	stream  uint32
	payload []byte
}

// encode renders f as one buffer, so a frame is written with one call.
func (f frame) encode() []byte {
	buf := make([]byte, lenSize+headSize+len(f.payload))
	binary.BigEndian.PutUint32(buf, uint32(headSize+len(f.payload))) //nolint:gosec // payloads are bounded by maxFrame
	buf[lenSize] = byte(f.typ)
	binary.BigEndian.PutUint32(buf[lenSize+1:], f.stream)
	copy(buf[lenSize+headSize:], f.payload)
	return buf
}

func readFrame(r *bufio.Reader) (frame, error) {
	var hdr [lenSize + headSize]byte
	if _, err := io.ReadFull(r, hdr[:lenSize]); err != nil {
		return frame{}, err
	}
	n := binary.BigEndian.Uint32(hdr[:lenSize])
	if n < headSize || n > maxFrame {
		return frame{}, fmt.Errorf("%w: length %d", errFrame, n)
	}
	if _, err := io.ReadFull(r, hdr[lenSize:]); err != nil {
		return frame{}, fmt.Errorf("%w: %w", errFrame, err)
	}
	f := frame{typ: frameType(hdr[lenSize]), stream: binary.BigEndian.Uint32(hdr[lenSize+1:])}
	if !frameTypes.Valid(f.typ) || f.typ == 0 {
		return frame{}, fmt.Errorf("%w: type %d", errFrame, hdr[lenSize])
	}
	f.payload = make([]byte, n-headSize)
	if _, err := io.ReadFull(r, f.payload); err != nil {
		return frame{}, fmt.Errorf("%w: %w", errFrame, err)
	}
	return f, nil
}

// Payloads.

type requestMeta struct {
	Method    string      `json:"method"`
	URL       string      `json:"url"`
	Headers   [][2]string `json:"headers,omitempty"`
	TimeoutMS int64       `json:"timeout_ms,omitempty"`
}

type headMeta struct {
	Status  int         `json:"status"`
	Headers [][2]string `json:"headers"`
}

type errorMeta struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

type helloMeta struct {
	Protocol int    `json:"protocol"`
	Wreq     string `json:"wreq"`
}

func requestPayload(meta requestMeta, body []byte) ([]byte, error) {
	raw, err := json.Marshal(meta)
	if err != nil {
		return nil, err
	}
	out := make([]byte, lenSize, lenSize+len(raw)+len(body))
	binary.BigEndian.PutUint32(out, uint32(len(raw))) //nolint:gosec // metadata is far below 4 GiB
	return append(append(out, raw...), body...), nil
}
