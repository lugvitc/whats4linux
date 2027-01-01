package gtkui

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

type localHistory interface {
	WalkLocalChat(context.Context, string, func(model.Message) error) error
	ClearLocalChat(context.Context, string, bool) error
}

func clearConversation(h *Host, chat model.Chat) {
	svc, ok := h.Backend().(localHistory)
	if !ok {
		return
	}
	showConfirm(h, confirmSpec{Title: i18n.T("Clear chat?"), Body: i18n.Tf("Remove messages and cached media from %s on this device? This cannot be undone. Other devices keep their copies.", chat.Name), Check: i18n.T("Keep starred messages"), Confirm: i18n.T("Clear chat"), Danger: true, SafeDefault: true}, func(ok, keep bool) {
		if !ok {
			return
		}
		runInfoCall(h, func(ctx context.Context) error { return svc.ClearLocalChat(ctx, chat.ID, keep) }, func(err error) {
			if err != nil {
				h.Toast(i18n.T("Couldn’t clear this chat"))
				return
			}
			if h.chat.ChatID() == chat.ID {
				h.chat.selectMessages(false)
			}
			h.Toast(i18n.T("Chat cleared on this device"))
		})
	})
}

func exportConversation(h *Host, svc localHistory, chat model.Chat) {
	ctx := ctxOf(h.Context())
	session := infoStateOf(h)
	saveDialogFn(ctx, h.Window(), i18n.T("Export chat without media"), "", safeSaveName(chat.Name+".txt"), func(path string, err error) {
		if dialogDismissed(err) || session != infoStateOf(h) {
			return
		}
		if err != nil || path == "" {
			h.Toast(i18n.T("Couldn’t save the chat"))
			return
		}
		go func() {
			err := writeConversation(ctx, svc, chat, path)
			h.Context().Post(func() {
				if session != infoStateOf(h) {
					return
				}
				if err != nil {
					h.Toast(i18n.T("Couldn’t save the chat"))
				} else {
					h.Toast(i18n.T("Chat exported"))
				}
			})
		}()
	})
}

// Only replace an existing export after the entire snapshot has been written.
func writeConversation(ctx context.Context, svc localHistory, chat model.Chat, path string) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".chat-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	w := bufio.NewWriter(file)
	err = svc.WalkLocalChat(ctx, chat.ID, func(m model.Message) error { return writeChatLine(w, chat, m) })
	if err == nil {
		err = w.Flush()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func writeChatLine(w io.Writer, chat model.Chat, m model.Message) error {
	name := m.SenderName
	switch {
	case m.FromMe:
		name = i18n.T("You")
	case name == "" && chat.Kind == model.ChatDirect:
		name = chat.Name
	case name == "" && m.SenderID != "":
		name = jidFallbackName(m.SenderID)
	}
	body, _ := view.CaptionRichWithNames(m, nil)
	switch {
	case m.Deleted || m.Kind == model.KindDeleted:
		body = i18n.T("This message was deleted")
	case m.ViewOnce:
		body = i18n.T("View once")
	case m.Media != nil:
		body = i18n.T("[Media omitted]") + " " + body
	case body == "":
		body = i18n.T("[Message omitted]")
	}
	at := m.At.Local()
	_, err := fmt.Fprintf(w, "[%s, %s] %s: %s\n", view.Date(at), view.Clock(at), name, body)
	return err
}
