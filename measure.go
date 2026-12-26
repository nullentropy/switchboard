package main

import (
	caution "github.com/nullentropy/caution"
)

func drawnW(s string, size float64, opts caution.TextOpts) float64 {
	t := currentText()
	scale := t.uiScale
	if opts.Mono {
		scale = t.monoScale
	}
	if opts.Family == "" {
		opts.Family = t.ui
		if opts.Mono {
			opts.Family = t.code
		}
	}
	w, _ := caution.MeasureText(s, size*scale, opts)
	return w
}

func iconW(glyph string, size float64) float64 {
	return drawnW(glyph, size, caution.TextOpts{Family: "Lucide"})
}
