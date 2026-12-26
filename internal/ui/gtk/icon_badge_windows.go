//go:build windows

package gtkui

/*
#cgo pkg-config: gtk4
#cgo LDFLAGS: -lgdi32 -lole32 -luuid -lshell32 -luser32
#define WIN32_LEAN_AND_MEAN
#include <stdint.h>
#include <windows.h>
#include <shobjidl.h>
#include <shellapi.h>
#include <gtk/gtk.h>
#include <gdk/win32/gdkwin32.h>

static HICON w4l_icon_from_bgra(const unsigned char *bgra, int size) {
	BITMAPV5HEADER bi;
	ZeroMemory(&bi, sizeof(bi));
	bi.bV5Size = sizeof(BITMAPV5HEADER);
	bi.bV5Width = size;
	bi.bV5Height = -size; // top-down
	bi.bV5Planes = 1;
	bi.bV5BitCount = 32;
	bi.bV5Compression = BI_BITFIELDS;
	bi.bV5RedMask   = 0x00FF0000;
	bi.bV5GreenMask = 0x0000FF00;
	bi.bV5BlueMask  = 0x000000FF;
	bi.bV5AlphaMask = 0xFF000000;

	void *bits = NULL;
	HDC hdc = GetDC(NULL);
	HBITMAP color = CreateDIBSection(hdc, (BITMAPINFO*)&bi, DIB_RGB_COLORS, &bits, NULL, 0);
	ReleaseDC(NULL, hdc);
	if (!color || !bits) {
		if (color) DeleteObject(color);
		return NULL;
	}
	memcpy(bits, bgra, (size_t)size * (size_t)size * 4);
	HBITMAP mask = CreateBitmap(size, size, 1, 1, NULL);
	ICONINFO ii;
	ZeroMemory(&ii, sizeof(ii));
	ii.fIcon = TRUE;
	ii.hbmColor = color;
	ii.hbmMask = mask;
	HICON icon = CreateIconIndirect(&ii);
	DeleteObject(color);
	if (mask) DeleteObject(mask);
	return icon;
}

static void w4l_set_app_user_model_id(const WCHAR *id) {
	if (id && id[0]) {
		SetCurrentProcessExplicitAppUserModelID(id);
	}
}

static const CLSID w4l_CLSID_TaskbarList = {0x56fdf344, 0xfd6d, 0x11d0, {0x95,0x8a,0x00,0x60,0x97,0xc9,0xa0,0x90}};
static const IID w4l_IID_ITaskbarList3   = {0xea1afb91, 0x9e28, 0x4b86, {0x90,0xe9,0x9e,0x9f,0x8a,0x5e,0xef,0xaf}};

static void w4l_set_taskbar_overlay(uintptr_t window, HICON icon, const WCHAR *desc) {
	GdkSurface *surface = gtk_native_get_surface(GTK_NATIVE((gpointer)window));
	if (!surface || !GDK_IS_WIN32_SURFACE(surface)) return;
	HWND hwnd = gdk_win32_surface_get_handle(surface);
	if (!hwnd) return;
	ITaskbarList3 *tbl = NULL;
	HRESULT hr = CoCreateInstance(&w4l_CLSID_TaskbarList, NULL, CLSCTX_INPROC_SERVER, &w4l_IID_ITaskbarList3, (void**)&tbl);
	if (SUCCEEDED(hr) && tbl) {
		tbl->lpVtbl->HrInit(tbl);
		tbl->lpVtbl->SetOverlayIcon(tbl, hwnd, icon, desc ? desc : L"");
		tbl->lpVtbl->Release(tbl);
	}
}
*/
import "C"

import (
	"unsafe"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/lugvitc/whats4linux/internal/accounts"
	"golang.org/x/sys/windows"
)

var (
	lastOverlayIcon  C.HICON
	lastTrayIcon     C.HICON
	updateNativeTray func(icon uintptr, tip string)
)

func setAccountAppUserModelID(accountID string) {
	id := accounts.AppIDFor(AppID, accountID)
	p, err := windows.UTF16PtrFromString(id)
	if err == nil {
		C.w4l_set_app_user_model_id((*C.WCHAR)(unsafe.Pointer(p)))
	}
}

func makeHIcon(bgra []byte, size int) C.HICON {
	if len(bgra) == 0 {
		return nil
	}
	return C.w4l_icon_from_bgra((*C.uchar)(unsafe.Pointer(&bgra[0])), C.int(size))
}

func applyAppIconBadge(u *ui, unread int) {
	if u == nil {
		return
	}
	tip := formatTrayTip(u.opts.AccountID, u.opts.AccountName, unread)

	// 1. Update tray icon with account color tint + unread badge pill.
	if updateNativeTray != nil {
		trayBGRA := renderTrayIconBGRA(32, u.opts.AccountColor, unread)
		hIcon := makeHIcon(trayBGRA, 32)
		if hIcon != nil {
			updateNativeTray(uintptr(unsafe.Pointer(hIcon)), tip)
			if lastTrayIcon != nil {
				C.DestroyIcon(lastTrayIcon)
			}
			lastTrayIcon = hIcon
		}
	}

	// 2. Update Windows taskbar button overlay icon with unread count badge.
	if u.window == nil || !u.window.Realized() {
		return
	}
	winPtr := C.uintptr_t(coreglib.InternObject(u.window).Native())
	if unread <= 0 {
		C.w4l_set_taskbar_overlay(winPtr, nil, nil)
		if lastOverlayIcon != nil {
			C.DestroyIcon(lastOverlayIcon)
			lastOverlayIcon = nil
		}
		return
	}
	badgeBGRA := renderOverlayBadgeBGRA(32, unread)
	hOverlay := makeHIcon(badgeBGRA, 32)
	if hOverlay != nil {
		descPtr, _ := windows.UTF16PtrFromString(appIconBadgeText(unread) + " unread")
		C.w4l_set_taskbar_overlay(winPtr, hOverlay, (*C.WCHAR)(unsafe.Pointer(descPtr)))
		if lastOverlayIcon != nil {
			C.DestroyIcon(lastOverlayIcon)
		}
		lastOverlayIcon = hOverlay
	}
}
