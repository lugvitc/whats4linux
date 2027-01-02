package gtkui

// Settings → General (React GeneralSettingsScreen.tsx): start at login,
// minimize to tray, the tray icon, language, font size, the zoom hint, and the GSK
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
	sc.build(col, settingsGeneralRows(sc.Host))
	return col
}

func settingsGeneralRows(*Host) []settingsRow {
	var rows []settingsRow
	if linuxDesktop {
		rows = append(rows, settingsToggleRow("start-at-login", i18n.Tf("Start %s at login", appName), "",
			func(s model.Settings) bool { return s.StartAtLogin },
			func(s *model.Settings, on bool) { s.StartAtLogin = on }, settingsToggleOpts{errText: startAtLoginSaveError}))
		rows = append(rows, settingsToggleRow("start-in-tray", i18n.T("Start in tray at login"), "",
			func(s model.Settings) bool { return s.StartInTray },
			func(s *model.Settings, on bool) { s.StartInTray = on }, settingsToggleOpts{errText: startAtLoginSaveError}))
	}
	if linuxDesktop || startNativeTray != nil {
		rows = append(rows, settingsToggleRow("minimize-to-tray", i18n.T("Minimize to system tray"), i18n.Tf("Keep %s running when you close the window", appName),
			func(s model.Settings) bool { return s.MinimizeToTray },
			func(s *model.Settings, on bool) { s.MinimizeToTray = on }, settingsToggleOpts{}))
		icons := make([]string, len(model.TrayIcons))
		for i, icon := range model.TrayIcons {
			icons[i] = view.TrayIconLabel(icon)
		}
		rows = append(rows, settingsDropdownRow("tray-icon", i18n.T("Tray icon"), icons,
			func(s model.Settings) int { return slices.Index(model.TrayIcons, s.TrayIcon) },
			func(s *model.Settings, i int) { s.TrayIcon = model.TrayIcons[i] }))
	}

	langs := languageOptions()
	names := make([]string, len(langs))
	for i, l := range langs {
		names[i] = l.Name
	}
	scales := model.FontScales
	sizes := make([]string, len(scales))
	for i, p := range scales {
		sizes[i] = view.FontScaleLabel(p)
	}
	renderers := make([]string, len(view.Renderers))
	for i, r := range view.Renderers {
		renderers[i] = view.RendererLabel(r)
	}
	return append(rows,
		settingsDropdownRow("language", i18n.T("Language"), names,
			func(s model.Settings) int { return languageIndex(langs, s.Language) },
			func(s *model.Settings, i int) { s.Language = langs[i].Tag }), // always the code
		settingsDropdownRow("font-size", i18n.T("Font size"), sizes,
			func(s model.Settings) int { return slices.Index(scales, s.FontScale) },
			func(s *model.Settings, i int) { s.FontScale = scales[i] }),
		settingsTextRow(i18n.T("Use Ctrl + / - to increase or decrease font size")),
		settingsDropdownRow("renderer", i18n.T("Renderer"), renderers,
			func(s model.Settings) int { return slices.Index(view.Renderers, s.Renderer) },
			func(s *model.Settings, i int) { s.Renderer = view.Renderers[i] }),
		settingsTextRow(i18n.T("Applies after restart. The GSK_RENDERER environment variable overrides it."), "settings-row-desc"),
	)
}

// languageOptions is what the language setting offers.
func languageOptions() []i18n.Language {
	return append([]i18n.Language{{Tag: model.LanguageSystem, Name: i18n.T("System default")}}, i18n.Languages()...)
}

// languageIndex is the entry of langs a saved language selects: a code or
// a display name in any letter case (i18n.Normalize); -1 for none.
func languageIndex(langs []i18n.Language, v string) int {
	tag := i18n.Normalize(v)
	return slices.IndexFunc(langs, func(l i18n.Language) bool {
		return tag != "" && (strings.EqualFold(l.Tag, tag) || strings.EqualFold(l.Name, tag))
	})
}
