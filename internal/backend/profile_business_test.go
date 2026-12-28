package backend

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
)

type bizFake struct {
	*fakeWA
	queries []whatsmeow.DangerousInfoQuery
	result  *waBinary.Node
	err     error
}

func (f *bizFake) sendBizIQ(_ context.Context, q whatsmeow.DangerousInfoQuery) (*waBinary.Node, error) {
	f.queries = append(f.queries, q)
	return f.result, f.err
}

func bizFixture(t *testing.T) (*Backend, *bizFake) {
	t.Helper()
	b, f := newPairedFake(t)
	c := &bizFake{fakeWA: f}
	setClient(b, c)
	return b, c
}

func bizResponse(profileChildren ...waBinary.Node) *waBinary.Node {
	return bizResponseWithAttrs(waBinary.Attrs{"jid": jid("777@s.whatsapp.net")}, profileChildren...)
}

func contentNodes(t *testing.T, v any) []waBinary.Node {
	t.Helper()
	ns, ok := v.([]waBinary.Node)
	if !ok {
		t.Fatalf("content = %T, want []waBinary.Node", v)
	}
	return ns
}

func bizResponseWithAttrs(profileAttrs waBinary.Attrs, profileChildren ...waBinary.Node) *waBinary.Node {
	return &waBinary.Node{
		Tag:   "iq",
		Attrs: waBinary.Attrs{"type": "result"},
		Content: []waBinary.Node{{
			Tag: "business_profile",
			Content: []waBinary.Node{{
				Tag:     "profile",
				Attrs:   profileAttrs,
				Content: profileChildren,
			}},
		}},
	}
}

