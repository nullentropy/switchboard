package attach

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"net/http"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	maxImageBytes  = 20 << 20
	sendImageBytes = 3<<20 + 3<<18
	maxImageSide   = 2000
	ThumbH         = 48
	Max            = 10
)

type Image struct {
	ID    string
	Type  string
	Data  []byte
	Thumb string
	W, H  float64
}

func (im Image) String() string { return im.ID }

func (im Image) Ext() string { return ext[im.Type] }

var ext = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp"}

func Megabytes(n int) string { return fmt.Sprintf("%.1f MB", float64(n)/(1<<20)) }

func New(name string, data []byte) (Image, error) {
	if name == "" {
		name = "The image"
	}
	typ := http.DetectContentType(data)
	if _, ok := ext[typ]; !ok {
		return Image{}, fmt.Errorf("%s is not an image. Only PNG, JPEG, GIF and WebP images can be attached.", name)
	}
	if len(data) > maxImageBytes {
		return Image{}, fmt.Errorf("%s is %s. Images up to %s can be attached.", name, Megabytes(len(data)), Megabytes(maxImageBytes))
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return Image{}, fmt.Errorf("%s could not be read as an image.", name)
	}
	b := img.Bounds()
	if len(data) > sendImageBytes || b.Dx() > maxImageSide || b.Dy() > maxImageSide {
		if data, typ, err = shrink(img); err != nil {
			return Image{}, fmt.Errorf("%s is too large to send, even scaled down.", name)
		}
	}
	thumb := ScaleTo(img, 2*ThumbH*4, 2*ThumbH)
	var buf bytes.Buffer
	if err := png.Encode(&buf, thumb); err != nil {
		return Image{}, err
	}
	sum := sha256.Sum256(data)
	tb := thumb.Bounds()
	return Image{
		ID:    hex.EncodeToString(sum[:8]),
		Type:  typ,
		Data:  data,
		Thumb: "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes()),
		W:     float64(tb.Dx()) / 2,
		H:     float64(tb.Dy()) / 2,
	}, nil
}

func ScaleTo(img image.Image, maxW, maxH int) image.Image {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= maxW && h <= maxH {
		return img
	}
	k := min(float64(maxW)/float64(w), float64(maxH)/float64(h))
	dst := image.NewNRGBA(image.Rect(0, 0, max(1, int(float64(w)*k)), max(1, int(float64(h)*k))))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
	return dst
}

func shrink(img image.Image) ([]byte, string, error) {
	small := ScaleTo(img, maxImageSide, maxImageSide)
	var buf bytes.Buffer
	if err := png.Encode(&buf, small); err == nil && buf.Len() <= sendImageBytes {
		return buf.Bytes(), "image/png", nil
	}
	flat := image.NewRGBA(small.Bounds())
	draw.Draw(flat, flat.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(flat, flat.Bounds(), small, small.Bounds().Min, draw.Over)
	buf.Reset()
	if err := jpeg.Encode(&buf, flat, &jpeg.Options{Quality: 85}); err != nil {
		return nil, "", err
	}
	if buf.Len() > sendImageBytes {
		return nil, "", fmt.Errorf("image is %s after scaling", Megabytes(buf.Len()))
	}
	return buf.Bytes(), "image/jpeg", nil
}
