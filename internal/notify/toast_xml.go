package notify

import (
	"strings"

	"github.com/lugvitc/whats4linux/internal/i18n"
)

// replyInputID is the toast text input the Reply action reads.
const replyInputID = "replyText"

// The toast document is XML: text goes in CDATA, everything else in
// double-quoted attributes. Both helpers drop characters XML cannot carry at
// all, so a hostile chat name or path cannot break the document.

var xmlAttributeEscaper = strings.NewReplacer(
	"&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;",
)

// xmlAttribute escapes s for a double-quoted XML attribute.
func xmlAttribute(s string) string { return xmlAttributeEscaper.Replace(xmlValidText(s)) }

// xmlCDATA makes s safe between <![CDATA[ ... ]]>: only "]]>" can end the
// section early, and splitting it into two sections preserves the text.
func xmlCDATA(s string) string {
	return strings.ReplaceAll(xmlValidText(s), "]]>", "]]]]><![CDATA[>")
}

// xmlValidText drops characters XML 1.0 cannot represent.
func xmlValidText(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			return r
		case r < 0x20, r == 0xFFFE, r == 0xFFFF, r >= 0xD800 && r <= 0xDFFF:
			return -1
		default:
			return r
		}
	}, s)
}

// actionXML is one <action> button.
func actionXML(content string, a Action) string {
	return `<action activationType="foreground" content="` + xmlAttribute(content) +
		`" arguments="` + xmlAttribute(activationArgs(a)) + `" />`
}

// toastXML renders o as a Windows toast document: avatar badge, title and
// body, silent audio (the app plays its own sounds), and Open/Reply or
// Answer/Decline actions.
func toastXML(o Options) string {
	var b strings.Builder
	launch := Action{Kind: Open, ChatID: o.ChatID, MessageID: o.MessageID}
	b.WriteString(`<toast activationType="Foreground" launch="` + xmlAttribute(activationArgs(launch)) + `"`)
	if o.CallID != "" {
		b.WriteString(` duration="Long"`) // a ringing call stays on screen
	}
	b.WriteString(`><visual><binding template="ToastGeneric">`)
	if o.AvatarPath != "" {
		b.WriteString(`<image placement="appLogoOverride" hint-crop="circle" src="` + xmlAttribute(o.AvatarPath) + `" />`)
	}
	b.WriteString(`<text><![CDATA[` + xmlCDATA(o.Title) + `]]></text>`)
	b.WriteString(`<text><![CDATA[` + xmlCDATA(o.Body) + `]]></text>`)
	b.WriteString(`</binding></visual><audio silent="true" />`)
	switch {
	case o.CallID != "":
		b.WriteString(`<actions>`)
		b.WriteString(actionXML(i18n.T("Answer"), Action{Kind: AcceptCall, CallID: o.CallID}))
		b.WriteString(actionXML(i18n.T("Decline"), Action{Kind: DeclineCall, CallID: o.CallID}))
		b.WriteString(`</actions>`)
	case o.Actions:
		b.WriteString(`<actions><input id="` + replyInputID + `" type="text" placeHolderContent="` + xmlAttribute(i18n.T("Type your reply…")) + `" />`)
		b.WriteString(actionXML(i18n.T("Open"), Action{Kind: Open, ChatID: o.ChatID, MessageID: o.MessageID}))
		b.WriteString(actionXML(i18n.T("Reply"), Action{Kind: Reply, ChatID: o.ChatID, MessageID: o.MessageID}))
		b.WriteString(`</actions>`)
	}
	b.WriteString(`</toast>`)
	return b.String()
}
