package driver

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"switchboard/attach"
	"switchboard/host"
)

func claudeUserMessage(text string, imgs []attach.Image) map[string]any {
	var content any = text
	if len(imgs) > 0 {
		var blocks []any
		for _, im := range imgs {
			blocks = append(blocks, map[string]any{"type": "image", "source": map[string]any{
				"type": "base64", "media_type": im.Type, "data": base64.StdEncoding.EncodeToString(im.Data)}})
		}
		if text != "" {
			blocks = append(blocks, map[string]any{"type": "text", "text": text})
		}
		content = blocks
	}
	return map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": content}}
}

func replayImage(source any) (attach.Image, bool) {
	if im, ok := source.(attach.Image); ok {
		return im, true
	}
	src, _ := source.(map[string]any)
	s, _ := src["data"].(string)
	data, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return attach.Image{}, false
	}
	im, err := attach.New("", data)
	return im, err == nil
}

func claudeReplayUser(content any) (string, []attach.Image, bool) {
	blocks, _ := content.([]any)
	var texts []string
	var imgs []attach.Image
	hadImage := false
	for _, b := range blocks {
		blk, _ := b.(map[string]any)
		switch blk["type"] {
		case "text":
			if t, _ := blk["text"].(string); t != "" {
				texts = append(texts, t)
			}
		case "image":
			hadImage = true
			if im, ok := replayImage(blk["source"]); ok {
				imgs = append(imgs, im)
			}
		default:
			return "", nil, false
		}
	}
	text := strings.Join(texts, "\n\n")
	if !hadImage || len(imgs) == 0 && text == "" || strings.HasPrefix(text, "<") {
		return "", nil, false
	}
	return text, imgs, true
}

func imageDir() string { return filepath.Join(os.TempDir(), "switchboard-images") }

func imageFile(dir string, im attach.Image) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	p := filepath.Join(dir, im.ID+im.Ext())
	if _, err := os.Stat(p); err == nil {
		return p, nil
	}
	if err := os.WriteFile(p, im.Data, 0o600); err != nil {
		return "", err
	}
	return p, nil
}

func remoteImageFile(hh host.Host, im attach.Image) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	info, err := hh.Info(ctx)
	if err != nil {
		return "", err
	}
	dir := info.Data + "/switchboard/images"
	if err := hh.MkdirAll(ctx, dir, 0o700); err != nil {
		return "", err
	}
	p := dir + "/" + im.ID + im.Ext()
	if _, err := hh.Stat(ctx, p); err == nil {
		return p, nil
	}
	return p, hh.WriteFile(ctx, p, im.Data, 0o600)
}

func codexInputWith(text string, imgs []attach.Image, save func(attach.Image) (string, error)) ([]any, error) {
	var in []any
	if text != "" || len(imgs) == 0 {
		in = append(in, map[string]any{"type": "text", "text": text, "text_elements": []any{}})
	}
	for _, im := range imgs {
		p, err := save(im)
		if err != nil {
			return nil, fmt.Errorf("save an image for Codex: %w", err)
		}
		in = append(in, map[string]any{"type": "localImage", "path": p})
	}
	return in, nil
}

func geminiPrompt(text string, imgs []attach.Image) []any {
	if strings.HasPrefix(text, "/") || strings.HasPrefix(text, "$") {
		text = " " + text
	}
	var out []any
	if text != "" || len(imgs) == 0 {
		out = append(out, map[string]any{"type": "text", "text": text})
	}
	for _, im := range imgs {
		out = append(out, map[string]any{"type": "image", "mimeType": im.Type, "data": base64.StdEncoding.EncodeToString(im.Data)})
	}
	return out
}

func geminiReplayUser(content any) (string, []attach.Image, bool) {
	c, _ := content.(map[string]any)
	switch c["type"] {
	case "text":
		if t, _ := c["text"].(string); t != "" {
			return t, nil, true
		}
	case "image":
		s, _ := c["data"].(string)
		if data, err := base64.StdEncoding.DecodeString(s); err == nil {
			if im, err := attach.New("", data); err == nil {
				return "", []attach.Image{im}, true
			}
		}
	}
	return "", nil, false
}
