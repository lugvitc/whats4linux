package main

import _ "embed"

//go:embed symbolic.png
var symbolicIcon []byte

func trayIcon(style string) []byte {
	if style == "symbolic" {
		return symbolicIcon
	}
	return icon
}
