// Package updater checks GitHub Releases for newer Whats4Linux builds,
// downloads the platform package, verifies its SHA-256 against SHA256SUMS,
// and applies or reveals the update.
package updater

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Channel selects which GitHub release stream to check.
type Channel string

const (
	ChannelStable  Channel = "stable"
	ChannelNightly Channel = "nightly"
)

const (
	// DefaultRepo is the upstream GitHub repository.
	DefaultRepo = "lugvitc/whats4linux"
	// DefaultAPIBase is the GitHub REST API base URL.
	DefaultAPIBase = "https://api.github.com"

	maxDownloadBytes = 512 << 20 // 512 MiB safety cap
	maxChecksumBytes = 1 << 20   // 1 MiB
	maxJSONBytes     = 2 << 20   // 2 MiB
	checksumFileName = "SHA256SUMS"
)

// Errors returned by Check and DownloadAndVerify.
var (
	ErrNoStableRelease  = errors.New("updater: no stable release published yet")
	ErrNoAsset          = errors.New("updater: no matching package for this platform")
	ErrChecksumMissing  = errors.New("updater: SHA256SUMS entry missing for asset")
	ErrChecksumMismatch = errors.New("updater: SHA-256 checksum mismatch")
	ErrTooLarge         = errors.New("updater: download exceeds maximum allowed size")
)

// Asset represents a downloadable GitHub release asset.
type Asset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
	Size int64  `json:"size"`
}

// Release describes the latest release for a channel.
type Release struct {
	Tag          string
	Version      string
	Name         string
	Body         string
	HTMLURL      string
	PublishedAt  time.Time
	Prerelease   bool
	AssetName    string
	AssetURL     string
	AssetSize    int64
	ChecksumsURL string
}

// CheckResult is returned by Client.Check.
type CheckResult struct {
	CurrentVersion string
	Channel        Channel
	Latest         Release
	Available      bool
}

// Client checks and downloads updates from a GitHub repository.
type Client struct {
	Repo       string
	APIBase    string
	HTTPClient *http.Client
	GOOS       string
	GOARCH     string
	// Installed reports whether Windows is running from an NSIS installation
	// (prefers Setup .exe over portable .zip). Defaults to detectWindowsInstall.
	Installed bool
}

// DefaultClient returns a Client configured for lugvitc/whats4linux on the
// current OS/architecture.
func DefaultClient() *Client {
	return &Client{
		Repo:       DefaultRepo,
		APIBase:    DefaultAPIBase,
		HTTPClient: &http.Client{Timeout: 30 * time.Second},
		GOOS:       runtime.GOOS,
		GOARCH:     runtime.GOARCH,
		Installed:  detectInstalled(),
	}
}

func (c *Client) httpClient() *http.Client {
	if c != nil && c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: 30 * time.Second}
}

func (c *Client) apiBase() string {
	if c != nil && c.APIBase != "" {
		return strings.TrimRight(c.APIBase, "/")
	}
	return DefaultAPIBase
}

func (c *Client) repo() string {
	if c != nil && c.Repo != "" {
		return c.Repo
	}
	return DefaultRepo
}

type githubRelease struct {
	TagName     string    `json:"tag_name"`
	Name        string    `json:"name"`
	Body        string    `json:"body"`
	HTMLURL     string    `json:"html_url"`
	Prerelease  bool      `json:"prerelease"`
	PublishedAt time.Time `json:"published_at"`
	Assets      []Asset   `json:"assets"`
}

