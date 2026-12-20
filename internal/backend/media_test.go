package backend

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
)

// avatarServer serves png for every request.
func avatarServer(t *testing.T, png []byte) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(png)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// noProfilePicture fails the test when the profile picture query is used:
// whatsmeow has no newsletter support there, so a channel JID must never
// reach it.
func noProfilePicture(t *testing.T) func(context.Context, types.JID, *whatsmeow.GetProfilePictureParams) (*types.ProfilePictureInfo, error) {
	return func(context.Context, types.JID, *whatsmeow.GetProfilePictureParams) (*types.ProfilePictureInfo, error) {
		t.Error("GetProfilePictureInfo called for a channel JID")
		return nil, whatsmeow.ErrProfilePictureNotSet
	}
}

// A channel's picture comes from its newsletter metadata, with the preview
// thumbnail as fallback; no metadata picture drops the cached one.
func TestRefreshAvatarChannel(t *testing.T) {
	b, fk := newPairedFake(t)
	ctx := context.Background()
	srv := avatarServer(t, testPNG(t, 3, 3))
	fk.picture = noProfilePicture(t)
	const id = "120363000000000001@newsletter"

	fk.newsletter = func(_ context.Context, j types.JID) (*types.NewsletterMetadata, error) {
		return &types.NewsletterMetadata{ID: j}, nil
	}
	if p, err := b.RefreshAvatar(ctx, id); err != nil || p != "" {
		t.Fatalf("no picture: %q %v", p, err)
	}

	fk.newsletter = func(_ context.Context, j types.JID) (*types.NewsletterMetadata, error) {
		return &types.NewsletterMetadata{ID: j, ThreadMeta: types.NewsletterThreadMetadata{
			Picture: &types.ProfilePictureInfo{URL: srv.URL}}}, nil
	}
	p, err := b.RefreshAvatar(ctx, id)
	if err != nil || p == "" {
		t.Fatalf("picture: %q %v", p, err)
	}
	if cached, _, err := b.st().Avatar(id); err != nil || cached != p {
		t.Fatalf("cached %q, fetched %q (%v)", cached, p, err)
	}

	// Without a full picture the preview thumbnail stands in.
	fk.newsletter = func(_ context.Context, j types.JID) (*types.NewsletterMetadata, error) {
		return &types.NewsletterMetadata{ID: j, ThreadMeta: types.NewsletterThreadMetadata{
			Preview: types.ProfilePictureInfo{URL: srv.URL + "/preview"}}}, nil
	}
	if p, err := b.RefreshAvatar(ctx, id); err != nil || p == "" {
		t.Fatalf("preview: %q %v", p, err)
	}

	// A failing metadata lookup is an error, not "no picture".
	fk.newsletter = func(context.Context, types.JID) (*types.NewsletterMetadata, error) {
		return nil, errors.New("iq timeout")
	}
	if _, err := b.RefreshAvatar(ctx, id); err == nil {
		t.Fatal("metadata error swallowed")
	}
}

