package main

import (
	"bytes"
	"image"
	"image/png"
	"reflect"
	"switchboard/attach"
	"testing"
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

func TestMidTurnImagesWaitForMessage(t *testing.T) {
	a, d := busyAgent(t)
	im := testImage(t)
	a.SendImages("What is this?", []attach.Image{im})
	a.SendImages("", []attach.Image{im, im})

	s := a.Snapshot()
	if len(s.Queued) != 2 || len(s.Queued[0].Images) != 1 || len(s.Queued[1].Images) != 2 {
		t.Fatalf("pending %+v, want both messages holding their images", s.Queued)
	}
	endTurn(a)
	wantDelivered(t, d, "Find the Ultimate Question", "What is this?")
	d.mu.Lock()
	sent := d.imgs[1]
	d.mu.Unlock()
	if len(sent) != 3 {
		t.Fatalf("delivered %d images, want all three", len(sent))
	}
	s = waitFor(t, a, "pending cleared", func(s Snapshot) bool { return len(s.Queued) == 0 })
	var shown []int
	for _, e := range s.Entries {
		if e.Kind == EntryUser {
			shown = append(shown, len(e.Images))
		}
	}
	if !reflect.DeepEqual(shown, []int{0, 1, 2}) {
		t.Fatalf("transcript image counts %v, want each message with its own images", shown)
	}
}

func TestEditingTextKeepsPendingImage(t *testing.T) {
	a, _ := busyAgent(t)
	a.SendImages("Look", []attach.Image{testImage(t)})
	id := a.Snapshot().Queued[0].ID
	if _, ok := a.BeginEdit(id); !ok {
		t.Fatal("could not edit")
	}
	a.EndEdit(id, "", true)
	if q := a.Snapshot().Queued; len(q) != 1 || q[0].Text != "" || len(q[0].Images) != 1 {
		t.Fatalf("pending %+v, want the image kept without text", q)
	}
}
