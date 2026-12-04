package obscura

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// ReleaseFile is the pinned release's description, relative to the
// asset root.
const ReleaseFile = "obscura.json"

// Install errors.
var (
	// ErrUnsupported means the pinned release has no build for this
	// platform or variant.
	ErrUnsupported = errors.New("obscura: no pinned build for this platform")
	// ErrChecksum means the download does not match its pinned SHA-256.
	ErrChecksum = errors.New("obscura: checksum mismatch")
	// ErrUnsafeArchive means the archive holds a path or entry type that
	// could write outside the install directory.
	ErrUnsafeArchive = errors.New("obscura: unsafe archive entry")
	// ErrIncomplete means the archive lacks a file the platform needs.
	ErrIncomplete = errors.New("obscura: archive is missing files")
	// ErrTooLarge means the archive or a file in it is over the cap.
	ErrTooLarge = errors.New("obscura: download too large")
)

// Placeholders in the release's URL and asset templates.
const (
	phVersion = "{version}"
	phAsset   = "{asset}"
	phOS      = "{os}"
	phArch    = "{arch}"
	phVariant = "{variant}"
	phFormat  = "{format}"
)

// Install layout.
const (
	// dirPrefix names an installed release's directory:
	// obscura-<version>-<variant>.
	dirPrefix = "obscura-"
	// marker is written last into a complete install; it holds the
	// archive's name and hash.
	marker = ".installed"
	// stagePattern names a build in progress next to the final directory.
	stagePattern = ".obscura-build-"
	archiveName  = "archive"
	unpackDir    = "files"
	dirPerm      = 0o755
	exePerm      = 0o755
	markerPerm   = 0o644
	platformSep  = "/"
	cwdPrefix    = "./"
)

// Platform is one platform's build in the pinned release.
type Platform struct {
	// OS and Arch are obscura's names, as in its asset names.
	OS   string `json:"os"`
	Arch string `json:"arch"`
	// Format is the archive's packing.
	Format domain.ArchiveFormat `json:"format"`
	// Binary is the executable to run; Files is every file the archive
	// must hold (the binary, its worker, runtime libraries). Nothing
	// else is unpacked.
	Binary string   `json:"binary"`
	Files  []string `json:"files"`
}

// Release is the pinned obscura release: its version, where its assets
// are, each platform's build and the SHA-256 of every asset, copied
// from the release's SHA256SUMS.
type Release struct {
	Version string `json:"version"`
	// URL downloads an asset; {version} and {asset} are filled in.
	URL string `json:"url"`
	// Asset names an archive from {arch}, {os}, {variant} and {format}.
	Asset string `json:"asset"`
	// Platforms is keyed by GOOS/GOARCH.
	Platforms map[string]Platform `json:"platforms"`
	// Variants maps each variant to its asset-name suffix.
	Variants map[string]string `json:"variants"`
	// SHA256 is keyed by asset name, hex-encoded.
	SHA256 map[string]string `json:"sha256"`
}

// LoadRelease reads the pinned release from the assets.
func LoadRelease(fsys fs.FS) (Release, error) {
	raw, err := fs.ReadFile(fsys, ReleaseFile)
	if err != nil {
		return Release{}, fmt.Errorf("obscura: %w", err)
	}
	var r Release
	if err := json.Unmarshal(raw, &r); err != nil {
		return Release{}, fmt.Errorf("obscura: %s: %w", ReleaseFile, err)
	}
	for name, sum := range r.SHA256 {
		if b, err := hex.DecodeString(sum); err != nil || len(b) != sha256.Size {
			return Release{}, fmt.Errorf("obscura: %s: bad sha256 for %s", ReleaseFile, name)
		}
	}
	for key, p := range r.Platforms {
		if !slices.Contains(p.Files, p.Binary) {
			return Release{}, fmt.Errorf("obscura: %s: %s does not list its binary", ReleaseFile, key)
		}
		for _, f := range p.Files {
			if f == "" || strings.ContainsAny(f, `/\:`) || f == ".." {
				return Release{}, fmt.Errorf("obscura: %s: %s lists a bad file %q", ReleaseFile, key, f)
			}
		}
	}
	for _, v := range domain.BrowserVariants() {
		if _, ok := r.Variants[v.String()]; !ok {
			return Release{}, fmt.Errorf("obscura: %s: no variant %s", ReleaseFile, v)
		}
	}
	return r, nil
}

// Build is one asset of the release: what to download for a platform
// and variant, and what it holds.
type Build struct {
	Platform
	Version string
	Variant domain.BrowserVariant
	// Asset is the archive's name; URL downloads it; Sum is its pinned
	// SHA-256.
	Asset string
	URL   string
	Sum   []byte
}