func TestGetMyBusinessProfile(t *testing.T) {
	b, f := bizFixture(t)
	f.result = bizResponse(
		waBinary.Node{Tag: "address", Content: []byte("14 Linking Road")},
		waBinary.Node{Tag: "email", Content: []byte("hello@example.com")},
		waBinary.Node{Tag: "description", Content: []byte("Coffee & ceramics")},
		waBinary.Node{Tag: "website", Content: []byte("https://a.example")},
		waBinary.Node{Tag: "website", Content: []byte("https://b.example")},
		waBinary.Node{Tag: "cover_photo", Attrs: waBinary.Attrs{"id": "cover-9"}},
		waBinary.Node{Tag: "business_hours", Attrs: waBinary.Attrs{"timezone": "Asia/Kolkata"}, Content: []waBinary.Node{
			{Tag: "business_hours_config", Attrs: waBinary.Attrs{
				"day_of_week": "mon", "mode": "specific_hours", "open_time": "540", "close_time": "1260",
			}},
			{Tag: "business_hours_config", Attrs: waBinary.Attrs{"day_of_week": "sun", "mode": "appointment_only"}},
		}},
		waBinary.Node{Tag: "categories", Content: []waBinary.Node{
			{Tag: "category", Attrs: waBinary.Attrs{"id": "1"}, Content: []byte("Coffee shop")},
			{Tag: "category", Attrs: waBinary.Attrs{"id": "2"}, Content: []byte("Home goods store")},
		}},
	)
	got, err := b.GetMyBusinessProfile(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := model.BusinessProfile{
		JID:          "777@s.whatsapp.net",
		Address:      "14 Linking Road",
		Email:        "hello@example.com",
		Description:  "Coffee & ceramics",
		Websites:     []string{"https://a.example", "https://b.example"},
		CoverPhotoID: "cover-9",
		Categories: []model.BusinessCategory{
			{ID: "1", Name: "Coffee shop"},
			{ID: "2", Name: "Home goods store"},
		},
		BusinessHoursTimeZone: "Asia/Kolkata",
		BusinessHours: []model.BusinessHoursConfig{
			{DayOfWeek: "mon", Mode: "specific_hours", OpenTime: "540", CloseTime: "1260"},
			{DayOfWeek: "sun", Mode: "appointment_only"},
		},
	}
	if !slices.Equal(got.Websites, want.Websites) || !slices.Equal(got.Categories, want.Categories) ||
		!slices.Equal(got.BusinessHours, want.BusinessHours) || got.JID != want.JID ||
		got.Address != want.Address || got.Email != want.Email || got.Description != want.Description ||
		got.CoverPhotoID != want.CoverPhotoID || got.BusinessHoursTimeZone != want.BusinessHoursTimeZone {
		t.Fatalf("profile = %+v, want %+v", got, want)
	}
	if len(f.queries) != 1 {
		t.Fatalf("queries = %d", len(f.queries))
	}
	q := f.queries[0]
	if q.Namespace != "w:biz" || q.Type != whatsmeow.DangerousInfoQueryType("get") || q.To != types.ServerJID {
		t.Fatalf("query = %+v", q)
	}
	content := contentNodes(t, q.Content)
	if len(content) != 1 || content[0].Tag != "business_profile" || content[0].Attrs["v"] != "244" {
		t.Fatalf("query content = %+v", q.Content)
	}
	profile := content[0].GetChildByTag("profile")
	if gotJID := profile.AttrGetter().OptionalJIDOrEmpty("jid"); gotJID != jid("777@s.whatsapp.net") {
		t.Fatalf("requested jid = %v", gotJID)
	}
}

func TestGetMyBusinessProfileOptionalAndInvalidText(t *testing.T) {
	b, f := bizFixture(t)
	f.result = bizResponse()
	got, err := b.GetMyBusinessProfile(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.JID != "777@s.whatsapp.net" || got.Address != "" || got.Email != "" || got.Description != "" ||
		got.Websites != nil || got.Categories != nil || got.BusinessHours != nil || got.CoverPhotoID != "" {
		t.Fatalf("minimal profile = %+v", got)
	}

	b, f = bizFixture(t)
	f.result = bizResponse(waBinary.Node{Tag: "description", Content: []byte("bad\xffvalue")})
	got, err = b.GetMyBusinessProfile(context.Background())
	if err != nil || got.Description != "bad\uFFFDvalue" {
		t.Fatalf("desc = %q, err = %v", got.Description, err)
	}
}

func TestGetMyBusinessProfileBadResponses(t *testing.T) {
	for name, result := range map[string]*waBinary.Node{
		"wrong account":   bizResponseWithAttrs(waBinary.Attrs{"jid": jid("778@s.whatsapp.net")}),
		"nil response":    nil,
		"missing wrapper": {Tag: "iq"},
		"missing profile": {Tag: "iq", Content: []waBinary.Node{{Tag: "business_profile"}}},
		"missing jid": bizResponseWithAttrs(waBinary.Attrs{},
			waBinary.Node{Tag: "description", Content: []byte("x")}),
	} {
		t.Run(name, func(t *testing.T) {
			b, f := bizFixture(t)
			f.result = result
			if _, err := b.GetMyBusinessProfile(context.Background()); !errors.Is(err, model.ErrInvalid) {
				t.Fatalf("err = %v, want ErrInvalid", err)
			}
		})
	}
}

func TestBusinessProfileErrorMapping(t *testing.T) {
	cases := []struct {
		name string
		in   error
		want []error
	}{
		{"cancelled", context.Canceled, []error{context.Canceled}},
		{"deadline", context.DeadlineExceeded, []error{context.DeadlineExceeded, model.ErrOffline}},
		{"wrapped deadline", fmt.Errorf("timeout: %w", context.DeadlineExceeded), []error{context.DeadlineExceeded, model.ErrOffline}},
		{"not connected", whatsmeow.ErrNotConnected, []error{model.ErrOffline}},
		{"iq timeout", whatsmeow.ErrIQTimedOut, []error{model.ErrOffline}},
		{"iq disconnected", whatsmeow.ErrIQDisconnected, []error{model.ErrOffline}},
		{"forbidden", whatsmeow.ErrIQForbidden, []error{model.ErrNotAllowed}},
		{"not allowed", whatsmeow.ErrIQNotAllowed, []error{model.ErrNotAllowed}},
		{"not found", whatsmeow.ErrIQNotFound, []error{model.ErrNotFound}},
		{"not acceptable", whatsmeow.ErrIQNotAcceptable, []error{model.ErrNotFound}},
		{"bad request", whatsmeow.ErrIQBadRequest, []error{model.ErrInvalid}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, f := bizFixture(t)
			f.err = tc.in
			_, err := b.GetMyBusinessProfile(context.Background())
			if err == nil {
				t.Fatal("expected an error")
			}
			for _, want := range tc.want {
				if !errors.Is(err, want) {
					t.Errorf("err = %v, want %v", err, want)
				}
			}
		})
	}

	b, f := bizFixture(t)
	f.err = errors.New("raw <iq>secret stanza</iq>")
	_, err := b.GetMyBusinessProfile(context.Background())
	if err == nil || err.Error() != "business profile request failed" || strings.Contains(err.Error(), "secret") {
		t.Fatalf("unknown get error = %v", err)
	}
	update := model.BusinessProfileUpdate{Description: ptrString("x")}
	err = b.UpdateBusinessProfile(context.Background(), update)
	if err == nil || err.Error() != "update business profile failed" || strings.Contains(err.Error(), "secret") {
		t.Fatalf("unknown update error = %v", err)
	}
}

func TestUpdateBusinessProfileRequest(t *testing.T) {
	b, f := bizFixture(t)
	address, email, description := "14 Linking Road", "hello@example.com", "Coffee & ceramics"
	websites := []string{"https://a.example", "https://b.example"}
	update := model.BusinessProfileUpdate{
		Address:     &address,
		Email:       &email,
		Description: &description,
		Websites:    &websites,
		Hours: &model.BusinessHoursUpdate{
			TimeZone: " Asia/Kolkata ",
			Days: []model.BusinessHoursDay{
				{DayOfWeek: "mon", Mode: "specific_hours", OpenTime: 540, CloseTime: 1260},
				{DayOfWeek: "sun", Mode: "appointment_only"},
			},
		},
	}
	if err := b.UpdateBusinessProfile(context.Background(), update); err != nil {
		t.Fatal(err)
	}
	if len(f.queries) != 1 {
		t.Fatalf("queries = %d", len(f.queries))
	}
	q := f.queries[0]
	if q.Namespace != "w:biz" || q.Type != whatsmeow.DangerousInfoQueryType("set") || q.To != types.ServerJID {
		t.Fatalf("query = %+v", q)
	}
	content := contentNodes(t, q.Content)
	if len(content) != 1 {
		t.Fatalf("content = %+v", q.Content)
	}
	node := content[0]
	if node.Tag != "business_profile" || node.Attrs["v"] != "3" || node.Attrs["mutation_type"] != "delta" {
		t.Fatalf("node = %+v", node)
	}
	children := contentNodes(t, node.Content)
	var tags []string
	for _, child := range children {
		tags = append(tags, child.Tag)
	}
	if !slices.Equal(tags, []string{"address", "email", "description", "website", "website", "business_hours"}) {
		t.Fatalf("child tags = %v", tags)
	}
	checkText := func(i int, want string) {
		t.Helper()
		got, _ := children[i].Content.([]byte)
		if string(got) != want {
			t.Fatalf("child %d content = %q, want %q", i, got, want)
		}
	}
	checkText(0, address)
	checkText(1, email)
	checkText(2, description)
	checkText(3, websites[0])
	checkText(4, websites[1])
	hours := children[5]
	if hours.AttrGetter().OptionalString("timezone") != "Asia/Kolkata" {
		t.Fatalf("hours attrs = %+v", hours.Attrs)
	}
	hourChildren := contentNodes(t, hours.Content)
	if len(hourChildren) != 2 {
		t.Fatalf("hours children = %+v", hours.Content)
	}
	mon := hourChildren[0].AttrGetter()
	if mon.OptionalString("day_of_week") != "mon" || mon.OptionalString("mode") != "specific_hours" ||
		mon.OptionalString("open_time") != "540" || mon.OptionalString("close_time") != "1260" {
		t.Fatalf("mon config = %+v", hourChildren[0].Attrs)
	}
	sun := hourChildren[1].AttrGetter()
	if sun.OptionalString("day_of_week") != "sun" || sun.OptionalString("mode") != "appointment_only" {
		t.Fatalf("sun config = %+v", hourChildren[1].Attrs)
	}
	if _, ok := hourChildren[1].Attrs["open_time"]; ok {
		t.Fatalf("appointment_only has open_time: %+v", hourChildren[1].Attrs)
	}
}

// Test sub-tests inline within TestUpdateBusinessProfileRequest
func TestUpdateBusinessProfileRequest_ClearWebsites(t *testing.T) {
	b, f := bizFixture(t)
	empty := []string{}
	if err := b.UpdateBusinessProfile(context.Background(), model.BusinessProfileUpdate{Websites: &empty}); err != nil {
		t.Fatal(err)
	}
	node := contentNodes(t, f.queries[0].Content)[0]
	children := contentNodes(t, node.Content)
	if len(children) != 1 || children[0].Tag != "website" {
		t.Fatalf("clear websites children = %+v", node.Content)
	}
	if body, ok := children[0].Content.([]byte); !ok || len(body) != 0 {
		t.Fatalf("empty website content = %#v", children[0].Content)
	}
}

func TestUpdateBusinessProfileRequest_PartialUpdate(t *testing.T) {
	b, f := bizFixture(t)
	if err := b.UpdateBusinessProfile(context.Background(), model.BusinessProfileUpdate{Description: ptrString("only")}); err != nil {
		t.Fatal(err)
	}
	node := contentNodes(t, f.queries[0].Content)[0]
	children := contentNodes(t, node.Content)
	if len(children) != 1 || children[0].Tag != "description" {
		t.Fatalf("partial update children = %+v", node.Content)
	}
}

func TestUpdateBusinessProfileRequest_Open24h(t *testing.T) {
	b, f := bizFixture(t)
	hoursUpdate := model.BusinessHoursUpdate{TimeZone: "UTC", Days: []model.BusinessHoursDay{
		{DayOfWeek: "sat", Mode: "open_24h"},
	}}
	if err := b.UpdateBusinessProfile(context.Background(), model.BusinessProfileUpdate{Hours: &hoursUpdate}); err != nil {
		t.Fatal(err)
	}
	hours := contentNodes(t, contentNodes(t, f.queries[0].Content)[0].Content)[0]
	hourChildren := contentNodes(t, hours.Content)
	if hourChildren[0].AttrGetter().OptionalString("mode") != "open_24h" {
		t.Fatalf("open_24h config = %+v", hourChildren[0].Attrs)
	}
	if _, ok := hourChildren[0].Attrs["open_time"]; ok {
		t.Fatalf("open_24h has open_time: %+v", hourChildren[0].Attrs)
	}
}

func TestUpdateBusinessProfileValidation(t *testing.T) {
	longEmail := strings.Repeat("a", 315) + "@b.com"
	websites3 := []string{"https://a.example", "https://b.example", "https://c.example"}
	longWebsite := "https://example.com/" + strings.Repeat("a", 2048)
	cases := map[string]model.BusinessProfileUpdate{
		"empty":            {},
		"long address":     {Address: ptrString(strings.Repeat("a", 513))},
		"long desc":        {Description: ptrString(strings.Repeat("a", 1025))},
		"long email":       {Email: ptrString(longEmail)},
		"bad email":        {Email: ptrString("not an email")},
		"display name":     {Email: ptrString("Name <a@b.co>")},
		"three websites":   {Websites: &websites3},
		"ftp website":      {Websites: &[]string{"ftp://example.com"}},
		"plain website":    {Websites: &[]string{"example.com"}},
		"empty host":       {Websites: &[]string{"https://"}},
		"relative website": {Websites: &[]string{"/path"}},
		"long website":     {Websites: &[]string{longWebsite}},
		"missing tz":       {Hours: &model.BusinessHoursUpdate{}},
		"long tz":          {Hours: &model.BusinessHoursUpdate{TimeZone: strings.Repeat("a", 129)}},
		"bad tz":           {Hours: &model.BusinessHoursUpdate{TimeZone: "Not/AZone"}},
		"too many days": {Hours: &model.BusinessHoursUpdate{TimeZone: "UTC", Days: []model.BusinessHoursDay{
			{DayOfWeek: "sun", Mode: "open_24h"}, {DayOfWeek: "mon", Mode: "open_24h"},
			{DayOfWeek: "tue", Mode: "open_24h"}, {DayOfWeek: "wed", Mode: "open_24h"},
			{DayOfWeek: "thu", Mode: "open_24h"}, {DayOfWeek: "fri", Mode: "open_24h"},
			{DayOfWeek: "sat", Mode: "open_24h"}, {DayOfWeek: "sun", Mode: "open_24h"},
		}}},
		"bad day": {Hours: &model.BusinessHoursUpdate{TimeZone: "UTC", Days: []model.BusinessHoursDay{
			{DayOfWeek: "monday", Mode: "open_24h"},
		}}},
		"duplicate day": {Hours: &model.BusinessHoursUpdate{TimeZone: "UTC", Days: []model.BusinessHoursDay{
			{DayOfWeek: "mon", Mode: "open_24h"}, {DayOfWeek: "mon", Mode: "appointment_only"},
		}}},
		"bad mode": {Hours: &model.BusinessHoursUpdate{TimeZone: "UTC", Days: []model.BusinessHoursDay{
			{DayOfWeek: "mon", Mode: "closed"},
		}}},
		"zero length hours": {Hours: &model.BusinessHoursUpdate{TimeZone: "UTC", Days: []model.BusinessHoursDay{
			{DayOfWeek: "mon", Mode: "specific_hours", OpenTime: 60, CloseTime: 60},
		}}},
		"negative open": {Hours: &model.BusinessHoursUpdate{TimeZone: "UTC", Days: []model.BusinessHoursDay{
			{DayOfWeek: "mon", Mode: "specific_hours", OpenTime: -1, CloseTime: 60},
		}}},
		"close too late": {Hours: &model.BusinessHoursUpdate{TimeZone: "UTC", Days: []model.BusinessHoursDay{
			{DayOfWeek: "mon", Mode: "specific_hours", OpenTime: 60, CloseTime: 1440},
		}}},
		"open_24h with times": {Hours: &model.BusinessHoursUpdate{TimeZone: "UTC", Days: []model.BusinessHoursDay{
			{DayOfWeek: "mon", Mode: "open_24h", OpenTime: 1},
		}}},
		"appointment with times": {Hours: &model.BusinessHoursUpdate{TimeZone: "UTC", Days: []model.BusinessHoursDay{
			{DayOfWeek: "mon", Mode: "appointment_only", CloseTime: 1},
		}}},
	}
	for name, update := range cases {
		t.Run(name, func(t *testing.T) {
			b, f := bizFixture(t)
			if err := b.UpdateBusinessProfile(context.Background(), update); !errors.Is(err, model.ErrInvalid) {
				t.Fatalf("err = %v, want ErrInvalid", err)
			}
			if len(f.queries) != 0 {
				t.Fatalf("sent %d queries for invalid input", len(f.queries))
			}
		})
	}

	// Validation runs before the session check, so a closed backend still
	// reports ErrInvalid for bad input.
	b, f := bizFixture(t)
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if err := b.UpdateBusinessProfile(context.Background(), model.BusinessProfileUpdate{}); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("closed invalid update = %v", err)
	}
	if len(f.queries) != 0 {
		t.Fatal("sent a query")
	}
}

