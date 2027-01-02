package gtkui

import (
	"strings"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

type callCard struct {
	root          *gtk.Box
	voice, video  *gtk.DrawingArea
	title, detail *gtk.Label
	h             *Host
	chat          model.Chat
	callback      bool
	callbackVideo bool // by a video call
}

var (
	callVoiceIcon = iconDef{24, "M19.95 21c-2.08 0-4.14-.45-6.17-1.36a18.3 18.3 0 0 1-5.55-3.87 18.47 18.47 0 0 1-3.87-5.54C3.46 8.18 3 6.13 3 4.04A1.02 1.02 0 0 1 4.05 3H8.1c.23 0 .44.08.63.24a.9.9 0 0 1 .32.56l.65 3.5c.03.27.03.5-.02.67-.05.19-.15.35-.28.48L6.97 10.9c.34.62.73 1.21 1.2 1.79.45.57.96 1.13 1.5 1.66A17.59 17.59 0 0 0 13.1 17l2.35-2.35a1.61 1.61 0 0 1 1.3-.4l3.45.7c.23.07.43.19.57.36.16.18.23.37.23.59v4.05A1.02 1.02 0 0 1 19.95 21ZM16.4 9H18c.28 0 .52.1.71.29.2.19.29.43.29.71 0 .28-.1.52-.29.71A.94.94 0 0 1 18 11h-4a.97.97 0 0 1-.71-.29A.97.97 0 0 1 13 10V6c0-.28.1-.52.29-.71.19-.2.43-.29.71-.29.28 0 .52.1.71.29.2.19.29.43.29.71v1.6l4.3-4.3a.95.95 0 0 1 .7-.27c.28 0 .52.09.7.27.18.18.28.42.28.7 0 .28-.1.52-.28.7L16.4 9Z"}
	callVideoIcon = iconDef{24, "M2.59 19.41c.39.4.86.59 1.41.59h12c.55 0 1.02-.2 1.41-.59.4-.39.59-.86.59-1.41v-4.5l3.15 3.15c.17.17.35.2.55.13.2-.09.3-.25.3-.48V7.7c0-.23-.1-.4-.3-.48-.2-.08-.38-.04-.55.13L18 10.5V6c0-.55-.2-1.02-.59-1.41-.39-.4-.86-.59-1.41-.59H4c-.55 0-1.02.2-1.41.59C2.19 4.98 2 5.45 2 6v12c0 .55.2 1.02.59 1.41ZM9 8a1 1 0 0 0 0 2h1.59l-4.3 4.3a1 1 0 1 0 1.42 1.4L12 11.42V13a1 1 0 1 0 2 0V9.25C14 8.56 13.44 8 12.75 8H9Z"}
)

func init() {
	registerBubblePart(BubblePartSpec{ID: "call.card", Slot: SlotContent,
		Kinds: []model.MessageKind{model.KindCall}, Caption: CaptionHidden,
		BubbleClass: "call-bubble", New: func(h *Host) BubblePart {
			p := &callCard{root: gtk.NewBox(gtk.OrientationHorizontal, 12), h: h}
			p.root.AddCSSClass("call-card")
			click := gtk.NewGestureClick()
			click.SetButton(1)
			click.ConnectReleased(func(n int, _, _ float64) {
				if n == 1 && p.callback {
					if p.callbackVideo {
						placeVideoCall(p.h, p.chat)
					} else {
						placeCall(p.h, p.chat)
					}
				}
			})
			p.root.AddController(click)
			icon := gtk.NewBox(gtk.OrientationHorizontal, 0)
			icon.AddCSSClass("call-card-icon")
			icon.SetSizeRequest(40, 40)
			icon.SetHAlign(gtk.AlignCenter)
			icon.SetVAlign(gtk.AlignCenter)
			p.voice = newIcon(callVoiceIcon, 22, "call-voice-icon")
			p.video = newIcon(callVideoIcon, 22, "call-video-icon")
			p.voice.SetMarginStart(9)
			p.video.SetMarginStart(9)
			icon.Append(p.voice)
			icon.Append(p.video)
			p.title = gtk.NewLabel("")
			p.title.AddCSSClass("call-card-title")
			p.title.SetXAlign(0)
			p.detail = gtk.NewLabel("")
			p.detail.AddCSSClass("call-card-detail")
			p.detail.SetXAlign(0)
			col := gtk.NewBox(gtk.OrientationVertical, 2)
			col.Append(p.title)
			col.Append(p.detail)
			p.root.Append(icon)
			p.root.Append(col)
			return p
		}})
}

func (p *callCard) Root() gtk.Widgetter { return p.root }

func (p *callCard) sameBinding(prev, next BubbleBinding) bool {
	return prev.Host == next.Host &&
		prev.Chat.ID == next.Chat.ID &&
		prev.Chat.Kind == next.Chat.Kind &&
		prev.Msg.ChatID == next.Msg.ChatID &&
		prev.Msg.Kind == next.Msg.Kind &&
		prev.Msg.Deleted == next.Msg.Deleted &&
		prev.Msg.Text == next.Msg.Text
}
func (p *callCard) Bind(b BubbleBinding) bool {
	title, detail, _ := strings.Cut(b.Msg.Text, "\n")
	p.title.SetText(title)
	video := strings.Contains(strings.ToLower(title), "video")
	p.voice.SetVisible(!video)
	p.video.SetVisible(video)
	p.chat = b.Chat
	if p.chat.ID == "" {
		p.chat.ID = b.Msg.ChatID
	}
	p.callbackVideo = video && callVideoService(p.h) != nil
	p.callback = detail == "Click to call back" && callService(p.h) != nil &&
		(p.chat.Kind == model.ChatDirect || callGroupChat(p.chat) && callGroupService(p.h) != nil)
	tip := ""
	switch {
	case detail != "Click to call back":
	case !p.callback:
		detail = "Missed"
	case p.callbackVideo:
		detail = i18n.T("Call back with video") // turns the camera on
		tip = detail
	case video:
		detail = i18n.T("Call back by voice")
		tip = detail
	default:
		tip = i18n.T("Call back")
	}
	p.detail.SetText(detail)
	setClass(&p.root.Widget, "call-back", p.callback)
	p.root.SetTooltipText(tip)
	setClass(&p.root.Widget, "missed", strings.HasPrefix(title, "Missed"))
	return true
}
func (p *callCard) Unbind() {
	p.chat = model.Chat{}
	p.callback, p.callbackVideo = false, false
}
