// Package updater checks GitHub Releases for newer Whats4Linux builds,
// downloads the platform package, verifies its SHA-256 against SHA256SUMS
// (and optional detached Ed25519 signature), and applies or reveals the update.
package updater

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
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
	"sync/atomic"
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

	defaultMetadataTimeout = 30 * time.Second
	defaultIdleTimeout     = 60 * time.Second

	maxDownloadBytes  = 512 << 20 // 512 MiB safety cap
	maxChecksumBytes  = 1 << 20   // 1 MiB
	maxSignatureBytes = 4 << 10   // 4 KiB
	maxJSONBytes      = 2 << 20   // 2 MiB
	checksumFileName  = "SHA256SUMS"
	signatureFileName = "SHA256SUMS.sig"
)

// Errors returned by Check and DownloadAndVerify.
var (
	ErrNoStableRelease  = errors.New("updater: no stable release published yet")
	ErrNoAsset          = errors.New("updater: no matching package for this platform")
	ErrChecksumMissing  = errors.New("updater: SHA256SUMS entry missing for asset")
	ErrChecksumMismatch = errors.New("updater: SHA-256 checksum mismatch")
	ErrSignatureMissing = errors.New("updater: SHA256SUMS.sig signature missing")
	ErrSignatureInvalid = errors.New("updater: SHA256SUMS.sig signature invalid")
	ErrTooLarge         = errors.New("updater: download exceeds maximum allowed size")
	ErrDownloadStalled  = errors.New("updater: download stalled (inactivity timeout)")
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
	BuildID      string // immutable identifier (e.g. UTC timestamp for Nightly)
	Name         string
	Body         string
	HTMLURL      string
	PublishedAt  time.Time
	Prerelease   bool
	Channel      Channel
	AssetName    string
	AssetURL     string
	AssetSize    int64
	ChecksumsURL string
	SignatureURL string
}

// CheckResult is returned by Client.Check / Client.CheckChannel.
type CheckResult struct {
	CurrentVersion   string
	CurrentChannel   Channel
	Channel          Channel
	Latest           Release
	Available        bool
	ChannelMigration bool // true when moving across channels (e.g. Nightly -> Stable)
}

// Client checks and downloads updates from a GitHub repository.
type Client struct {
	Repo    string
	APIBase string
	// HTTPClient is used for metadata requests (falls back to a 30s timeout client).
	// If set, DownloadClient defaults to a client with no total timeout so large
	// downloads rely on context cancellation and IdleTimeout.
	HTTPClient     *http.Client
	DownloadClient *http.Client
	IdleTimeout    time.Duration
	// TrustedPublicKey optionally verifies SHA256SUMS via a detached Ed25519
	// signature fetched from SignatureURL (SHA256SUMS.sig). When non-empty,
	// DownloadAndVerify fails closed if the signature is missing or invalid.
	TrustedPublicKey ed25519.PublicKey
	GOOS             string
	GOARCH           string
	// Installed reports whether Windows is running from an NSIS installation
	// (prefers Setup .exe over portable .zip). Defaults to detectInstalled.
	Installed bool
}

// DefaultClient returns a Client configured for lugvitc/whats4linux on the
// current OS/architecture with separate metadata and download timeouts.
func DefaultClient() *Client {
	return &Client{
		Repo:           DefaultRepo,
		APIBase:        DefaultAPIBase,
		HTTPClient:     &http.Client{Timeout: defaultMetadataTimeout},
		DownloadClient: &http.Client{Timeout: 0},
		IdleTimeout:    defaultIdleTimeout,
		GOOS:           runtime.GOOS,
		GOARCH:         runtime.GOARCH,
		Installed:      detectInstalled(),
	}
}

func (c *Client) metadataClient() *http.Client {
	if c != nil && c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: defaultMetadataTimeout}
}

func (c *Client) downloadClient() *http.Client {
	if c != nil && c.DownloadClient != nil {
		return c.DownloadClient
	}
	if c != nil && c.HTTPClient != nil {
		// Copy transport without copying a short total Timeout.
		return &http.Client{
			Transport:     c.HTTPClient.Transport,
			CheckRedirect: c.HTTPClient.CheckRedirect,
			Jar:           c.HTTPClient.Jar,
			Timeout:       0,
		}
	}
	return &http.Client{Timeout: 0}
}

