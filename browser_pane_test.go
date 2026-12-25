package main

import (
	"net/http/httptest"
	"switchboard/driver"
	"testing"
)

func TestBrowserFrames(t *testing.T) {
	f := &paneFrames{key: driver.NewID()}
	first, second := f.show([]byte("towel")), f.show([]byte("babel fish"))
	if first == second {
		t.Fatalf("two frames share the address %s, so the second would never be fetched", first)
	}
	get := func(src string) (int, string) {
		rec := httptest.NewRecorder()
		serveFrame(rec, httptest.NewRequest("GET", src, nil))
		return rec.Code, rec.Body.String()
	}
	if code, body := get(second); code != 200 || body != "babel fish" {
		t.Fatalf("the newest frame reads as %d %q", code, body)
	}
	f.drop()
	if code, _ := get(second); code != 404 {
		t.Fatalf("a closed pane's frame still answers %d", code)
	}
}