type plainWA struct{ waClient }

func TestBusinessProfileUnsupportedClient(t *testing.T) {
	b, f := newPairedFake(t)
	setClient(b, plainWA{waClient: f})
	if _, err := b.GetMyBusinessProfile(context.Background()); !errors.Is(err, model.ErrUnsupported) {
		t.Fatalf("get err = %v", err)
	}
	if err := b.UpdateBusinessProfile(context.Background(), model.BusinessProfileUpdate{Description: ptrString("x")}); !errors.Is(err, model.ErrUnsupported) {
		t.Fatalf("update err = %v", err)
	}
}

func TestBusinessProfileNotReadyAndClosed(t *testing.T) {
	unpaired, _ := newFakeBackend(t, newFakeWA())
	if _, err := unpaired.GetMyBusinessProfile(context.Background()); !errors.Is(err, ErrNotReady) {
		t.Fatalf("unpaired get = %v", err)
	}
	if err := unpaired.UpdateBusinessProfile(context.Background(), model.BusinessProfileUpdate{Description: ptrString("x")}); !errors.Is(err, ErrNotReady) {
		t.Fatalf("unpaired update = %v", err)
	}

	b, f := bizFixture(t)
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.GetMyBusinessProfile(context.Background()); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed get = %v", err)
	}
	if err := b.UpdateBusinessProfile(context.Background(), model.BusinessProfileUpdate{Description: ptrString("x")}); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed update = %v", err)
	}
	if len(f.queries) != 0 {
		t.Fatal("sent a query after close")
	}

	b, f = bizFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := b.GetMyBusinessProfile(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled get = %v", err)
	}
	if err := b.UpdateBusinessProfile(ctx, model.BusinessProfileUpdate{Description: ptrString("x")}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled update = %v", err)
	}
	if len(f.queries) != 0 {
		t.Fatal("sent a query with a cancelled context")
	}
}