// Newsletter metadata names a channel's picture by direct path, without a
// URL: it is downloaded from the client's media hosts, the preview's path
// standing in when the picture has none. Failures are errors that never
// show the path (it carries access tokens), and an oversized or empty
// download is refused.
func TestRefreshAvatarChannelDirectPath(t *testing.T) {
	b, fk := newPairedFake(t)
	ctx := context.Background()
	fk.picture = noProfilePicture(t)
	const (
		id      = "120363000000000003@newsletter"
		full    = "/v/t61.24694-24/full.jpg?ccb=11-4&oh=SECRET-TOKEN&oe=6800C1B1"
		preview = "/v/t61.24694-24/preview.jpg?stp=dst-jpg_s192x192&oh=SECRET-TOKEN"
	)
	meta := func(pic *types.ProfilePictureInfo, prev types.ProfilePictureInfo) {
		fk.newsletter = func(_ context.Context, j types.JID) (*types.NewsletterMetadata, error) {
			return &types.NewsletterMetadata{ID: j, ThreadMeta: types.NewsletterThreadMetadata{Picture: pic, Preview: prev}}, nil
		}
	}
	png := testPNG(t, 6, 6)
	var paths []string
	fk.downloadPath = func(_ context.Context, p string) ([]byte, error) {
		paths = append(paths, p)
		return png, nil
	}

	meta(&types.ProfilePictureInfo{ID: "1", Type: "IMAGE", DirectPath: full},
		types.ProfilePictureInfo{ID: "1", Type: "PREVIEW", DirectPath: preview})
	p, err := b.RefreshAvatar(ctx, id)
	if err != nil || p == "" {
		t.Fatalf("direct path picture: %q %v", p, err)
	}
	if got, err := os.ReadFile(p); err != nil || !bytes.Equal(got, png) {
		t.Fatalf("cached picture differs from the download (%v)", err)
	}
	if !strings.HasSuffix(p, ".png") {
		t.Fatalf("picture type not sniffed: %q", p)
	}
	if !slices.Equal(paths, []string{full}) {
		t.Fatalf("downloaded %q, want the full picture", paths)
	}

	// Only a preview (or a picture entry without a usable path).
	paths = nil
	meta(&types.ProfilePictureInfo{ID: "1", DirectPath: "no-slash"}, types.ProfilePictureInfo{ID: "1", DirectPath: preview})
	if p, err := b.RefreshAvatar(ctx, id); err != nil || p == "" || !slices.Equal(paths, []string{preview}) {
		t.Fatalf("preview path: %q %v %q", p, err, paths)
	}

	// Neither URL nor path anywhere: no picture, the cached one is dropped.
	meta(&types.ProfilePictureInfo{ID: "1"}, types.ProfilePictureInfo{})
	if p, err := b.RefreshAvatar(ctx, id); err != nil || p != "" {
		t.Fatalf("no picture: %q %v", p, err)
	}
	if _, _, err := b.st().Avatar(id); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("cached picture kept: %v", err)
	}

	// A failed download is an error whose text does not show the path.
	meta(&types.ProfilePictureInfo{DirectPath: full}, types.ProfilePictureInfo{})
	fk.downloadPath = func(context.Context, string) ([]byte, error) {
		return nil, fmt.Errorf("failed to download media from last host: %w",
			&url.Error{Op: "Get", URL: "https://mmg.whatsapp.net" + full, Err: errors.New("connection reset")})
	}
	_, err = b.RefreshAvatar(ctx, id)
	if err == nil || !strings.Contains(err.Error(), "connection reset") {
		t.Fatalf("download error: %v", err)
	}
	if strings.Contains(err.Error(), "SECRET-TOKEN") || strings.Contains(err.Error(), "whatsapp.net") {
		t.Fatalf("download error shows the URL: %v", err)
	}
	// Not connected stays recognisable (the avatar worker retries it after Connected).
	fk.downloadPath = func(context.Context, string) ([]byte, error) {
		return nil, fmt.Errorf("failed to refresh media connections: %w", whatsmeow.ErrNotConnected)
	}
	if _, err := b.RefreshAvatar(ctx, id); !errors.Is(err, whatsmeow.ErrNotConnected) {
		t.Fatalf("offline error: %v", err)
	}
	for name, data := range map[string][]byte{"empty": nil, "oversized": make([]byte, maxAvatarBytes+1)} {
		fk.downloadPath = func(context.Context, string) ([]byte, error) { return data, nil }
		if p, err := b.RefreshAvatar(ctx, id); err == nil || p != "" {
			t.Fatalf("%s download accepted: %q", name, p)
		}
	}
	// Exactly the limit is accepted.
	fk.downloadPath = func(context.Context, string) ([]byte, error) { return make([]byte, maxAvatarBytes), nil }
	if p, err := b.RefreshAvatar(ctx, id); err != nil || p == "" {
		t.Fatalf("picture of the maximum size: %q %v", p, err)
	}
	// The download is bounded by avatarTimeout and ends with the caller.
	fk.downloadPath = func(ctx context.Context, _ string) ([]byte, error) {
		if dl, ok := ctx.Deadline(); !ok || time.Until(dl) > avatarTimeout {
			t.Errorf("download deadline %v (set %v), want at most %v ahead", dl, ok, avatarTimeout)
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	cctx, cancel := context.WithCancel(ctx)
	time.AfterFunc(20*time.Millisecond, cancel)
	if _, err := b.RefreshAvatar(cctx, id); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled download: %v", err)
	}
}

