package postgres

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/leha-creator/chanly/internal/channel/domain"
	"github.com/leha-creator/chanly/internal/channel/postgres/sqlc"
	"github.com/leha-creator/chanly/internal/platform/db"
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

// VerifiedAuthorMAX resolves only a personal dialog verified during linking. Contacts
// enforces original authorship, current membership, resets and account uniqueness.
func (s *Store) VerifiedAuthorMAX(ctx context.Context, user, org uuid.UUID) (int64, error) {
	rows, err := db.Conn(ctx, s.pool).Query(ctx, `SELECT DISTINCT ON (a.max_user_id) a.channel_id
 FROM channel_author a JOIN channel c ON c.id=a.channel_id AND c.organization_id=a.organization_id
 LEFT JOIN channel_author_max_reset r ON r.user_id=a.user_id
 WHERE a.user_id=$1 AND a.organization_id=$2 AND a.max_user_id IS NOT NULL
 AND (r.reset_at IS NULL OR a.max_verified_at>r.reset_at)
 ORDER BY a.max_user_id,a.max_verified_at DESC LIMIT 2`, user, org)
	if err != nil {
		return 0, s.fail(ctx, "Channel.VerifiedAuthorMAX", err)
	}
	channels, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil || len(channels) != 1 {
		return 0, err
	}
	contacts, err := s.Contacts(ctx, channels[0])
	if errors.Is(err, domain.ErrNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	for _, c := range contacts {
		if c.UserID == user && c.Method == "max_bot" {
			return strconv.ParseInt(c.Address, 10, 64)
		}
	}
	return 0, nil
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
		IdempotencyKey: m.IdempotencyKey, Method: m.Method, Body: m.Body, RecipientHash: m.RecipientHash, CreatedAt: m.CreatedAt})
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

func (s *Store) History(ctx context.Context, channel, after uuid.UUID, limit int) ([]domain.AuthorMessageHistoryItem, error) {
	q := s.q(ctx)
	exists, err := q.AuthorHistoryChannelExists(ctx, channel)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, domain.ErrNotFound
	}
	p := sqlc.ListAuthorMessageHistoryParams{ChannelID: channel, Lim: int32(limit)}
	if after != uuid.Nil {
		p.AfterAt, err = q.AuthorHistoryCursorTime(ctx, sqlc.AuthorHistoryCursorTimeParams{ChannelID: channel, ID: after})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrInvalidCursor
		}
		if err != nil {
			return nil, err
		}
		p.HasCursor, p.AfterID = true, after
	}
	rows, err := q.ListAuthorMessageHistory(ctx, p)
	if err != nil {
		return nil, err
	}
	items := make([]domain.AuthorMessageHistoryItem, 0, len(rows))
	for _, row := range rows {
		items = append(items, domain.AuthorMessageHistoryItem(row))
	}
	return items, nil
}