func TestUpdateBusinessProfileRequest_Categories(t *testing.T) {
	b, f := bizFixture(t)
	cats := []model.BusinessCategory{{ID: "1021", Name: "Restaurant"}, {Name: "Cafe"}}
	if err := b.UpdateBusinessProfile(context.Background(), model.BusinessProfileUpdate{Categories: &cats}); err != nil {
		t.Fatal(err)
	}
	if len(f.queries) != 1 {
		t.Fatalf("queries = %d", len(f.queries))
	}
	node := contentNodes(t, f.queries[0].Content)[0]
	children := contentNodes(t, node.Content)
	if len(children) != 1 || children[0].Tag != "categories" {
		t.Fatalf("children = %+v", node.Content)
	}
	catNodes := contentNodes(t, children[0].Content)
	if len(catNodes) != 2 {
		t.Fatalf("cat nodes = %+v", children[0].Content)
	}
	if catNodes[0].Tag != "category" || catNodes[0].Attrs["id"] != "1021" {
		t.Fatalf("cat0 = %+v", catNodes[0])
	}
	if name, _ := catNodes[0].Content.([]byte); string(name) != "Restaurant" {
		t.Fatalf("cat0 name = %q", name)
	}
	if _, ok := catNodes[1].Attrs["id"]; ok {
		t.Fatalf("cat1 should have no id: %+v", catNodes[1].Attrs)
	}
	if name, _ := catNodes[1].Content.([]byte); string(name) != "Cafe" {
		t.Fatalf("cat1 name = %q", name)
	}

	// clear categories
	b2, f2 := bizFixture(t)
	empty := []model.BusinessCategory{}
	if err := b2.UpdateBusinessProfile(context.Background(), model.BusinessProfileUpdate{Categories: &empty}); err != nil {
		t.Fatal(err)
	}
	node2 := contentNodes(t, f2.queries[0].Content)[0]
	children2 := contentNodes(t, node2.Content)
	if len(children2) != 1 || children2[0].Tag != "categories" {
		t.Fatalf("clear children = %+v", node2.Content)
	}
	if got := contentNodes(t, children2[0].Content); len(got) != 0 {
		t.Fatalf("expected empty categories, got %+v", got)
	}
}