// Check fetches the latest release for channel and reports whether it is newer
// than currentVersion.
func (c *Client) Check(ctx context.Context, currentVersion string, channel Channel) (CheckResult, error) {
	if channel != ChannelNightly {
		channel = ChannelStable
	}
	var endpoint string
	if channel == ChannelNightly {
		endpoint = fmt.Sprintf("%s/repos/%s/releases/tags/nightly", c.apiBase(), c.repo())
	} else {
		endpoint = fmt.Sprintf("%s/repos/%s/releases/latest", c.apiBase(), c.repo())
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return CheckResult{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Whats4Linux-Updater")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return CheckResult{}, fmt.Errorf("updater: fetch release: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusNotFound && channel == ChannelStable {
			return CheckResult{}, ErrNoStableRelease
		}
		return CheckResult{}, fmt.Errorf("updater: GitHub returned %s", resp.Status)
	}

	var gh githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxJSONBytes)).Decode(&gh); err != nil {
		return CheckResult{}, fmt.Errorf("updater: decode release: %w", err)
	}

	goos, goarch := c.GOOS, c.GOARCH
	if goos == "" {
		goos = runtime.GOOS
	}
	if goarch == "" {
		goarch = runtime.GOARCH
	}

	asset, ok := SelectAsset(gh.Assets, goos, goarch, c.Installed)
	var checksumsURL string
	for _, a := range gh.Assets {
		if a.Name == checksumFileName {
			checksumsURL = a.URL
			break
		}
	}

	version := strings.TrimPrefix(strings.TrimSpace(gh.TagName), "v")
	if channel == ChannelNightly && !gh.PublishedAt.IsZero() {
		version = gh.PublishedAt.UTC().Format("2006.01.02")
	}

	rel := Release{
		Tag:          gh.TagName,
		Version:      version,
		Name:         gh.Name,
		Body:         gh.Body,
		HTMLURL:      gh.HTMLURL,
		PublishedAt:  gh.PublishedAt,
		Prerelease:   gh.Prerelease,
		ChecksumsURL: checksumsURL,
	}
	if ok {
		rel.AssetName = asset.Name
		rel.AssetURL = asset.URL
		rel.AssetSize = asset.Size
	}

	available := CompareVersions(currentVersion, version) < 0
	return CheckResult{
		CurrentVersion: currentVersion,
		Channel:        channel,
		Latest:         rel,
		Available:      available,
	}, nil
}

// SelectAsset picks the best release asset for goos/goarch.
// On Windows, installed builds prefer the NSIS installer; portable builds
// prefer the ZIP archive.
func SelectAsset(assets []Asset, goos, goarch string, installed bool) (Asset, bool) {
	var wanted []string
	switch goos + "/" + goarch {
	case "windows/amd64":
		if installed {
			wanted = []string{"Whats4Linux-Setup-x64.exe", "Whats4Linux-Windows-x64.zip"}
		} else {
			wanted = []string{"Whats4Linux-Windows-x64.zip", "Whats4Linux-Setup-x64.exe"}
		}
	case "linux/amd64":
		wanted = []string{"Whats4Linux-Linux-x86_64.AppImage"}
	case "darwin/arm64":
		wanted = []string{"Whats4Linux-macOS-arm64.zip"}
	default:
		return Asset{}, false
	}
	for _, name := range wanted {
		for _, a := range assets {
			if a.Name == name && a.URL != "" {
				return a, true
			}
		}
	}
	return Asset{}, false
}

// ParseSHA256Sums parses a sha256sum-formatted manifest into filename -> hex hash.
func ParseSHA256Sums(r io.Reader) map[string]string {
	out := map[string]string{}
	sc := bufio.NewScanner(io.LimitReader(r, maxChecksumBytes))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		sum := strings.ToLower(fields[0])
		name := strings.TrimPrefix(fields[1], "*")
		if len(sum) == 64 {
			out[name] = sum
		}
	}
	return out
}

