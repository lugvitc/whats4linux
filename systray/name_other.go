//go:build !linux

package main

// setName is for Linux panels only; elsewhere the tooltip names the icon.
func setName(string) {}
