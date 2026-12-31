package agent

import (
	"encoding/json"
	"testing"
)

func TestChatStreamEventMarshalJSON_QueueUpdateIncludesEmptyArray(t *testing.T) {
	for _, tc := range []struct {
		name  string
		items []*PromptQueueItem
	}{
		{name: "nil slice", items: nil},
		{name: "empty slice", items: []*PromptQueueItem{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(ChatStreamEvent{
				SessionID:  "claude-code:local:test",
				Type:       "queue_update",
				QueueItems: tc.items,
			})
			if err != nil {
				t.Fatalf("json.Marshal failed: %v", err)
			}
			var decoded map[string]any
			if err := json.Unmarshal(raw, &decoded); err != nil {
				t.Fatalf("json.Unmarshal failed: %v", err)
			}
			v, exists := decoded["queue_items"]
			if !exists {
				t.Fatalf("expected queue_items key in %s", string(raw))
			}
			arr, ok := v.([]any)
			if !ok || len(arr) != 0 {
				t.Fatalf("expected empty JSON array for queue_items, got %#v in %s", v, string(raw))
			}
		})
	}

	rawItems, err := json.Marshal(ChatStreamEvent{
		SessionID:  "claude-code:local:test",
		Type:       "queue_update",
		QueueItems: []*PromptQueueItem{{ID: "q1", SessionID: "s1", Text: "next"}},
	})
	if err != nil {
		t.Fatalf("json.Marshal with item failed: %v", err)
	}
	var decodedItems map[string]any
	if err := json.Unmarshal(rawItems, &decodedItems); err != nil {
		t.Fatalf("json.Unmarshal with item failed: %v", err)
	}
	if arr, ok := decodedItems["queue_items"].([]any); !ok || len(arr) != 1 {
		t.Fatalf("expected 1 queue item, got %#v in %s", decodedItems["queue_items"], string(rawItems))
	}

	rawDelta, err := json.Marshal(ChatStreamEvent{
		SessionID: "claude-code:local:test",
		Type:      "text_delta",
		Text:      "hi",
	})
	if err != nil {
		t.Fatalf("json.Marshal delta failed: %v", err)
	}
	var decodedDelta map[string]any
	if err := json.Unmarshal(rawDelta, &decodedDelta); err != nil {
		t.Fatalf("json.Unmarshal delta failed: %v", err)
	}
	if _, exists := decodedDelta["queue_items"]; exists {
		t.Fatalf("expected queue_items omitted on non-queue_update event, got %s", string(rawDelta))
	}
}
