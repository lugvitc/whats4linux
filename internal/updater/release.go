// Package updater finds newer Whats4Linux builds on GitHub, downloads them
// and restarts into them.
//
// Manager holds the state the settings page shows. Its Source does the work:
// Client is the real one (GitHub Releases), package fake has one for --fake.
// Without a Source nothing in the app contacts GitHub.
//
// An update replaces the program only where that is ours to do: an AppImage
// that is provably Whats4Linux, or the installation of the Windows Setup
// (Target). Every other installation gets a notice. An AppImage update only
// downloads the blocks that changed (zsync.go). SHA256SUMS of the release
// decides whether the result is right.
package updater

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Channel is a stream of releases.
type Channel string

const (
	Stable  Channel = "stable"
	Nightly Channel = "nightly"
)

// ParseChannel returns the channel named s ("" and unknown names: def).
func ParseChannel(s string, def Channel) Channel {
	switch c := Channel(s); c {
	case Stable, Nightly:
		return c
	}
	return def
}

// BuildChannel is the channel a build of this type comes from. Only released
// builds have one: a local build, a CI snapshot or a distribution's own
// build is never told to update.
func BuildChannel(buildType string) (Channel, bool) {
	switch buildType {
	case "release":
		return Stable, true
	case "nightly":
		return Nightly, true
	}
	return "", false
}

const (
	repo        = "lugvitc/whats4linux"
	githubAPI   = "https://api.github.com"
	githubFiles = "https://github.com/" + repo + "/releases/download/"
	userAgent   = "Whats4Linux-Updater"
	sumsName    = "SHA256SUMS"
	sigName     = sumsName + ".sig"
	indexExt    = ".zsync"
	nightlyTag  = "nightly"

	// The release workflow titles nightly releases "Nightly Build <version>".
	nightlyTitle = "Nightly Build "

	requestTimeout   = 30 * time.Second
	maxReleaseBytes  = 2 << 20
	maxSumsBytes     = 1 << 20
	maxDownloadBytes = 512 << 20
)

var (
	// ErrNoRelease: the channel has no release yet.
	ErrNoRelease = errors.New("updater: nothing released yet")
	// ErrNoPackage: the release lacks a file for this installation.
	ErrNoPackage = errors.New("updater: the release has no package for this installation")
	// ErrChecksum: the download is not the file the release lists.
	ErrChecksum = errors.New("updater: the download does not match the release's checksum")
	// ErrSignature: the release's checksums are not signed by us.
	ErrSignature = errors.New("updater: the release is not signed correctly")
	// ErrStalled: the server stopped sending.
	ErrStalled = errors.New("updater: the server stopped answering")
)

// RateLimitError says that GitHub refuses further requests from this network
// until the given time (zero = unknown).
type RateLimitError struct{ Until time.Time }

func (e *RateLimitError) Error() string { return "updater: GitHub's request limit is reached" }

// Asset is a file of a release.
type Asset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
	Size int64  `json:"size"`
}

// Release is the newest release of a channel.
type Release struct {
	Channel   Channel
	Version   string
	Page      string // its web page
	Published time.Time

	File      Asset // the package for this installation (no name = none)
	Index     Asset // File's .zsync
	Sums      Asset
	Signature Asset
}

// Client is the Source for GitHub Releases.
type Client struct {
	Target Target
	// Dir keeps downloads. It belongs to the updater alone.
	Dir string
	// Log receives details the user does not see (nil = none).
	Log func(format string, args ...any)

	api   string
	files string // where the files of our releases are
	http  *http.Client
	key   []byte        // release signing key (nil = not signed yet)
	idle  time.Duration // longest silence of a server
	sum   string        // SHA-256 of the file Download returned last
}

// NewClient returns the client for this installation.
func NewClient(target Target, dir string, log func(string, ...any)) *Client {
	return &Client{
		Target: target, Dir: dir, Log: log,
		api: githubAPI, files: githubFiles, http: &http.Client{CheckRedirect: staySecure},
		key: releaseKey(), idle: 30 * time.Second,
	}
}

// staySecure refuses to go from HTTPS to an address anyone on the way can
// answer for.
func staySecure(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("updater: too many redirects")
	}
	if via[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
		return errors.New("updater: redirected to an insecure address")
	}
	return nil
}

func (c *Client) logf(format string, args ...any) {
	if c.Log != nil {
		c.Log(format, args...)
	}
}

// CanInstall reports whether the updater may replace this installation.
func (c *Client) CanInstall() bool { return c.Target.Method != NoMethod }

// Latest looks up the newest release of ch. GitHub sees this computer's IP
// address; the request says nothing else about the user or the app.
func (c *Client) Latest(ctx context.Context, ch Channel) (Release, error) {
	url := c.api + "/repos/" + repo + "/releases/latest"
	if ch == Nightly {
		url = c.api + "/repos/" + repo + "/releases/tags/" + nightlyTag
	}
	raw, err := c.small(ctx, url, maxReleaseBytes)
	if err != nil {
		return Release{}, err
	}
	var gh struct {
		Tag       string    `json:"tag_name"`
		Title     string    `json:"name"`
		Page      string    `json:"html_url"`
		Published time.Time `json:"published_at"`
		Assets    []Asset   `json:"assets"`
	}
	if err := json.Unmarshal(raw, &gh); err != nil {
		return Release{}, fmt.Errorf("updater: read GitHub's answer: %w", err)
	}
	rel := Release{Channel: ch, Version: strings.TrimPrefix(gh.Tag, "v"), Page: gh.Page, Published: gh.Published}
	if ch == Nightly {
		rel.Version = strings.TrimPrefix(gh.Title, nightlyTitle)
	}
	if _, ok := parseVersion(rel.Version); !ok {
		// Also the nightly release while its files are being replaced.
		return Release{}, fmt.Errorf("%w: no version in %q", ErrNoRelease, gh.Title)
	}
	file := c.Target.Method.asset()
	for _, a := range gh.Assets {
		if !strings.HasPrefix(a.URL, c.files) {
			continue
		}
		switch a.Name {
		case "":
		case file:
			rel.File = a
		case file + indexExt:
			rel.Index = a
		case sumsName:
			rel.Sums = a
		case sigName:
			rel.Signature = a
		}
	}
	return rel, nil
}

// small fetches a file of at most limit bytes.
func (c *Client) small(ctx context.Context, url string, limit int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("updater: %w", err)
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("updater: %w", err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusOK:
	case resp.StatusCode == http.StatusNotFound:
		return nil, fmt.Errorf("%w (%s)", ErrNoRelease, resp.Status)
	case resp.StatusCode == http.StatusTooManyRequests,
		resp.StatusCode == http.StatusForbidden && resp.Header.Get("X-RateLimit-Remaining") == "0":
		e := &RateLimitError{}
		if at, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil && at > 0 {
			e.Until = time.Unix(at, 0)
		}
		return nil, e
	default:
		return nil, fmt.Errorf("updater: GitHub answered %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("updater: %w", err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("updater: GitHub's answer is larger than %d bytes", limit)
	}
	return data, nil
}
