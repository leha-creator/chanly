package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"html"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/leha-creator/chanly/internal/channel/domain"
	"github.com/leha-creator/chanly/internal/platform/apperr"
	"github.com/leha-creator/chanly/internal/platform/audit"
	"github.com/leha-creator/chanly/internal/platform/ids"
	"github.com/leha-creator/chanly/internal/platform/job"
	"github.com/leha-creator/chanly/internal/platform/outbound"
)

const KindSendAuthorMessage = "send_channel_author_message"

func (s *Service) AuthorMessageHistory(ctx context.Context, channel uuid.UUID, cursor string, limit int) ([]domain.AuthorMessageHistoryItem, string, error) {
	if limit < 1 || limit > 100 {
		return nil, "", apperr.Validation("limit", "out_of_range")
	}
	var after uuid.UUID
	if cursor != "" {
		var err error
		after, err = uuid.Parse(cursor)
		if err != nil || after == uuid.Nil {
			return nil, "", ruleError(domain.ErrInvalidCursor)
		}
	}
	items, err := s.AuthorMessages.History(ctx, channel, after, limit+1)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, "", apperr.NotFound("channel not found")
	}
	if err != nil {
		return nil, "", ruleError(err)
	}
	if len(items) > limit {
		return items[:limit], items[limit-1].ID.String(), nil
	}
	return items, "", nil
}

type AuthorMessagePayload struct {
	MessageID uuid.UUID `json:"message_id"`
}

type AuthorDelivery struct {
	EmailEnabled, MAXEnabled bool
	Mail                     interface {
		SendNotification(context.Context, string, string, string, string) error
	}
	MAX interface {
		SendPrivateText(context.Context, int64, string) error
	}
	Telegram interface {
		SendUserMessage(context.Context, int64, string) error
	}
}

func (s *Service) contacts(ctx context.Context, id uuid.UUID) ([]domain.AuthorContact, error) {
	items, err := s.AuthorMessages.Contacts(ctx, id)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, apperr.NotFound("channel not found")
	}
	return items, err
}

func (s *Service) AuthorContactMethods(ctx context.Context, id uuid.UUID) ([]string, error) {
	items, err := s.contacts(ctx, id)
	if err != nil {
		return nil, err
	}
	methods := make([]string, 0, len(items))
	for _, item := range items {
		if s.methodEnabled(item.Method) {
			methods = append(methods, item.Method)
		}
	}
	return methods, nil
}

// The API and worker share the configured transports. Only the worker has mail and MAX clients.
func (s *Service) methodEnabled(method string) bool {
	switch method {
	case "email":
		return s.AuthorDelivery.EmailEnabled
	case "max_bot":
		return s.AuthorDelivery.MAXEnabled
	case "telegram_bot":
		return s.AuthorDelivery.Telegram != nil
	}
	return false
}

func (s *Service) recipient(ctx context.Context, id uuid.UUID, method string) (domain.AuthorContact, error) {
	items, err := s.contacts(ctx, id)
	if err != nil {
		return domain.AuthorContact{}, err
	}
	for _, c := range items {
		if c.Method == method && s.methodEnabled(method) {
			return c, nil
		}
	}
	return domain.AuthorContact{}, nil
}

func recipientHash(c domain.AuthorContact) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{c.UserID.String(), c.Method, c.Address, c.Version}, "\x00")))
	return hex.EncodeToString(sum[:])
}

func (s *Service) QueueAuthorMessage(ctx context.Context, channel, admin uuid.UUID, key, method, body string) error {
	if strings.TrimSpace(key) == "" || utf8.RuneCountInString(key) > 64 {
		return apperr.Validation("Idempotency-Key", "invalid")
	}
	if body == "" || utf8.RuneCountInString(body) > 2000 || strings.ContainsRune(body, 0) {
		return apperr.Validation("text", "invalid")
	}
	if method != "email" && method != "max_bot" && method != "telegram_bot" {
		return apperr.Validation("method", "invalid")
	}
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		if err := s.AuthorMessages.LockChannel(ctx, channel); err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return apperr.NotFound("channel not found")
			}
			return err
		}
		old, err := s.AuthorMessages.FindMessage(ctx, channel, admin, key)
		if err == nil {
			if old.Method != method || old.Body != body {
				return apperr.Conflict("idempotency key already used").WithDetail("reason", "idempotency_conflict")
			}
			return nil
		}
		if !errors.Is(err, domain.ErrNotFound) {
			return err
		}
		c, err := s.recipient(ctx, channel, method)
		if err != nil {
			return err
		}
		if c.UserID == uuid.Nil {
			return apperr.Conflict("contact method unavailable").WithDetail("reason", "method_unavailable")
		}
		m := domain.AuthorMessage{ID: ids.New(), ChannelID: channel, AdminID: admin, IdempotencyKey: key, Method: method, Body: body, RecipientHash: recipientHash(c), CreatedAt: s.Clock.Now()}
		if err = s.AuthorMessages.InsertMessage(ctx, m); err != nil {
			return err
		}
		if err = s.Jobs.Enqueue(ctx, job.Job{Kind: KindSendAuthorMessage, Payload: AuthorMessagePayload{m.ID}, DedupeKey: KindSendAuthorMessage + ":" + m.ID.String(), MaxAttempts: 5}); err != nil {
			return err
		}
		actor := audit.ActorFrom(ctx)
		actor.Type, actor.UserID = audit.ActorAdmin, &admin
		return s.authorMessageAudit(audit.WithActor(ctx, actor), m, "queued")
	})
}

