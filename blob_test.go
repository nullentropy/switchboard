package main

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"switchboard/repo"
)

func pngOf(t *testing.T, w, h int) []byte {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestBlobSides(t *testing.T) {
	dir := testRepo(t)
	os.WriteFile(filepath.Join(dir, "marvin.png"), pngOf(t, 2, 1), 0o644)
	os.WriteFile(filepath.Join(dir, "towel.bin"), []byte{0, 1, 2}, 0o644)
	os.WriteFile(filepath.Join(dir, "fake.png"), []byte{0, 9, 9, 9}, 0o644)
	sha, err := checkpoint("", dir, checkpointRef("zaphod", 0))
	if err != nil {
		t.Fatal(err)
	}
	after := pngOf(t, 3, 4)
	os.WriteFile(filepath.Join(dir, "marvin.png"), after, 0o644)
	os.WriteFile(filepath.Join(dir, "towel.bin"), []byte{0, 1, 2, 3, 4}, 0o644)
	os.WriteFile(filepath.Join(dir, "fake.png"), []byte{0, 9}, 0o644)
	os.WriteFile(filepath.Join(dir, "heart.png"), pngOf(t, 5, 5), 0o644)

	c := computeChanges("", dir, []string{sha}, repo.ChangeLimits, repo.Known{})
	sides := map[string]blobSides{}
	for _, fd := range c.files {
		b, err := c.blobSides(fd)
		if err != nil {
			t.Fatalf("%s: %v", fd.Path, err)
		}
		sides[fd.Path] = b
	}

	m := sides["marvin.png"]
	if !m.asImages() || m.old.image.W != 2 || m.new.image.W != 3 || m.new.image.H != 4 || m.new.size != int64(len(after)) {
		t.Errorf("marvin.png: %+v", m)
	}
	if h := sides["heart.png"]; !h.asImages() || h.old.there || h.new.image.W != 5 {
		t.Errorf("heart.png: %+v", h)
	}
	if f := sides["fake.png"]; f.asImages() || f.summary() != "PNG file. Before: 4 bytes. After: 2 bytes." {
		t.Errorf("fake.png: %q", f.summary())
	}
	if b := sides["towel.bin"]; b.asImages() || b.summary() != "BIN file. Before: 3 bytes. After: 5 bytes." {
		t.Errorf("towel.bin: %q", b.summary())
	}
}
