package cdp

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // RFC 6455 fixes SHA-1 for the handshake; it is not used for security
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/textproto"
	"net/url"
	"strings"
	"sync"
)

// WebSocket protocol facts (RFC 6455).
const (
	wsGUID       = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
	wsVersion    = "13"
	wsKeyBytes   = 16
	wsMaskBytes  = 4
	wsSchemeWS   = "ws"
	finBit       = 0x80
	opMask       = 0x0f
	maskBit      = 0x80
	lenMask      = 0x7f
	len16        = 126
	len64        = 127
	maxLen7      = 125
	maxLen16     = 0xffff
	headerMax    = 14
	statusSwitch = "101"

	opContinuation = 0x0
	opText         = 0x1
	opBinary       = 0x2
	opClose        = 0x8
	opPing         = 0x9
	opPong         = 0xa
)

// Errors.
var (
	// ErrNotLoopback is returned for an endpoint off this machine: the
	// CDP channel never leaves it (docs/adr/0005).
	ErrNotLoopback = errors.New("cdp: endpoint is not on loopback")
	// ErrHandshake is a refused or malformed WebSocket upgrade.
	ErrHandshake = errors.New("cdp: websocket handshake failed")
	// ErrTooLarge is a message over the configured limit.
	ErrTooLarge = errors.New("cdp: message too large")
	// ErrProtocol is a malformed frame.
	ErrProtocol = errors.New("cdp: websocket protocol error")
)

// ws is a minimal client side of RFC 6455: text messages, fragmentation,
// ping/pong and close. It is all the CDP channel needs, without net/http.
type ws struct {
	c   net.Conn
	r   *bufio.Reader
	max int64

	wmu sync.Mutex
}

// dialWS opens a WebSocket to a loopback ws:// URL, sending token as a
// bearer token when set.
func dialWS(ctx context.Context, rawURL, token string, maxMessage int64) (*ws, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrHandshake, err) //nolint:errorlint // detail
	}
	if u.Scheme != wsSchemeWS {
		return nil, fmt.Errorf("%w: scheme %q", ErrHandshake, u.Scheme)
	}
	if !loopbackHost(u.Hostname()) {
		return nil, fmt.Errorf("%w: %s", ErrNotLoopback, u.Host)
	}
	var d net.Dialer
	c, err := d.DialContext(ctx, "tcp", u.Host)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	w, err := handshake(c, u, token, maxMessage)
	if !stop() || err != nil {
		_ = c.Close()
		if err == nil {
			err = ctx.Err()
		}
		return nil, err
	}
	return w, nil
}

func loopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func handshake(c net.Conn, u *url.URL, token string, maxMessage int64) (*ws, error) {
	raw := make([]byte, wsKeyBytes)
	_, _ = rand.Read(raw)
	key := base64.StdEncoding.EncodeToString(raw)
	var b strings.Builder
	fmt.Fprintf(&b, "GET %s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n", u.RequestURI(), u.Host)
	fmt.Fprintf(&b, "Sec-WebSocket-Key: %s\r\nSec-WebSocket-Version: %s\r\n", key, wsVersion)
	if token != "" {
		fmt.Fprintf(&b, "Authorization: Bearer %s\r\n", token)
	}
	b.WriteString("\r\n")
	if _, err := io.WriteString(c, b.String()); err != nil {
		return nil, err
	}
	r := bufio.NewReader(c)
	tp := textproto.NewReader(r)
	status, err := tp.ReadLine()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrHandshake, err) //nolint:errorlint // detail
	}
	if f := strings.Fields(status); len(f) < 2 || f[1] != statusSwitch {
		return nil, fmt.Errorf("%w: %s", ErrHandshake, status)
	}
	h, err := tp.ReadMIMEHeader()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrHandshake, err) //nolint:errorlint // detail
	}
	if h.Get("Sec-WebSocket-Accept") != acceptKey(key) {
		return nil, fmt.Errorf("%w: bad Sec-WebSocket-Accept", ErrHandshake)
	}
	return &ws{c: c, r: r, max: maxMessage}, nil
}

// acceptKey is the server's expected answer to key.
func acceptKey(key string) string {
	sum := sha1.Sum([]byte(key + wsGUID)) //nolint:gosec // fixed by RFC 6455
	return base64.StdEncoding.EncodeToString(sum[:])
}

// write sends one masked frame.
func (w *ws) write(op byte, payload []byte) error {
	hdr := make([]byte, 0, headerMax)
	hdr = append(hdr, finBit|op)
	n := len(payload)
	switch {
	case n <= maxLen7:
		hdr = append(hdr, maskBit|byte(n))
	case n <= maxLen16:
		hdr = append(hdr, maskBit|len16)
		hdr = binary.BigEndian.AppendUint16(hdr, uint16(n))
	default:
		hdr = append(hdr, maskBit|len64)
		hdr = binary.BigEndian.AppendUint64(hdr, uint64(n))
	}
	mask := make([]byte, wsMaskBytes)
	_, _ = rand.Read(mask)
	hdr = append(hdr, mask...)
	buf := make([]byte, len(hdr)+n)
	copy(buf, hdr)
	for i, c := range payload {
		buf[len(hdr)+i] = c ^ mask[i%wsMaskBytes]
	}
	w.wmu.Lock()
	defer w.wmu.Unlock()
	_, err := w.c.Write(buf)
	return err
}

// Send writes one text message.
func (w *ws) Send(msg []byte) error { return w.write(opText, msg) }

// Read returns the next complete data message, answering pings on the
// way. A close frame ends the stream with io.EOF.
func (w *ws) Read() ([]byte, error) {
	var msg []byte
	for {
		fin, op, payload, err := w.frame(int64(len(msg)))
		if err != nil {
			return nil, err
		}
		switch op {
		case opPing:
			if err := w.write(opPong, payload); err != nil {
				return nil, err
			}
			continue
		case opPong:
			continue
		case opClose:
			_ = w.write(opClose, nil)
			return nil, io.EOF
		case opText, opBinary, opContinuation:
			msg = append(msg, payload...)
		default:
			return nil, fmt.Errorf("%w: opcode %#x", ErrProtocol, op)
		}
		if fin {
			return msg, nil
		}
	}
}

// frame reads one frame; have is how much of the message is buffered.
func (w *ws) frame(have int64) (bool, byte, []byte, error) {
	var h [2]byte
	if _, err := io.ReadFull(w.r, h[:]); err != nil {
		return false, 0, nil, err
	}
	fin, op := h[0]&finBit != 0, h[0]&opMask
	if h[1]&maskBit != 0 {
		return false, 0, nil, fmt.Errorf("%w: masked server frame", ErrProtocol)
	}
	n := int64(h[1] & lenMask)
	switch n {
	case len16:
		var b [2]byte
		if _, err := io.ReadFull(w.r, b[:]); err != nil {
			return false, 0, nil, err
		}
		n = int64(binary.BigEndian.Uint16(b[:]))
	case len64:
		var b [8]byte
		if _, err := io.ReadFull(w.r, b[:]); err != nil {
			return false, 0, nil, err
		}
		u := binary.BigEndian.Uint64(b[:])
		if u > math.MaxInt64 {
			return false, 0, nil, ErrTooLarge
		}
		n = int64(u)
	}
	if have+n > w.max {
		return false, 0, nil, ErrTooLarge
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(w.r, payload); err != nil {
		return false, 0, nil, err
	}
	return fin, op, payload, nil
}

// Close sends a close frame and drops the connection.
func (w *ws) Close() error {
	_ = w.write(opClose, nil)
	return w.c.Close()
}