// Build picks the asset for goos/goarch and variant, or ErrUnsupported.
func (r Release) Build(goos, goarch string, variant domain.BrowserVariant) (Build, error) {
	p, ok := r.Platforms[goos+platformSep+goarch]
	if !ok {
		return Build{}, fmt.Errorf("%w: %s/%s", ErrUnsupported, goos, goarch)
	}
	suffix, ok := r.Variants[variant.String()]
	if !ok {
		return Build{}, fmt.Errorf("%w: variant %s", ErrUnsupported, variant)
	}
	asset := strings.NewReplacer(phArch, p.Arch, phOS, p.OS, phVariant, suffix, phFormat, p.Format.String()).Replace(r.Asset)
	sum, err := hex.DecodeString(r.SHA256[asset])
	if err != nil || len(sum) != sha256.Size {
		return Build{}, fmt.Errorf("%w: %s %s/%s has no pinned checksum", ErrUnsupported, variant, goos, goarch)
	}
	return Build{
		Platform: p, Version: r.Version, Variant: variant, Asset: asset, Sum: sum,
		URL: strings.NewReplacer(phVersion, r.Version, phAsset, asset).Replace(r.URL),
	}, nil
}

// Dir is where b installs under root: obscura-<version>-<variant>.
func (b Build) Dir(root string) string {
	return filepath.Join(root, dirPrefix+b.Version+"-"+b.Variant.String())
}

// Exe is the installed executable under root.
func (b Build) Exe(root string) string { return filepath.Join(b.Dir(root), b.Binary) }

// Installed returns the executable if a complete install of b is under
// root: its marker names b's archive and hash and every file is there.
func (b Build) Installed(root string) (string, bool) {
	dir := b.Dir(root)
	raw, err := os.ReadFile(filepath.Join(dir, marker)) //nolint:gosec // our own install directory
	if err != nil || strings.TrimSpace(string(raw)) != b.stamp() {
		return "", false
	}
	for _, f := range b.Files {
		if st, err := os.Stat(filepath.Join(dir, f)); err != nil || !st.Mode().IsRegular() {
			return "", false
		}
	}
	return b.Exe(root), true
}

// stamp is what the marker of a complete install says.
func (b Build) stamp() string { return hex.EncodeToString(b.Sum) + "  " + b.Asset }

// Source downloads release assets; github.Releases implements it over
// the wreq transport.
type Source interface {
	Open(ctx context.Context, asset ports.ReleaseAsset) (io.ReadCloser, error)
}

// Installer installs a pinned build under Root.
type Installer struct {
	Source Source
	// Root holds every installed release (browser.install_dir).
	Root string
	// MaxDownload caps the archive and each unpacked file, in bytes.
	MaxDownload int64
	// Progress, if set, hears each stage as it starts.
	Progress func(domain.BrowserStage)
}

func (in Installer) report(s domain.BrowserStage) {
	if in.Progress != nil {
		in.Progress(s)
	}
}

// Install makes sure b is installed under Root and returns its
// executable. A complete install is left as is. Otherwise the archive is
// downloaded into a build directory beside the final one, verified
// against the pinned SHA-256 before anything is unpacked, unpacked
// (only b.Files, refusing any entry that could escape), marked complete
// and renamed into place, so a half-built install is never used. Any
// failure removes the build directory, the download with it.
func (in Installer) Install(ctx context.Context, b Build) (string, error) {
	if exe, ok := b.Installed(in.Root); ok {
		in.report(domain.BrowserDone)
		return exe, nil
	}
	if err := os.MkdirAll(in.Root, dirPerm); err != nil {
		return "", err
	}
	stage, err := os.MkdirTemp(in.Root, stagePattern)
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
	in.report(domain.BrowserDownload)
	archive := filepath.Join(stage, archiveName)
	got, err := in.download(ctx, b, archive)
	if err != nil {
		return "", err
	}
	in.report(domain.BrowserVerify)
	if subtle.ConstantTimeCompare(got, b.Sum) != 1 {
		// Never unpack, nor keep, bytes that are not the pinned release.
		_ = os.Remove(archive)
		return "", fmt.Errorf("%w: %s is %x, pinned %x; the download was deleted", ErrChecksum, b.Asset, got, b.Sum)
	}
	in.report(domain.BrowserUnpack)
	files := filepath.Join(stage, unpackDir)
	if err := os.Mkdir(files, dirPerm); err != nil {
		return "", err
	}
	if err := in.unpack(archive, files, b); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(files, marker), []byte(b.stamp()+"\n"), markerPerm); err != nil {
		return "", err
	}
	if err := in.place(files, b); err != nil {
		return "", err
	}
	in.report(domain.BrowserDone)
	return b.Exe(in.Root), nil
}

