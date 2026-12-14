package backend

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// Cache subdirectories (inside Options.CacheDir) for files the store does
// not index itself. store owns images/ and avatars/.
const (
	thumbsDir = "thumbs"
	mediaDir  = "media"
)

// isImageMime accepts raster image types (SVG is never treated as an image).
func isImageMime(mime string) bool {
	mime = strings.ToLower(strings.TrimSpace(mime))
	return strings.HasPrefix(mime, "image/") && !strings.HasPrefix(mime, "image/svg")
}

// getFileExtension returns the file extension for an image mime type
// (".jpg" for anything unknown).
func getFileExtension(mime string) string {
	switch mime {
	case "image/png":
		return ".png"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	default:
		return ".jpg"
	}
}

// mediaExtension is the cache file extension for any media mime type.
func mediaExtension(mime string) string {
	mime = strings.ToLower(strings.TrimSpace(mime))
	if i := strings.IndexByte(mime, ';'); i >= 0 {
		mime = strings.TrimSpace(mime[:i])
	}
	switch mime {
	case "video/mp4":
		return ".mp4"
	case "video/3gpp":
		return ".3gp"
	case "audio/ogg":
		return ".ogg"
	case "audio/mpeg":
		return ".mp3"
	case "audio/mp4", "audio/aac":
		return ".m4a"
	case "application/pdf":
		return ".pdf"
	}
	if isImageMime(mime) {
		return getFileExtension(mime)
	}
	return ".bin"
}

// safeDownloadName returns a filesystem-safe default name for saving a
// message's file: the stored file name when it is a plain name, otherwise
// the sanitised message ID plus an extension derived from mime.
func safeDownloadName(messageID, mime, storedName string) string {
	ext := getFileExtension(mime)
	if storedName = strings.TrimSpace(storedName); storedName != "" {
		base := filepath.Base(storedName)
		if base != "" && base != "." && base != ".." && !strings.Contains(base, string(filepath.Separator)) {
			return base
		}
	}
	id := filepath.Base(strings.TrimSpace(messageID))
	id = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 || unicode.IsControl(r) {
			return '_'
		}
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			return '_'
		}
		return r
	}, id)
	id = strings.Trim(id, " .")
	if id == "" || id == "." || id == ".." {
		id = "image"
	}
	if !strings.HasSuffix(strings.ToLower(id), ext) {
		id += ext
	}
	return id
}

// writeCacheFile stores data content-addressed as <dir>/<sha256><ext>
// (directory 0700, file 0600), atomically through a temp file. An existing
// file with the same content is reused. It returns the absolute path.
func writeCacheFile(dir string, data []byte, ext string) (string, error) {
	if len(data) == 0 {
		return "", errors.New("backend: empty cache file")
	}
	if dir == "" {
		return "", errors.New("backend: no cache directory")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("backend: cache dir: %w", err)
	}
	sum := sha256.Sum256(data)
	path := filepath.Join(dir, hex.EncodeToString(sum[:])+ext)
	if st, err := os.Stat(path); err == nil && st.Mode().IsRegular() && st.Size() == int64(len(data)) {
		return absPath(path)
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return "", fmt.Errorf("backend: cache file: %w", err)
	}
	name := tmp.Name()
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(name)
		return "", fmt.Errorf("backend: cache file: %w", err)
	}
	if err := os.Chmod(name, 0o600); err != nil {
		_ = os.Remove(name)
		return "", fmt.Errorf("backend: cache file: %w", err)
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return "", fmt.Errorf("backend: cache file: %w", err)
	}
	return absPath(path)
}

func absPath(p string) (string, error) {
	a, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	return a, nil
}
