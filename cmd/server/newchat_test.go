package main

import (
	"testing"

	"example.com/tessora/internal/interaction"
)

func TestConfiguredChatAdapter(t *testing.T) {
	if adapter, err := configuredChatAdapter(""); err != nil || adapter != nil {
		t.Fatal("empty setting must disable chat")
	}
	for _, name := range []string{"unknown", "NewChat", "newchat ", " "} {
		if adapter, err := configuredChatAdapter(name); err == nil || adapter != nil {
			t.Errorf("expected rejection for %q", name)
		}
	}
	adapter, err := configuredChatAdapter("newchat")
	if err != nil || adapter == nil {
		t.Fatal("explicit newchat setting failed", err)
	}
	card := adapter(interaction.View{ID: "task"})
	if card["version"] != "newchat/v1" || card["taskId"] != "task" {
		t.Fatal("unexpected card", card)
	}
}
