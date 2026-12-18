package bridge

import (
	"context"
	"strconv"

	"github.com/google/uuid"
)

// AdminSupportLinks looks up current associations for the configured support bot.
type AdminSupportLinks struct {
	BotID    string
	Accounts interface {
		UniqueUserForMAXID(context.Context, int64) (*uuid.UUID, error)
		UniqueMAXIDForUser(context.Context, uuid.UUID) (int64, error)
	}
	Support interface {
		FindConversationIDByMAX(context.Context, string, string) (*uuid.UUID, error)
	}
}

func (l AdminSupportLinks) LinkedUser(ctx context.Context, botID, maxID string) (*uuid.UUID, error) {
	if botID != l.BotID {
		return nil, nil
	}
	id, err := strconv.ParseInt(maxID, 10, 64)
	if err != nil || id <= 0 || strconv.FormatInt(id, 10) != maxID {
		return nil, nil
	}
	return l.Accounts.UniqueUserForMAXID(ctx, id)
}

func (l AdminSupportLinks) LinkedConversation(ctx context.Context, userID uuid.UUID) (*uuid.UUID, error) {
	id, err := l.Accounts.UniqueMAXIDForUser(ctx, userID)
	if err != nil || id <= 0 {
		return nil, err
	}
	return l.Support.FindConversationIDByMAX(ctx, l.BotID, strconv.FormatInt(id, 10))
}