// fetchPicture refuses a picture it cannot download, with or without a client.
func TestFetchPictureUnusable(t *testing.T) {
	_, fk := newPairedFake(t)
	fk.downloadPath = func(context.Context, string) ([]byte, error) {
		t.Error("download attempted")
		return nil, nil
	}
	ctx := context.Background()
	for _, pic := range []types.ProfilePictureInfo{{}, {DirectPath: "relative/path"}, {ID: "1", Type: "IMAGE"}} {
		if pictureDownloadable(&pic) {
			t.Errorf("%+v downloadable", pic)
		}
		if _, _, err := fetchPicture(ctx, fk, &pic); err == nil {
			t.Errorf("%+v fetched", pic)
		}
	}
	if pictureDownloadable(nil) {
		t.Error("nil picture downloadable")
	}
	if _, _, err := fetchPicture(ctx, nil, &types.ProfilePictureInfo{DirectPath: "/p"}); err == nil {
		t.Error("direct path fetched without a client")
	}
	if newsletterPicture(nil) != nil {
		t.Error("picture of nil metadata")
	}
	if err := errors.New("plain"); withoutURL(err) != err {
		t.Error("an error without a URL changed")
	}
}

// The avatar worker announces a channel picture, and a channel without one
// is not written off for the session: a picture appearing later is fetched.
// Until avatarBackoff has passed it is not asked again, however often its
// rows are bound: every ask is a metadata query.
func TestChannelAvatarWorkerRetries(t *testing.T) {
	b, fk := newPairedFake(t)
	ctx := context.Background()
	srv := avatarServer(t, testPNG(t, 2, 2))
	fk.picture = noProfilePicture(t)
	const id = "120363000000000002@newsletter"
	now := t0
	b.now = func() time.Time { return now }

	fk.newsletter = func(_ context.Context, j types.JID) (*types.NewsletterMetadata, error) {
		return &types.NewsletterMetadata{ID: j}, nil
	}
	for range 5 { // five binds of the channel's row
		if p, err := b.AvatarPath(ctx, id); err != nil || p != "" {
			t.Fatalf("no picture: %q %v", p, err)
		}
		waitTasks(b)
	}
	if n := fk.count("GetNewsletterInfo"); n != 1 {
		t.Fatalf("%d metadata queries for five binds of a channel without a picture, want 1", n)
	}
	b.avatarMu.Lock()
	none := b.avatarNone[id]
	b.avatarMu.Unlock()
	if none {
		t.Fatal("a channel without a picture was cached as none")
	}

	fk.newsletter = func(_ context.Context, j types.JID) (*types.NewsletterMetadata, error) {
		return &types.NewsletterMetadata{ID: j, ThreadMeta: types.NewsletterThreadMetadata{
			Picture: &types.ProfilePictureInfo{URL: srv.URL}}}, nil
	}
	// Just before the backoff ends: still not asked.
	now = now.Add(avatarBackoff - time.Second)
	if _, err := b.AvatarPath(ctx, id); err != nil {
		t.Fatal(err)
	}
	waitTasks(b)
	if n := fk.count("GetNewsletterInfo"); n != 1 {
		t.Fatalf("asked again within the backoff: %d queries", n)
	}
	now = now.Add(2 * time.Second)
	if _, err := b.AvatarPath(ctx, id); err != nil {
		t.Fatal(err)
	}
	waitTasks(b)
	if n := fk.count("GetNewsletterInfo"); n != 2 {
		t.Fatalf("not asked again after the backoff: %d queries", n)
	}
	if p, err := b.AvatarPath(ctx, id); err != nil || p == "" {
		t.Fatalf("late picture %q %v", p, err)
	}
	select {
	case ev := <-b.Events():
		if ev.Type != model.EventPictureUpdate || ev.JID != id {
			t.Fatalf("event %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("picture not announced")
	}
}
