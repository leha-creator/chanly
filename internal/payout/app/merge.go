package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/leha-creator/chanly/internal/payout/domain"
	"github.com/leha-creator/chanly/internal/platform/audit"
	"github.com/leha-creator/chanly/internal/platform/ids"
)

func (s *Service) BankDetails(ctx context.Context, org uuid.UUID) (domain.BankDetails, error) {
	store, ok := s.Store.(domain.MergeStore)
	if !ok {
		return domain.BankDetails{}, domain.ErrUnsupported
	}
	return store.BankDetails(ctx, org)
}

func mergeToken(lines []domain.MergeLine) string {
	data, _ := json.Marshal(lines)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func (s *Service) MergePreview(ctx context.Context, org uuid.UUID) (*domain.PeriodBreakdown, string, error) {
	store, ok := s.Store.(domain.MergeStore)
	if !ok {
		return nil, "", nil
	}
	start, end, err := store.Window(ctx, org, time.Time{})
	if err != nil {
		return nil, "", err
	}
	lines, err := store.MergeCandidates(ctx, org, start, end, false)
	if err != nil || len(lines) == 0 || len(lines) > 1000 {
		return nil, "", err
	}

	preview := domain.PeriodBreakdown{Month: start.In(time.FixedZone("MSK", 10800)).Format("2006-01"), Start: start, End: end, PlannedEnd: end}
	for _, line := range lines {
		preview.Items = append(preview.Items, line.PeriodAmount)
	}
	return &preview, mergeToken(lines), nil
}

// MergePending replaces only the exact preview. The settlement and advertiser
// hold have already been posted by acceptance and must never be replayed.
func (s *Service) MergePending(ctx context.Context, admin, org uuid.UUID, revision int64, token, reason string) error {
	reason = strings.TrimSpace(reason)
	if org == uuid.Nil || !validDecision(admin, reason) || utf8.RuneCountInString(reason) > 500 || revision < 1 || len(token) != 64 {
		return domain.ErrInvalidPayout
	}
	store, ok := s.Store.(interface {
		domain.ScheduleStore
		domain.MergeStore
		domain.PeriodStore
	})
	if !ok {
		return domain.ErrUnsupported
	}
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		scope := domain.ScheduleScope{OrganizationID: org}
		if err := store.LockSchedule(ctx, scope, revision); err != nil {
			return err
		}
		state, err := s.PayoutSchedule(ctx, scope)
		if err != nil {
			return err
		}
		if !state.Monthly || state.Locked || !state.Available {
			return domain.ErrInvalidPayoutState
		}
		if err := store.LockPeriods(ctx, org); err != nil {
			return err
		}
		start, end, err := store.Window(ctx, org, time.Time{})
		if err != nil {
			return err
		}
		lines, err := store.MergeCandidates(ctx, org, start, end, true)
		if err != nil {
			return err
		}
		if len(lines) == 0 || len(lines) > 1000 || mergeToken(lines) != token {
			return domain.ErrInvalidPayoutState
		}
		var period uuid.UUID
		original := make([]uuid.UUID, 0, len(lines))
		for _, line := range lines {
			p, err := s.Store.PayoutByID(ctx, line.PayoutID, true)
			if err != nil {
				return err
			}
			if p.PlacementID != line.PlacementID || p.Amount != line.Amount || p.BloggerOrganizationID != org || p.Method != line.Method || p.Status != domain.StatusCreated {
				return domain.ErrInvalidPayoutState
			}
			if err := store.ArchiveUnsubmitted(ctx, p.ID); err != nil {
				return err
			}
			original = append(original, p.ID)
			p.ID = ids.New()
			id, err := s.accumulatePeriod(ctx, p, line.AcceptedAt)
			if err != nil {
				return err
			}
			if period != uuid.Nil && period != id {
				return domain.ErrInvalidPayoutState
			}
			period = id
		}
		b, err := store.LoadPeriod(ctx, period, true)
		if err != nil {
			return err
		}
		total, err := b.Total()
		if err != nil {
			return err
		}
		first := b.Lines[0].Facts
		for _, l := range b.Lines {
			f := l.Facts
			if f.LegalType != first.LegalType || f.TaxRegime != first.TaxRegime || !f.OfferAcceptedAt.Equal(first.OfferAcceptedAt) {
				return domain.ErrInvalidPayoutState
			}
		}
		return s.Audit.Record(ctx, audit.Entry{ActorType: audit.ActorAdmin, Action: "payout.merge", ObjectType: "payout", ObjectID: period.String(), OrganizationID: &org, Reason: &reason, Data: map[string]any{"admin_id": admin, "payout_ids": original, "period_amount": total}})
	})
}
