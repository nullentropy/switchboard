package main

import (
	"bytes"
	"image"
	"image/color"
	plan9 "image/color/palette"
	"image/gif"
	"image/png"
	"math"
)

func demoLogo(ring color.RGBA, rings int) string {
	const w, h = 480, 240
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			t := float64(x+y) / float64(w+h)
			bg := color.RGBA{uint8(20 + 30*t), uint8(24 + 20*t), uint8(48 + 60*t), 255}
			d := math.Hypot(float64(x-w/2), float64(y-h/2))
			for r := range rings {
				if math.Abs(d-float64(40+r*28)) < 9 {
					bg = ring
				}
			}
			img.SetRGBA(x, y, bg)
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.String()
}

func demoSpinner() string {
	const size, frames = 64, 12
	anim := &gif.GIF{}
	for f := range frames {
		img := image.NewPaletted(image.Rect(0, 0, size, size), plan9.Plan9)
		for i := range frames {
			a := 2 * math.Pi * float64(i) / frames
			cx, cy := size/2+22*math.Cos(a), size/2+22*math.Sin(a)
			shade := uint8(60 + 195*((i-f+frames)%frames)/frames)
			for y := range size {
				for x := range size {
					if math.Hypot(float64(x)-cx, float64(y)-cy) < 5 {
						img.Set(x, y, color.RGBA{shade, shade / 2, 255 - shade/2, 255})
					}
				}
			}
		}
		anim.Image = append(anim.Image, img)
		anim.Delay = append(anim.Delay, 8)
	}
	var b bytes.Buffer
	_ = gif.EncodeAll(&b, anim)
	return b.String()
}

func demoIcon(seed byte) string {
	b := []byte{0, 0, 1, 0, 1, 0, 16, 16, 0, 0, 1, 0, 32, 0}
	for i := range 1100 + int(seed)*40 {
		b = append(b, byte(i)*seed)
	}
	return string(b)
}
