package updater

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		cur, latest string
		want        int
	}{
		{"1.0.0", "1.0.0", 0},
		{"v1.0.0", "1.0.0", 0},
		{"1.0.0", "1.0.1", -1},
		{"1.0.2", "1.0.1", 1},
		{"1.2.0", "1.10.0", -1},
		{"1.2.3-rc.1", "1.2.3", -1},
		{"1.2.3", "1.2.3-rc.1", 1},
		{"1.2.3-rc.1", "1.2.3-rc.2", -1},
		{"1.0.0-rc.2", "1.0.0-rc.10", -1},
		{"1.0.0-rc.10", "1.0.0-rc.2", 1},
		{"1.0.0-alpha.1", "1.0.0-beta", -1},
		{"2026.12.24", "2026.12.25", -1},
		{"development build", "1.0.0", -1},
		{"0.0.0", "1.0.0", -1},
		{"0.0.1", "0.0.2", -1},
		{"0.0.2", "0.0.1", 1},
		{"(devel)", "1.0.0", -1},
	}
	for _, tc := range cases {
		if got := CompareVersions(tc.cur, tc.latest); got != tc.want {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", tc.cur, tc.latest, got, tc.want)
		}
	}
}

func TestSelectAsset(t *testing.T) {
	assets := []Asset{
		{Name: "Whats4Linux-Setup-x64.exe", URL: "https://example.com/setup.exe"},
		{Name: "Whats4Linux-Windows-x64.zip", URL: "https://example.com/win.zip"},
		{Name: "Whats4Linux-Linux-x86_64.AppImage", URL: "https://example.com/linux.AppImage"},
		{Name: "Whats4Linux-macOS-arm64.zip", URL: "https://example.com/mac.zip"},
	}

	got, ok := SelectAsset(assets, "windows", "amd64", true)
	if !ok || got.Name != "Whats4Linux-Setup-x64.exe" {
		t.Fatalf("windows installed = (%+v, %v), want Setup exe", got, ok)
	}
	got, ok = SelectAsset(assets, "windows", "amd64", false)
	if !ok || got.Name != "Whats4Linux-Windows-x64.zip" {
		t.Fatalf("windows portable = (%+v, %v), want Windows zip", got, ok)
	}
	got, ok = SelectAsset(assets, "linux", "amd64", false)
	if !ok || got.Name != "Whats4Linux-Linux-x86_64.AppImage" {
		t.Fatalf("linux = (%+v, %v), want AppImage", got, ok)
	}
	got, ok = SelectAsset(assets, "darwin", "arm64", false)
	if !ok || got.Name != "Whats4Linux-macOS-arm64.zip" {
		t.Fatalf("darwin = (%+v, %v), want macOS zip", got, ok)
	}
	if _, ok := SelectAsset(assets, "freebsd", "amd64", false); ok {
		t.Fatal("expected unsupported platform to return false")
	}
}

func TestParseSHA256Sums(t *testing.T) {
	sum := strings.Repeat("a", 64)
	input := fmt.Sprintf("# comment\n%s  Whats4Linux-Setup-x64.exe\n%s *Whats4Linux-Linux-x86_64.AppImage\nbadline\n", sum, strings.ToUpper(sum))
	got := ParseSHA256Sums(strings.NewReader(input))
	if got["Whats4Linux-Setup-x64.exe"] != sum {
		t.Fatalf("exe sum = %q, want %q", got["Whats4Linux-Setup-x64.exe"], sum)
	}
	if got["Whats4Linux-Linux-x86_64.AppImage"] != sum {
		t.Fatalf("appimage sum = %q, want %q", got["Whats4Linux-Linux-x86_64.AppImage"], sum)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(got))
	}
}

