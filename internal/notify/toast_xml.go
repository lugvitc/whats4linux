package notify

import (
	"fmt"
	"strings"

	"github.com/lugvitc/whats4linux/internal/i18n"
)

// replyInputID is the toast text input the Reply action reads.
const replyInputID = "replyText"

// xmlEscape makes s safe as XML text and in a double-quoted attribute, so a
// hostile chat name or path cannot break the document. Characters XML cannot
// carry are dropped. Characters outside the BMP become references: go-ole
// passes a string to Windows with its rune count as the UTF-16 length, so
// every raw emoji would cut one character off the end of the document.
func xmlEscape(s string) string {
	var b strings.Builder
	for _, r := range s { // invalid UTF-8 becomes U+FFFD
		switch {
		case r == '&':
			b.WriteString("&amp;")
		case r == '<':
			b.WriteString("&lt;")
		case r == '>':
			b.WriteString("&gt;")
		case r == '"':
			b.WriteString("&quot;")
		case r == '\'':
			b.WriteString("&apos;")
		case r > 0xFFFF:
			fmt.Fprintf(&b, "&#x%X;", r)
		case r < 0x20 && r != '\t' && r != '\n' && r != '\r', r == 0xFFFE, r == 0xFFFF:
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// fileURI is the file URI of an absolute Windows path (toast images are
// URIs). Only ASCII that means something else in a URI is escaped: Windows
// decodes escaped octets of a file URI in the system code page, which would
// garble a non-ASCII user name.
func fileURI(path string) string {
	p := strings.ReplaceAll(path, `\`, "/")
	var b strings.Builder
	if strings.HasPrefix(p, "//") { // \\server\share
		b.WriteString("file:")
	} else {
		b.WriteString("file:///")
		p = strings.TrimPrefix(p, "/")
	}
	for i := range len(p) {
		if c := p[i]; c <= ' ' || c == 0x7F || strings.IndexByte("%#?\"<>^`{|}", c) >= 0 {
			fmt.Fprintf(&b, "%%%02X", c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// actionXML is one button; input is the text input it belongs to ("" for
// none): the button sits next to it and Enter presses it.
func actionXML(content, input string, a Action) string {
	hint := ""
	if input != "" {
		hint = ` hint-inputId="` + input + `"`
	}
	return `<action activationType="foreground" content="` + xmlEscape(content) +
		`" arguments="` + xmlEscape(activationArgs(a)) + `"` + hint + ` />`
}

// toastXML renders o as a toast document
// (learn.microsoft.com/uwp/schemas/tiles/toastschema/schema-root): avatar,
// title and body, no sound (the app plays its own), and the actions.
func toastXML(o Options) string {
	action := func(k Kind) Action {
		return Action{Kind: k, Session: o.Session, ChatID: o.ChatID, MessageID: o.MessageID, CallID: o.CallID}
	}
	var b strings.Builder
	b.WriteString(`<toast activationType="foreground" launch="` + xmlEscape(activationArgs(action(Open))) + `"`)
	if o.CallID != "" && !o.Quiet {
		b.WriteString(` duration="long"`) // a ringing call stays on screen
	}
	b.WriteString(`><visual><binding template="ToastGeneric">`)
	if o.AvatarPath != "" {
		b.WriteString(`<image placement="appLogoOverride" hint-crop="circle" src="` + xmlEscape(fileURI(o.AvatarPath)) + `" />`)
	}
	b.WriteString(`<text>` + xmlEscape(o.Title) + `</text><text>` + xmlEscape(o.Body) + `</text>`)
	b.WriteString(`</binding></visual><audio silent="true" /><actions>`)
	switch {
	case o.CallID != "" && o.Quiet:
		b.WriteString(actionXML(i18n.T("Join"), "", action(JoinCall)))
	case o.CallID != "":
		take := i18n.T("Answer")
		if o.Join {
			take = i18n.T("Join")
		} else if o.Take != "" {
			take = o.Take
		}
		b.WriteString(actionXML(take, "", action(AcceptCall)))
		b.WriteString(actionXML(i18n.T("Decline"), "", action(DeclineCall)))
	default:
		if o.Reply {
			b.WriteString(`<input id="` + replyInputID + `" type="text" placeHolderContent="` + xmlEscape(i18n.T("Type a reply…")) + `" />`)
			b.WriteString(actionXML(i18n.T("Reply"), replyInputID, action(Reply)))
		}
		b.WriteString(actionXML(i18n.T("Open"), "", action(Open)))
		if o.CallBack != "" {
			label := i18n.T("Call back")
			if o.CallBack == CallBackVideo {
				label = i18n.T("Call back with video") // turns the camera on
			}
			b.WriteString(actionXML(label, "", action(o.CallBack)))
		}
	}
	b.WriteString(`</actions></toast>`)
	return b.String()
}
