package update

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/enum"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// Stage is one step of an update.
type Stage uint8

// Update stages, in order.
const (
	StageCheck Stage = iota
	StageDownload
	StageVerify
	StageInstall
	StageDone
)

var stages = enum.New[Stage]("update stage", "check", "download", "verify", "install", "done")

func (s Stage) String() string { return stages.Name(s) }

// Stages lists every stage in order.
func Stages() []Stage { return stages.All() }

// Progress reports where an update is. Done and Total count bytes while
// downloading; Total is zero when the size is unknown.
type Progress struct {
	Stage       Stage
	Done, Total int64
	// Version is the release being installed and Asset its archive, once
	// known.
	Version Version
	Asset   string
}

// Errors.
var (
	ErrUpToDate  = errors.New("update: already the newest version")
	ErrNoRelease = errors.New("update: no release on this channel")
	ErrNoAsset   = errors.New("update: release has no asset for this platform")
	ErrChecksum  = errors.New("update: checksum mismatch")
	ErrTooLarge  = errors.New("update: download too large")
	ErrNoBinary  = errors.New("update: archive holds no binary")
	ErrNoBackup  = errors.New("update: no previous version to roll back to")
)

// File name suffixes next to the executable.
const (
	// BackupSuffix marks the previous binary, kept for rollback.
	BackupSuffix   = ".previous"
	rollbackSuffix = ".rollback"
	tempPattern    = ".wandersim-update-*"
	exePerm        = 0o755
	// sha256 lines in checksums.txt: "<hex>  <name>".
	checksumFields = 2
)

// Newest returns the newest release on channel ch that outranks
// current.
func Newest(ctx context.Context, src ports.ReleaseSource, ch domain.UpdateChannel, current string) (ports.Release, Version, error) {
	cur, err := ParseVersion(current)
	if err != nil {
		return ports.Release{}, Version{}, fmt.Errorf("%w: %w", ErrDevBuild, err)
	}
	rels, err := src.Releases(ctx)
	if err != nil {
		return ports.Release{}, Version{}, err
	}
	rel, v, ok := Latest(rels, ch)
	switch {
	case !ok:
		return ports.Release{}, Version{}, ErrNoRelease
	case v.Compare(cur) <= 0:
		return ports.Release{}, v, ErrUpToDate
	default:
		return rel, v, nil
	}
}

// Layout describes a release's assets for one platform.
type Layout struct {
	// Archive is the archive name without extension, with {version},
	// {os} and {arch} placeholders.
	Archive string
	Format  domain.ArchiveFormat
	// Binary is the executable's file name inside the archive.
	Binary string
	// Checksums is the checksums asset's name.
	Checksums    string
	GOOS, GOARCH string
}

// ArchiveName is the asset name for version v.
func (l Layout) ArchiveName(v Version) string {
	r := strings.NewReplacer("{version}", strings.TrimPrefix(v.String(), versionPrefix), "{os}", l.GOOS, "{arch}", l.GOARCH)
	return r.Replace(l.Archive) + dotSep + l.Format.String()
}

// Installer replaces the running binary with a verified release.
type Installer struct {
	Source ports.ReleaseSource
	Layout Layout
	// Exe is the binary to replace.
	Exe string
	// MaxDownload caps the archive and the unpacked binary, in bytes.
	MaxDownload int64
	// MaxMetadata caps the checksums file, in bytes.
	MaxMetadata int64
	// RenameAside moves the old binary away before putting the new one
	// in place. Windows needs it: a running .exe cannot be overwritten,
	// but it can be renamed. Elsewhere the old binary is hard-linked to
	// the backup and the new one renamed over it atomically.
	RenameAside bool
	// Progress, if set, hears about every step.
	Progress func(Progress)

	// version and asset label every report of the running Install.
	version Version
	asset   string
}

func (in *Installer) report(p Progress) {
	if in.Progress != nil {
		p.Version, p.Asset = in.version, in.asset
		in.Progress(p)
	}
}

// Install downloads rel's archive for this platform, verifies it against
// the release's SHA-256 checksums, unpacks the binary and swaps it in,
// keeping the old one at BackupPath for Rollback. Any failure before the
// swap leaves the old binary untouched.
func (in *Installer) Install(ctx context.Context, rel ports.Release, v Version) error {
	name := in.Layout.ArchiveName(v)
	in.version, in.asset = v, name
	archive, ok := asset(rel, name)
	sums, sumsOK := asset(rel, in.Layout.Checksums)
	if !ok || !sumsOK {
		return fmt.Errorf("%w: %s", ErrNoAsset, name)
	}
	in.report(Progress{Stage: StageDownload, Total: archive.Size})
	want, err := in.checksum(ctx, sums, name)
	if err != nil {
		return err
	}
	dir := filepath.Dir(in.Exe)
	tmp, got, err := in.download(ctx, archive, dir)
	if tmp != "" {
		defer os.Remove(tmp)
	}
	if err != nil {
		return err
	}
	in.report(Progress{Stage: StageVerify})
	if subtle.ConstantTimeCompare(got, want) != 1 {
		return fmt.Errorf("%w: %s", ErrChecksum, name)
	}
	in.report(Progress{Stage: StageInstall})
	next, err := in.extract(tmp, dir)
	if next != "" {
		defer os.Remove(next) // gone once renamed into place
	}
	if err != nil {
		return err
	}
	if err := in.replace(next); err != nil {
		return err
	}
	in.report(Progress{Stage: StageDone})
	return nil
}

func asset(rel ports.Release, name string) (ports.ReleaseAsset, bool) {
	for _, a := range rel.Assets {
		if a.Name == name {
			return a, true
		}
	}
	return ports.ReleaseAsset{}, false
}