func TestCheckAndDownloadVerify(t *testing.T) {
	payload := []byte("fake-whats4linux-binary-payload")
	sumBytes := sha256.Sum256(payload)
	validSum := hex.EncodeToString(sumBytes[:])
	manifest := []byte(fmt.Sprintf("%s  Whats4Linux-Linux-x86_64.AppImage\n", validSum))

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	validSig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, manifest))

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/org/app/releases/latest":
			_ = json.NewEncoder(w).Encode(githubRelease{
				TagName: "v1.2.0",
				Name:    "Whats4Linux v1.2.0",
				HTMLURL: srv.URL + "/release",
				Assets: []Asset{
					{Name: "Whats4Linux-Linux-x86_64.AppImage", URL: srv.URL + "/asset.AppImage", Size: int64(len(payload))},
					{Name: "SHA256SUMS", URL: srv.URL + "/SHA256SUMS"},
					{Name: "SHA256SUMS.sig", URL: srv.URL + "/SHA256SUMS.sig"},
				},
			})
		case "/asset.AppImage":
			_, _ = w.Write(payload)
		case "/SHA256SUMS":
			_, _ = w.Write(manifest)
		case "/SHA256SUMS.sig":
			_, _ = w.Write([]byte(validSig))
		case "/SHA256SUMS.sig-bad":
			_, _ = w.Write([]byte(base64.StdEncoding.EncodeToString(make([]byte, ed25519.SignatureSize))))
		case "/SHA256SUMS-bad":
			fmt.Fprintf(w, "%s  Whats4Linux-Linux-x86_64.AppImage\n", strings.Repeat("0", 64))
		case "/SHA256SUMS-missing":
			fmt.Fprintf(w, "%s  OtherFile.bin\n", validSum)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := &Client{
		Repo:             "org/app",
		APIBase:          srv.URL,
		HTTPClient:       srv.Client(),
		TrustedPublicKey: pub,
		GOOS:             "linux",
		GOARCH:           "amd64",
	}

	res, err := c.Check(context.Background(), "1.1.0", ChannelStable)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !res.Available || res.Latest.Version != "1.2.0" || res.Latest.AssetName != "Whats4Linux-Linux-x86_64.AppImage" {
		t.Fatalf("unexpected check result: %+v", res)
	}

	dir := t.TempDir()
	var sawProgress bool
	dest, err := c.DownloadAndVerify(context.Background(), res.Latest, dir, func(done, total int64) {
		if done > 0 && total == int64(len(payload)) {
			sawProgress = true
		}
	})
	if err != nil {
		t.Fatalf("DownloadAndVerify: %v", err)
	}
	if !sawProgress {
		t.Fatal("expected progress callback to fire")
	}
	if got, err := os.ReadFile(dest); err != nil || string(got) != string(payload) {
		t.Fatalf("downloaded file mismatch: %v", err)
	}

	// Missing signature must fail closed when TrustedPublicKey is set.
	noSig := res.Latest
	noSig.SignatureURL = ""
	if _, err := c.DownloadAndVerify(context.Background(), noSig, filepath.Join(dir, "nosig"), nil); !errors.Is(err, ErrSignatureMissing) {
		t.Fatalf("expected ErrSignatureMissing, got %v", err)
	}

	// Invalid signature must fail closed.
	badSig := res.Latest
	badSig.SignatureURL = srv.URL + "/SHA256SUMS.sig-bad"
	if _, err := c.DownloadAndVerify(context.Background(), badSig, filepath.Join(dir, "badsig"), nil); !errors.Is(err, ErrSignatureInvalid) {
		t.Fatalf("expected ErrSignatureInvalid, got %v", err)
	}

	// Checksum mismatch (without signature key) must fail closed.
	unsigned := *c
	unsigned.TrustedPublicKey = nil
	badRel := res.Latest
	badRel.ChecksumsURL = srv.URL + "/SHA256SUMS-bad"
	if _, err := unsigned.DownloadAndVerify(context.Background(), badRel, filepath.Join(dir, "bad"), nil); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("expected ErrChecksumMismatch, got %v", err)
	}

	missingRel := res.Latest
	missingRel.ChecksumsURL = srv.URL + "/SHA256SUMS-missing"
	if _, err := unsigned.DownloadAndVerify(context.Background(), missingRel, filepath.Join(dir, "missing"), nil); !errors.Is(err, ErrChecksumMissing) {
		t.Fatalf("expected ErrChecksumMissing, got %v", err)
	}
}

