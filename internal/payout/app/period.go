package app

import (
	"context"
	"errors"
	"fmt"
	"github.com/leha-creator/chanly/internal/platform/audit"
	"github.com/leha-creator/chanly/internal/platform/money"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/leha-creator/chanly/internal/payout/domain"
	"github.com/leha-creator/chanly/internal/platform/job"
)

func noticePlacement(p domain.Payout) uuid.UUID {
	if p.IsPeriod() {
		return uuid.Nil
	}
	return p.PlacementID
}

// Only explicitly allowlisted pilots can use the separate automatic approval flag.
func (s *Service) automaticPilot(org uuid.UUID) bool {
	return slices.Contains(s.Config.MonthlyOrgs, org.String())
}

func (s *Service) accumulatePeriod(ctx context.Context, p domain.Payout, accepted time.Time) (uuid.UUID, error) {
	store, ok := s.Store.(domain.PeriodStore)
	if !ok || accepted.IsZero() || (p.Method == domain.MethodRocketwork && !s.canGroup()) {
		return uuid.Nil, domain.ErrInvalidPayout
	}
	p.CreatedAt = accepted
	facts := domain.ActData{OrganizationID: p.BloggerOrganizationID, LegalType: domain.LegalEntity}
	if p.Method == domain.MethodRocketwork {
		var err error
		facts, err = s.ActSource.ForAct(ctx, p)
		if err != nil {
			return uuid.Nil, err
		}
	}
	if facts.OrganizationID != p.BloggerOrganizationID {
		return uuid.Nil, domain.ErrInvalidPayout
	}
	windows, ok := s.Store.(domain.WindowStore)
	if !ok {
		return uuid.Nil, domain.ErrUnsupported
	}
	if err := windows.LockPeriods(ctx, p.BloggerOrganizationID); err != nil {
		return uuid.Nil, err
	}
	from, to, err := windows.Window(ctx, p.BloggerOrganizationID, accepted)
	if err != nil {
		return uuid.Nil, err
	}
	b := domain.Period{ID: p.ID, OrganizationID: p.BloggerOrganizationID, Start: from, End: to, AllowAutomatic: s.Config.MonthlyAutomatic && s.automaticPilot(p.BloggerOrganizationID)}
	line := domain.PeriodLine{PlacementID: p.PlacementID, Amount: p.Amount, AcceptedAt: accepted, Facts: facts}
	id, first, err := store.Accumulate(ctx, b, line)
	if err != nil {
		return uuid.Nil, err
	}
	if first {
		err = s.Jobs.Enqueue(ctx, job.Job{Kind: KindClosePeriod, DedupeKey: KindClosePeriod + ":" + id.String(),
			RunAt: to, Payload: PayoutPayload{PayoutID: id}, MaxAttempts: SendAttempts})
		if err != nil {
			return uuid.Nil, err
		}
	}
	s.log.InfoContext(ctx, "placement reserved for monthly payout", "period_id", id, KeyPlacementID, p.PlacementID, "ends_at", to)
	return id, nil
}

// ClosePeriod commits membership, the first attempt, immutable agreement, review
// policy and send job together. Initial executor binding happens before the transaction.
func (s *Service) ClosePeriod(ctx context.Context, id uuid.UUID) (err error) {
	return s.closePeriod(ctx, id, nil)
}

type EarlyDecision struct {
	Admin, ID     uuid.UUID
	Reason, Token string
	Amount        money.Kopecks
}

func (s *Service) CloseEarly(ctx context.Context, d EarlyDecision) error {
	d.Reason = strings.TrimSpace(d.Reason)
	if !validDecision(d.Admin, d.Reason) || utf8.RuneCountInString(d.Reason) > 500 || d.ID == uuid.Nil || d.Amount <= 0 || len(d.Token) != 64 {
		return domain.ErrInvalidPayout
	}
	return s.closePeriod(ctx, d.ID, &d)
}

