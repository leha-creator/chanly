package domain

import (
	"context"
	"time"

	"github.com/google/uuid"
)

type AuthorContact struct {
	UserID                   uuid.UUID
	Method, Address, Version string
}

type AuthorMessage struct {
	ID, ChannelID, AdminID                              uuid.UUID
	IdempotencyKey, Method, Body, RecipientHash, Status string
}

type AuthorMessages interface {
	RecordConnectionAuthor(context.Context, uuid.UUID, *Connection, bool, time.Time) error
	RecordCodeAuthor(context.Context, uuid.UUID, *LinkCode, time.Time) error
	Contacts(context.Context, uuid.UUID) ([]AuthorContact, error)
	LockChannel(context.Context, uuid.UUID) error
	FindMessage(ctx context.Context, channel, admin uuid.UUID, key string) (AuthorMessage, error)
	InsertMessage(context.Context, AuthorMessage) error
	LockMessage(context.Context, uuid.UUID) (AuthorMessage, error)
	ActiveAdmin(context.Context, uuid.UUID) (bool, error)
	SetMessageStatus(context.Context, uuid.UUID, string) error
}
