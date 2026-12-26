package fake

import (
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Scenario "m4" (media): the default fixtures plus a direct chat with every
// kind of media (ready to show) and a group with the download states. All
// files are generated into Options.MediaDir; videos and GIFs use the
// embedded sample.webm (320×240, 1 s, no audio).
const (
	M4ChatID  = "919800040001@s.whatsapp.net" // Leo Park: one message per media kind
	M4GroupID = "120363025550040001@g.us"     // Photo Club: download states

	// M4ChatID (Ready unless noted)
	M4MsgImage           = "m4-image"          // 640×360 PNG, caption with bold/italic
	M4MsgImagePortrait   = "m4-image-portrait" // 360×640 PNG
	M4MsgImageTiny       = "m4-image-tiny"     // 8×8 PNG
	M4MsgSticker         = "m4-sticker"        // 512×512 transparent PNG
	M4MsgStickerAnimated = "m4-sticker-anim"   // 160×160 animated WebP (8 frames)
	M4MsgGIF             = "m4-gif"            // GIF video (sample.webm)
	M4MsgVideo           = "m4-video"          // video (sample.webm) with caption
	M4MsgVoice           = "m4-voice"          // voice note, 0:07 WAV
	M4MsgAudio           = "m4-audio"          // audio file, 3:12 WAV
	M4MsgDoc             = "m4-doc"            // PDF "Quarterly_Report_Q3_2026.pdf"
	M4MsgDocLongName     = "m4-doc-long-name"  // PDF with a 120-character name, Remote

	// M4GroupID
	M4MsgRemote       = "m4-remote"         // 800×600 image, Remote (thumbnail only)
	M4MsgDownloading  = "m4-downloading"    // 640×480 image, Downloading 40 %
	M4MsgFailed       = "m4-failed"         // 480×480 image, Failed; the next fetch fails once more, then works
	M4MsgExpired      = "m4-expired"        // 640×427 image, Expired (thumbnail only): FetchMedia → ErrExpired
	M4MsgImageNoThumb = "m4-image-no-thumb" // 720×540 image, Remote, no embedded preview
)

// M4DocLongName is the file name of M4MsgDocLongName.
const M4DocLongName = "Annual_General_Meeting_Minutes_and_Financial_Statements_for_the_Fiscal_Year_2025-2026_FINAL_v3_signed (1).pdf"

func addM4(f *fx) {
	addM4Chat(f)
	addM4Group(f)
	f.asset("cover-aaraav-1.png", genPNG(960, 320, f.seed, 61, false))
	f.sc.x.business = &model.BusinessProfile{
		JID:          selfJID,
		Description:  "Small-batch coffee and handmade ceramics. Roasted every Tuesday.",
		Address:      "14 Linking Road, Bandra West, Mumbai 400050",
		Email:        "hello@aaraav.studio",
		Websites:     []string{"https://aaraav.studio", "https://instagram.com/aaraav.studio"},
		CoverPhotoID: "cover-aaraav-1",
		Categories: []model.BusinessCategory{
			{ID: "1", Name: "Coffee shop"},
			{ID: "2", Name: "Home goods store"},
		},
		BusinessHoursTimeZone: "Asia/Kolkata",
		BusinessHours: []model.BusinessHoursConfig{
			{DayOfWeek: "mon", Mode: "specific_hours", OpenTime: "540", CloseTime: "1260"},
			{DayOfWeek: "tue", Mode: "specific_hours", OpenTime: "540", CloseTime: "1260"},
			{DayOfWeek: "wed", Mode: "specific_hours", OpenTime: "540", CloseTime: "1260"},
			{DayOfWeek: "thu", Mode: "specific_hours", OpenTime: "540", CloseTime: "1260"},
			{DayOfWeek: "fri", Mode: "specific_hours", OpenTime: "540", CloseTime: "1260"},
			{DayOfWeek: "sat", Mode: "specific_hours", OpenTime: "600", CloseTime: "1320"},
			{DayOfWeek: "sun", Mode: "appointment_only"},
		},
	}
	f.sc.x.contacts[selfJID] = model.ContactInfo{
		JID:      selfJID,
		Name:     selfProfileName,
		PushName: selfProfileName,
		Phone:    phoneOf(selfJID),
		About:    "Designing calm, useful things.",
	}
}

func addM4Chat(f *fx) {
	leo := person{M4ChatID, "Leo Park"}
	c := M4ChatID
	ready := model.MediaReady

	md, p := f.image("m4-image", 640, 360, 41, ready)
	image := f.mediaMsg(c, M4MsgImage, leo, 50*mins, model.KindImage, "*Sunset* at _Marine Drive_ \U0001F305", md, p)
	md, p = f.image("m4-image-portrait", 360, 640, 42, ready)
	portrait := f.mediaMsg(c, M4MsgImagePortrait, me, 48*mins, model.KindImage, "", md, p)
	md, p = f.image("m4-image-tiny", 8, 8, 43, ready)
	tiny := f.mediaMsg(c, M4MsgImageTiny, leo, 46*mins, model.KindImage, "", md, p)
	sticker := f.asset("m4-sticker.png", genPNG(512, 512, f.seed, 44, true))
	stickerMsg := f.mediaMsg(c, M4MsgSticker, leo, 44*mins, model.KindSticker, "", model.Media{
		Mime: "image/png", Width: 512, Height: 512, Size: int64(len(f.sc.x.assets["m4-sticker.png"])), State: ready,
	}, sticker)
	animSticker := f.asset("m4-sticker-anim.webp", stickerAnimWebP)
	stickerAnim := f.mediaMsg(c, M4MsgStickerAnimated, me, 42*mins, model.KindSticker, "", model.Media{
		Mime: "image/webp", Width: stickerAnimSide, Height: stickerAnimSide, Size: int64(len(stickerAnimWebP)), State: ready,
	}, animSticker)
	md, p = f.video("m4-gif", 45, true, ready)
	gif := f.mediaMsg(c, M4MsgGIF, me, 40*mins, model.KindVideo, "", md, p)
	md, p = f.video("m4-video", 46, false, ready)
	video := f.mediaMsg(c, M4MsgVideo, leo, 36*mins, model.KindVideo, "Test pattern from the new camera \U0001F3A5", md, p)
	md, p = f.audio("m4-voice", 7*time.Second, true, ready)
	voice := f.mediaMsg(c, M4MsgVoice, leo, 30*mins, model.KindAudio, "", md, p)
	md, p = f.audio("m4-audio", 3*time.Minute+12*time.Second, false, ready)
	md.FileName = "Morning Raga.wav"
	audio := f.mediaMsg(c, M4MsgAudio, me, 25*mins, model.KindAudio, "", md, p)
	md, p = f.pdf("m4-doc", "Quarterly_Report_Q3_2026.pdf", ready)
	doc := f.mediaMsg(c, M4MsgDoc, leo, 20*mins, model.KindDocument, "Numbers for Thursday", md, p)
	md, p = f.pdf("m4-doc-long-name", M4DocLongName, model.MediaRemote)
	long := f.mediaMsg(c, M4MsgDocLongName, leo, 18*mins, model.KindDocument, "", md, p)

	f.chat(model.Chat{ID: c, Name: leo.name, Unread: 3}, []model.Message{
		f.msg("m4-c-01", me, 55*mins, "Send me the pictures from yesterday?"),
		image, portrait, tiny, stickerMsg, stickerAnim, gif, video, voice, audio, doc, long,
		reply(f.msg("m4-reply-image", me, 15*mins, "That sunset \U0001F60D"), image),
	})
}

func addM4Group(f *fx) {
	g := M4GroupID
	ines := person{"919800040101@s.whatsapp.net", "Ines Duarte"}
	rafael := person{"919800040102@s.whatsapp.net", "Rafael Lima"}
	yuki := person{"919800040103@s.whatsapp.net", "Yuki Sato"}

	md, p := f.image("m4-remote", 800, 600, 51, model.MediaRemote)
	remote := f.mediaMsg(g, M4MsgRemote, ines, 3*hour, model.KindImage, "Morning light at the lake", md, p)
	md, p = f.image("m4-downloading", 640, 480, 52, model.MediaDownloading)
	md.Progress = 40
	downloading := f.mediaMsg(g, M4MsgDownloading, rafael, 2*hour, model.KindImage, "", md, p)
	md, p = f.image("m4-failed", 480, 480, 53, model.MediaFailed)
	failed := f.mediaMsg(g, M4MsgFailed, yuki, time.Hour, model.KindImage, "Macro shot, f/2.8", md, p)
	md, p = f.image("m4-expired", 640, 427, 54, model.MediaExpired)
	expired := f.mediaMsg(g, M4MsgExpired, ines, 40*mins, model.KindImage, "", md, p)
	md, p = f.image("m4-image-no-thumb", 720, 540, 56, model.MediaRemote)
	md.ThumbPath = "" // no embedded preview: the placeholder shows until downloaded
	noThumb := f.mediaMsg(g, M4MsgImageNoThumb, yuki, 30*mins, model.KindImage, "", md, p)
	md, p = f.video("m4-group-video", 55, false, model.MediaRemote)
	video := f.mediaMsg(g, "m4-group-video", rafael, 20*mins, model.KindVideo, "Timelapse test", md, p)

	f.group(model.Chat{ID: g, Name: "Photo Club \U0001F4F7", Unread: 5}, model.GroupInfo{
		Topic:     "Weekly photo walks. Share your best shot of the week!",
		OwnerJID:  ines.jid,
		CreatedAt: f.at(200 * day),
	}, []model.Member{
		selfMember(false),
		{JID: ines.jid, Name: ines.name, Phone: phoneOf(ines.jid), IsAdmin: true, IsSuperAdmin: true},
		member(rafael.jid, rafael.name, false),
		member(yuki.jid, yuki.name, false),
	}, []model.Message{
		f.msg("m4-g-01", ines, 4*hour, "This week's theme: *light* \U0001F4A1"),
		remote, downloading, failed, expired, noThumb, video,
		f.msg("m4-g-02", yuki, 10*mins, "Love these!"),
	})
}
