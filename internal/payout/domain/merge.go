package domain

import (
	"context"
	"time"

	"github.com/google/uuid"
)

type BankDetails struct {
	Name, INN, KPP, Account, Bank, BIK, Correspondent, VAT string
}

type MergeLine struct {
	PeriodAmount
	PayoutID   uuid.UUID
	AcceptedAt time.Time
	Method     Method
}

type MergeStore interface {
	WindowStore
	MergeCandidates(context.Context, uuid.UUID, time.Time, time.Time, bool) ([]MergeLine, error)
	ArchiveUnsubmitted(context.Context, uuid.UUID) error
	BankDetails(context.Context, uuid.UUID) (BankDetails, error)
}
