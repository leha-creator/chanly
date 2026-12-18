package app

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/leha-creator/chanly/internal/placement/domain"
	"github.com/leha-creator/chanly/internal/platform/apperr"
	"github.com/leha-creator/chanly/internal/platform/audit"
	"github.com/leha-creator/chanly/internal/platform/logx"
)

type AdminPublicationCheck struct {
	CheckedAt time.Time
	Result    string
	Reason    string
}

func (s *Service) CheckAdminPublication(ctx context.Context, id uuid.UUID) (AdminPublicationCheck, error) {
	const op = "Placement.CheckAdminPublication"
	p, err := s.Placements.Get(ctx, id)
	if err != nil {
		return AdminPublicationCheck{}, notFound(err, "placement")
	}
	stored, err := s.Publications.GetByPlacement(ctx, id)
	var pub *domain.Publication
	switch {
	case err == nil:
		pub = &stored
	case !errors.Is(err, domain.ErrNotFound):
		return AdminPublicationCheck{}, err
	}
	if !domain.CanCheckPublication(&p, pub) {
		return AdminPublicationCheck{}, apperr.Conflict("publication is not scheduled")
	}
	result := AdminPublicationCheck{Result: "unknown", Reason: "no_message_id"}
	if pub != nil && pub.MaxMessageID != "" {
		msg, err := s.Publisher.GetMessage(domain.WithCallPriority(ctx, domain.CallReconcile), pub.MaxMessageID)
		switch {
		case errors.Is(err, domain.ErrMessageNotFound):
			result.Result, result.Reason = "missing", "message_missing"
		case err != nil || msg.ID != pub.MaxMessageID:
			result.Reason = "max_unavailable"
		default:
			result.Result, result.Reason = "found", "message_found"
			if pub.ContentHash != "" && msg.ContentHash != "" && pub.ContentHash != msg.ContentHash {
				result.Reason = "content_changed"
			}
		}
	}
	result.CheckedAt = s.Clock.Now()
	if err := s.Audit.Record(ctx, audit.Entry{
		Action: "placement.publication_checked", ObjectType: "placement", ObjectID: id.String(),
		Data: map[string]string{"result": result.Result, "reason": result.Reason},
	}); err != nil {
		return AdminPublicationCheck{}, err
	}
	level := slog.LevelInfo
	if result.Result == "unknown" {
		level = slog.LevelWarn
	}
	s.log.Log(ctx, level, "admin checked publication", logx.KeyOp, op, KeyPlacementID, id,
		"result", result.Result, "reason", result.Reason)
	return result, nil
}
