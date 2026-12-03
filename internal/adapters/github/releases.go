// Package github implements ports.ReleaseSource over the GitHub REST
// API. Every request goes through ports.Transport (the wreq sidecar,
// docs/adr/0002); this package follows redirects itself so it does not
// depend on the transport's redirect policy.
package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// GitHub API protocol constants (docs.github.com/rest).
const (
	acceptJSON    = "application/vnd.github+json"
	acceptBinary  = "application/octet-stream"
	apiVersionKey = "X-GitHub-Api-Version"
	apiVersion    = "2022-11-28"
	schemeHTTPS   = "https"
)

// Errors.
var (
	ErrStatus           = errors.New("github: unexpected status")
	ErrTooLarge         = errors.New("github: response too large")
	ErrTooManyRedirects = errors.New("github: too many redirects")
	ErrBadRedirect      = errors.New("github: bad redirect")
)

// Options configures a Releases source.
type Options struct {
	Transport ports.Transport
	// API is the REST base URL, e.g. https://api.github.com.
	API string
	// Repo is owner/name.
	Repo string
	// PerPage is how many releases one listing asks for.
	PerPage int
	// MaxBody caps the listing's size in bytes.
	MaxBody int64
	// MaxRedirects bounds the redirects one request follows.
	MaxRedirects int
}

// Releases reads a repository's GitHub Releases.
type Releases struct{ opts Options }

var _ ports.ReleaseSource = (*Releases)(nil)

// New returns a release source.
func New(opts Options) *Releases { return &Releases{opts: opts} }

// apiRelease is the subset of the API's release object the CLI reads.
type apiRelease struct {
	TagName     string     `json:"tag_name"`
	HTMLURL     string     `json:"html_url"`
	Draft       bool       `json:"draft"`
	Prerelease  bool       `json:"prerelease"`
	PublishedAt time.Time  `json:"published_at"`
	Assets      []apiAsset `json:"assets"`
}

type apiAsset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
	Size int64  `json:"size"`
}

// Releases implements ports.ReleaseSource.
func (r *Releases) Releases(ctx context.Context) ([]ports.Release, error) {
	u := fmt.Sprintf("%s/repos/%s/releases?per_page=%d", strings.TrimRight(r.opts.API, "/"), r.opts.Repo, r.opts.PerPage)
	h := http.Header{}
	h.Set("Accept", acceptJSON)
	h.Set(apiVersionKey, apiVersion)
	resp, err := r.Get(ctx, u, h)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, r.opts.MaxBody+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > r.opts.MaxBody {
		return nil, fmt.Errorf("%w: over %d bytes", ErrTooLarge, r.opts.MaxBody)
	}
	var list []apiRelease
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("github: releases: %w", err)
	}
	out := make([]ports.Release, 0, len(list))
	for _, a := range list {
		if a.Draft {
			continue
		}
		rel := ports.Release{Tag: a.TagName, Page: a.HTMLURL, Prerelease: a.Prerelease, Published: a.PublishedAt}
		for _, as := range a.Assets {
			rel.Assets = append(rel.Assets, ports.ReleaseAsset{Name: as.Name, URL: as.URL, Size: as.Size})
		}
		out = append(out, rel)
	}
	return out, nil
}

// Open implements ports.ReleaseSource.
func (r *Releases) Open(ctx context.Context, asset ports.ReleaseAsset) (io.ReadCloser, error) {
	h := http.Header{}
	h.Set("Accept", acceptBinary)
	resp, err := r.Get(ctx, asset.URL, h)
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}

// Get fetches u, following redirects, and returns a 200 response whose
// body the caller must close. A redirect may not leave https.
func (r *Releases) Get(ctx context.Context, u string, h http.Header) (*ports.HTTPResponse, error) {
	for range r.opts.MaxRedirects + 1 {
		resp, err := r.opts.Transport.Do(ctx, ports.HTTPRequest{Method: http.MethodGet, URL: u, Header: h})
		if err != nil {
			return nil, err
		}
		switch {
		case resp.Status == http.StatusOK:
			return resp, nil
		case resp.Status >= http.StatusMultipleChoices && resp.Status < http.StatusBadRequest:
			_ = resp.Body.Close()
			next, err := redirect(u, resp.Header.Get("Location"))
			if err != nil {
				return nil, err
			}
			u = next
		default:
			_ = resp.Body.Close()
			return nil, fmt.Errorf("%w: %d %s", ErrStatus, resp.Status, http.StatusText(resp.Status))
		}
	}
	return nil, fmt.Errorf("%w: more than %d", ErrTooManyRedirects, r.opts.MaxRedirects)
}

// redirect resolves location against from, refusing a downgrade from
// https.
func redirect(from, location string) (string, error) {
	if location == "" {
		return "", fmt.Errorf("%w: no location", ErrBadRedirect)
	}
	base, err := url.Parse(from)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrBadRedirect, err)
	}
	ref, err := url.Parse(location)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrBadRedirect, err)
	}
	next := base.ResolveReference(ref)
	if base.Scheme == schemeHTTPS && next.Scheme != schemeHTTPS {
		return "", fmt.Errorf("%w: %s leaves https", ErrBadRedirect, next.Redacted())
	}
	return next.String(), nil
}
