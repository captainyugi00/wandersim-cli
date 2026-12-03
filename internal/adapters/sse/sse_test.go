package sse

import (
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"go.uber.org/goleak"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

const testMax = 1 << 10

func readAll(t *testing.T, in string) []Event {
	t.Helper()
	r := NewReader(strings.NewReader(in), testMax)
	var out []Event
	for {
		ev, err := r.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, ev)
	}
}

func TestParse(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []Event
	}{
		{"openai chunks", "data: {\"a\":1}\n\ndata: [DONE]\n\n", []Event{{Data: `{"a":1}`}, {Data: "[DONE]"}}},
		{"crlf", "data: x\r\n\r\n", []Event{{Data: "x"}}},
		{"multi-line data", "data: a\ndata: b\n\n", []Event{{Data: "a\nb"}}},
		{"comments and keepalives", ": ping\n\n: ping\ndata: x\n\n", []Event{{Data: "x"}}},
		{"named event with id and retry", "event: error\nid: 7\nretry: 1500\ndata: boom\n\n", []Event{{Name: "error", ID: "7", Retry: 1500 * time.Millisecond, Data: "boom"}}},
		{"id persists", "id: 1\ndata: a\n\ndata: b\n\n", []Event{{ID: "1", Data: "a"}, {ID: "1", Data: "b"}}},
		{"no space after colon", "data:x\n\n", []Event{{Data: "x"}}},
		{"only first space stripped", "data:  x\n\n", []Event{{Data: " x"}}},
		{"field without colon", "data\n\n", []Event{{Data: ""}}},
		{"event without data is dropped", "event: x\n\ndata: y\n\n", []Event{{Data: "y"}}},
		{"unterminated last event discarded", "data: a\n\ndata: partial", []Event{{Data: "a"}}},
		{"unknown fields ignored", "foo: bar\ndata: a\n\n", []Event{{Data: "a"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := readAll(t, tt.in)
			if len(got) != len(tt.want) {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("event %d = %+v, want %+v", i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestEventTooLarge(t *testing.T) {
	big := "data: " + strings.Repeat("x", testMax) + "\n\n"
	if _, err := NewReader(strings.NewReader(big), testMax).Next(); !errors.Is(err, ErrEventTooLarge) {
		t.Fatalf("err = %v", err)
	}
	many := strings.Repeat("data: "+strings.Repeat("x", 100)+"\n", 20) + "\n"
	if _, err := NewReader(strings.NewReader(many), testMax).Next(); !errors.Is(err, ErrEventTooLarge) {
		t.Fatalf("multi-line err = %v", err)
	}
}

func TestLongLineWithinLimit(t *testing.T) {
	// Longer than bufio's default buffer, within a larger limit.
	payload := strings.Repeat("y", 10_000)
	ev, err := NewReader(strings.NewReader("data: "+payload+"\n\n"), 1<<20).Next()
	if err != nil || ev.Data != payload {
		t.Fatalf("len %d, err %v", len(ev.Data), err)
	}
}

// TestRealtime proves Next returns as soon as an event is complete, while
// the writer still holds the stream open.
func TestRealtime(t *testing.T) {
	pr, pw := io.Pipe()
	r := NewReader(pr, testMax)
	got := make(chan Event)
	go func() {
		defer close(got)
		for {
			ev, err := r.Next()
			if err != nil {
				return
			}
			got <- ev
		}
	}()
	for _, tok := range []string{"tok1", "tok2", "tok3"} {
		// Split each event across writes, as a network would.
		if _, err := io.WriteString(pw, "data: "+tok[:2]); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(pw, tok[2:]+"\n\n"); err != nil {
			t.Fatal(err)
		}
		select {
		case ev := <-got:
			if ev.Data != tok {
				t.Fatalf("got %q, want %q", ev.Data, tok)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("%s not delivered while the stream stayed open", tok)
		}
	}
	_ = pw.Close()
	for range got {
		t.Fatal("no event expected after close")
	}
}

func TestReadError(t *testing.T) {
	boom := errors.New("boom")
	r := NewReader(io.MultiReader(strings.NewReader("data: a\n"), errReader{boom}), testMax)
	if _, err := r.Next(); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
}

type errReader struct{ err error }

func (e errReader) Read([]byte) (int, error) { return 0, e.err }

func BenchmarkNext(b *testing.B) {
	ev := `data: {"choices":[{"delta":{"content":" token"}}]}` + "\n\n"
	stream := strings.Repeat(ev, 1000)
	b.ReportAllocs()
	b.SetBytes(int64(len(stream)))
	for b.Loop() {
		r := NewReader(strings.NewReader(stream), testMax)
		for {
			if _, err := r.Next(); err != nil {
				break
			}
		}
	}
}
