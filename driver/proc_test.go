package driver

import (
	"strings"
	"testing"
)

func TestReplayRepliesSkipAnswered(t *testing.T) {
	p := &Proc{done: make(chan struct{})}
	p.Mute(true)
	_ = p.WriteJSON(map[string]any{"type": "control_response", "response": map[string]any{"request_id": "r1", "subtype": "success"}})
	_ = p.WriteJSON(map[string]any{"type": "control_response", "response": map[string]any{"request_id": "r2", "subtype": "error"}})
	_ = p.WriteJSON(map[string]any{"id": 5, "error": map[string]any{"code": -32601}})
	_ = p.WriteJSON(map[string]any{"id": 6, "method": "model/list"})
	got := p.UnansweredReplies(map[string]bool{"r1": true})
	if len(got) != 2 || !strings.Contains(string(got[0]), `"r2"`) || !strings.Contains(string(got[1]), `"id":5`) {
		t.Fatalf("replies to send after the replay: %q", got)
	}
	if again := p.UnansweredReplies(nil); len(again) != 0 {
		t.Fatalf("sent twice: %q", again)
	}
}
