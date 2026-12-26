//go:build !windows

package gtkui

import (
	"fmt"

	"github.com/godbus/dbus/v5"
	"github.com/lugvitc/whats4linux/internal/accounts"
)

func setAccountAppUserModelID(_ string) {}

func applyAppIconBadge(u *ui, unread int) {
	if u == nil {
		return
	}
	conn, err := dbus.SessionBus()
	if err != nil {
		return
	}
	desktop := fmt.Sprintf("application://%s.desktop", accounts.AppIDFor(AppID, u.opts.AccountID))
	props := map[string]dbus.Variant{
		"count":         dbus.MakeVariant(int64(unread)),
		"count-visible": dbus.MakeVariant(unread > 0),
	}
	_ = conn.Emit(dbus.ObjectPath("/com/canonical/unity/launcherentry"), "com.canonical.Unity.LauncherEntry.Update", desktop, props)
}