func TestChannelMigrationAndSameDayNightly(t *testing.T) {
	published := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/org/app/releases/latest":
			_ = json.NewEncoder(w).Encode(githubRelease{TagName: "v1.3.0", Name: "Stable 1.3.0"})
		case "/repos/org/app/releases/tags/nightly":
			_ = json.NewEncoder(w).Encode(githubRelease{TagName: "nightly", Name: "Nightly Build 2026.12.25+42", PublishedAt: published, Prerelease: true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := &Client{Repo: "org/app", APIBase: srv.URL, HTTPClient: srv.Client(), GOOS: "linux", GOARCH: "amd64"}

	// Nightly -> Stable migration must be allowed even though 2026.12.25 > 1.3.0.
	mig, err := c.CheckChannel(context.Background(), "2026.12.25", ChannelNightly, ChannelStable)
	if err != nil {
		t.Fatalf("CheckChannel migration: %v", err)
	}
	if !mig.Available || !mig.ChannelMigration || mig.Latest.Version != "1.3.0" {
		t.Fatalf("expected migration to Stable 1.3.0, got %+v", mig)
	}

	// The rolling release keeps its publication time when its assets change.
	sameDay, err := c.CheckChannel(context.Background(), "2026.12.25+41", ChannelNightly, ChannelNightly)
	if err != nil {
		t.Fatalf("CheckChannel nightly: %v", err)
	}
	if !sameDay.Available || sameDay.Latest.BuildID != "2026.12.25+42" {
		t.Fatalf("expected newer same-day Nightly to be available: %+v", sameDay)
	}
	sameBuild, err := c.CheckChannel(context.Background(), sameDay.Latest.BuildID, ChannelNightly, ChannelNightly)
	if err != nil {
		t.Fatalf("CheckChannel same nightly: %v", err)
	}
	if sameBuild.Available {
		t.Fatalf("expected identical Nightly BuildID to be up to date: %+v", sameBuild)
	}
	legacyBuild, err := c.CheckChannel(context.Background(), "2026.12.25", ChannelNightly, ChannelNightly)
	if err != nil || !legacyBuild.Available {
		t.Fatalf("expected one update for older nightly without build ID: %+v, %v", legacyBuild, err)
	}
}

func TestDownloadIdleTimeout(t *testing.T) {
	payload := []byte("partial")
	sum := sha256.Sum256(payload)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sums":
			fmt.Fprintf(w, "%s  app.AppImage\n", hex.EncodeToString(sum[:]))
		case "/asset":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(payload[:3])
			w.(http.Flusher).Flush()
			time.Sleep(500 * time.Millisecond)
		}
	}))
	defer srv.Close()

	c := &Client{
		Repo:        "org/app",
		APIBase:     srv.URL,
		HTTPClient:  srv.Client(),
		IdleTimeout: 100 * time.Millisecond,
	}
	rel := Release{
		AssetName:    "app.AppImage",
		AssetURL:     srv.URL + "/asset",
		ChecksumsURL: srv.URL + "/sums",
	}
	if _, err := c.DownloadAndVerify(context.Background(), rel, t.TempDir(), nil); !errors.Is(err, ErrDownloadStalled) {
		t.Fatalf("expected ErrDownloadStalled, got %v", err)
	}
}

func TestManagerInvalidatesOnChannelSwitch(t *testing.T) {
	var mu sync.Mutex
	block := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/org/app/releases/tags/nightly" {
			<-block
			_ = json.NewEncoder(w).Encode(githubRelease{TagName: "nightly", PublishedAt: time.Now().UTC()})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	c := &Client{Repo: "org/app", APIBase: srv.URL, HTTPClient: srv.Client(), GOOS: "linux", GOARCH: "amd64"}
	mgr := NewManager(c, ChannelNightly)

	called := false
	mgr.CheckAsync(context.Background(), "1.0.0", ChannelNightly, func(Snapshot, CheckResult, error) {
		mu.Lock()
		called = true
		mu.Unlock()
	})
	mgr.SetChannel(ChannelStable)
	close(block)
	time.Sleep(100 * time.Millisecond)

	mu.Lock()
	wasCalled := called
	mu.Unlock()
	if wasCalled {
		t.Fatal("stale Nightly check callback should have been discarded after SetChannel")
	}
	snap := mgr.Snapshot()
	if snap.Channel != ChannelStable || snap.Latest != nil || snap.State != StateIdle {
		t.Fatalf("expected clean Idle Stable snapshot, got %+v", snap)
	}
	// InstalledChannel must remain Nightly across SetChannel so migration works.
	if mgr.InstalledChannel() != ChannelNightly {
		t.Fatalf("expected InstalledChannel Nightly, got %s", mgr.InstalledChannel())
	}
}

