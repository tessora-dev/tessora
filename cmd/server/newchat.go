package main

import (
	"errors"

	"example.com/tessora/examples/newchat"
	"example.com/tessora/internal/interaction"
)

func configuredChatAdapter(name string) (interaction.Adapter, error) {
	switch name {
	case "":
		return nil, nil
	case "newchat":
		return newchat.Card, nil
	default:
		return nil, errors.New("unsupported TESSORA_CHAT_ADAPTER")
	}
}
