package postgres

import (
	"context"
	"github.com/google/uuid"
	"github.com/leha-creator/chanly/internal/payout/domain"
	"github.com/leha-creator/chanly/internal/payout/postgres/sqlc"
)

func (s *Store) EnableManualReview(ctx context.Context, id uuid.UUID) error {
	n, err := s.q(ctx).EnableManualReview(ctx, id)
	if err != nil {
		return s.fail(ctx, "enable_manual_review", err)
	}
	if n != 1 {
		return domain.ErrInvalidPayoutState
	}
	return nil
}

func (s *Store) DepositWait(ctx context.Context, key string) (string, error) {
	return s.q(ctx).PayoutDepositWait(ctx, &key)
}

func (s *Store) ListManualReviews(ctx context.Context, ids []uuid.UUID) ([]uuid.UUID, error) {
	return s.q(ctx).ListManualReviews(ctx, ids)
}

func (s *Store) ReviewDefault(ctx context.Context) (bool, int64, error) {
	v, err := s.q(ctx).GetReviewDefault(ctx)
	return v.Manual, v.Revision, err
}

func (s *Store) SetReviewDefault(ctx context.Context, manual bool, revision int64) error {
	n, err := s.q(ctx).SetReviewDefault(ctx, sqlc.SetReviewDefaultParams{Manual: manual, Revision: revision})
	if err != nil {
		return s.fail(ctx, "set_review_default", err)
	}
	if n != 1 {
		return domain.ErrInvalidPayoutState
	}
	return nil
}

func (s *Store) ManualReview(ctx context.Context, id uuid.UUID) (bool, error) {
	manual, _, err := s.ReviewMode(ctx, id)
	return manual, err
}

func (s *Store) ReviewMode(ctx context.Context, id uuid.UUID) (bool, int64, error) {
	v, err := s.q(ctx).GetReviewMode(ctx, id)
	return v.Manual, v.ReleaseRevision, err
}

func (s *Store) EnableAutomaticReview(ctx context.Context, id uuid.UUID, revision int64) error {
	n, err := s.q(ctx).EnableAutomaticReview(ctx, sqlc.EnableAutomaticReviewParams{PayoutID: id, ReleaseRevision: revision})
	if err != nil {
		return s.fail(ctx, "enable_automatic_review", err)
	}
	if n != 1 {
		return domain.ErrInvalidPayoutState
	}
	return nil
}

func (s *Store) StepApproval(ctx context.Context, id uuid.UUID, action string) (domain.StepApproval, error) {
	v, err := s.q(ctx).GetStepApproval(ctx, sqlc.GetStepApprovalParams{PayoutID: id, Action: action})
	if err != nil {
		return domain.StepApproval{}, s.fail(ctx, "step_approval", err)
	}
	return domain.StepApproval(v), nil
}

func (s *Store) AddStepApproval(ctx context.Context, a domain.StepApproval) error {
	n, err := s.q(ctx).AddStepApproval(ctx, sqlc.AddStepApprovalParams(a))
	if err != nil {
		return s.fail(ctx, "add_step_approval", err)
	}
	if n != 1 {
		return domain.ErrInvalidPayoutState
	}
	return nil
}

func (s *Store) PreparationFailure(ctx context.Context, id uuid.UUID) (string, error) {
	return s.q(ctx).PayoutPreparationFailure(ctx, id)
}
