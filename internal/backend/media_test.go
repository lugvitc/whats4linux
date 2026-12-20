package backend

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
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
