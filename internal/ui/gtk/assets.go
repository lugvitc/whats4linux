package gtkui

import (
	"bytes"
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

//go:generate go run ./testdata/wallpaper

//go:embed assets/*.png
var assetFS embed.FS

// assetsDir is where embedded images are extracted so CSS can reference them
// by path: $XDG_CACHE_HOME/whats4linux/assets.
func assetsDir() (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("locate cache dir: %w", err)
	}
	return filepath.Join(cache, "whats4linux", "assets"), nil
}

// writeAssets extracts the embedded images into dir (created 0700). Files that
// already hold the right bytes are left alone; others are replaced atomically.
func writeAssets(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create assets dir: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("chmod assets dir: %w", err)
	}
	entries, err := fs.ReadDir(assetFS, "assets")
	if err != nil {
		return err
	}
	for _, e := range entries {
		data, err := assetFS.ReadFile("assets/" + e.Name())
		if err != nil {
			return err
		}
		dst := filepath.Join(dir, e.Name())
		if cur, err := os.ReadFile(dst); err == nil && bytes.Equal(cur, data) {
			continue
		}
		if err := writeFileAtomic(dst, data); err != nil {
			return fmt.Errorf("write asset %s: %w", e.Name(), err)
		}
	}
	return nil
}

func writeFileAtomic(dst string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".asset-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(name, dst)
	}
	if werr != nil {
		os.Remove(name)
	}
	return werr
}

// prepareAssets extracts the assets into the cache dir and returns it.
func prepareAssets() (string, error) {
	dir, err := assetsDir()
	if err != nil {
		return "", err
	}
	if err := writeAssets(dir); err != nil {
		return "", err
	}
	return dir, nil
}
