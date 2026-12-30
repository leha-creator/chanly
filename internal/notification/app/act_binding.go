package app

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"github.com/leha-creator/chanly/internal/notification/domain"
	"github.com/leha-creator/chanly/internal/platform/ids"
)

// NotifyBoundMAXActs catches up only the original recipient, even after a worker restart.
func (s *Service) NotifyBoundMAXActs(ctx context.Context) error {
	rows, err := s.Repo.PendingMAXActs(ctx)
	if err != nil || len(rows) == 0 {
		return err
	}
	if s.ActPending == nil {
		return errors.New("act checker missing")
	}
	for _, n := range rows {
		if n.ObjectID == nil || n.OrganizationID == nil || n.DedupeKey == nil {
			continue
		}
		id, err := uuid.Parse(*n.ObjectID)
		if err != nil {
			return err
		}
		pending, err := s.ActPending(ctx, id, *n.OrganizationID)
		if err != nil {
			return err
		}
		if !pending {
			continue
		}
		if err = s.queueBoundAct(ctx, n); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) queueBoundAct(ctx context.Context, original domain.Notification) error {
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		n := domain.Notice{Template: original.Template, Role: domain.RoleBlogger, OrganizationID: *original.OrganizationID,
			ObjectType: "payout", ObjectID: *original.ObjectID, Key: *original.DedupeKey, Data: original.Payload}
		a, err := s.audience(ctx, n)
		if err != nil {
			return err
		}
		if a.MAXUsers[original.UserID] == 0 {
			return nil
		}
		a.UserIDs = []uuid.UUID{original.UserID}
		rows, err := domain.Plan(n, a, ids.New, s.Clock.Now())
		if err != nil {
			return err
		}
		for _, r := range rows {
			if r.Channel == domain.ChannelMaxBot {
				return s.scheduleRows(ctx, n, []domain.Notification{r})
			}
		}
		return nil
	})
}

// A channel administrator ID alone is never proof of a private bot conversation.
// Use the author's verified dialog only for an outstanding act in their own organization.
func (s *Service) maxRecipient(ctx context.Context, recipients domain.MAXRecipients, user, org uuid.UUID, event string) (int64, error) {
	id, err := recipients.NotificationMAXRecipient(ctx, user)
	if err != nil || id != 0 || event != "payout.act_required" || org == uuid.Nil || s.VerifiedAuthorMAX == nil {
		return id, err
	}
	return s.VerifiedAuthorMAX(ctx, user, org)
}