func TestUpdateBusinessProfileValidation_Categories(t *testing.T) {
	b, f := bizFixture(t)
	tooMany := []model.BusinessCategory{{Name: "A"}, {Name: "B"}, {Name: "C"}, {Name: "D"}}
	bad := []struct {
		name string
		u    model.BusinessProfileUpdate
	}{
		{"too many", model.BusinessProfileUpdate{Categories: &tooMany}},
		{"empty name", model.BusinessProfileUpdate{Categories: &[]model.BusinessCategory{{Name: "  "}}}},
		{"long name", model.BusinessProfileUpdate{Categories: &[]model.BusinessCategory{{Name: strings.Repeat("x", 129)}}}},
		{"long id", model.BusinessProfileUpdate{Categories: &[]model.BusinessCategory{{ID: strings.Repeat("1", 65), Name: "Ok"}}}},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			if err := b.UpdateBusinessProfile(context.Background(), tc.u); !errors.Is(err, model.ErrInvalid) {
				t.Fatalf("err = %v, want ErrInvalid", err)
			}
		})
	}
	if len(f.queries) != 0 {
		t.Fatalf("sent %d queries", len(f.queries))
	}
}

func ptrString(s string) *string { return &s }

func TestCoverPhotoPath(t *testing.T) {
	b, f := newPairedFake(t)
	b.paths.thumbs = filepath.Join(t.TempDir(), "thumbs")
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 5, 5))); err != nil {
		t.Fatal(err)
	}
	f.downloadPath = func(ctx context.Context, directPath string) ([]byte, error) {
		if directPath == "/bad" {
			return []byte("invalid image"), nil
		}
		return buf.Bytes(), nil
	}
	const attempts = 12
	paths := make(chan string, attempts)
	for range attempts {
		go func() {
			path, err := b.CoverPhotoPath(t.Context(), "cover:1", "/image")
			if err != nil {
				t.Errorf("cover: %v", err)
			}
			paths <- path
		}()
	}
	path := <-paths
	for range attempts - 1 {
		if p := <-paths; p != path {
			t.Errorf("inconsistent path %q", p)
		}
	}
	if f.count("DownloadMediaWithPath") != 1 || filepath.Dir(path) != b.paths.thumbs {
		t.Fatalf("expected one cached download, got %q", path)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm()&0077 != 0 {
		t.Fatalf("expected a private cached file: %v, %v", fi, err)
	}
	if cached, err := b.CoverPhotoPath(t.Context(), "cover:1", ""); err != nil || cached != path {
		t.Fatalf("cache miss: %q, %v", cached, err)
	}
	if other, err := b.CoverPhotoPath(t.Context(), "cover1", "/other"); err != nil || other == "" || other == path {
		t.Fatalf("IDs collided: %q, %v", other, err)
	}
	if p, err := b.CoverPhotoPath(t.Context(), "bad", "/bad"); p != "" || !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("cached malformed image: %q, %v", p, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if p, err := b.CoverPhotoPath(ctx, "cover:1", "/image"); p != "" || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled lookup: %q, %v", p, err)
	}
}

func TestBusinessProfilePersonalAccount(t *testing.T) {
	b, f := bizFixture(t)
	clk := &fakeClock{t: t0}
	b.now = clk.now
	f.err = whatsmeow.ErrIQNotFound
	for range 3 {
		if _, err := b.GetMyBusinessProfile(t.Context()); !errors.Is(err, model.ErrNotFound) {
			t.Fatalf("unexpected result: %v", err)
		}
	}
	if len(f.queries) != 1 {
		t.Fatalf("repeated queries for a personal account: %d", len(f.queries))
	}
	clk.add(2 * time.Minute)
	f.err = whatsmeow.ErrIQTimedOut
	if _, err := b.GetMyBusinessProfile(t.Context()); !errors.Is(err, model.ErrOffline) {
		t.Fatalf("did not retry after expiry: %v", err)
	}
	f.err = nil
	f.result = bizResponse()
	if _, err := b.GetMyBusinessProfile(t.Context()); err != nil {
		t.Fatalf("cached transient error: %v", err)
	}
}
