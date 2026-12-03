package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

const (
	oldBinary = "old binary"
	newBinary = "new binary v0.2.0"
	binName   = "wandersim"
	sumsName  = "checksums.txt"
)

// assetSource serves releases and asset bodies by URL.
type assetSource struct {
	rels  []ports.Release
	files map[string][]byte
}

func (s *assetSource) Releases(context.Context) ([]ports.Release, error) { return s.rels, nil }

func (s *assetSource) Open(_ context.Context, a ports.ReleaseAsset) (io.ReadCloser, error) {
	b, ok := s.files[a.URL]
	if !ok {
		return nil, fmt.Errorf("no asset at %s", a.URL)
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

func tarGz(t *testing.T, name string, body []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range []struct {
		name string
		body []byte
	}{{"README.md", []byte("readme")}, {name, body}} {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Mode: 0o755, Size: int64(len(f.body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(f.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(tw.Close(), gz.Close()); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func zipped(t *testing.T, name string, body []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type fixture struct {
	src  *assetSource
	in   *Installer
	exe  string
	rel  ports.Release
	ver  Version
	seen []Stage
}

// newFixture publishes archive as v0.2.0 for goos/amd64; sumOf is what
// checksums.txt claims for it.
func newFixture(t *testing.T, format domain.ArchiveFormat, archive, sumOf []byte, renameAside bool) *fixture {
	t.Helper()
	dir := t.TempDir()
	exe := filepath.Join(dir, binName)
	if err := os.WriteFile(exe, []byte(oldBinary), 0o755); err != nil {
		t.Fatal(err)
	}
	layout := Layout{Archive: "wandersim_{version}_{os}_{arch}", Format: format, Binary: binName, Checksums: sumsName, GOOS: "testos", GOARCH: "amd64"}
	ver, _ := ParseVersion("v0.2.0")
	name := layout.ArchiveName(ver)
	sum := sha256.Sum256(sumOf)
	sums := fmt.Sprintf("%s  other.tar.gz\n%s  %s\n", strings.Repeat("0", 64), hex.EncodeToString(sum[:]), name)
	rel := ports.Release{Tag: "v0.2.0", Assets: []ports.ReleaseAsset{
		{Name: name, URL: "u/" + name, Size: int64(len(archive))},
		{Name: sumsName, URL: "u/sums"},
	}}
	src := &assetSource{rels: []ports.Release{rel}, files: map[string][]byte{"u/" + name: archive, "u/sums": []byte(sums)}}
	f := &fixture{src: src, exe: exe, rel: rel, ver: ver}
	f.in = &Installer{
		Source: src, Layout: layout, Exe: exe, MaxDownload: 1 << 20, MaxMetadata: 1 << 16, RenameAside: renameAside,
		Progress: func(p Progress) {
			if len(f.seen) == 0 || f.seen[len(f.seen)-1] != p.Stage {
				f.seen = append(f.seen, p.Stage)
			}
		},
	}
	return f
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// assertClean fails if the update left temp files next to the binary.
func assertClean(t *testing.T, exe string, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(exe))
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(entries))
	for _, e := range entries {
		got = append(got, e.Name())
	}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("dir holds %v, want %v", got, want)
	}
}

func TestInstallAndRollback(t *testing.T) {
	for _, c := range []struct {
		name        string
		format      domain.ArchiveFormat
		pack        func(*testing.T, string, []byte) []byte
		renameAside bool
	}{
		{"tar.gz, link", domain.ArchiveTarGz, tarGz, false},
		{"zip, rename aside (windows)", domain.ArchiveZip, zipped, true},
		{"tar.gz, rename aside", domain.ArchiveTarGz, tarGz, true},
		{"zip, link", domain.ArchiveZip, zipped, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			archive := c.pack(t, "wandersim_0.2.0/"+binName, []byte(newBinary))
			f := newFixture(t, c.format, archive, archive, c.renameAside)
			if err := f.in.Install(context.Background(), f.rel, f.ver); err != nil {
				t.Fatal(err)
			}
			if got := read(t, f.exe); got != newBinary {
				t.Fatalf("exe = %q", got)
			}
			if got := read(t, BackupPath(f.exe)); got != oldBinary {
				t.Fatalf("backup = %q", got)
			}
			if want := []Stage{StageDownload, StageVerify, StageInstall, StageDone}; !slices.Equal(f.seen, want) {
				t.Fatalf("stages = %v, want %v", f.seen, want)
			}
			assertClean(t, f.exe, binName, binName+BackupSuffix)

			if err := Rollback(f.exe); err != nil {
				t.Fatal(err)
			}
			if read(t, f.exe) != oldBinary || read(t, BackupPath(f.exe)) != newBinary {
				t.Fatal("rollback did not swap the binaries")
			}
			if err := Rollback(f.exe); err != nil || read(t, f.exe) != newBinary {
				t.Fatalf("second rollback: %v", err)
			}
			assertClean(t, f.exe, binName, binName+BackupSuffix)
		})
	}
}

func TestInstallFailuresKeepTheOldBinary(t *testing.T) {
	good := tarGz(t, binName, []byte(newBinary))
	cases := []struct {
		name    string
		archive []byte
		sumOf   []byte
		mutate  func(*fixture)
		want    error
	}{
		{"checksum mismatch", good, []byte("something else"), nil, ErrChecksum},
		{"no binary in archive", tarGz(t, "other", []byte("x")), nil, nil, ErrNoBinary},
		{"too large", good, good, func(f *fixture) { f.in.MaxDownload = 10 }, ErrTooLarge},
		{"no asset for platform", good, good, func(f *fixture) { f.in.Layout.GOARCH = "riscv" }, ErrNoAsset},
		{"not in checksums", good, good, func(f *fixture) { f.src.files["u/sums"] = []byte("") }, ErrChecksum},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sumOf := c.sumOf
			if sumOf == nil {
				sumOf = c.archive
			}
			f := newFixture(t, domain.ArchiveTarGz, c.archive, sumOf, false)
			if c.mutate != nil {
				c.mutate(f)
			}
			if err := f.in.Install(context.Background(), f.rel, f.ver); !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
			if got := read(t, f.exe); got != oldBinary {
				t.Fatalf("exe changed to %q", got)
			}
			assertClean(t, f.exe, binName)
		})
	}
}

func TestRollbackWithoutBackup(t *testing.T) {
	exe := filepath.Join(t.TempDir(), binName)
	if err := os.WriteFile(exe, []byte(oldBinary), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Rollback(exe); !errors.Is(err, ErrNoBackup) {
		t.Fatalf("err = %v, want ErrNoBackup", err)
	}
}

func TestNewest(t *testing.T) {
	src := &assetSource{rels: []ports.Release{{Tag: "v0.2.0"}, {Tag: "v0.3.0-rc.1", Prerelease: true}}}
	ctx := context.Background()
	if rel, v, err := Newest(ctx, src, domain.ChannelStable, "v0.1.0"); err != nil || rel.Tag != "v0.2.0" || v.String() != "v0.2.0" {
		t.Fatalf("newest = %v %v %v", rel.Tag, v, err)
	}
	if _, _, err := Newest(ctx, src, domain.ChannelStable, "v0.2.0"); !errors.Is(err, ErrUpToDate) {
		t.Fatalf("err = %v, want ErrUpToDate", err)
	}
	if _, v, err := Newest(ctx, src, domain.ChannelPrerelease, "v0.2.0"); err != nil || v.String() != "v0.3.0-rc.1" {
		t.Fatalf("prerelease = %v %v", v, err)
	}
	if _, _, err := Newest(ctx, &assetSource{}, domain.ChannelStable, "v0.1.0"); !errors.Is(err, ErrNoRelease) {
		t.Fatalf("err = %v, want ErrNoRelease", err)
	}
	if _, _, err := Newest(ctx, src, domain.ChannelStable, "dev"); !errors.Is(err, ErrDevBuild) {
		t.Fatalf("err = %v, want ErrDevBuild", err)
	}
}

func TestArchiveName(t *testing.T) {
	v, _ := ParseVersion("v1.2.3")
	l := Layout{Archive: "wandersim_{version}_{os}_{arch}", Format: domain.ArchiveZip, GOOS: "windows", GOARCH: "arm64"}
	if got := l.ArchiveName(v); got != "wandersim_1.2.3_windows_arm64.zip" {
		t.Fatalf("name = %q", got)
	}
}
