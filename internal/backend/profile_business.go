package backend

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
)

var _ model.SelfProfileService = (*Backend)(nil)

// waBizClient is the part of the session client the business profile
// service uses. It is asserted on waClient (bizClient) so client.go stays
// untouched: the production waAdapter embeds *whatsmeow.Client and test
// fakes wrap *fakeWA to add it.
type waBizClient interface {
	sendBizIQ(ctx context.Context, query whatsmeow.DangerousInfoQuery) (*waBinary.Node, error)
}

var _ waBizClient = waAdapter{}

func (a waAdapter) sendBizIQ(ctx context.Context, query whatsmeow.DangerousInfoQuery) (*waBinary.Node, error) {
	return a.DangerousInternals().SendIQ(ctx, query)
}

func bizClient(c waClient) (waBizClient, error) {
	if bc, ok := c.(waBizClient); ok {
		return bc, nil
	}
	return nil, fmt.Errorf("%w: client cannot manage the business profile", model.ErrUnsupported)
}

// bizError maps business profile query failures without surfacing raw
// stanza bodies. Context cancellation and offline transport states stay
// distinguishable for the UI.
func bizError(err error, fallback string) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return markOffline(err)
	case errors.Is(err, whatsmeow.ErrIQForbidden), errors.Is(err, whatsmeow.ErrIQNotAllowed):
		return model.ErrNotAllowed
	case errors.Is(err, whatsmeow.ErrIQNotFound), errors.Is(err, whatsmeow.ErrIQNotAcceptable):
		return model.ErrNotFound
	case errors.Is(err, whatsmeow.ErrIQBadRequest):
		return model.ErrInvalid
	}
	if errors.Is(markOffline(err), model.ErrOffline) {
		return markOffline(err)
	}
	return errors.New(fallback)
}

// GetMyBusinessProfile reads the logged-in account's own business profile.
func (b *Backend) GetMyBusinessProfile(ctx context.Context) (model.BusinessProfile, error) {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return model.BusinessProfile{}, opErr
	}
	defer done()
	client, err := b.loggedIn()
	if err != nil {
		return model.BusinessProfile{}, err
	}
	bc, err := bizClient(client)
	if err != nil {
		return model.BusinessProfile{}, err
	}
	self := b.self().PN
	if self.IsEmpty() {
		return model.BusinessProfile{}, ErrNotReady
	}
	resp, err := bc.sendBizIQ(ctx, whatsmeow.DangerousInfoQuery{
		Namespace: "w:biz",
		Type:      whatsmeow.DangerousInfoQueryType("get"),
		To:        types.ServerJID,
		Content: []waBinary.Node{{
			Tag:   "business_profile",
			Attrs: waBinary.Attrs{"v": "244"},
			Content: []waBinary.Node{{
				Tag:   "profile",
				Attrs: waBinary.Attrs{"jid": self},
			}},
		}},
	})
	if err != nil {
		return model.BusinessProfile{}, bizError(err, "business profile request failed")
	}
	return parseBusinessProfile(resp)
}

func parseBusinessProfile(resp *waBinary.Node) (model.BusinessProfile, error) {
	if resp == nil {
		return model.BusinessProfile{}, fmt.Errorf("%w: missing business profile response", model.ErrInvalid)
	}
	node, ok := resp.GetOptionalChildByTag("business_profile")
	if !ok {
		return model.BusinessProfile{}, fmt.Errorf("%w: missing business_profile in response", model.ErrInvalid)
	}
	profile := node.GetChildByTag("profile")
	jid, ok := profile.AttrGetter().GetJID("jid", true)
	if !ok {
		return model.BusinessProfile{}, fmt.Errorf("%w: missing jid in business profile", model.ErrInvalid)
	}
	out := model.BusinessProfile{JID: jid.String()}
	if body, ok := profile.GetChildByTag("address").Content.([]byte); ok {
		out.Address = validUTF8(string(body))
	}
	if body, ok := profile.GetChildByTag("email").Content.([]byte); ok {
		out.Email = validUTF8(string(body))
	}
	if body, ok := profile.GetChildByTag("description").Content.([]byte); ok {
		out.Description = validUTF8(string(body))
	}
	websites := profile.GetChildrenByTag("website")
	if len(websites) > 0 {
		out.Websites = make([]string, 0, len(websites))
		for _, website := range websites {
			body, _ := website.Content.([]byte)
			out.Websites = append(out.Websites, validUTF8(string(body)))
		}
	}
	cover := profile.GetChildByTag("cover_photo")
	out.CoverPhotoID = validUTF8(cover.AttrGetter().OptionalString("id"))
	out.CoverPhotoDirectPath = validUTF8(cover.AttrGetter().OptionalString("direct_path"))
	hours := profile.GetChildByTag("business_hours")
	out.BusinessHoursTimeZone = validUTF8(hours.AttrGetter().OptionalString("timezone"))
	configs := hours.GetChildrenByTag("business_hours_config")
	if len(configs) > 0 {
		out.BusinessHours = make([]model.BusinessHoursConfig, 0, len(configs))
		for _, config := range configs {
			ag := config.AttrGetter()
			out.BusinessHours = append(out.BusinessHours, model.BusinessHoursConfig{
				DayOfWeek: validUTF8(ag.OptionalString("day_of_week")),
				Mode:      validUTF8(ag.OptionalString("mode")),
				OpenTime:  validUTF8(ag.OptionalString("open_time")),
				CloseTime: validUTF8(ag.OptionalString("close_time")),
			})
		}
	}
	categoryParent := profile.GetChildByTag("categories")
	categories := categoryParent.GetChildrenByTag("category")
	if len(categories) > 0 {
		out.Categories = make([]model.BusinessCategory, 0, len(categories))
		for _, category := range categories {
			name, _ := category.Content.([]byte)
			out.Categories = append(out.Categories, model.BusinessCategory{
				ID:   validUTF8(category.AttrGetter().OptionalString("id")),
				Name: validUTF8(string(name)),
			})
		}
	}
	return out, nil
}

