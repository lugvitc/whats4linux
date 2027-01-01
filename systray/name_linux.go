package main

// #cgo pkg-config: glib-2.0
// #include <stdlib.h>
// #include <glib.h>
import "C"

import "unsafe"

// setName names the tray icon for the panel (its title or tooltip). It
// replaces systray.SetTitle, which also draws the name as a label beside the
// icon; without either, the panel shows the program's file name.
func setName(name string) {
	c := C.CString(name)
	defer C.free(unsafe.Pointer(c))
	C.g_set_application_name(c)
}
