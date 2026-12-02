// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package provider

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/domain"
)

func TestBuildOpenAIMessages(t *testing.T) {
	t.Run("system message", func(t *testing.T) {
		msgs := buildOpenAIMessages(nil, "You are helpful.")
		if len(msgs) != 1 {
			t.Fatalf("expected 1 message, got %d", len(msgs))
		}
		if msgs[0].Role != "system" {
			t.Errorf("role = %q", msgs[0].Role)
		}
	})

	t.Run("user and assistant", func(t *testing.T) {
		history := []domain.TranscriptMessage{
			{Role: "user", Content: "hello"},
			{Role: "assistant", Content: "hi there"},
		}
		msgs := buildOpenAIMessages(history, "sys")
		if len(msgs) != 3 {
			t.Fatalf("expected 3 messages, got %d", len(msgs))
		}
		if msgs[0].Role != "system" {
			t.Errorf("msgs[0].Role = %q", msgs[0].Role)
		}
		if msgs[1].Role != "user" {
			t.Errorf("msgs[1].Role = %q", msgs[1].Role)
		}
		if msgs[2].Role != "assistant" {
			t.Errorf("msgs[2].Role = %q", msgs[2].Role)
		}
	})

	t.Run("no system", func(t *testing.T) {
		history := []domain.TranscriptMessage{
			{Role: "user", Content: "hi"},
		}
		msgs := buildOpenAIMessages(history, "")
		if len(msgs) != 1 {
			t.Fatalf("expected 1 message, got %d", len(msgs))
		}
	})
}

func TestConvertOpenAIProp(t *testing.T) {
	prop := ToolProp{
		Type:        "array",
		Description: "list of names",
		Items:       &ToolProp{Type: "string"},
	}
	m := convertOpenAIProp(prop)
	if m["type"] != "array" {
		t.Errorf("type = %v", m["type"])
	}
	if m["description"] != "list of names" {
		t.Errorf("description = %v", m["description"])
	}
}

func TestBuildOpenAIMessages_ImageBlock(t *testing.T) {
	msgs := []domain.TranscriptMessage{
		{
			Role: "user",
			Blocks: []domain.ContentBlock{
				{Type: "image", MediaType: "image/png", Base64Data: "aWNvbg==", ImagePath: "test.png"},
				{Type: "text", Text: "describe this"},
			},
		},
	}
	result := buildOpenAIMessages(msgs, "")
	if len(result) != 1 {
		t.Fatalf("expected 1 message, got %d", len(result))
	}
	if result[0].Role != "user" {
		t.Fatalf("expected user role, got %s", result[0].Role)
	}

	var parts []map[string]any
	if err := json.Unmarshal(result[0].Content, &parts); err != nil {
		t.Fatalf("unmarshal content: %v", err)
	}
	if len(parts) != 2 {
		t.Fatalf("expected 2 parts, got %d", len(parts))
	}
	if parts[0]["type"] != "image_url" {
		t.Errorf("expected image_url part, got %v", parts[0]["type"])
	}
	imgURL := parts[0]["image_url"].(map[string]any)
	url := imgURL["url"].(string)
	if !strings.HasPrefix(url, "data:image/png;base64,") {
		t.Errorf("expected data URI prefix, got %s", url[:40])
	}
	if parts[1]["type"] != "text" {
		t.Errorf("expected text part, got %v", parts[1]["type"])
	}
	if parts[1]["text"] != "describe this" {
		t.Errorf("expected 'describe this', got %v", parts[1]["text"])
	}
}
