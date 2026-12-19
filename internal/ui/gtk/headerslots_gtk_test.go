// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"slices"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestHeaderActionReplacesDefault(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	var ran []string
	registerHeaderAction(HeaderAction{ID: "info", Order: 20, Icon: iconChatInfo, Tooltip: "Info",
		Activate: func(h *Host, chat model.Chat) { ran = append(ran, "info:"+chat.ID) }})
	registerHeaderAction(HeaderAction{ID: "search", Order: 15, Icon: iconSearch, Tooltip: "Search",
		Visible:  func(_ *Host, chat model.Chat) bool { return chat.Kind == model.ChatGroup },
		Activate: func(h *Host, chat model.Chat) { ran = append(ran, "search:"+chat.ID) }})
	registerHeaderTitleActivate(func(h *Host, chat model.Chat) { ran = append(ran, "title:"+chat.ID) })

	v := NewChatView(testRowContext())
	var kinds []string
	for _, e := range v.header {
		kinds = append(kinds, e.id+"="+gtk.BaseWidget(e.widget).Type().Name())
	}
	if want := []string{"call=GtkDrawingArea", "search=GtkButton", "info=GtkButton"}; !slices.Equal(kinds, want) {
		t.Fatalf("header %v, want %v", kinds, want)
	}
	v.Open(chatA)
	vis := func(id string) bool {
		for _, e := range v.header {
			if e.id == id {
				return gtk.BaseWidget(e.widget).Visible()
			}
		}
		return false
	}
	if !vis("call") || vis("search") || !vis("info") {
		t.Fatal("direct chat visibility")
	}
	v.header[2].widget.(*gtk.Button).Emit("clicked")
	if !slices.Equal(ran, []string{"info:" + chatA.ID}) {
		t.Fatalf("ran %v", ran)
	}
	grp := model.Chat{ID: "g@g.us", Name: "G", Kind: model.ChatGroup}
	v.Open(grp)
	if vis("call") || !vis("search") {
		t.Fatal("group visibility")
	}
	if !gtk.BaseWidget(v.avatar.Root).HasCSSClass("header-title-activatable") {
		t.Fatal("title not activatable")
	}
}

func TestHeaderDefaultsWithoutActions(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	v := NewChatView(testRowContext())
	for _, e := range v.header {
		if _, ok := e.widget.(*gtk.DrawingArea); !ok || !e.builtin {
			t.Fatalf("%s is not the decorative icon", e.id)
		}
	}
	if gtk.BaseWidget(v.avatar.Root).HasCSSClass("header-title-activatable") {
		t.Fatal("title activatable without a registration")
	}
}

type probeBanner struct {
	root  *gtk.Label
	chats []string
}

func (b *probeBanner) Root() gtk.Widgetter     { return b.root }
func (b *probeBanner) SetChat(chat model.Chat) { b.chats = append(b.chats, chat.ID) }

func TestChatBannerLifecycle(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	var banners []*probeBanner
	registerChatBanner(ChatBannerSpec{ID: "pins", New: func(h *Host) ChatBanner {
		b := &probeBanner{root: gtk.NewLabel("pinned")}
		banners = append(banners, b)
		return b
	}})
	v := NewChatView(testRowContext())
	if len(banners) != 1 {
		t.Fatalf("banners made %d", len(banners))
	}
	// Between the header and the history-sync row.
	header := gtk.BaseWidget(v.Root).FirstChild()
	if !sameWidget(gtk.BaseWidget(header).NextSibling(), banners[0].root) {
		t.Fatal("banner not under the header")
	}
	v.Open(chatA)
	v.Open(chatB)
	v.Close()
	if want := []string{chatA.ID, chatB.ID, ""}; !slices.Equal(banners[0].chats, want) {
		t.Fatalf("SetChat %v, want %v", banners[0].chats, want)
	}
}