func (c *Client) idleTimeout() time.Duration {
	if c != nil && c.IdleTimeout > 0 {
		return c.IdleTimeout
	}
	return defaultIdleTimeout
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
// than currentVersion, assuming the installed channel matches channel.
func (c *Client) Check(ctx context.Context, currentVersion string, channel Channel) (CheckResult, error) {
	return c.CheckChannel(ctx, currentVersion, channel, channel)
}

// CheckChannel fetches the latest release for targetChannel and compares it
// against currentVersion/currentChannel. Cross-channel switches (for example
// Nightly 2026.12.25 -> Stable 1.3.0) are flagged with ChannelMigration=true
// and Available=true so users can explicitly confirm migrating channels.
func (c *Client) CheckChannel(ctx context.Context, currentVersion string, currentChannel, targetChannel Channel) (CheckResult, error) {
	if currentChannel != ChannelNightly {
		currentChannel = ChannelStable
	}
	if targetChannel != ChannelNightly {
		targetChannel = ChannelStable
	}

	var endpoint string
	if targetChannel == ChannelNightly {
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

	resp, err := c.metadataClient().Do(req)
	if err != nil {
		return CheckResult{}, fmt.Errorf("updater: fetch release: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusNotFound && targetChannel == ChannelStable {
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
	var checksumsURL, sigURL string
	for _, a := range gh.Assets {
		switch a.Name {
		case checksumFileName:
			checksumsURL = a.URL
		case signatureFileName:
			sigURL = a.URL
		}
	}

	version := strings.TrimPrefix(strings.TrimSpace(gh.TagName), "v")
	buildID := version
	if targetChannel == ChannelNightly {
		if id, ok := strings.CutPrefix(gh.Name, "Nightly Build "); ok {
			if day, run, ok := strings.Cut(id, "+"); ok && day != "" && run != "" {
				if _, err := strconv.ParseUint(run, 10, 64); err == nil {
					version, buildID = day, id
				}
			}
		} else if !gh.PublishedAt.IsZero() {
			// Older rolling releases have no build ID in the title.
			version = gh.PublishedAt.UTC().Format("2006.01.02")
			buildID = version
		}
	}

	rel := Release{
		Tag:          gh.TagName,
		Version:      version,
		BuildID:      buildID,
		Name:         gh.Name,
		Body:         gh.Body,
		HTMLURL:      gh.HTMLURL,
		PublishedAt:  gh.PublishedAt,
		Prerelease:   gh.Prerelease,
		Channel:      targetChannel,
		ChecksumsURL: checksumsURL,
		SignatureURL: sigURL,
	}
	if ok {
		rel.AssetName = asset.Name
		rel.AssetURL = asset.URL
		rel.AssetSize = asset.Size
	}

	migration := currentChannel != targetChannel
	var available bool
	if migration {
		available = rel.Version != "" && !isDevVersion(rel.Version)
	} else if targetChannel == ChannelNightly {
		available = compareNightly(currentVersion, rel) < 0
	} else {
		available = CompareVersions(currentVersion, rel.Version) < 0
	}

	return CheckResult{
		CurrentVersion:   currentVersion,
		CurrentChannel:   currentChannel,
		Channel:          targetChannel,
		Latest:           rel,
		Available:        available,
		ChannelMigration: migration,
	}, nil
}

func compareNightly(current string, latest Release) int {
	c := strings.TrimSpace(current)
	if isDevVersion(c) {
		return -1
	}
	// Strip any build metadata and compare calendar dates first.
	cBase, cRun, hasCRun := strings.Cut(c, "+")
	cmp := CompareVersions(cBase, latest.Version)
	if cmp != 0 {
		return cmp
	}
	// Same date: compare the immutable "+<run>" build number suffix when present.
	if hasCRun && latest.BuildID != "" {
		if _, lRun, hasLRun := strings.Cut(latest.BuildID, "+"); hasLRun {
			cn, cerr := strconv.ParseInt(cRun, 10, 64)
			ln, lerr := strconv.ParseInt(lRun, 10, 64)
			if cerr == nil && lerr == nil {
				switch {
				case cn < ln:
					return -1
				case cn > ln:
					return 1
				default:
					return 0
				}
			}
		}
	}
	if cmp == 0 && latest.BuildID != latest.Version && cBase == c {
		return -1 // One update from an older nightly without a build ID.
	}
	return cmp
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

// VerifySignature verifies a detached Ed25519 signature (raw 64 bytes or
// base64-encoded) over manifest bytes.
func VerifySignature(pub ed25519.PublicKey, manifest, sigBytes []byte) error {
	if len(pub) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: invalid public key length %d", ErrSignatureInvalid, len(pub))
	}
	sig := bytes.TrimSpace(sigBytes)
	if len(sig) != ed25519.SignatureSize {
		decoded, err := base64.StdEncoding.DecodeString(string(sig))
		if err != nil || len(decoded) != ed25519.SignatureSize {
			return fmt.Errorf("%w: malformed signature", ErrSignatureInvalid)
		}
		sig = decoded
	}
	if !ed25519.Verify(pub, manifest, sig) {
		return ErrSignatureInvalid
	}
	return nil
}

// DownloadAndVerify downloads rel's SHA256SUMS manifest (verifying its
// detached Ed25519 signature when TrustedPublicKey is configured) and package
// asset into destDir, validates the SHA-256 hash, and returns the verified path.
// It fails closed if no matching asset, checksum, or required signature is present.
func (c *Client) DownloadAndVerify(ctx context.Context, rel Release, destDir string, progress func(downloaded, total int64)) (string, error) {
	if rel.AssetName == "" || rel.AssetURL == "" {
		return "", ErrNoAsset
	}
	if rel.ChecksumsURL == "" {
		return "", ErrChecksumMissing
	}

	rawSums, err := c.fetchBytes(ctx, rel.ChecksumsURL, maxChecksumBytes, "checksums")
	if err != nil {
		return "", err
	}
	if len(c.TrustedPublicKey) > 0 {
		if rel.SignatureURL == "" {
			return "", ErrSignatureMissing
		}
		rawSig, err := c.fetchBytes(ctx, rel.SignatureURL, maxSignatureBytes, "signature")
		if err != nil {
			return "", err
		}
		if err := VerifySignature(c.TrustedPublicKey, rawSums, rawSig); err != nil {
			return "", err
		}
	}

	sums := ParseSHA256Sums(bytes.NewReader(rawSums))
	wantSum, ok := sums[rel.AssetName]
	if !ok {
		return "", fmt.Errorf("%w: %s", ErrChecksumMissing, rel.AssetName)
	}

	if err := os.MkdirAll(destDir, 0o700); err != nil {
		return "", fmt.Errorf("updater: create download dir: %w", err)
	}

	dlCtx, cancelDL := context.WithCancel(ctx)
	defer cancelDL()

	req, err := http.NewRequestWithContext(dlCtx, http.MethodGet, rel.AssetURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Whats4Linux-Updater")

	resp, err := c.downloadClient().Do(req)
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

	// Inactivity watchdog cancels the body read if no bytes arrive within IdleTimeout.
	idle := c.idleTimeout()
	var stalled atomic.Bool
	timer := time.AfterFunc(idle, func() {
		stalled.Store(true)
		cancelDL()
	})
	defer timer.Stop()

	h := sha256.New()
	var downloaded int64
	buf := make([]byte, 64*1024)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			timer.Reset(idle)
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
			if stalled.Load() {
				return "", ErrDownloadStalled
			}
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

func (c *Client) fetchBytes(ctx context.Context, url string, maxBytes int64, label string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Whats4Linux-Updater")
	resp, err := c.metadataClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("updater: fetch %s: %w", label, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("updater: %s returned %s", label, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("updater: read %s: %w", label, err)
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("updater: %s exceeds %d byte limit", label, maxBytes)
	}
	return data, nil
}

// CompareVersions compares two SemVer-compatible version strings (optional "v"
// prefix, dot-separated integers, optional prerelease suffix after "-", build
// metadata after "+" ignored). Returns -1 if current < latest, 0 if equal,
// 1 if current > latest. Only exact development placeholders ("", "0.0.0",
// "devel", "(devel)", "development build") are treated as older than concrete
// releases; released versions like "0.0.1" are compared normally.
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

	return comparePrerelease(cPre, lPre)
}

// comparePrerelease implements SemVer 2.0.0 prerelease precedence:
// empty > non-empty; dot-separated identifiers compared numerically when both
// are integers (so rc.2 < rc.10), otherwise lexically.
func comparePrerelease(a, b string) int {
	switch {
	case a == "" && b == "":
		return 0
	case a == "":
		return 1
	case b == "":
		return -1
	}
	ap := strings.Split(a, ".")
	bp := strings.Split(b, ".")
	n := min(len(ap), len(bp))
	for i := 0; i < n; i++ {
		if ap[i] == bp[i] {
			continue
		}
		ai, aerr := strconv.Atoi(ap[i])
		bi, berr := strconv.Atoi(bp[i])
		switch {
		case aerr == nil && berr == nil:
			if ai < bi {
				return -1
			}
			return 1
		case aerr == nil:
			return -1 // numeric identifiers have lower precedence than non-numeric
		case berr == nil:
			return 1
		default:
			return strings.Compare(ap[i], bp[i])
		}
	}
	switch {
	case len(ap) < len(bp):
		return -1
	case len(ap) > len(bp):
		return 1
	default:
		return 0
	}
}

func normalizeVersion(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")
	v, _, _ = strings.Cut(v, "+") // SemVer build metadata does not affect precedence
	return v
}

func isDevVersion(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "0.0.0", "devel", "(devel)", "development build":
		return true
	}
	return false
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
