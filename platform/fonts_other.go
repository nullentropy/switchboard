//go:build !linux && !windows

package platform

func InstalledFonts() []FontFace { return nil }
