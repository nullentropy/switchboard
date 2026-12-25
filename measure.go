package main

import (
	caution "github.com/nullentropy/caution"
)

func drawnW(s string, size float64, opts caution.TextOpts) float64 {
	if opts.Family == "" {
		opts.Family = "Inter"
		if opts.Mono {
			opts.Family = "JetBrains Mono"
		}
	}
	w, _ := caution.MeasureText(s, size, opts)
	return w
}

func iconW(glyph string, size float64) float64 {
	return drawnW(glyph, size, caution.TextOpts{Family: "Lucide"})
}