// place renames the unpacked files to b's directory. A leftover there
// that is not a complete install is removed first; if another setup
// finished the same install meanwhile, its copy wins.
func (in Installer) place(files string, b Build) error {
	dir := b.Dir(in.Root)
	if _, ok := b.Installed(in.Root); ok {
		return nil
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.Rename(files, dir); err != nil {
		if _, ok := b.Installed(in.Root); ok {
			return nil
		}
		return err
	}
	return nil
}

// download streams b's archive to dst, hashing it on the way, and
// returns its SHA-256.
func (in Installer) download(ctx context.Context, b Build, dst string) ([]byte, error) {
	body, err := in.Source.Open(ctx, ports.ReleaseAsset{Name: b.Asset, URL: b.URL})
	if err != nil {
		return nil, err
	}
	defer body.Close()
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, markerPerm) //nolint:gosec // inside our build directory
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(body, in.MaxDownload+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > in.MaxDownload {
		err = fmt.Errorf("%w: %s is over %d bytes", ErrTooLarge, b.Asset, in.MaxDownload)
	}
	if err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
}

// unpack writes b.Files from archive into dir.
func (in Installer) unpack(archive, dir string, b Build) error {
	var err error
	switch b.Format {
	case domain.ArchiveZip:
		err = in.unzip(archive, dir, b)
	case domain.ArchiveTarGz:
		err = in.untar(archive, dir, b)
	default:
		err = fmt.Errorf("%w: format %s", ErrUnsupported, b.Format)
	}
	if err != nil {
		return err
	}
	for _, f := range b.Files {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			return fmt.Errorf("%w: %s has no %s", ErrIncomplete, b.Asset, f)
		}
	}
	return nil
}

// entry checks one archive entry's name and says which expected file it
// is, if any. A name that is absolute, climbs with "..", uses
// backslashes or a drive letter is refused outright, whatever it names.
func entry(name string, b Build) (string, error) {
	if name == "" || strings.ContainsAny(name, `\:`) || path.IsAbs(name) {
		return "", fmt.Errorf("%w: %q", ErrUnsafeArchive, name)
	}
	for part := range strings.SplitSeq(name, "/") {
		if part == ".." {
			return "", fmt.Errorf("%w: %q", ErrUnsafeArchive, name)
		}
	}
	clean := strings.TrimPrefix(path.Clean(name), cwdPrefix)
	// The name written is the pinned list's own, never the archive's.
	if i := slices.Index(b.Files, clean); i >= 0 {
		return b.Files[i], nil
	}
	return "", nil
}

func (in Installer) untar(archive, dir string, b Build) error {
	f, err := os.Open(archive) //nolint:gosec // inside our build directory
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	seen := map[string]bool{}
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name, err := entry(hdr.Name, b)
		if err != nil {
			return err
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			continue
		case tar.TypeReg:
		default:
			// Links, devices and the like are never unpacked; one that
			// claims an expected name is refused.
			if name != "" {
				return fmt.Errorf("%w: %q is not a regular file", ErrUnsafeArchive, hdr.Name)
			}
			continue
		}
		if name == "" {
			continue
		}
		if err := in.write(tr, dir, name, seen); err != nil {
			return err
		}
	}
}

func (in Installer) unzip(archive, dir string, b Build) error {
	r, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer r.Close()
	seen := map[string]bool{}
	for _, zf := range r.File {
		name, err := entry(zf.Name, b)
		if err != nil {
			return err
		}
		mode := zf.Mode()
		if mode.IsDir() {
			continue
		}
		if name == "" {
			continue
		}
		if !mode.IsRegular() {
			return fmt.Errorf("%w: %q is not a regular file", ErrUnsafeArchive, zf.Name)
		}
		if err := in.writeZip(zf, dir, name, seen); err != nil {
			return err
		}
	}
	return nil
}

func (in Installer) writeZip(zf *zip.File, dir, name string, seen map[string]bool) error {
	rc, err := zf.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	return in.write(rc, dir, name, seen)
}

// write copies r, capped at MaxDownload, into the new file dir/name. A
// name the archive holds twice is refused.
func (in Installer) write(r io.Reader, dir, name string, seen map[string]bool) error {
	if seen[name] {
		return fmt.Errorf("%w: %q appears twice", ErrUnsafeArchive, name)
	}
	seen[name] = true
	// entry already refused anything that climbs; this keeps the write
	// inside dir whatever the name.
	dst := filepath.Join(dir, name)
	if !strings.HasPrefix(dst, filepath.Clean(dir)+string(os.PathSeparator)) {
		return fmt.Errorf("%w: %q leaves the install directory", ErrUnsafeArchive, name)
	}
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, exePerm) //nolint:gosec // a checked name inside our build directory
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(r, in.MaxDownload+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > in.MaxDownload {
		err = fmt.Errorf("%w: %s is over %d bytes", ErrTooLarge, name, in.MaxDownload)
	}
	return err
}