func buildBusinessProfileDelta(update model.BusinessProfileUpdate) (waBinary.Node, error) {
	if err := update.Validate(); err != nil {
		return waBinary.Node{}, err
	}
	children := make([]waBinary.Node, 0, 6)
	if update.Address != nil {
		children = append(children, waBinary.Node{Tag: "address", Content: []byte(*update.Address)})
	}
	if update.Email != nil {
		children = append(children, waBinary.Node{Tag: "email", Content: []byte(*update.Email)})
	}
	if update.Description != nil {
		children = append(children, waBinary.Node{Tag: "description", Content: []byte(*update.Description)})
	}
	if update.Websites != nil {
		if len(*update.Websites) == 0 {
			children = append(children, waBinary.Node{Tag: "website", Content: []byte{}})
		}
		for _, website := range *update.Websites {
			children = append(children, waBinary.Node{Tag: "website", Content: []byte(website)})
		}
	}
	if update.Categories != nil {
		cats := make([]waBinary.Node, 0, len(*update.Categories))
		for _, c := range *update.Categories {
			name := strings.TrimSpace(c.Name)
			if name == "" {
				continue
			}
			attrs := waBinary.Attrs{}
			if id := strings.TrimSpace(c.ID); id != "" {
				attrs["id"] = id
			}
			cats = append(cats, waBinary.Node{Tag: "category", Attrs: attrs, Content: []byte(name)})
		}
		children = append(children, waBinary.Node{Tag: "categories", Content: cats})
	}
	if update.Hours != nil {
		children = append(children, buildBusinessHoursNode(*update.Hours))
	}
	return waBinary.Node{
		Tag: "business_profile",
		Attrs: waBinary.Attrs{
			"v":             "3",
			"mutation_type": "delta",
		},
		Content: children,
	}, nil
}

func buildBusinessHoursNode(update model.BusinessHoursUpdate) waBinary.Node {
	configs := make([]waBinary.Node, 0, len(update.Days))
	for _, day := range update.Days {
		attrs := waBinary.Attrs{"day_of_week": day.DayOfWeek, "mode": day.Mode}
		if day.Mode == "specific_hours" {
			attrs["open_time"] = strconv.Itoa(day.OpenTime)
			attrs["close_time"] = strconv.Itoa(day.CloseTime)
		}
		configs = append(configs, waBinary.Node{Tag: "business_hours_config", Attrs: attrs})
	}
	return waBinary.Node{
		Tag:     "business_hours",
		Attrs:   waBinary.Attrs{"timezone": strings.TrimSpace(update.TimeZone)},
		Content: configs,
	}
}

// UpdateBusinessProfile applies a delta to the logged-in account's business
// profile.
func (b *Backend) UpdateBusinessProfile(ctx context.Context, update model.BusinessProfileUpdate) error {
	node, err := buildBusinessProfileDelta(update)
	if err != nil {
		return err
	}
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return opErr
	}
	defer done()
	client, err := b.loggedIn()
	if err != nil {
		return err
	}
	bc, err := bizClient(client)
	if err != nil {
		return err
	}
	if _, err := bc.sendBizIQ(ctx, whatsmeow.DangerousInfoQuery{
		Namespace: "w:biz",
		Type:      whatsmeow.DangerousInfoQueryType("set"),
		To:        types.ServerJID,
		Content:   []waBinary.Node{node},
	}); err != nil {
		return bizError(err, "update business profile failed")
	}
	return nil
}

// CoverPhotoPath returns a local cached path for a business cover photo.
// Best effort: if WhatsApp provided a direct_path, try downloading via the
// normal media endpoint (works when the object is unencrypted/accessible
// without media keys). If the photo cannot be downloaded safely, returns "".
// The fake backend returns a local fixture path.
func (b *Backend) CoverPhotoPath(ctx context.Context, coverPhotoID, directPath string) (string, error) {
	coverPhotoID = strings.TrimSpace(coverPhotoID)
	directPath = strings.TrimSpace(directPath)
	if coverPhotoID == "" || directPath == "" {
		return "", nil
	}
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return "", opErr
	}
	defer done()
	st := b.st()
	if st == nil {
		return "", nil
	}
	cacheDir := st.CacheDir()
	if cacheDir == "" {
		return "", nil
	}
	dir := filepath.Join(cacheDir, "business")
	name := "cover-" + sanitizeCoverID(coverPhotoID) + ".jpg"
	path := filepath.Join(dir, name)
	if fi, err := os.Stat(path); err == nil && fi.Size() > 0 {
		return path, nil
	}
	client, err := b.loggedIn()
	if err != nil {
		return "", nil
	}
	data, err := client.DownloadMediaWithPath(ctx, directPath, nil, nil, nil, whatsmeow.MediaImage, "image", true)
	if err != nil || len(data) == 0 {
		if err != nil {
			b.log.Debugf("cover photo download %s: %v", coverPhotoID, err)
		}
		return "", nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", err
	}
	return path, nil
}

func sanitizeCoverID(id string) string {
	var b strings.Builder
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "._")
	if out == "" {
		return "unknown"
	}
	return out
}
