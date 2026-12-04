package obscura

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// fakeSource serves release bytes by URL, as the wreq transport would.
type fakeSource struct {
	files map[string][]byte
	opens atomic.Int32
}

func (s *fakeSource) Open(_ context.Context, a ports.ReleaseAsset) (io.ReadCloser, error) {
	s.opens.Add(1)
	b, ok := s.files[a.URL]
	if !ok {
		return nil, errors.New("404")
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

// entryKind is how a test archive stores an entry.
type entryKind uint8

const (
	regular entryKind = iota
	symlink
	directory
)

type testEntry struct {
	name string
	body string
	kind entryKind
}

func zipOf(t *testing.T, entries []testEntry) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		switch e.kind {
		case symlink:
			h.SetMode(os.ModeSymlink | 0o777)
		case directory:
			h.SetMode(os.ModeDir | 0o755)
		case regular:
			h.SetMode(0o755)
		}
		f, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func tarGzOf(t *testing.T, entries []testEntry) []byte {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	w := tar.NewWriter(gz)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Mode: 0o755, Size: int64(len(e.body)), Typeflag: tar.TypeReg}
		switch e.kind {
		case symlink:
			h.Typeflag, h.Linkname, h.Size = tar.TypeSymlink, "/etc/passwd", 0
		case directory:
			h.Typeflag, h.Size = tar.TypeDir, 0
		case regular:
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			if _, err := w.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := errors.Join(w.Close(), gz.Close()); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

const testURL = "https://example.test/{version}/{asset}"

// testRelease pins archive for both test platforms' plain builds.
func testRelease(zipped, tarred []byte) Release {
	sum := func(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }
	return Release{
		Version: "v9.9.9", URL: testURL, Asset: "obscura-{arch}-{os}{variant}.{format}",
		Platforms: map[string]Platform{
			"windows/amd64": {OS: "windows", Arch: "x86_64", Format: domain.ArchiveZip, Binary: "obscura.exe", Files: []string{"obscura.exe", "obscura-worker.exe"}},
			"linux/amd64":   {OS: "linux", Arch: "x86_64", Format: domain.ArchiveTarGz, Binary: "obscura", Files: []string{"obscura", "obscura-worker"}},
		},
		Variants: map[string]string{"plain": "", "no-render": "-no-render", "stealth": "-stealth", "no-render-stealth": "-no-render-stealth"},
		SHA256: map[string]string{
			"obscura-x86_64-windows.zip":  sum(zipped),
			"obscura-x86_64-linux.tar.gz": sum(tarred),
		},
	}
}

var goodWindows = []testEntry{
	{name: "obscura.exe", body: "MZ obscura"},
	{name: "obscura-worker.exe", body: "MZ worker"},
	{name: "README.md", body: "not unpacked"},
}

var goodLinux = []testEntry{
	{name: "./", kind: directory},
	{name: "./obscura", body: "ELF obscura"},
	{name: "obscura-worker", body: "ELF worker"},
}

func setup(t *testing.T, zipped, tarred []byte) (Release, *fakeSource, Installer) {
	t.Helper()
	rel := testRelease(zipped, tarred)
	src := &fakeSource{files: map[string][]byte{
		"https://example.test/v9.9.9/obscura-x86_64-windows.zip":  zipped,
		"https://example.test/v9.9.9/obscura-x86_64-linux.tar.gz": tarred,
	}}
	return rel, src, Installer{Source: src, Root: t.TempDir(), MaxDownload: 1 << 20}
}

func TestInstallAndRerun(t *testing.T) {
	zipped, tarred := zipOf(t, goodWindows), tarGzOf(t, goodLinux)
	for _, goos := range []string{"windows", "linux"} {
		t.Run(goos, func(t *testing.T) {
			rel, src, in := setup(t, zipped, tarred)
			b, err := rel.Build(goos, "amd64", domain.VariantPlain)
			if err != nil {
				t.Fatal(err)
			}
			var stages []domain.BrowserStage
			in.Progress = func(s domain.BrowserStage) { stages = append(stages, s) }
			exe, err := in.Install(context.Background(), b)
			if err != nil {
				t.Fatal(err)
			}
			want := filepath.Join(in.Root, "obscura-v9.9.9-plain", b.Binary)
			if exe != want {
				t.Fatalf("exe = %q, want %q", exe, want)
			}
			if !slices.Equal(stages, domain.BrowserStages()) {
				t.Fatalf("stages = %v", stages)
			}
			names := dirNames(t, b.Dir(in.Root))
			wantNames := append(slices.Clone(b.Files), marker)
			slices.Sort(wantNames)
			if !slices.Equal(names, wantNames) {
				t.Fatalf("installed %v, want %v", names, wantNames)
			}
			// Nothing else is left in the root: no archive, no build dir.
			if root := dirNames(t, in.Root); len(root) != 1 {
				t.Fatalf("root holds %v", root)
			}
			// A re-run downloads nothing.
			again, err := in.Install(context.Background(), b)
			if err != nil || again != exe || src.opens.Load() != 1 {
				t.Fatalf("re-run = %q, %v after %d downloads", again, err, src.opens.Load())
			}
		})
	}
}

func TestInstallReplacesBrokenInstall(t *testing.T) {
	zipped := zipOf(t, goodWindows)
	rel, _, in := setup(t, zipped, nil)
	b, err := rel.Build("windows", "amd64", domain.VariantPlain)
	if err != nil {
		t.Fatal(err)
	}
	// A directory without its marker, as an interrupted copy would leave.
	if err := os.MkdirAll(b.Dir(in.Root), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b.Exe(in.Root), []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := b.Installed(in.Root); ok {
		t.Fatal("a directory without a marker counts as installed")
	}
	if _, err := in.Install(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(b.Exe(in.Root)); string(got) != "MZ obscura" {
		t.Fatalf("binary = %q", got)
	}
}

func TestChecksumMismatchRefused(t *testing.T) {
	zipped := zipOf(t, goodWindows)
	rel, src, in := setup(t, zipped, nil)
	// The server hands out other bytes than the pinned ones.
	src.files["https://example.test/v9.9.9/obscura-x86_64-windows.zip"] = zipOf(t, []testEntry{{name: "obscura.exe", body: "evil"}})
	b, err := rel.Build("windows", "amd64", domain.VariantPlain)
	if err != nil {
		t.Fatal(err)
	}
	var stages []domain.BrowserStage
	in.Progress = func(s domain.BrowserStage) { stages = append(stages, s) }
	_, err = in.Install(context.Background(), b)
	if !errors.Is(err, ErrChecksum) {
		t.Fatalf("err = %v, want checksum mismatch", err)
	}
	if slices.Contains(stages, domain.BrowserUnpack) {
		t.Fatal("unpacked an unverified archive")
	}
	if left := dirNames(t, in.Root); len(left) != 0 {
		t.Fatalf("left behind %v", left)
	}
}

func TestMaliciousArchivesRefused(t *testing.T) {
	cases := map[string][]testEntry{
		"parent":             {{name: "../obscura.exe", body: "x"}},
		"nested parent":      {{name: "a/../../obscura.exe", body: "x"}},
		"absolute":           {{name: "/tmp/obscura.exe", body: "x"}},
		"backslash":          {{name: `..\obscura.exe`, body: "x"}},
		"drive":              {{name: "C:/Windows/obscura.exe", body: "x"}},
		"symlink as binary":  append(slices.Clone(goodWindows[1:]), testEntry{name: "obscura.exe", kind: symlink}),
		"duplicate":          append(slices.Clone(goodWindows), testEntry{name: "obscura.exe", body: "again"}),
		"missing the worker": {{name: "obscura.exe", body: "x"}},
	}
	for name, entries := range cases {
		for _, goos := range []string{"windows", "linux"} {
			t.Run(name+"/"+goos, func(t *testing.T) {
				linux := make([]testEntry, len(entries))
				for i, e := range entries {
					e.name = trimExe(e.name)
					linux[i] = e
				}
				rel, _, in := setup(t, zipOf(t, entries), tarGzOf(t, linux))
				b, err := rel.Build(goos, "amd64", domain.VariantPlain)
				if err != nil {
					t.Fatal(err)
				}
				_, err = in.Install(context.Background(), b)
				if !errors.Is(err, ErrUnsafeArchive) && !errors.Is(err, ErrIncomplete) {
					t.Fatalf("err = %v, want a refusal", err)
				}
				if left := dirNames(t, in.Root); len(left) != 0 {
					t.Fatalf("left behind %v", left)
				}
				if _, err := os.Stat(filepath.Join(filepath.Dir(in.Root), "obscura.exe")); err == nil {
					t.Fatal("wrote outside the install root")
				}
			})
		}
	}
}

func TestTooLargeRefused(t *testing.T) {
	zipped := zipOf(t, goodWindows)
	rel, _, in := setup(t, zipped, nil)
	in.MaxDownload = 16
	b, _ := rel.Build("windows", "amd64", domain.VariantPlain)
	if _, err := in.Install(context.Background(), b); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want too large", err)
	}
}

func TestUnsupported(t *testing.T) {
	rel := testRelease(nil, nil)
	if _, err := rel.Build("plan9", "amd64", domain.VariantPlain); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("plan9: %v", err)
	}
	// The platform exists but this variant has no pinned checksum.
	if _, err := rel.Build("linux", "amd64", domain.VariantStealth); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("unpinned variant: %v", err)
	}
}

// TestPinnedRelease checks the embedded pin: every platform it lists
// has every variant, with a checksum, under the expected names.
func TestPinnedRelease(t *testing.T) {
	rel, err := LoadRelease(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"windows/amd64": "obscura-x86_64-windows.zip",
		"linux/amd64":   "obscura-x86_64-linux.tar.gz",
		"linux/arm64":   "obscura-aarch64-linux.tar.gz",
		"darwin/amd64":  "obscura-x86_64-macos.tar.gz",
		"darwin/arm64":  "obscura-aarch64-macos.tar.gz",
	}
	for platform, asset := range want {
		goos, goarch, _ := strings.Cut(platform, "/")
		for _, v := range domain.BrowserVariants() {
			b, err := rel.Build(goos, goarch, v)
			if err != nil {
				t.Fatalf("%s %s: %v", platform, v, err)
			}
			if v == domain.VariantPlain && b.Asset != asset {
				t.Fatalf("%s asset = %q, want %q", platform, b.Asset, asset)
			}
		}
	}
	b, _ := rel.Build("windows", "amd64", domain.VariantNoRenderStealth)
	if b.URL != "https://github.com/h4ckf0r0day/obscura/releases/download/v0.2.8/obscura-x86_64-windows-no-render-stealth.zip" {
		t.Fatalf("url = %q", b.URL)
	}
	if _, err := rel.Build("windows", "arm64", domain.VariantPlain); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("windows/arm64: %v", err)
	}
}

func TestLocateOrder(t *testing.T) {
	installed := filepath.Join(t.TempDir(), "obscura")
	if err := os.WriteFile(installed, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	onPath := func(p string) (string, error) {
		if p == defaultBinary {
			return "/usr/bin/obscura", nil
		}
		return p, nil
	}
	nowhere := func(p string) (string, error) {
		if p == defaultBinary {
			return "", errors.New("not on PATH")
		}
		return p, nil
	}
	cases := map[string]struct {
		opts Options
		want string
	}{
		"config wins":            {Options{Binary: "/opt/obscura", Installed: installed, LookPath: onPath}, "/opt/obscura"},
		"PATH before installed":  {Options{Installed: installed, LookPath: onPath}, "/usr/bin/obscura"},
		"installed last":         {Options{Installed: installed, LookPath: nowhere}, installed},
		"installed but missing":  {Options{Installed: installed + ".gone", LookPath: nowhere}, ""},
		"nothing installed here": {Options{LookPath: nowhere}, ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := Locate(tc.opts)
			if tc.want == "" {
				if !errors.Is(err, ErrNotInstalled) {
					t.Fatalf("err = %v, want not installed", err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("Locate = %q, %v, want %q", got, err, tc.want)
			}
		})
	}
}

func trimExe(name string) string {
	ext := filepath.Ext(name)
	if ext == ".exe" {
		return name[:len(name)-len(ext)]
	}
	return name
}

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(ents))
	for _, e := range ents {
		names = append(names, e.Name())
	}
	slices.Sort(names)
	return names
}