// checksum reads the expected SHA-256 of name from the checksums asset.
func (in *Installer) checksum(ctx context.Context, sums ports.ReleaseAsset, name string) ([]byte, error) {
	body, err := in.Source.Open(ctx, sums)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	sc := bufio.NewScanner(io.LimitReader(body, in.MaxMetadata))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) != checksumFields || strings.TrimPrefix(f[1], "*") != name {
			continue
		}
		sum, err := hex.DecodeString(f[0])
		if err != nil || len(sum) != sha256.Size {
			return nil, fmt.Errorf("%w: bad checksum line for %s", ErrChecksum, name)
		}
		return sum, nil
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("%w: %s is not in %s", ErrChecksum, name, sums.Name)
}

// download streams the archive to a temp file in dir, hashing it on the
// way, and returns the file and its SHA-256.
func (in *Installer) download(ctx context.Context, a ports.ReleaseAsset, dir string) (string, []byte, error) {
	f, err := os.CreateTemp(dir, tempPattern)
	if err != nil {
		return "", nil, err
	}
	body, err := in.Source.Open(ctx, a)
	if err != nil {
		return f.Name(), nil, errors.Join(err, f.Close())
	}
	defer body.Close()
	h := sha256.New()
	prog := &progressWriter{report: in.report, total: a.Size}
	n, err := io.Copy(io.MultiWriter(f, h, prog), io.LimitReader(body, in.MaxDownload+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > in.MaxDownload {
		err = fmt.Errorf("%w: %s is over %d bytes", ErrTooLarge, a.Name, in.MaxDownload)
	}
	return f.Name(), h.Sum(nil), err
}

type progressWriter struct {
	report func(Progress)
	done   int64
	total  int64
}

func (p *progressWriter) Write(b []byte) (int, error) {
	p.done += int64(len(b))
	p.report(Progress{Stage: StageDownload, Done: p.done, Total: p.total})
	return len(b), nil
}

// extract unpacks the binary from the archive into a new executable
// file in dir.
func (in *Installer) extract(archive, dir string) (string, error) {
	switch in.Layout.Format {
	case domain.ArchiveZip:
		return in.extractZip(archive, dir)
	case domain.ArchiveTarGz:
		return in.extractTarGz(archive, dir)
	default:
		return "", fmt.Errorf("update: unknown archive format %s", in.Layout.Format)
	}
}

func (in *Installer) extractTarGz(archive, dir string) (string, error) {
	f, err := os.Open(archive) //nolint:gosec // our own temp file, next to the binary
	if err != nil {
		return "", err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return "", err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return "", ErrNoBinary
		}
		if err != nil {
			return "", err
		}
		if hdr.Typeflag == tar.TypeReg && path.Base(hdr.Name) == in.Layout.Binary {
			return in.writeExe(tr, dir)
		}
	}
}

func (in *Installer) extractZip(archive, dir string) (string, error) {
	r, err := zip.OpenReader(archive)
	if err != nil {
		return "", err
	}
	defer r.Close()
	for _, zf := range r.File {
		if zf.FileInfo().IsDir() || path.Base(zf.Name) != in.Layout.Binary {
			continue
		}
		rc, err := zf.Open()
		if err != nil {
			return "", err
		}
		defer rc.Close()
		return in.writeExe(rc, dir)
	}
	return "", ErrNoBinary
}

// writeExe copies r, capped at MaxDownload, into a new executable file.
func (in *Installer) writeExe(r io.Reader, dir string) (string, error) {
	f, err := os.CreateTemp(dir, tempPattern)
	if err != nil {
		return "", err
	}
	n, err := io.Copy(f, io.LimitReader(r, in.MaxDownload+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > in.MaxDownload {
		err = fmt.Errorf("%w: binary is over %d bytes", ErrTooLarge, in.MaxDownload)
	}
	if err == nil {
		err = os.Chmod(f.Name(), exePerm)
	}
	return f.Name(), err
}

// BackupPath is where the previous binary is kept.
func BackupPath(exe string) string { return exe + BackupSuffix }

// replace puts next in place of the executable, keeping the old one at
// BackupPath. If the new binary cannot be put in place, the old one is
// restored.
func (in *Installer) replace(next string) error {
	backup := BackupPath(in.Exe)
	if err := os.Remove(backup); err != nil && !errors.Is(err, fs.ErrNotExist) {
		// On Windows the backup is still running if this process already
		// updated itself once.
		return fmt.Errorf("update: remove old backup: %w", err)
	}
	if in.RenameAside {
		if err := os.Rename(in.Exe, backup); err != nil {
			return err
		}
		if err := os.Rename(next, in.Exe); err != nil {
			return errors.Join(err, os.Rename(backup, in.Exe))
		}
		return nil
	}
	if err := os.Link(in.Exe, backup); err != nil {
		if err := copyFile(in.Exe, backup); err != nil {
			return err
		}
	}
	return os.Rename(next, in.Exe)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src) //nolint:gosec // the running binary
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, exePerm) //nolint:gosec // its backup, beside it
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}

// Rollback swaps the executable with the backup the last update kept,
// so a second rollback undoes the first. Renames only, so it works on
// a running Windows binary.
func Rollback(exe string) error {
	backup := BackupPath(exe)
	if _, err := os.Stat(backup); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return ErrNoBackup
		}
		return err
	}
	tmp := exe + rollbackSuffix
	if err := os.Remove(tmp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Rename(exe, tmp); err != nil {
		return err
	}
	if err := os.Rename(backup, exe); err != nil {
		return errors.Join(err, os.Rename(tmp, exe))
	}
	return os.Rename(tmp, backup)
}