func TestManagerDownloadInvalidationAndFinishApply(t *testing.T) {
	payload := []byte("data")
	sum := sha256.Sum256(payload)
	block := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/org/app/releases/latest":
			_ = json.NewEncoder(w).Encode(githubRelease{
				TagName: "v2.0.0",
				Assets: []Asset{
					{Name: "Whats4Linux-Linux-x86_64.AppImage", URL: "http://" + r.Host + "/asset", Size: int64(len(payload))},
					{Name: "SHA256SUMS", URL: "http://" + r.Host + "/sums"},
				},
			})
		case "/sums":
			fmt.Fprintf(w, "%s  Whats4Linux-Linux-x86_64.AppImage\n", hex.EncodeToString(sum[:]))
		case "/asset":
			<-block
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := &Client{Repo: "org/app", APIBase: srv.URL, HTTPClient: srv.Client(), GOOS: "linux", GOARCH: "amd64"}
	mgr := NewManager(c, ChannelStable)

	done := make(chan struct{})
	mgr.CheckAsync(context.Background(), "1.0.0", ChannelStable, func(Snapshot, CheckResult, error) { close(done) })
	<-done

	var dlCalled bool
	var mu sync.Mutex
	mgr.DownloadAsync(context.Background(), t.TempDir(), nil, func(Snapshot, string, error) {
		mu.Lock()
		dlCalled = true
		mu.Unlock()
	})
	mgr.SetChannel(ChannelNightly)
	close(block)
	time.Sleep(100 * time.Millisecond)

	mu.Lock()
	wasCalled := dlCalled
	mu.Unlock()
	if wasCalled {
		t.Fatal("stale DownloadAsync callback should have been discarded after SetChannel")
	}

	// FinishApply transitions cleanly out of StateApplying.
	mgr.FinishApply(errors.New("boom"))
	if snap := mgr.Snapshot(); snap.State != StateFailed || snap.Err == nil {
		t.Fatalf("expected StateFailed after FinishApply(err), got %+v", snap)
	}
	mgr.FinishApply(nil)
	if snap := mgr.Snapshot(); snap.State != StateIdle || snap.Err != nil {
		t.Fatalf("expected StateIdle after FinishApply(nil), got %+v", snap)
	}
}

func TestDownloadTooLarge(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sums":
			fmt.Fprintf(w, "%s  app.AppImage\n", strings.Repeat("a", 64))
		case "/asset":
			w.Header().Set("Content-Length", fmt.Sprintf("%d", maxDownloadBytes+1))
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()

	c := &Client{Repo: "org/app", APIBase: srv.URL, HTTPClient: srv.Client()}
	rel := Release{
		AssetName:    "app.AppImage",
		AssetURL:     srv.URL + "/asset",
		AssetSize:    maxDownloadBytes + 1,
		ChecksumsURL: srv.URL + "/sums",
	}
	if _, err := c.DownloadAndVerify(context.Background(), rel, t.TempDir(), nil); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("expected ErrTooLarge, got %v", err)
	}
}

func TestCheckNoStableRelease(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()

	c := &Client{
		Repo:       "org/app",
		APIBase:    srv.URL,
		HTTPClient: srv.Client(),
		GOOS:       "windows",
		GOARCH:     "amd64",
	}
	if _, err := c.Check(context.Background(), "0.0.0", ChannelStable); !errors.Is(err, ErrNoStableRelease) {
		t.Fatalf("expected ErrNoStableRelease, got %v", err)
	}
}
