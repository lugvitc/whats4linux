package gtkui

import (
	"math"

	"github.com/diamondburned/gotk4/pkg/cairo"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Chat view icons copied from frontend/src/assets/svgs/chat_icons.tsx,
// chat_info_icons.tsx and ChatHeader.tsx; drawn with the shared
// parseSVGPath/newIcon helpers (svgpath.go, icons.go).
var (
	// Rounded paper plane. The inset on the left centres its visual weight.
	iconChatSend   = iconDef{24, "M4.8 2.9C3.6 2.35 2.4 3.34 2.73 4.62L4.32 10.7L14.45 12L4.32 13.3L2.73 19.38C2.4 20.66 3.6 21.65 4.8 21.1L22.04 13.24C23.13 12.74 23.13 11.26 22.04 10.76Z"}
	iconChatEmoji  = iconDef{24, "M9 2h6a7 7 0 0 1 7 7v4q0 2-2 4l-3 3q-2 2-4 2H9a7 7 0 0 1-7-7V9a7 7 0 0 1 7-7ZM9 4a5 5 0 0 0-5 5v6a5 5 0 0 0 5 5h3v-3a6 6 0 0 1-5.5-3.5l1.8-.9Q10 15 12.4 15q1-3 4.6-3h3V9a5 5 0 0 0-5-5ZM14 19.5l5.5-5.5H17a3 3 0 0 0-3 3ZM9 8a1.25 1.25 0 1 1 0 2.5A1.25 1.25 0 1 1 9 8ZM15 8a1.25 1.25 0 1 1 0 2.5A1.25 1.25 0 1 1 15 8Z"}
	iconChatAttach = iconDef{24, "M6 7a5 5 0 0 1 10 0v9a3 3 0 0 1-6 0V7h2v9a1 1 0 0 0 2 0V7a3 3 0 0 0-6 0v9a5 5 0 0 0 10 0V7h2v9a7 7 0 0 1-14 0Z"}
	iconChatPhone  = iconDef{24, "M19.95 21q-3.225 0-6.287-1.438-3.063-1.437-5.425-3.8-2.363-2.362-3.8-5.425Q3 7.275 3 4.05q0-.45.3-.75t.75-.3H8.1q.35 0 .613.213.262.212.337.537l.787 3.45q.05.2-.012.387-.063.188-.238.338l-2.65 2.65q1.15 2 2.8 3.65t3.675 2.775l2.65-2.625q.15-.15.35-.225.2-.075.4-.025l3.375.8q.35.075.563.337.212.263.212.613v4.05q0 .45-.3.75t-.75.3Z"}
	iconChatInfo   = iconDef{24, "M12 2C6.48 2 2 6.48 2 12s4.48 10 10 10 10-4.48 10-10S17.52 2 12 2zm1 15h-2v-6h2v6zm0-8h-2V7h2v2z"}
	// chat_icons.tsx UserAvatar (48×48 viewBox).
	iconChatUser      = iconDef{48, "M24 23q-1.857 0-3.178-1.322Q19.5 20.357 19.5 18.5t1.322-3.178T24 14t3.178 1.322Q28.5 16.643 28.5 18.5t-1.322 3.178T24 23m-6.75 10q-.928 0-1.59-.66-.66-.662-.66-1.59v-.9q0-.956.492-1.758A3.3 3.3 0 0 1 16.8 26.87a16.7 16.7 0 0 1 3.544-1.308q1.8-.435 3.656-.436 1.856 0 3.656.436T31.2 26.87q.816.422 1.308 1.223T33 29.85v.9q0 .928-.66 1.59-.662.66-1.59.66z"}
	iconChatForwarded = iconDef{24, "M19.175 11L15.3 7.12505C15.1 6.92505 15 6.68755 15 6.41255C15 6.13755 15.1 5.90005 15.3 5.70005C15.5 5.51672 15.7375 5.42505 16.0125 5.42505C16.2875 5.42505 16.5167 5.51672 16.7 5.70005L21.3 10.3C21.4 10.4 21.4708 10.5084 21.5125 10.625C21.5542 10.7417 21.575 10.8667 21.575 11C21.575 11.1334 21.5542 11.2584 21.5125 11.375C21.4708 11.4917 21.4 11.6 21.3 11.7L16.7 16.3C16.5 16.5 16.2667 16.5959 16 16.5875C15.7333 16.5792 15.5 16.4834 15.3 16.3C15.1 16.1 14.9958 15.8667 14.9875 15.6C14.9792 15.3334 15.075 15.1 15.275 14.9L19.175 11ZM13.175 12H7C6.16667 12 5.45833 12.2917 4.875 12.875C4.29167 13.4584 4 14.1667 4 15V18C4 18.2834 3.90417 18.5209 3.7125 18.7125C3.52083 18.9042 3.28333 19 3 19C2.71667 19 2.47917 18.9042 2.2875 18.7125C2.09583 18.5209 2 18.2834 2 18V15C2 13.6167 2.4875 12.4375 3.4625 11.4625C4.4375 10.4875 5.61667 10 7 10H13.175L10.3 7.12505C10.1 6.92505 10 6.68755 10 6.41255C10 6.13755 10.1 5.90005 10.3 5.70005C10.5 5.51672 10.7375 5.42505 11.0125 5.42505C11.2875 5.42505 11.5167 5.51672 11.7 5.70005L16.3 10.3C16.4 10.4 16.4708 10.5084 16.5125 10.625C16.5542 10.7417 16.575 10.8667 16.575 11C16.575 11.1334 16.5542 11.2584 16.5125 11.375C16.4708 11.4917 16.4 11.6 16.3 11.7L11.7 16.3C11.5 16.5 11.2667 16.5959 11 16.5875C10.7333 16.5792 10.5 16.4834 10.3 16.3C10.1 16.1 9.99583 15.8667 9.9875 15.6C9.97917 15.3334 10.075 15.1 10.275 14.9L13.175 12Z"}

	// BlueTickIcon (16×15 viewBox): right check then left check.
	doubleTickPath = "M15.01 3.316l-.478-.372a.365.365 0 0 0-.51.063L8.666 9.879a.32.32 0 0 1-.484.033l-.358-.325a.319.319 0 0 0-.484.032l-.378.483a.418.418 0 0 0 .036.541l1.32 1.266c.143.14.361.125.484-.033l6.272-8.048a.366.366 0 0 0-.064-.512zm-4.1 0l-.478-.372a.365.365 0 0 0-.51.063L4.566 9.879a.32.32 0 0 1-.484.033L1.891 7.769a.366.366 0 0 0-.515.006l-.423.433a.364.364 0 0 0 .006.514l3.258 3.185c.143.14.361.125.484-.033l6.272-8.048a.365.365 0 0 0-.063-.51z"
	// Single tick: the left check of BlueTickIcon, shifted right by 2.05 to
	// centre it in the 16×15 box.
	singleTickPath = "M12.96 3.316l-.478-.372a.365.365 0 0 0-.51.063L6.616 9.879a.32.32 0 0 1-.484.033L3.941 7.769a.366.366 0 0 0-.515.006l-.423.433a.364.364 0 0 0 .006.514l3.258 3.185c.143.14.361.125.484-.033l6.272-8.048a.365.365 0 0 0-.063-.51z"

	doubleTickOps = mustSVGPath(doubleTickPath)
	singleTickOps = mustSVGPath(singleTickPath)
)

// mustSVGPath parses a compile-time icon path and panics if it is invalid.
func mustSVGPath(d string) []pathOp {
	ops, err := parseSVGPath(d)
	if err != nil {
		panic(err)
	}
	return ops
}

// drawStatusIcon draws the delivery indicator for st into a w×h area in
// rgba: a clock for pending (ClockPendingIcon, 16×16 viewBox) and one or two
// checks for sent/delivered/read (16×15 viewBox).
func drawStatusIcon(cr *cairo.Context, st model.MessageStatus, w, h int, rgba [4]float64) {
	switch st {
	case model.StatusPending:
		const box = 16.0
		s := math.Min(float64(w), float64(h)) / box
		cr.Save()
		defer cr.Restore()
		cr.Translate((float64(w)-box*s)/2, (float64(h)-box*s)/2)
		cr.Scale(s, s)
		cr.SetSourceRGBA(rgba[0], rgba[1], rgba[2], rgba[3])
		// circle r=7 and hands "M8 4v4l3 1.5", stroke 1.5.
		cr.SetLineWidth(1.5)
		cr.SetLineCap(cairo.LineCapRound)
		cr.Arc(8, 8, 7, 0, 2*math.Pi)
		cr.Stroke()
		cr.MoveTo(8, 4)
		cr.LineTo(8, 8)
		cr.LineTo(11, 9.5)
		cr.Stroke()
	case model.StatusSent:
		paintIcon(cr, singleTickOps, 16, w, h, rgba)
	case model.StatusFailed, model.StatusUnconfirmed:
		// Circled exclamation mark (Material "error_outline" proportions).
		const box = 16.0
		s := math.Min(float64(w), float64(h)) / box
		cr.Save()
		defer cr.Restore()
		cr.Translate((float64(w)-box*s)/2, (float64(h)-box*s)/2)
		cr.Scale(s, s)
		cr.SetSourceRGBA(rgba[0], rgba[1], rgba[2], rgba[3])
		cr.SetLineWidth(1.5)
		cr.Arc(8, 8, 7, 0, 2*math.Pi)
		cr.Stroke()
		cr.SetLineCap(cairo.LineCapRound)
		cr.SetLineWidth(1.8)
		cr.MoveTo(8, 4.2)
		cr.LineTo(8, 9)
		cr.Stroke()
		cr.Arc(8, 11.6, 1.05, 0, 2*math.Pi)
		cr.Fill()
	default:
		paintIcon(cr, doubleTickOps, 16, w, h, rgba)
	}
}
