package app

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/leha-creator/chanly/internal/payout/domain"
)

// BloggerAct проверяет владельца до чтения PDF, в том числе при повторной загрузке.
func (s *Service) BloggerAct(ctx context.Context, org, id uuid.UUID) ([]byte, error) {
	if org == uuid.Nil {
		return nil, domain.ErrNotFound
	}
	p, err := s.Store.PayoutByID(ctx, id, false)
	if err != nil {
		return nil, err
	}
	if p.BloggerOrganizationID != org {
		return nil, domain.ErrNotFound
	}
	return s.legalAct(ctx, p)
}

func (s *Service) AdminAct(ctx context.Context, id uuid.UUID) ([]byte, error) {
	p, err := s.Store.PayoutByID(ctx, id, false)
	if err != nil {
		return nil, err
	}
	return s.legalAct(ctx, p)
}

func (s *Service) legalAct(ctx context.Context, p domain.Payout) ([]byte, error) {
	if p.Method != domain.MethodBankTransfer || p.Status == domain.StatusFailed {
		return nil, domain.ErrNotFound
	}
	store, ok := s.Store.(domain.LegalActStore)
	if !ok || s.LegalActs == nil {
		return nil, domain.ErrUnsupported
	}
	body, err := store.LegalActPDF(ctx, p.ID)
	if !errors.Is(err, domain.ErrNotFound) {
		return body, err
	}
	var period domain.Period
	lines := []domain.PeriodLine{{PlacementID: p.PlacementID, Amount: p.Amount}}
	if p.IsPeriod() {
		period, err = s.loadPayoutPeriod(ctx, p)
		if err != nil {
			return nil, err
		}
		lines = period.Lines
	}
	doc, err := store.LegalActData(ctx, p, lines)
	if err != nil {
		return nil, err
	}
	doc.PeriodStart, doc.PeriodEnd = period.Start, period.End
	body, err = s.LegalActs.RenderLegalAct(doc)
	if err != nil {
		return nil, err
	}
	return store.SaveLegalAct(ctx, p.ID, body)
}
