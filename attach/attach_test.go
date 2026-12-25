package attach

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math/rand/v2"
	"strings"
	"testing"
)

func pngOf(t *testing.T, w, h int, noisy bool) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	r := rand.New(rand.NewPCG(42, 42))
	for y := range h {
		for x := range w {
			c := color.NRGBA{uint8(x), uint8(y), 42, 255}
			if noisy {
				c = color.NRGBA{uint8(r.IntN(256)), uint8(r.IntN(256)), uint8(r.IntN(256)), 255}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestPastedPNGGetsThumbnail(t *testing.T) {
	data := pngOf(t, 400, 100, false)
	im, err := New("image.png", data)
	if err != nil {
		t.Fatal(err)
	}
	if im.Type != "image/png" || !bytes.Equal(im.Data, data) {
		t.Fatalf("type %q, %d bytes; want the PNG unchanged", im.Type, len(im.Data))
	}
	if !strings.HasPrefix(im.Thumb, "data:image/png;base64,") || im.H != ThumbH || im.W != 4*ThumbH {
		t.Fatalf("thumb %.30q at %vx%v, want a PNG data URI %dpx high keeping the aspect", im.Thumb, im.W, im.H, ThumbH)
	}
}

func TestANonImageDropIsRefused(t *testing.T) {
	_, err := New("guide.txt", []byte("Don't panic."))
	if err == nil || !strings.Contains(err.Error(), "guide.txt is not an image") {
		t.Fatalf("err %v, want a refusal naming the file", err)
	}
}

func TestOversizeImageRefused(t *testing.T) {
	data := append(pngOf(t, 8, 8, false), make([]byte, maxImageBytes)...)
	_, err := New("heart-of-gold.png", data)
	if err == nil || !strings.Contains(err.Error(), "Images up to 20.0 MB") {
		t.Fatalf("err %v, want a size refusal", err)
	}
}

func TestABrokenImageIsRefused(t *testing.T) {
	data := pngOf(t, 8, 8, false)
	_, err := New("vogon.png", data[:40])
	if err == nil || !strings.Contains(err.Error(), "could not be read") {
		t.Fatalf("err %v, want a refusal", err)
	}
}

func TestBigScreenshotScaledDown(t *testing.T) {
	im, err := New("screenshot.png", pngOf(t, 3000, 1200, true))
	if err != nil {
		t.Fatal(err)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(im.Data))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Width != maxImageSide || cfg.Height != 800 || len(im.Data) > sendImageBytes {
		t.Fatalf("sent %dx%d at %d bytes, want %dx800 under %d bytes", cfg.Width, cfg.Height, len(im.Data), maxImageSide, sendImageBytes)
	}
}
