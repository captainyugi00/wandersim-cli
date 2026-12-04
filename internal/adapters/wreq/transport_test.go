package wreq

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/sidecar"
)

func TestMain(m *testing.M) {
	if os.Getenv(envFake) != "" {
		fakeSidecar()
		os.Exit(0)
	}
	goleak.VerifyTestMain(m)
}

// fakeStartTimeout is generous: spawning the race-instrumented test
// binary can take seconds while the whole suite runs in parallel.
const fakeStartTimeout = 10 * time.Second

func fakeOptions(mode string) Options {
	return Options{
		Python: os.Args[0], Args: []string{"-test.run=^$"},
		Env:          []string{envFake + "=1", envFakeMode + "=" + mode},
		StartTimeout: fakeStartTimeout, IdleTimeout: time.Minute, RequestTimeout: time.Minute,
		ShutdownGrace: time.Second, StreamBuffer: 8,
	}
}

func newFake(t *testing.T, mode string, tweak func(*Options)) *Transport {
	t.Helper()
	opts := fakeOptions(mode)
	if tweak != nil {
		tweak(&opts)
	}
	tr := New(opts)
	t.Cleanup(func() { _ = tr.Close() })
	return tr
}

func get(path string) ports.HTTPRequest {
	return ports.HTTPRequest{Method: http.MethodGet, URL: "http://fake" + path}
}

func kindOf(t *testing.T, err error) ports.TransportErrorKind {
	t.Helper()
	var te *ports.TransportError
	if !errors.As(err, &te) {
		t.Fatalf("error %v is not a TransportError", err)
	}
	return te.Kind
}

