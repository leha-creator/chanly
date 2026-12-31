package domain

import (
	"context"
	"github.com/google/uuid"
	"time"
)

type StepApproval struct {
	PayoutID       uuid.UUID
	Action         string
	TaskID         int64
	ProviderStatus string
	Commission     int64
	AdminID        uuid.UUID
	ApprovedAt     time.Time
}

type ReviewStore interface {
	ReviewMode(context.Context, uuid.UUID) (bool, int64, error)
	EnableAutomaticReview(context.Context, uuid.UUID, int64) error
	EnableManualReview(context.Context, uuid.UUID) error
	PreparationFailure(context.Context, uuid.UUID) (string, error)
	DepositWait(context.Context, string) (string, error)
	ListManualReviews(context.Context, []uuid.UUID) ([]uuid.UUID, error)
	ReviewDefault(context.Context) (bool, int64, error)
	SetReviewDefault(context.Context, bool, int64) error
	ManualReview(context.Context, uuid.UUID) (bool, error)
	StepApproval(context.Context, uuid.UUID, string) (StepApproval, error)
	AddStepApproval(context.Context, StepApproval) error
}
