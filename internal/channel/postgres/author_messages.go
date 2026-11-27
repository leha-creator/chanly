package postgres

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/leha-creator/chanly/internal/channel/domain"
	"github.com/leha-creator/chanly/internal/channel/postgres/sqlc"
)

func (s *Store) RecordConnectionAuthor(ctx context.Context, channel uuid.UUID, c *domain.Connection, initial bool, at time.Time) error {
	if initial {
		return s.q(ctx).SetChannelAuthor(ctx, sqlc.SetChannelAuthorParams{ChannelID: channel, OrganizationID: c.OrganizationID,
			UserID: c.UserID, LinkedAt: at, MaxUserID: c.MaxUserID, MaxVerifiedAt: c.TokenUsedAt})
	}
	if c.MaxUserID == nil {
		return nil
	}
	return s.q(ctx).RefreshChannelAuthorMAX(ctx, sqlc.RefreshChannelAuthorMAXParams{ChannelID: channel,
		OrganizationID: c.OrganizationID, UserID: c.UserID, MaxUserID: c.MaxUserID, MaxVerifiedAt: c.TokenUsedAt})
}

func (s *Store) RecordCodeAuthor(ctx context.Context, channel uuid.UUID, c *domain.LinkCode, at time.Time) error {
	return s.q(ctx).RecordLinkCodeAuthor(ctx, sqlc.RecordLinkCodeAuthorParams{ChannelID: channel, LinkedAt: at, CodeID: c.ID.String(), OrganizationID: c.OrganizationID})
}

func (s *Store) Contacts(ctx context.Context, channel uuid.UUID) ([]domain.AuthorContact, error) {
	rows, err := s.q(ctx).ChannelAuthorContacts(ctx, channel)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, domain.ErrNotFound
	}
	contacts := make([]domain.AuthorContact, 0, len(rows))
	for _, r := range rows {
		if r.Method != "" {
			contacts = append(contacts, domain.AuthorContact(r))
		}
	}
	return contacts, nil
}

func (s *Store) LockChannel(ctx context.Context, id uuid.UUID) error {
	_, err := s.q(ctx).LockAuthorMessageChannel(ctx, id)
	if err != nil {
		return s.fail(ctx, "Channel.AuthorMessage.LockChannel", err)
	}
	return nil
}

func (s *Store) FindMessage(ctx context.Context, channel, admin uuid.UUID, key string) (domain.AuthorMessage, error) {
	r, err := s.q(ctx).FindAuthorMessage(ctx, sqlc.FindAuthorMessageParams{ChannelID: channel, AdminID: admin, IdempotencyKey: key})
	if err != nil {
		return domain.AuthorMessage{}, s.fail(ctx, "Channel.AuthorMessage.Find", err)
	}
	return domain.AuthorMessage(r), nil
}

func (s *Store) InsertMessage(ctx context.Context, m domain.AuthorMessage) error {
	return s.q(ctx).InsertAuthorMessage(ctx, sqlc.InsertAuthorMessageParams{ID: m.ID, ChannelID: m.ChannelID, AdminID: m.AdminID,
		IdempotencyKey: m.IdempotencyKey, Method: m.Method, Body: m.Body, RecipientHash: m.RecipientHash})
}

func (s *Store) LockMessage(ctx context.Context, id uuid.UUID) (domain.AuthorMessage, error) {
	r, err := s.q(ctx).LockAuthorMessage(ctx, id)
	return domain.AuthorMessage(r), err
}

func (s *Store) ActiveAdmin(ctx context.Context, id uuid.UUID) (bool, error) {
	return s.q(ctx).AuthorMessageAdminActive(ctx, id)
}

func (s *Store) SetMessageStatus(ctx context.Context, id uuid.UUID, status string) error {
	return s.q(ctx).SetAuthorMessageStatus(ctx, sqlc.SetAuthorMessageStatusParams{ID: id, Status: status})
}
