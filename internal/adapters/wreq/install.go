package wreq

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/captainyugi00/wandersim-cli/internal/config"
)

// Install copies the embedded sidecar sources into cacheDir, in a
// directory named by their content hash, and returns that directory.
// Unchanged sources are reused; an upgraded CLI gets a fresh copy.
func Install(src fs.FS, cacheDir string) (string, error) {
	sum, files, err := digest(src)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(cacheDir, sum)
	if _, err := os.Stat(dir); err == nil {
		return dir, nil
	}
	tmp, err := os.MkdirTemp(cacheDir, ".install-")
	if err != nil {
		if err := os.MkdirAll(cacheDir, dirPerm); err != nil {
			return "", fmt.Errorf("wreq: %w", err)
		}
		if tmp, err = os.MkdirTemp(cacheDir, ".install-"); err != nil {
			return "", fmt.Errorf("wreq: %w", err)
		}
	}
	for _, name := range files {
		data, err := fs.ReadFile(src, name)
		if err != nil {
			return "", errors.Join(fmt.Errorf("wreq: %w", err), os.RemoveAll(tmp))
		}
		dst := filepath.Join(tmp, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(dst), dirPerm); err != nil {
			return "", errors.Join(fmt.Errorf("wreq: %w", err), os.RemoveAll(tmp))
		}
		if err := os.WriteFile(dst, data, filePerm); err != nil {
			return "", errors.Join(fmt.Errorf("wreq: %w", err), os.RemoveAll(tmp))
		}
	}
	if err := os.Rename(tmp, dir); err != nil {
		_ = os.RemoveAll(tmp)
		if _, statErr := os.Stat(dir); statErr == nil {
			return dir, nil // another CLI installed it concurrently
		}
		return "", fmt.Errorf("wreq: %w", err)
	}
	return dir, nil
}

const (
	dirPerm  = 0o700
	filePerm = 0o600
)

func digest(src fs.FS) (string, []string, error) {
	var files []string
	err := fs.WalkDir(src, ".", func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files = append(files, path)
		}
		return err
	})
	if err != nil {
		return "", nil, fmt.Errorf("wreq: %w", err)
	}
	slices.Sort(files)
	h := sha256.New()
	for _, name := range files {
		data, err := fs.ReadFile(src, name)
		if err != nil {
			return "", nil, fmt.Errorf("wreq: %w", err)
		}
		_, _ = fmt.Fprintf(h, "%s\x00%d\x00", name, len(data))
		_, _ = h.Write(data)
	}
	const shortHash = 16
	return hex.EncodeToString(h.Sum(nil))[:shortHash], files, nil
}

// FromConfig builds options for the installed sources in dir.
func FromConfig(cfg config.Transport, dir string) Options {
	return Options{
		Python:         cfg.Python,
		Args:           []string{"-m", cfg.Module, "--emulation", cfg.Emulation},
		Env:            []string{"PYTHONPATH=" + dir, "PYTHONUNBUFFERED=1"},
		Dir:            dir,
		StartTimeout:   cfg.StartTimeout.Std(),
		IdleTimeout:    cfg.IdleTimeout.Std(),
		RequestTimeout: cfg.RequestTimeout.Std(),
		ShutdownGrace:  cfg.ShutdownGrace.Std(),
		StreamBuffer:   cfg.StreamBuffer,
	}
}
