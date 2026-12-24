//go:build !race

package gtkui

import (
	"context"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/lugvitc/whats4linux/internal/model"
)

type logTestBackend struct {
	*callTestBackend
	video bool
}

func (b logTestBackend) CallHistory(string, int) ([]model.CallRecord, error) {
	return []model.CallRecord{{ID: "first", Direction: "incoming", ChatJID: "12345@s.whatsapp.net", StartedAt: time.Now(), EndedAt: time.Now(), Video: b.video}}, nil
}
func (b logTestBackend) CallFavorites() ([]string, error)   { return nil, nil }
func (b logTestBackend) SetCallFavorite(string, bool) error { return nil }
func (b logTestBackend) DeleteCalls([]string, bool) error   { return nil }
func (b logTestBackend) ShareableContacts(context.Context) ([]model.Contact, error) {
	return []model.Contact{{JID: "12345@s.whatsapp.net", FullName: "Jamie"}}, nil
}
func (b logTestBackend) SendContactCard(context.Context, string, model.Contact) (model.Message, error) {
	return model.Message{}, nil
}

func TestCallsTab(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	callTestInstall(t)
	b := logTestBackend{callTestBackend: newCallTestBackend()}
	runUISteps(t, b, Options{}, steps(stepLoaded, stepTab(callsTabID),
		uiStep{"select calls", func(u *ui) bool {
			tab := visibleCalls(u.c.host())
			if len(tab.recent) == 0 || tab.names == nil {
				return false
			}
			if tab.name(tab.recent[0].jid) != "Jamie" || u.contentPage.cur == nil || u.contentPage.cur.ID != callsTabID {
				failf("missing call details or welcome page")
			}
			tab.setMode(callsSelect)
			tab.activate(1)
			if !tab.selected["first"] || !tab.del.Sensitive() {
				failf("selection was not recorded")
			}
			tab.activate(1)
			if tab.del.Sensitive() || len(b.opList()) > 0 {
				failf("unexpected call from selection")
			}
			tab.setMode(callsNew)
			u.sidebar.search.SetText("jam")
			return true
		}},
		uiStep{"pick contact", func(u *ui) bool {
			tab := visibleCalls(u.c.host())
			if len(tab.picker.shown) != 1 {
				return false
			}
			tab.picker.activate(0)
			return true
		}},
		uiStep{"voice call", func(u *ui) bool { return b.count("place:12345@s.whatsapp.net") == 1 }},
		stepTab(tabChats),
		uiStep{"leave calls", func(u *ui) bool {
			if u.contentPage.cur != nil || !u.sidebar.newChat.Visible() || !u.sidebar.headerMenu.Visible() {
				failf("calls leaked into chats")
			}
			return true
		}},
	)...)
}

// walkTestWidgets visits w and every descendant widget.
func walkTestWidgets(w gtk.Widgetter, fn func(gtk.Widgetter)) {
	if w == nil {
		return
	}
	fn(w)
	base := gtk.BaseWidget(w)
	for c := base.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		walkTestWidgets(c, fn)
	}
}

func TestCallsDialVideoButton(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	callTestInstall(t)
	b := newCallTestBackend()
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepTab(callsTabID),
		uiStep{"open dial", func(u *ui) bool {
			tab := visibleCalls(u.c.host())
			if tab == nil || u.contentPage.cur == nil {
				return false
			}
			tab.dial()
			var entry *gtk.Entry
			var video, voice *gtk.Button
			walkTestWidgets(u.contentPage.cur.Body, func(w gtk.Widgetter) {
				switch x := w.(type) {
				case *gtk.Entry:
					entry = x
				case *gtk.Button:
					switch x.TooltipText() {
					case "Video call":
						video = x
					case "Voice call":
						voice = x
					}
				}
			})
			if entry == nil || video == nil || voice == nil {
				failf("dial widgets missing: entry %v video %v voice %v", entry, video, voice)
				return true
			}
			if video.Sensitive() || voice.Sensitive() {
				failf("dial buttons enabled without a number")
			}
			return true
		}},
		sbStepPainted(2),
		uiStep{"dial with video", func(u *ui) bool {
			var entry *gtk.Entry
			btns := map[string]*gtk.Button{}
			walkTestWidgets(u.contentPage.cur.Body, func(w gtk.Widgetter) {
				switch x := w.(type) {
				case *gtk.Entry:
					entry = x
				case *gtk.Button:
					btns[x.TooltipText()] = x
				}
			})
			video, voice := btns["Video call"], btns["Voice call"]
			// The same discs, far enough apart that one is not hit for the
			// other: a video call turns the camera on.
			a, ok1 := sbRectIn(voice, u.contentPage.cur.Body)
			b, ok2 := sbRectIn(video, u.contentPage.cur.Body)
			if !ok1 || !ok2 || a.w == 0 {
				return false
			}
			if a.w != b.w || a.h != b.h || a.y != b.y || b.x-a.right() < a.w/2 {
				failf("voice %+v, video %+v", a, b)
			}
			entry.SetText("12345")
			if !video.Sensitive() || !voice.Sensitive() {
				failf("dial buttons stayed disabled for a number")
			}
			video.Emit("clicked")
			return true
		}},
		uiStep{"video placed", func(u *ui) bool {
			if callCtlOf(u.c.host()).placing {
				return false
			}
			if b.count("video:12345@s.whatsapp.net") != 1 || b.count("place:12345@s.whatsapp.net") != 0 {
				failf("ops %v", b.opList())
			}
			return true
		}},
	)...)
}