func (s *Service) closePeriod(ctx context.Context, id uuid.UUID, decision *EarlyDecision) (err error) {
	defer func() {
		if err != nil {
			if _, waiting := job.PostponedFor(err); !waiting {
				s.log.ErrorContext(ctx, "monthly payout close blocked", "period_id", id, "error_type", fmt.Sprintf("%T", err))
			}
		}
	}()
	store, ok := s.Store.(domain.PeriodStore)
	if !ok {
		return domain.ErrProviderDisabled
	}
	preview, err := store.LoadPeriod(ctx, id, false)
	// Removing the final line cancels the empty header, including on replay.
	if errors.Is(err, domain.ErrNotFound) {
		if decision != nil {
			return domain.ErrInvalidPayoutState
		}
		return nil
	}
	if err != nil {
		return err
	}
	if preview.Closed {
		return replayDecision(preview, decision)
	}
	if decision != nil {
		if err := s.verifyEarly(preview, *decision, s.Clock.Now()); err != nil {
			return err
		}
	} else if now := s.Clock.Now(); now.Before(preview.End) {
		return job.Postpone(domain.ErrInvalidPayoutState, preview.End.Sub(now))
	}
	if len(preview.Lines) == 0 {
		return domain.ErrInvalidPayout
	}
	bank := preview.Lines[0].Facts.LegalType == domain.LegalEntity
	if !bank {
		if s.Config.ProviderScope == nil || s.Config.ActTemplates == nil || s.Config.AgreementTemplate == nil || !s.Config.ProviderEnabled {
			return domain.ErrProviderDisabled
		}
		workflow, ok := s.Store.(domain.WorkflowStore)
		if !ok {
			return domain.ErrProviderDisabled
		}
		if _, err := workflow.ExecutorBinding(ctx, *s.Config.ProviderScope, preview.OrganizationID); errors.Is(err, domain.ErrNotFound) {
			c, err := s.Store.ContractorByOrg(ctx, preview.OrganizationID, false)
			if err != nil {
				return err
			}
			resolved, err := s.resolveContractor(ctx, c)
			if err != nil {
				return err
			}
			if resolved.Status != domain.ContractorActive {
				return s.workflowWait("executor not ready")
			}
		} else if err != nil {
			return err
		}
	}
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		if decision != nil {
			windows, ok := s.Store.(domain.WindowStore)
			if !ok {
				return domain.ErrUnsupported
			}
			if err := windows.LockPeriods(ctx, preview.OrganizationID); err != nil {
				return err
			}
		}
		b, err := store.LoadPeriod(ctx, id, true)
		if errors.Is(err, domain.ErrNotFound) {
			if decision != nil {
				return domain.ErrInvalidPayoutState
			}
			return nil
		}
		if err != nil {
			return err
		}
		if b.Closed {
			return replayDecision(b, decision)
		}
		now := s.Clock.Now()
		if decision != nil {
			if err := s.verifyEarly(b, *decision, now); err != nil {
				return err
			}
			b.AllowAutomatic = false
		} else if now.Before(b.End) {
			return job.Postpone(domain.ErrInvalidPayoutState, b.End.Sub(now))
		}
		amount, err := b.Total()
		if err != nil {
			return err
		}
		method := domain.MethodFor(b.Lines[0].Facts.LegalType)
		var contractorID uuid.UUID
		if method == domain.MethodRocketwork {
			contractor, err := s.Store.ContractorByOrg(ctx, b.OrganizationID, false)
			if err != nil {
				return err
			}
			contractorID = contractor.ID
		}
		p, err := domain.NewPayout(b.ID, b.Anchor, b.OrganizationID, method, contractorID, amount, now)
		if err != nil {
			return err
		}
		p.IdempotencyKey = domain.PeriodKey(p.ID)
		if err := s.checkLines(ctx, p, b.Lines); err != nil {
			return err
		}
		if s.Organizations == nil {
			return domain.ErrProviderDisabled
		}
		payee, err := s.Organizations.ForPayout(ctx, b.OrganizationID)
		if err != nil {
			return err
		}
		if payee.LegalType != b.Lines[0].Facts.LegalType {
			return domain.ErrInvalidPayout
		}
		confirmation := ""
		if decision != nil {
			confirmation = decision.key()
		}
		if err := store.SealPeriod(ctx, id, now, confirmation); err != nil {
			return err
		}
		if err := s.Store.InsertPayout(ctx, p); err != nil {
			return err
		}
		if decision != nil {
			placements := make([]uuid.UUID, 0, len(b.Lines))
			for _, line := range b.Lines {
				placements = append(placements, line.PlacementID)
			}
			err = s.Audit.Record(ctx, audit.Entry{ActorType: audit.ActorAdmin, Action: "payout.close_early", ObjectType: "payout", ObjectID: p.ID.String(), OrganizationID: &b.OrganizationID, Reason: &decision.Reason, Data: map[string]any{"admin_id": decision.Admin, "period_id": b.ID, "payout_id": p.ID, "placement_ids": placements, "amount": amount, "starts_at": b.Start, "closed_at": now, "planned_end": b.End}})
			if err != nil {
				return err
			}
		}
		if method == domain.MethodBankTransfer {
			return nil
		}
		if err := s.preparePeriod(ctx, p, b.AllowAutomatic); err != nil {
			return err
		}
		if err := s.Jobs.Enqueue(ctx, job.Job{Kind: KindSendPayout, DedupeKey: SendKey(p.ID), Payload: PayoutPayload{PayoutID: p.ID}, MaxAttempts: SendAttempts}); err != nil {
			return err
		}
		if b.Lines[0].Facts.LegalType == domain.SelfEmployed {
			s.checkNPD(ctx, p)
		}
		s.log.InfoContext(ctx, "monthly payout prepared", KeyPayoutID, p.ID, "placements", len(b.Lines), KeyAmount, int64(amount))
		return nil
	})
}

