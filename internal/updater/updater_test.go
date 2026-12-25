package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
		{"2026.12.24", "2026.12.25", -1},
		{"development build", "1.0.0", -1},
		{"0.0.0", "1.0.0", -1},
		{"0.0.123", "1.0.0", -1},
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
				},
			})
		case "/asset.AppImage":
			_, _ = w.Write(payload)
		case "/SHA256SUMS":
			fmt.Fprintf(w, "%s  Whats4Linux-Linux-x86_64.AppImage\n", validSum)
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
		Repo:       "org/app",
		APIBase:    srv.URL,
		HTTPClient: srv.Client(),
		GOOS:       "linux",
		GOARCH:     "amd64",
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

	badRel := res.Latest
	badRel.ChecksumsURL = srv.URL + "/SHA256SUMS-bad"
	if _, err := c.DownloadAndVerify(context.Background(), badRel, filepath.Join(dir, "bad"), nil); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("expected ErrChecksumMismatch, got %v", err)
	}

	missingRel := res.Latest
	missingRel.ChecksumsURL = srv.URL + "/SHA256SUMS-missing"
	if _, err := c.DownloadAndVerify(context.Background(), missingRel, filepath.Join(dir, "missing"), nil); !errors.Is(err, ErrChecksumMissing) {
		t.Fatalf("expected ErrChecksumMissing, got %v", err)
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