func TestEcho(t *testing.T) {
	tr := newFake(t, "ok", nil)
	req := ports.HTTPRequest{Method: http.MethodPost, URL: "http://fake/echo", Header: http.Header{"X-Probe": {"42"}}, Body: []byte("payload")}
	resp, err := tr.Do(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	got, err := io.ReadAll(resp.Body)
	if err != nil || string(got) != "payload42" || resp.Status != 200 || resp.Header.Get("X-Method") != "POST" {
		t.Fatalf("resp = %d %v %q %v", resp.Status, resp.Header, got, err)
	}
}

// Each chunk must be readable as soon as it arrives, not when the
// response ends.
func TestStreamsInRealTime(t *testing.T) {
	tr := newFake(t, "ok", nil)
	resp, err := tr.Do(context.Background(), get("/stream"))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	buf := make([]byte, 64)
	start := time.Now()
	n, err := resp.Body.Read(buf)
	if err != nil || string(buf[:n]) != streamChunks[0] {
		t.Fatalf("first read = %q, %v", buf[:n], err)
	}
	if took := time.Since(start); took >= streamGap*time.Duration(len(streamChunks)-1) {
		t.Fatalf("first chunk took %v: stream was buffered", took)
	}
	rest, _ := io.ReadAll(resp.Body)
	if string(buf[:n])+string(rest) != strings.Join(streamChunks, "") {
		t.Fatalf("body = %q", string(buf[:n])+string(rest))
	}
}

// Hundreds of concurrent requests share one sidecar.
func TestOneSidecarForAllRequests(t *testing.T) {
	tr := newFake(t, "ok", nil)
	var wg sync.WaitGroup
	errs := make(chan error, 200)
	for i := range 200 {
		wg.Go(func() {
			req := ports.HTTPRequest{Method: http.MethodPost, URL: "http://fake/echo", Body: fmt.Appendf(nil, "%d", i)}
			resp, err := tr.Do(context.Background(), req)
			if err != nil {
				errs <- err
				return
			}
			defer resp.Body.Close()
			if got, _ := io.ReadAll(resp.Body); string(got) != fmt.Sprint(i) {
				errs <- fmt.Errorf("request %d got %q", i, got)
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if s := tr.Stats(); s.Starts != 1 || s.InFlight != 0 {
		t.Fatalf("stats = %+v", s)
	}
}

func TestContextCancelMidStream(t *testing.T) {
	tr := newFake(t, "ok", nil)
	ctx, cancel := context.WithCancel(context.Background())
	resp, err := tr.Do(ctx, get("/hang"))
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, err := resp.Body.Read(make([]byte, 8)); kindOf(t, err) != ports.TransportCancelled {
		t.Fatalf("err = %v", err)
	}
	_ = resp.Body.Close()
	if tr.Stats().InFlight != 0 {
		t.Fatal("request not released")
	}
}

func TestEarlyCloseCancelsUpstream(t *testing.T) {
	tr := newFake(t, "ok", nil)
	resp, err := tr.Do(context.Background(), get("/hang"))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	_ = resp.Body.Close()
	if _, err := resp.Body.Read(make([]byte, 1)); err == nil {
		t.Fatal("read after close succeeded")
	}
	// The sidecar keeps serving after the cancel.
	resp2, err := tr.Do(context.Background(), get("/echo"))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp2.Body.Close()
	if tr.Stats().InFlight != 0 {
		t.Fatalf("stats = %+v", tr.Stats())
	}
}

func TestUpstreamErrorIsTyped(t *testing.T) {
	tr := newFake(t, "ok", nil)
	_, err := tr.Do(context.Background(), get("/refused"))
	if k := kindOf(t, err); k != ports.TransportConnect || !k.Retryable() {
		t.Fatalf("kind = %v", k)
	}
}

// A crash fails the open stream with a retryable error and the next
// request starts a new sidecar.
func TestCrashRestarts(t *testing.T) {
	tr := newFake(t, "ok", nil)
	resp, err := tr.Do(context.Background(), get("/crash"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(resp.Body)
	if string(got) != "partial" || kindOf(t, err) != ports.TransportExited {
		t.Fatalf("got %q, %v", got, err)
	}
	_ = resp.Body.Close()
	resp, err = tr.Do(context.Background(), get("/echo"))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if s := tr.Stats(); s.Starts != 2 {
		t.Fatalf("stats = %+v", s)
	}
}

func TestIdleSidecarExits(t *testing.T) {
	tr := newFake(t, "ok", func(o *Options) { o.IdleTimeout = 30 * time.Millisecond })
	resp, err := tr.Do(context.Background(), get("/echo"))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	deadline := time.Now().Add(3 * time.Second)
	for tr.Stats().Running {
		if time.Now().After(deadline) {
			t.Fatal("idle sidecar still running")
		}
		time.Sleep(10 * time.Millisecond)
	}
	resp, err = tr.Do(context.Background(), get("/echo"))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if tr.Stats().Starts != 2 {
		t.Fatalf("stats = %+v", tr.Stats())
	}
}

func TestUnavailable(t *testing.T) {
	cases := []struct {
		mode, want string
		tweak      func(*Options)
	}{
		{"nohello", "No module named 'wreq'", nil},
		{"badversion", "protocol", nil},
		{"silent", "no handshake", func(o *Options) { o.StartTimeout = 100 * time.Millisecond }},
		{"ok", "start", func(o *Options) { o.Python = "definitely-not-a-python-binary" }},
	}
	for _, tc := range cases {
		t.Run(tc.mode, func(t *testing.T) {
			tr := newFake(t, tc.mode, tc.tweak)
			_, err := tr.Do(context.Background(), get("/echo"))
			if kindOf(t, err) != ports.TransportUnavailable || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestClosedTransport(t *testing.T) {
	tr := newFake(t, "ok", nil)
	_ = tr.Close()
	if _, err := tr.Do(context.Background(), get("/echo")); kindOf(t, err) != ports.TransportCancelled {
		t.Fatalf("err = %v", err)
	}
}

func TestInstall(t *testing.T) {
	cache := t.TempDir()
	dir, err := Install(sidecar.FS(), cache)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir + "/wreq_sidecar/server.py"); err != nil {
		t.Fatal(err)
	}
	again, err := Install(sidecar.FS(), cache)
	if err != nil || again != dir {
		t.Fatalf("reinstall = %q, %v", again, err)
	}
}

// TestRealSidecar runs the Python sidecar against a local server when
// WANDERSIM_TEST_PYTHON names an interpreter with wreq installed.
func TestRealSidecar(t *testing.T) {
	python := os.Getenv("WANDERSIM_TEST_PYTHON")
	if python == "" {
		t.Skip("WANDERSIM_TEST_PYTHON not set")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fl, _ := w.(http.Flusher)
		for _, c := range streamChunks {
			_, _ = io.WriteString(w, c)
			fl.Flush()
			time.Sleep(streamGap)
		}
	}))
	defer srv.Close()
	dir, err := Install(sidecar.FS(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults().Transport
	cfg.Python = python
	tr := New(FromConfig(cfg, dir))
	defer tr.Close()
	resp, err := tr.Do(context.Background(), ports.HTTPRequest{Method: http.MethodGet, URL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var reads []string
	buf := make([]byte, 64)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			reads = append(reads, string(buf[:n]))
		}
		if err != nil {
			break
		}
	}
	if strings.Join(reads, "") != strings.Join(streamChunks, "") || len(reads) != len(streamChunks) {
		t.Fatalf("reads = %q", reads)
	}
}

func TestStartReportsWreqVersion(t *testing.T) {
	picked := 0
	tr := newFake(t, "ok", func(o *Options) {
		python := o.Python
		o.Python = "no-such-python"
		o.Interpreter = func() string { picked++; return python }
	})
	v, err := tr.Start()
	if err != nil || v != "fake" {
		t.Fatalf("Start() = %q, %v; want the handshake's version", v, err)
	}
	if picked != 1 {
		t.Fatalf("Interpreter called %d times, want once per start", picked)
	}
	if _, err := newFake(t, "nohello", nil).Start(); kindOf(t, err) != ports.TransportUnavailable {
		t.Fatalf("Start() on a sidecar without wreq = %v", err)
	}
}
