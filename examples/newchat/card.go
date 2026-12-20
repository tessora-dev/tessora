// Package newchat presents an example task card over the existing human API.
package newchat

import (
	"context"

	"example.com/tessora/internal/store"
)

// NewChat never accepts a signer, task projection or authority from the card.
// The ordinary human endpoints own all task locks, receipts and signatures.
func Handle(ctx context.Context, db store.Store, scope store.Principal, c store.Credentials, op, id, key, session string, cmd store.HumanCommand) (any, error) {
	switch op {
	case "getChatCard":
		v, err := db.Human(ctx, scope, c, "getHumanTask", id, "", "", store.HumanCommand{})
		if err != nil {
			return nil, err
		}
		t := v.(store.TaskView)
		summary := store.Object{}
		for _, field := range []string{"requester", "unit", "amount", "currency"} {
			summary[field] = t.Projection[field]
		}
		return store.Object{"version": "newchat/v1", "taskId": t.ID, "revision": t.Revision, "status": t.Status, "evidenceDigest": t.Digest, "actions": t.Actions, "summary": summary}, nil
	case "openChatSession":
		return db.Human(ctx, scope, c, "openActionSession", id, key, "", cmd)
	case "claimChatTask", "decideChatTask":
		if session == "" {
			return nil, store.ErrDenied
		}
		action := "decide"
		if op == "claimChatTask" {
			action = "claimHumanTask"
		}
		return db.Human(ctx, scope, c, action, id, key, session, cmd)
	default:
		return nil, store.ErrDenied
	}
}
