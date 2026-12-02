package domain

import (
	"encoding/json"
	"testing"
)

func TestContentBlock_ThinkingSerialization(t *testing.T) {
	in := ContentBlock{
		Type:      "thinking",
		Text:      "let me think...",
		Signature: "EqoBCkBwUUx...",
	}
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var out ContentBlock
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if out.Signature != in.Signature {
		t.Fatalf("Signature lost in round-trip: got %q want %q", out.Signature, in.Signature)
	}
	if out.Type != "thinking" || out.Text != "let me think..." {
		t.Fatalf("block fields wrong: %+v", out)
	}
}

func TestTranscriptMessage_SeqStaysOffTheWire(t *testing.T) {
	raw, err := json.Marshal(TranscriptMessage{Role: "user", Content: "hi", Seq: 7})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if want := `{"Role":"user","Content":"hi","Blocks":null}`; string(raw) != want {
		t.Errorf("json = %s, want %s", raw, want)
	}
}
