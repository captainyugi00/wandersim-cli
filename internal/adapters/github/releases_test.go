package github

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

// reply is one canned response.
type reply struct {
	status   int
	location string
	body     string
}

// fakeTransport answers by URL and records requests.
type fakeTransport struct {
	replies map[string]reply
	seen    []ports.HTTPRequest
	err     error
}

func (f *fakeTransport) Do(_ context.Context, req ports.HTTPRequest) (*ports.HTTPResponse, error) {
	f.seen = append(f.seen, req)
	if f.err != nil {
		return nil, f.err
	}
	r, ok := f.replies[req.URL]
	if !ok {
		r = reply{status: http.StatusNotFound}
	}
	h := http.Header{}
	if r.location != "" {
		h.Set("Location", r.location)
	}
	return &ports.HTTPResponse{Status: r.status, Header: h, Body: io.NopCloser(strings.NewReader(r.body))}, nil
}

func (*fakeTransport) Close() error { return nil }

const listURL = "https://api.example/repos/o/r/releases?per_page=5"

const listing = `[
 {"tag_name":"v0.3.0-rc.1","html_url":"https://x/rc","prerelease":true,"published_at":"2026-12-02T00:00:00Z","assets":[]},
 {"tag_name":"v0.2.0","html_url":"https://x/2","published_at":"2026-12-01T00:00:00Z",
  "assets":[{"name":"checksums.txt","browser_download_url":"https://dl/c","size":10}]},
 {"tag_name":"v0.9.0","draft":true}
]`

func source(tr ports.Transport) *Releases {
	return New(Options{Transport: tr, API: "https://api.example/", Repo: "o/r", PerPage: 5, MaxBody: 4096, MaxRedirects: 2})
}

func TestReleasesParsesAndSkipsDrafts(t *testing.T) {
	tr := &fakeTransport{replies: map[string]reply{listURL: {status: http.StatusOK, body: listing}}}
	got, err := source(tr).Releases(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Tag != "v0.3.0-rc.1" || !got[0].Prerelease || got[1].Tag != "v0.2.0" {
		t.Fatalf("releases = %+v", got)
	}
	if a := got[1].Assets; len(a) != 1 || a[0].Name != "checksums.txt" || a[0].URL != "https://dl/c" || a[0].Size != 10 {
		t.Fatalf("assets = %+v", a)
	}
	if h := tr.seen[0].Header; h.Get("Accept") != acceptJSON || h.Get(apiVersionKey) != apiVersion {
		t.Fatalf("headers = %v", h)
	}
}

func TestReleasesErrors(t *testing.T) {
	down := errors.New("sidecar unavailable")
	cases := []struct {
		name string
		tr   *fakeTransport
		want error
	}{
		{"transport", &fakeTransport{err: down}, down},
		{"status", &fakeTransport{replies: map[string]reply{listURL: {status: http.StatusForbidden}}}, ErrStatus},
		{"too large", &fakeTransport{replies: map[string]reply{listURL: {status: http.StatusOK, body: strings.Repeat(" ", 5000)}}}, ErrTooLarge},
		{"loop", &fakeTransport{replies: map[string]reply{listURL: {status: http.StatusFound, location: listURL}}}, ErrTooManyRedirects},
		{"downgrade", &fakeTransport{replies: map[string]reply{listURL: {status: http.StatusFound, location: "http://evil/x"}}}, ErrBadRedirect},
		{"no location", &fakeTransport{replies: map[string]reply{listURL: {status: http.StatusFound}}}, ErrBadRedirect},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := source(c.tr).Releases(context.Background()); !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
		})
	}
}

func TestOpenDownloadsThroughRedirects(t *testing.T) {
	tr := &fakeTransport{replies: map[string]reply{
		"https://github.example/dl/a.zip": {status: http.StatusFound, location: "https://objects.example/a.zip"},
		"https://objects.example/a.zip":   {status: http.StatusOK, body: "PK"},
	}}
	body, err := source(tr).Open(context.Background(), ports.ReleaseAsset{Name: "a.zip", URL: "https://github.example/dl/a.zip"})
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	if b, _ := io.ReadAll(body); string(b) != "PK" {
		t.Fatalf("body = %q", b)
	}
	if got := tr.seen[0].Header.Get("Accept"); got != acceptBinary {
		t.Fatalf("accept = %q", got)
	}
}

func TestGetFollowsRelativeRedirects(t *testing.T) {
	tr := &fakeTransport{replies: map[string]reply{
		"https://h/a":     {status: http.StatusFound, location: "/b?x=1"},
		"https://h/b?x=1": {status: http.StatusOK, body: "ok"},
	}}
	resp, err := source(tr).Get(context.Background(), "https://h/a", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if b, _ := io.ReadAll(resp.Body); string(b) != "ok" {
		t.Fatalf("body = %q", b)
	}
}
