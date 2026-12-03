package ports

import (
	"context"
	"io"
	"time"
)

// Release is one published version of the CLI.
type Release struct {
	// Tag is the git tag, e.g. "v0.2.0".
	Tag string
	// Page is the release's web page.
	Page       string
	Prerelease bool
	Published  time.Time
	Assets     []ReleaseAsset
}

// ReleaseAsset is a file attached to a release.
type ReleaseAsset struct {
	Name string
	// URL downloads the asset.
	URL  string
	Size int64
}

// ReleaseSource lists the CLI's published releases. Its only production
// implementation reads GitHub Releases through the Transport.
type ReleaseSource interface {
	// Releases returns recent releases, newest first. Drafts are never
	// included.
	Releases(ctx context.Context) ([]Release, error)
	// Open downloads an asset. The caller closes the stream.
	Open(ctx context.Context, asset ReleaseAsset) (io.ReadCloser, error)
}
