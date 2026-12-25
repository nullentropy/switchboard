package driver

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"switchboard/attach"
	"switchboard/host"
)

func testImage(t *testing.T) attach.Image {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 40, 30))); err != nil {
		t.Fatal(err)
	}
	im, err := attach.New("towel.png", buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	return im
}

func TestClaudeImageBlocksPrecedeText(t *testing.T) {
	im := testImage(t)
	msg := claudeUserMessage("What is on the towel?", []attach.Image{im, im})
	content := msg["message"].(map[string]any)["content"].([]any)
	if len(content) != 3 {
		t.Fatalf("content %v, want two images and the text", content)
	}
	src := content[0].(map[string]any)["source"].(map[string]any)
	if content[0].(map[string]any)["type"] != "image" || src["type"] != "base64" || src["media_type"] != "image/png" ||
		src["data"] != base64.StdEncoding.EncodeToString(im.Data) {
		t.Fatalf("first block %v, want a base64 PNG image", content[0])
	}
	if want := map[string]any{"type": "text", "text": "What is on the towel?"}; !reflect.DeepEqual(content[2], want) {
		t.Fatalf("last block %v, want the text", content[2])
	}
	if got := claudeUserMessage("hello", nil)["message"].(map[string]any)["content"]; got != "hello" {
		t.Fatalf("plain message content %v, want the bare string", got)
	}
	if got := claudeUserMessage("", []attach.Image{im})["message"].(map[string]any)["content"].([]any); len(got) != 1 {
		t.Fatalf("image-only content %v, want one image block and no empty text", got)
	}
}

func TestClaudeHistoryShowsSentImages(t *testing.T) {
	im := testImage(t)
	content := claudeUserMessage("Look", []attach.Image{im})["message"].(map[string]any)["content"]
	text, imgs, ok := claudeReplayUser(content)
	if !ok || text != "Look" || len(imgs) != 1 || imgs[0].ID != im.ID {
		t.Fatalf("replayed %q %d images %v, want the text and the image", text, len(imgs), ok)
	}
	if _, _, ok := claudeReplayUser([]any{map[string]any{"type": "tool_result"}}); ok {
		t.Fatal("a tool result replayed as a user message")
	}
}

func TestCodexImageIsLocalFile(t *testing.T) {
	im := testImage(t)
	dir := t.TempDir()
	save := func(im attach.Image) (string, error) { return imageFile(dir, im) }
	in, err := codexInputWith("Describe it", []attach.Image{im}, save)
	if err != nil {
		t.Fatal(err)
	}
	if len(in) != 2 || in[0].(map[string]any)["text"] != "Describe it" || in[1].(map[string]any)["type"] != "localImage" {
		t.Fatalf("input %v, want the text then a localImage", in)
	}
	p := in[1].(map[string]any)["path"].(string)
	if data, err := os.ReadFile(p); err != nil || !bytes.Equal(data, im.Data) || !strings.HasPrefix(p, dir) {
		t.Fatalf("image file %s: %v, want the image bytes in %s", p, err, dir)
	}
	if in, _ := codexInputWith("", []attach.Image{im}, save); len(in) != 1 {
		t.Fatalf("image-only input %v, want just the image", in)
	}
}

func TestGeminiGetsAnImageBlock(t *testing.T) {
	im := testImage(t)
	p := geminiPrompt("/help", []attach.Image{im})
	want := []any{
		map[string]any{"type": "text", "text": " /help"},
		map[string]any{"type": "image", "mimeType": "image/png", "data": base64.StdEncoding.EncodeToString(im.Data)},
	}
	if !reflect.DeepEqual(p, want) {
		t.Fatalf("prompt %v, want text then image", p)
	}
	_, imgs, ok := geminiReplayUser(want[1])
	if !ok || len(imgs) != 1 || imgs[0].ID != im.ID {
		t.Fatalf("replayed %d images %v, want the image", len(imgs), ok)
	}
}

func TestHostCodexImagesUsePrivateDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", "")
	p, err := remoteImageFile(&host.Local{}, attach.Image{ID: "abc", Type: "image/png", Data: []byte("png")})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(p, home) {
		t.Fatalf("image at %s, outside the user's own folders", p)
	}
	st, err := os.Stat(filepath.Dir(p))
	if err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("folder %v %v", st.Mode(), err)
	}
}
