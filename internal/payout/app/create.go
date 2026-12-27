package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/leha-creator/chanly/internal/payout/domain"
	"github.com/leha-creator/chanly/internal/platform/alert"
	"github.com/leha-creator/chanly/internal/platform/ids"
	"github.com/leha-creator/chanly/internal/platform/job"
	"github.com/leha-creator/chanly/internal/platform/logx"
	"github.com/leha-creator/chanly/internal/platform/money"
)

// PayoutRequest — создать выплату по принятому размещению (R-4).
type PayoutRequest struct {
	AcceptedAt   time.Time
	PlacementID  uuid.UUID
	BloggerOrgID uuid.UUID
	Amount       money.Kopecks
}

// Create создаёт выплату в транзакции вызывающего (I-10): переход в accepted, проводка
// settlement и выплата фиксируются вместе. Способ — по типу лица (R-3); для rocketwork —
// задание send_payout (I-13). Выплата уже есть — её идентификатор без новой строки.
func (s *Service) Create(ctx context.Context, r PayoutRequest) (uuid.UUID, error) {
	const op = "Payout.Create"
	if r.Amount <= 0 {
		return uuid.Nil, fmt.Errorf("%w: amount %d", domain.ErrInvalidPayout, r.Amount)
	}
	latest, err := s.Store.LatestPayout(ctx, r.PlacementID, true)
	// Перезапуск неудачной попытки — отдельная операция Retry с проверками и аудитом.
	if err == nil {
		s.log.DebugContext(ctx, "payout already exists", logx.KeyOp, op, KeyPlacementID, r.PlacementID, KeyPayoutID, latest.ID,
			"status", latest.Status)
		return latest.ID, nil
	}
	if !errors.Is(err, domain.ErrNotFound) {
		return uuid.Nil, err
	}
	if store, ok := s.Store.(domain.PeriodStore); ok {
		reserved, lookupErr := store.ReservedPeriod(ctx, r.PlacementID)
		if lookupErr != nil {
			return uuid.Nil, lookupErr
		}
		if reserved != uuid.Nil {
			return reserved, nil
		}
	}
	payee, err := s.Organizations.ForPayout(ctx, r.BloggerOrgID)
	if err != nil {
		return uuid.Nil, err
	}
	method := domain.MethodFor(payee.LegalType)
	contractorID := uuid.Nil
	if method == domain.MethodRocketwork {
		c, err := s.Store.ContractorByOrg(ctx, r.BloggerOrgID, false)
		if err != nil {
			return uuid.Nil, fmt.Errorf("%s: contractor of %s: %w", op, r.BloggerOrgID, err)
		}
		contractorID = c.ID
	}
	now := s.Clock.Now()
	p, err := domain.NewPayout(ids.New(), r.PlacementID, r.BloggerOrgID, method, contractorID, r.Amount, now)
	if err != nil {
		return uuid.Nil, err
	}
	if method == domain.MethodRocketwork {
		monthly, err := s.scheduleAtAcceptance(ctx, r)
		if err != nil {
			return uuid.Nil, err
		}
		if monthly {
			return s.accumulatePeriod(ctx, p, r.AcceptedAt)
		}
	}
	return s.insertIndividual(ctx, p, payee.LegalType == domain.SelfEmployed, false)
}

// insertIndividual records review requirements in the transaction before the send job is visible.
func (s *Service) insertIndividual(ctx context.Context, p domain.Payout, selfEmployed, requireReview bool) (uuid.UUID, error) {
	const op = "Payout.InsertIndividual"
	if err := s.Store.InsertPayout(ctx, p); err != nil {
		return uuid.Nil, err
	}
	if p.Method == domain.MethodRocketwork {
		if requireReview {
			workflow, ok := s.Store.(domain.WorkflowStore)
			if !ok {
				return uuid.Nil, domain.ErrProviderDisabled
			}
			manual, err := workflow.ManualReview(ctx, p.ID)
			if err != nil {
				return uuid.Nil, err
			}
			if !manual {
				if err := workflow.EnableManualReview(ctx, p.ID); err != nil {
					return uuid.Nil, err
				}
			}
		}
		if err := s.Jobs.Enqueue(ctx, job.Job{Kind: KindSendPayout, DedupeKey: SendKey(p.ID),
			Payload: PayoutPayload{PayoutID: p.ID}, MaxAttempts: SendAttempts}); err != nil {
			return uuid.Nil, err
		}
	}
	s.log.InfoContext(ctx, "payout created", logx.KeyOp, op, KeyPayoutID, p.ID, KeyPlacementID, p.PlacementID,
		logx.KeyOrganizationID, p.BloggerOrganizationID, "method", p.Method, KeyAmount, int64(p.Amount), KeyAttempt, p.Attempt,
		KeyIdempotencyKey, p.IdempotencyKey)
	if selfEmployed {
		s.checkNPD(ctx, p)
	}
	return p.ID, nil
}

// checkNPD — предупреждение о годовом лимите самозанятого (R-13). Не блокирует выплату.
func (s *Service) checkNPD(ctx context.Context, p domain.Payout) {
	from, to := domain.YearBounds(s.Clock.Now())
	sum, err := s.Store.SucceededSum(ctx, p.BloggerOrganizationID, from, to)
	if err != nil {
		s.log.WarnContext(ctx, "npd income check failed", logx.KeyOp, "Payout.CheckNPD", logx.KeyError, err.Error())
		return
	}
	if !domain.NPDWarning(sum, p.Amount, s.Config.NPDAnnualLimit) {
		return
	}
	s.log.WarnContext(ctx, "npd income limit approaching", logx.KeyOp, "Payout.CheckNPD", logx.KeyOrganizationID,
		p.BloggerOrganizationID, "year_sum", int64(sum), KeyAmount, int64(p.Amount), "limit", int64(s.Config.NPDAnnualLimit))
	s.raise(ctx, alert.LevelWarn, AlertNPDLimit, organizationObject(p.BloggerOrganizationID),
		"self-employed blogger is close to the annual income limit",
		map[string]any{"organization_id": p.BloggerOrganizationID.String(), "year_sum": int64(sum), "amount": int64(p.Amount)})
}