func (s *Service) preparePeriod(ctx context.Context, p domain.Payout, allowAutomatic bool) error {
	store, ok := s.Store.(domain.WorkflowStore)
	if !ok {
		return domain.ErrProviderDisabled
	}
	// The pilot requires senior approval even when individual payouts are automatic.
	if !allowAutomatic || !s.Config.MonthlyAutomatic || !s.automaticPilot(p.BloggerOrganizationID) {
		manual, err := store.ManualReview(ctx, p.ID)
		if err != nil {
			return err
		}
		if !manual {
			if err := store.EnableManualReview(ctx, p.ID); err != nil {
				return err
			}
		}
	}
	_, err := s.preparePayoutWorkflow(ctx, p)
	return err
}

func (s *Service) loadPayoutPeriod(ctx context.Context, p domain.Payout) (domain.Period, error) {
	store, ok := s.Store.(domain.PeriodStore)
	if !ok {
		return domain.Period{}, domain.ErrProviderDisabled
	}
	b, err := store.PeriodForAnchor(ctx, p.PlacementID)
	if err != nil {
		return domain.Period{}, err
	}
	if !b.Closed {
		return domain.Period{}, domain.ErrInvalidPayoutState
	}
	return b, b.ValidatePayout(p)
}

func (s *Service) payoutLines(ctx context.Context, p domain.Payout) ([]domain.PeriodLine, error) {
	if !p.IsPeriod() {
		return []domain.PeriodLine{{PlacementID: p.PlacementID, Amount: p.Amount}}, nil
	}
	b, err := s.loadPayoutPeriod(ctx, p)
	return b.Lines, err
}

func (s *Service) checkPayoutPlacements(ctx context.Context, p domain.Payout) error {
	lines, err := s.payoutLines(ctx, p)
	if err != nil {
		return err
	}
	return s.checkLines(ctx, p, lines)
}

func (s *Service) checkLines(ctx context.Context, p domain.Payout, lines []domain.PeriodLine) error {
	for _, line := range lines {
		info, err := s.Placements.Info(ctx, line.PlacementID)
		if err != nil {
			return err
		}
		if info.Status != domain.PlacementStatusAccepted || info.BloggerOrgID != p.BloggerOrganizationID || info.PayoutAmount != line.Amount {
			return domain.ErrPlacementState
		}
	}
	return nil
}

func (s *Service) settlePlacements(ctx context.Context, p domain.Payout) error {
	lines, err := s.payoutLines(ctx, p)
	if err != nil {
		return err
	}
	posting := p
	if p.IsPeriod() {
		if err := s.checkLines(ctx, p, lines); err != nil {
			return err
		}
		// The aggregate ledger entry is linked through payout_id, not a single placement.
		posting.PlacementID = uuid.Nil
	}
	if err := s.Ledger.Payout(ctx, posting); err != nil {
		return fmt.Errorf("payout ledger: %w", err)
	}
	for _, line := range lines {
		if err := s.Placements.MarkPaid(ctx, line.PlacementID, p.ID); err != nil {
			return err
		}
	}
	return nil
}
