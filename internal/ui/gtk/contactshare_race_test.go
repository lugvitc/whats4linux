//go:build race

package gtkui

// csTestSlowdown scales timing limits: the race detector slows code ~10×.
const csTestSlowdown = 10
