package wreq

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

// The test binary doubles as a fake sidecar when WREQ_FAKE_SIDECAR is
// set, so the Go side is tested without Python.
const (
	envFake     = "WREQ_FAKE_SIDECAR"
	envFakeMode = "WREQ_FAKE_MODE"
	streamGap   = 40 * time.Millisecond
)

var streamChunks = []string{"tok1 ", "tok2 ", "tok3"}

func fakeSidecar() {
	out := bufio.NewWriter(os.Stdout)
	var wmu sync.Mutex
	send := func(f frame) {
		wmu.Lock()
		defer wmu.Unlock()
		_, _ = out.Write(f.encode())
		_ = out.Flush()
	}
	sendJSON := func(t frameType, id uint32, v any) {
		raw, _ := json.Marshal(v)
		send(frame{typ: t, stream: id, payload: raw})
	}
	switch os.Getenv(envFakeMode) {
	case "nohello":
		fmt.Fprintln(os.Stderr, "ModuleNotFoundError: No module named 'wreq'")
		os.Exit(1)
	case "silent":
		time.Sleep(time.Minute)
		os.Exit(0)
	case "badversion":
		sendJSON(frameHello, 0, helloMeta{Protocol: protocolVersion + 1})
	default:
		sendJSON(frameHello, 0, helloMeta{Protocol: protocolVersion, Wreq: "fake"})
	}
	var mu sync.Mutex
	cancels := map[uint32]chan struct{}{}
	in := bufio.NewReader(os.Stdin)
	var wg sync.WaitGroup
	for {
		f, err := readFrame(in)
		if err != nil {
			break
		}
		switch f.typ {
		case frameCancel:
			mu.Lock()
			if c, ok := cancels[f.stream]; ok {
				close(c)
				delete(cancels, f.stream)
			}
			mu.Unlock()
		case frameRequest:
			c := make(chan struct{})
			mu.Lock()
			cancels[f.stream] = c
			mu.Unlock()
			wg.Go(func() { serveFake(f, c, send, sendJSON) })
		default:
		}
	}
	wg.Wait()
}

func serveFake(f frame, cancel <-chan struct{}, send func(frame), sendJSON func(frameType, uint32, any)) {
	meta, body, err := splitRequest(f.payload)
	if err != nil {
		sendJSON(frameError, f.stream, errorMeta{Kind: "protocol", Message: err.Error()})
		return
	}
	id := f.stream
	path := meta.URL[strings.LastIndex(meta.URL, "/"):]
	head := func() {
		sendJSON(frameHead, id, headMeta{Status: 200, Headers: [][2]string{{"X-Method", meta.Method}}})
	}
	switch path {
	case "/echo":
		head()
		probe := ""
		for _, kv := range meta.Headers {
			if kv[0] == "X-Probe" {
				probe = kv[1]
			}
		}
		send(frame{typ: frameData, stream: id, payload: []byte(string(body) + probe)})
		send(frame{typ: frameEnd, stream: id})
	case "/stream":
		head()
		for _, c := range streamChunks {
			send(frame{typ: frameData, stream: id, payload: []byte(c)})
			time.Sleep(streamGap)
		}
		send(frame{typ: frameEnd, stream: id})
	case "/hang":
		head()
		<-cancel
		sendJSON(frameError, id, errorMeta{Kind: "cancelled", Message: "cancelled"})
	case "/crash":
		head()
		send(frame{typ: frameData, stream: id, payload: []byte("partial")})
		os.Exit(3)
	case "/refused":
		sendJSON(frameError, id, errorMeta{Kind: "connect", Message: "connection refused"})
	default:
		sendJSON(frameHead, id, headMeta{Status: 404})
		send(frame{typ: frameEnd, stream: id})
	}
}