func TestCallsVideoRowPlacesVideo(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	callTestInstall(t)
	b := logTestBackend{callTestBackend: newCallTestBackend(), video: true}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepTab(callsTabID),
		uiStep{"activate recent video call", func(u *ui) bool {
			tab := visibleCalls(u.c.host())
			if tab == nil {
				return false
			}
			for i, r := range tab.rows {
				if r.call != nil && r.jid == "12345@s.whatsapp.net" {
					// Said before the click: it turns the camera on.
					if got := gtk.BaseWidget(tab.row(r)).TooltipText(); got != "Call back with video" {
						failf("tooltip %q", got)
					}
					tab.activate(uint(i))
					return true
				}
			}
			return false
		}},
		uiStep{"video placed", func(u *ui) bool {
			if callCtlOf(u.c.host()).placing {
				return false
			}
			if b.count("video:12345@s.whatsapp.net") != 1 || b.count("place:12345@s.whatsapp.net") != 0 {
				failf("ops %v", b.opList())
			}
			return true
		}},
	)...)
}

type voiceOnlyLogBackend struct {
	*callServiceOnly
	tb    *callTestBackend
	video bool
}

func (b voiceOnlyLogBackend) count(name string) int { return b.tb.count(name) }
func (b voiceOnlyLogBackend) opList() []string      { return b.tb.opList() }

func (b voiceOnlyLogBackend) CallHistory(string, int) ([]model.CallRecord, error) {
	return []model.CallRecord{{ID: "first", Direction: "incoming", ChatJID: "12345@s.whatsapp.net", StartedAt: time.Now(), EndedAt: time.Now(), Video: b.video}}, nil
}
func (b voiceOnlyLogBackend) CallFavorites() ([]string, error)   { return nil, nil }
func (b voiceOnlyLogBackend) SetCallFavorite(string, bool) error { return nil }
func (b voiceOnlyLogBackend) DeleteCalls([]string, bool) error   { return nil }
func (b voiceOnlyLogBackend) ShareableContacts(context.Context) ([]model.Contact, error) {
	return []model.Contact{{JID: "12345@s.whatsapp.net", FullName: "Jamie"}}, nil
}
func (b voiceOnlyLogBackend) SendContactCard(context.Context, string, model.Contact) (model.Message, error) {
	return model.Message{}, nil
}

func newVoiceOnlyBackend() voiceOnlyLogBackend {
	svc := newCallTestBackend()
	return voiceOnlyLogBackend{
		callServiceOnly: &callServiceOnly{extBackend: svc.extBackend, CallService: svc},
		tb:              svc,
		video:           true,
	}
}

func TestCallsDialVoiceOnlyBackend(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	callTestInstall(t)
	b := newVoiceOnlyBackend()
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepTab(callsTabID),
		uiStep{"open dial", func(u *ui) bool {
			tab := visibleCalls(u.c.host())
			if tab == nil || u.contentPage.cur == nil {
				return false
			}
			tab.dial()
			var entry *gtk.Entry
			var voice, video *gtk.Button
			walkTestWidgets(u.contentPage.cur.Body, func(w gtk.Widgetter) {
				switch x := w.(type) {
				case *gtk.Entry:
					entry = x
				case *gtk.Button:
					switch x.TooltipText() {
					case "Voice call":
						voice = x
					case "Video call":
						video = x
					}
				}
			})
			if entry == nil || voice == nil {
				failf("dial widgets missing: entry %v voice %v", entry, voice)
				return true
			}
			if video != nil {
				failf("video dial button shown without CallVideoService")
			}
			entry.SetText("12345")
			voice.Emit("clicked")
			return true
		}},
		uiStep{"voice placed", func(u *ui) bool {
			if callCtlOf(u.c.host()).placing {
				return false
			}
			if b.count("place:12345@s.whatsapp.net") != 1 || b.count("video:12345@s.whatsapp.net") != 0 {
				failf("ops %v", b.opList())
			}
			return true
		}},
	)...)
}

func TestCallsVideoRowFallsBackToVoice(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	callTestInstall(t)
	b := newVoiceOnlyBackend()
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepTab(callsTabID),
		uiStep{"activate video history row", func(u *ui) bool {
			tab := visibleCalls(u.c.host())
			if tab == nil {
				return false
			}
			for i, r := range tab.rows {
				if r.call != nil && r.jid == "12345@s.whatsapp.net" {
					if got := gtk.BaseWidget(tab.row(r)).TooltipText(); got != "" {
						failf("tooltip %q of a row that calls by voice", got)
					}
					tab.activate(uint(i))
					return true
				}
			}
			return false
		}},
		uiStep{"voice placed", func(u *ui) bool {
			if callCtlOf(u.c.host()).placing {
				return false
			}
			if b.count("place:12345@s.whatsapp.net") != 1 || b.count("video:12345@s.whatsapp.net") != 0 {
				failf("ops %v", b.opList())
			}
			return true
		}},
	)...)
}
