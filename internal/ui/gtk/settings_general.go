package gtkui

// Settings → General (React GeneralSettingsScreen.tsx): start at login,
// minimize to tray, language, font size, the zoom hint, and the GSK
// renderer (applies after a restart).

import (
	"slices"
	"strings"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

func newSettingsGeneral(sc *settingsCtx) gtk.Widgetter {
	col := newSettingsColumn("settings-general")
	if linuxDesktop {
		col.Append(sc.toggle(i18n.T("Start Whatsapp at login"), "",
			func(s model.Settings) bool { return s.StartAtLogin },
			func(s *model.Settings, on bool) { s.StartAtLogin = on }, settingsToggleOpts{errText: startAtLoginSaveError}).Widget())
	}
	if linuxDesktop || startNativeTray != nil {
		col.Append(sc.toggle(i18n.T("Minimize to system tray"), i18n.T("Keep Whatsapp running after closing the application window"),
			func(s model.Settings) bool { return s.MinimizeToTray },
			func(s *model.Settings, on bool) { s.MinimizeToTray = on }, settingsToggleOpts{}).Widget())
	}

	langs := i18n.Languages()
	names := make([]string, len(langs))
	for i, l := range langs {
		names[i] = l.Name
	}
	col.Append(sc.dropdown(i18n.T("Language"), names,
		func(s model.Settings) int { return languageIndex(langs, s.Language) },
		func(s *model.Settings, i int) { s.Language = langs[i].Tag }).Widget()) // always the code

	scales := model.FontScales
	labels := make([]string, len(scales))
	for i, p := range scales {
		labels[i] = view.FontScaleLabel(p)
	}
	col.Append(sc.dropdown(i18n.T("Font Size"), labels,
		func(s model.Settings) int { return slices.Index(scales, s.FontScale) },
		func(s *model.Settings, i int) { s.FontScale = scales[i] }).Widget())
	col.Append(newSettingsParagraph(i18n.T("Use Ctrl + / - to increase or decrease font size")))

	rlabels := make([]string, len(view.Renderers))
	for i, r := range view.Renderers {
		rlabels[i] = view.RendererLabel(r)
	}
	col.Append(sc.dropdown(i18n.T("Renderer"), rlabels,
		func(s model.Settings) int { return slices.Index(view.Renderers, s.Renderer) },
		func(s *model.Settings, i int) { s.Renderer = view.Renderers[i] }).Widget())
	hint := newSettingsParagraph(i18n.T("Applies after restart. The GSK_RENDERER environment variable overrides it."))
	hint.AddCSSClass("settings-row-desc")
	col.Append(hint)
	return col
}

// languageIndex is the entry of langs a saved language selects: a code or
// a display name in any letter case (i18n.Normalize); -1 for none.
func languageIndex(langs []i18n.Language, v string) int {
	tag := i18n.Normalize(v)
	return slices.IndexFunc(langs, func(l i18n.Language) bool {
		return tag != "" && (strings.EqualFold(l.Tag, tag) || strings.EqualFold(l.Name, tag))
	})
}
