//go:build !race

package gtkui

import (
	"context"
	"github.com/lugvitc/whats4linux/internal/model"
	"testing"
	"time"
)

type logTestBackend struct {
	*callTestBackend
}

func (b logTestBackend) CallHistory(string, int) ([]model.CallRecord, error) {
	return []model.CallRecord{{ID: "first", Direction: "incoming", ChatJID: "12345@s.whatsapp.net", StartedAt: time.Now(), EndedAt: time.Now()}}, nil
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
	b := logTestBackend{newCallTestBackend()}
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