func (s *Service) authorMessageAudit(ctx context.Context, m domain.AuthorMessage, status string) error {
	return s.Audit.Record(ctx, audit.Entry{Action: "channel.author_message." + status, ObjectType: "channel", ObjectID: m.ChannelID.String(),
		Data: map[string]any{"message_id": m.ID, "method": m.Method}})
}

func (s *Service) markAuthorMessage(ctx context.Context, m domain.AuthorMessage, status string) error {
	if err := s.AuthorMessages.SetMessageStatus(ctx, m.ID, status); err != nil {
		return err
	}
	return s.authorMessageAudit(ctx, m, status)
}

// Commit the claim before the external write. A worker crash after dispatch leaves the
// outcome unknown. Replaying a non-idempotent SMTP/bot call could deliver a second copy.
func (s *Service) SendAuthorMessage(ctx context.Context, id uuid.UUID) error {
	var m domain.AuthorMessage
	var c domain.AuthorContact
	var dispatch bool
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		var err error
		m, err = s.AuthorMessages.LockMessage(ctx, id)
		if err != nil {
			return err
		}
		if m.Status == "sending" {
			return s.markAuthorMessage(ctx, m, "unknown")
		}
		if m.Status != "queued" {
			return nil
		}
		active, err := s.AuthorMessages.ActiveAdmin(ctx, m.AdminID)
		if err != nil {
			return err
		}
		c, err = s.recipient(ctx, m.ChannelID, m.Method)
		if err != nil {
			return err
		}
		if !active || c.UserID == uuid.Nil || recipientHash(c) != m.RecipientHash {
			return s.markAuthorMessage(ctx, m, "suppressed")
		}
		dispatch = true
		return s.AuthorMessages.SetMessageStatus(ctx, id, "sending")
	})
	if err != nil || !dispatch {
		return err
	}
	sendErr := s.AuthorDelivery.send(ctx, c, m.Body)
	status := "sent"
	if sendErr != nil {
		status = "unknown"
		if job.IsPermanent(sendErr) {
			status = "failed"
		}
	}
	// Explicit throttling means the provider did not accept the message.
	delay, retry := job.RetryAfter(sendErr)
	// The breaker can open after an ambiguous external write.
	retry = retry && !errors.Is(sendErr, outbound.ErrCircuitOpen)
	if retry {
		status = "queued"
	}
	err = s.Tx.InTx(ctx, func(ctx context.Context) error {
		if retry {
			return s.AuthorMessages.SetMessageStatus(ctx, id, status)
		}
		return s.markAuthorMessage(ctx, m, status)
	})
	if err != nil {
		return err
	}
	if retry {
		return job.Retry(errors.New("author message throttled"), delay)
	}
	if sendErr != nil {
		return job.Permanent(errors.New("author message delivery unconfirmed"))
	}
	return nil
}

func (s *Service) AuthorMessageExhausted(ctx context.Context, id uuid.UUID) error {
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		m, err := s.AuthorMessages.LockMessage(ctx, id)
		if err != nil {
			return err
		}
		switch m.Status {
		case "queued":
			return s.markAuthorMessage(ctx, m, "failed")
		case "sending":
			return s.markAuthorMessage(ctx, m, "unknown")
		default:
			return nil
		}
	})
}

func (d AuthorDelivery) send(ctx context.Context, c domain.AuthorContact, body string) error {
	if c.Method == "email" && d.Mail != nil {
		htmlBody := "<p>" + strings.ReplaceAll(html.EscapeString(body), "\n", "<br>\n") + "</p>"
		return d.Mail.SendNotification(ctx, c.Address, "Сообщение от модератора канала", body, htmlBody)
	}
	id, err := strconv.ParseInt(c.Address, 10, 64)
	if err == nil && id > 0 {
		switch {
		case c.Method == "max_bot" && d.MAX != nil:
			return d.MAX.SendPrivateText(ctx, id, body)
		case c.Method == "telegram_bot" && d.Telegram != nil:
			return d.Telegram.SendUserMessage(ctx, id, body)
		}
	}
	return job.Permanent(errors.New("author message transport unavailable"))
}
