//go:build !windows

package gtkui

// systemUIScalePercent is 100 where the toolkit already applies the
// platform's display scale itself (Linux, macOS).
func systemUIScalePercent(*Host) int { return 100 }