// DownloadAndVerify downloads rel's SHA256SUMS manifest and package asset into
// destDir, validates the SHA-256 hash, and returns the verified file path.
// It fails closed if no matching asset or checksum is present.
func (c *Client) DownloadAndVerify(ctx context.Context, rel Release, destDir string, progress func(downloaded, total int64)) (string, error) {
	if rel.AssetName == "" || rel.AssetURL == "" {
		return "", ErrNoAsset
	}
	if rel.ChecksumsURL == "" {
		return "", ErrChecksumMissing
	}

	sums, err := c.fetchChecksums(ctx, rel.ChecksumsURL)
	if err != nil {
		return "", err
	}
	wantSum, ok := sums[rel.AssetName]
	if !ok {
		return "", fmt.Errorf("%w: %s", ErrChecksumMissing, rel.AssetName)
	}

	if err := os.MkdirAll(destDir, 0o700); err != nil {
		return "", fmt.Errorf("updater: create download dir: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rel.AssetURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Whats4Linux-Updater")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("updater: download asset: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("updater: asset download returned %s", resp.Status)
	}

	total := resp.ContentLength
	if total <= 0 {
		total = rel.AssetSize
	}
	if total > maxDownloadBytes {
		return "", ErrTooLarge
	}

	tmp, err := os.CreateTemp(destDir, ".w4l-update-*.tmp")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	h := sha256.New()
	var downloaded int64
	buf := make([]byte, 64*1024)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			downloaded += int64(n)
			if downloaded > maxDownloadBytes {
				_ = tmp.Close()
				return "", ErrTooLarge
			}
			if _, werr := tmp.Write(buf[:n]); werr != nil {
				_ = tmp.Close()
				return "", werr
			}
			_, _ = h.Write(buf[:n])
			if progress != nil {
				progress(downloaded, total)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			_ = tmp.Close()
			return "", fmt.Errorf("updater: read asset: %w", rerr)
		}
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}

	gotSum := hex.EncodeToString(h.Sum(nil))
	if gotSum != wantSum {
		return "", fmt.Errorf("%w: got %s, want %s", ErrChecksumMismatch, gotSum, wantSum)
	}

	destPath := filepath.Join(destDir, filepath.Base(rel.AssetName))
	if err := os.Rename(tmpPath, destPath); err != nil {
		return "", fmt.Errorf("updater: finalize download: %w", err)
	}
	cleanup = false
	return destPath, nil
}

func (c *Client) fetchChecksums(ctx context.Context, url string) (map[string]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Whats4Linux-Updater")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("updater: fetch checksums: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("updater: checksums returned %s", resp.Status)
	}
	return ParseSHA256Sums(resp.Body), nil
}

// CompareVersions compares two version strings (optional "v" prefix,
// dot-separated integers, optional prerelease suffix after "-").
// Returns -1 if current < latest, 0 if equal, 1 if current > latest.
// Development placeholders ("", "devel", "(devel)", "development build", "0.0.0")
// are treated as older than any concrete release version.
func CompareVersions(current, latest string) int {
	cStr := normalizeVersion(current)
	lStr := normalizeVersion(latest)
	if cStr == lStr {
		return 0
	}
	if isDevVersion(cStr) && lStr != "" && !isDevVersion(lStr) {
		return -1
	}
	if isDevVersion(lStr) {
		return 0
	}

	cCore, cPre, _ := strings.Cut(cStr, "-")
	lCore, lPre, _ := strings.Cut(lStr, "-")

	cParts := parseNumericParts(cCore)
	lParts := parseNumericParts(lCore)
	if len(cParts) == 0 || len(lParts) == 0 {
		return strings.Compare(cStr, lStr)
	}

	n := max(len(cParts), len(lParts))
	for i := 0; i < n; i++ {
		var cv, lv int
		if i < len(cParts) {
			cv = cParts[i]
		}
		if i < len(lParts) {
			lv = lParts[i]
		}
		if cv < lv {
			return -1
		}
		if cv > lv {
			return 1
		}
	}

	// Same core version: stable (empty prerelease) > prerelease.
	switch {
	case cPre == "" && lPre != "":
		return 1
	case cPre != "" && lPre == "":
		return -1
	default:
		return strings.Compare(cPre, lPre)
	}
}

func normalizeVersion(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")
	return v
}

func isDevVersion(v string) bool {
	switch strings.ToLower(v) {
	case "", "0.0.0", "devel", "(devel)", "development build":
		return true
	}
	return strings.HasPrefix(strings.ToLower(v), "0.0.")
}

func parseNumericParts(core string) []int {
	if core == "" {
		return nil
	}
	raw := strings.Split(core, ".")
	out := make([]int, 0, len(raw))
	for _, p := range raw {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil
		}
		out = append(out, n)
	}
	return out
}
