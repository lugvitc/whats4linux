package gtkui

/*
#cgo LDFLAGS: -lshell32 -luser32
#define WIN32_LEAN_AND_MEAN
#include <stdint.h>
#include <windows.h>
#include <shellapi.h>
#include <gio/gio.h>

// A hidden top-level window gets Explorer's TaskbarCreated broadcast as
// well as our notification callbacks. GTK pumps its messages on the UI thread.
typedef struct {
 NOTIFYICONDATAW icon;
 HMENU menu;
 UINT restart;
 GActionGroup *actions;
} W4LTray;

enum { W4L_NOTIFY=WM_APP+1, W4L_SHOW=1, W4L_HIDE, W4L_QUIT };

static LRESULT CALLBACK w4l_tray_proc(HWND hwnd, UINT msg, WPARAM wp, LPARAM lp) {
 W4LTray *t=(W4LTray*)GetWindowLongPtrW(hwnd, GWLP_USERDATA);
 if(!t) return DefWindowProcW(hwnd,msg,wp,lp);
 if(msg == t->restart && t->restart != 0) {
  if(!Shell_NotifyIconW(NIM_ADD,&t->icon))
   g_action_group_activate_action(t->actions,"tray-lost",NULL);
  else
   g_action_group_activate_action(t->actions,"tray-ready",NULL);
  return 0;
 }
 if(msg==WM_CLOSE) return 0;
 if(msg!=W4L_NOTIFY) return DefWindowProcW(hwnd,msg,wp,lp);
 UINT item=0;
 if(lp==WM_LBUTTONUP) item=W4L_SHOW;
 if(lp==WM_RBUTTONUP) {
  POINT pt;
  if(!GetCursorPos(&pt)) return 0;
  SetForegroundWindow(hwnd);
  item=TrackPopupMenu(t->menu,TPM_RETURNCMD|TPM_RIGHTBUTTON,pt.x,pt.y,0,hwnd,NULL);
  PostMessageW(hwnd,WM_NULL,0,0);
 }
 if(item==W4L_SHOW) g_action_group_activate_action(t->actions,"tray-show",NULL);
 if(item==W4L_HIDE) g_action_group_activate_action(t->actions,"tray-hide",NULL);
 if(item==W4L_QUIT) g_action_group_activate_action(t->actions,"tray-quit",NULL);
 return 0;
}

static void w4l_tray_free(W4LTray *t) {
 if(t->icon.hWnd) {
  SetWindowLongPtrW(t->icon.hWnd,GWLP_USERDATA,0);
  Shell_NotifyIconW(NIM_DELETE,&t->icon);
  DestroyWindow(t->icon.hWnd);
 }
 if(t->menu) DestroyMenu(t->menu);
 g_free(t);
}

// The icon with this number in the executable's resources (build-windows.sh).
static HICON w4l_tray_icon(int id) {
 return LoadImageW(GetModuleHandleW(NULL),MAKEINTRESOURCEW(id),IMAGE_ICON,
     GetSystemMetrics(SM_CXSMICON),GetSystemMetrics(SM_CYSMICON),LR_SHARED);
}

// An icon the executable lacks leaves the one shown.
static void w4l_tray_set_icon(W4LTray *t, int id) {
 HICON icon=w4l_tray_icon(id);
 if(!icon || icon==t->icon.hIcon) return;
 t->icon.hIcon=icon;
 Shell_NotifyIconW(NIM_MODIFY,&t->icon);
}

static W4LTray *w4l_tray_new(uintptr_t app, const WCHAR *show, const WCHAR *hide, const WCHAR *quit) {
 HINSTANCE instance=GetModuleHandleW(NULL);
 WNDCLASSW cls={0};
 cls.hInstance=instance;
 cls.lpfnWndProc=w4l_tray_proc;
 cls.lpszClassName=L"Whats4LinuxTray";
 if(!RegisterClassW(&cls) && GetLastError()!=ERROR_CLASS_ALREADY_EXISTS) return NULL;
 W4LTray *t=g_new0(W4LTray,1);
 t->actions=G_ACTION_GROUP((gpointer)app);
 t->restart=RegisterWindowMessageW(L"TaskbarCreated");
 t->menu=CreatePopupMenu();
 if(!t->menu || !AppendMenuW(t->menu,MF_STRING,W4L_SHOW,show) ||
    !AppendMenuW(t->menu,MF_STRING,W4L_HIDE,hide) ||
    !AppendMenuW(t->menu,MF_SEPARATOR,0,NULL) ||
    !AppendMenuW(t->menu,MF_STRING,W4L_QUIT,quit)) goto fail;
 t->icon.cbSize=sizeof(t->icon);
 t->icon.uID=1;
 t->icon.uFlags=NIF_ICON|NIF_MESSAGE|NIF_TIP;
 t->icon.uCallbackMessage=W4L_NOTIFY;
 t->icon.hIcon=w4l_tray_icon(1);
 if(!t->icon.hIcon) goto fail;
 lstrcpyW(t->icon.szTip,L"Whats4Linux");
 t->icon.hWnd=CreateWindowExW(WS_EX_TOOLWINDOW,cls.lpszClassName,L"",WS_POPUP,
                              0,0,0,0,NULL,NULL,instance,NULL);
 if(!t->icon.hWnd) goto fail;
 SetWindowLongPtrW(t->icon.hWnd,GWLP_USERDATA,(LONG_PTR)t);
 if(Shell_NotifyIconW(NIM_ADD,&t->icon)) return t;
fail:
 w4l_tray_free(t);
 return NULL;
}
*/
import "C"

import (
	"log"
	"slices"
	"unsafe"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"golang.org/x/sys/windows"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/shared/trayicon"
)

func init() { startNativeTray = windowsTray }

func windowsTray(u *ui) *nativeTray {
	label := func(s string) *C.WCHAR {
		p, _ := windows.UTF16PtrFromString(s)
		return (*C.WCHAR)(unsafe.Pointer(p))
	}
	menu := trayMenu()
	tray := C.w4l_tray_new(C.uintptr_t(coreglib.InternObject(u.app).Native()),
		label(menu.Open), label(menu.Hide), label(menu.Quit))
	if tray == nil {
		log.Print("Windows notification icon unavailable, closing the window will quit")
		return nil
	}
	commands := map[string]model.WindowCommand{
		"tray-show":  model.WindowShow,
		"tray-hide":  model.WindowHide,
		"tray-quit":  model.WindowQuit,
		"tray-lost":  model.WindowShow,
		"tray-ready": model.WindowShow,
	}
	for name, cmd := range commands {
		action := gio.NewSimpleAction(name, nil)
		action.ConnectActivate(func(*glib.Variant) {
			switch name {
			case "tray-lost":
				u.trayRunning = false
			case "tray-ready":
				u.trayRunning = true
				return
			}
			u.windowCommand(cmd)
		})
		u.app.AddAction(action)
	}
	u.trayRunning = true
	t := &nativeTray{
		// The resources hold the icons in the order of trayicon.Styles, from 1.
		setIcon: func(style string) { C.w4l_tray_set_icon(tray, C.int(slices.Index(trayicon.Styles, style)+1)) },
		stop: func() {
			C.w4l_tray_free(tray)
			for name := range commands {
				u.app.RemoveAction(name)
			}
		},
	}
	t.setIcon(u.c.host().Prefs().TrayIcon)
	return t
}
