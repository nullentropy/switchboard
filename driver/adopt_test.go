package driver

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"strings"
	"testing"

	"switchboard/attach"
	"switchboard/hostd"
)

func TestAdoptedKeepsLongAndImageText(t *testing.T) {
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 300, 300))
	x := uint32(1)
	for i := range img.Pix {
		x = x*1664525 + 1013904223
		img.Pix[i] = byte(x >> 24)
	}
	_ = png.Encode(&buf, img)
	im, err := attach.New("", buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	withImage, _ := json.Marshal(claudeUserMessage("look at this", []attach.Image{im}))
	if len(hostd.SlimInput(withImage)) == len(withImage) {
		t.Fatal("the image was not trimmed from the logged line")
	}
	if text, _, ok := Sent(Claude{}, hostd.SlimInput(withImage)); !ok || text != "look at this" {
		t.Fatalf("a message with an image came back as %q %v", text, ok)
	}
	long := strings.Repeat("all work and no play ", 4000)
	longLine, _ := json.Marshal(claudeUserMessage(long, nil))
	if text, _, ok := Sent(Claude{}, hostd.SlimInput(longLine)); !ok || text != long {
		t.Fatalf("a long message came back as %d characters, %v", len(text), ok)
	}
}
