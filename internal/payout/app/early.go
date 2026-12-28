package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"

	"github.com/leha-creator/chanly/internal/payout/domain"
	"github.com/leha-creator/chanly/internal/platform/money"
)

type PeriodPreview struct {
	domain.PeriodBreakdown
	Amount         money.Kopecks
	Token, Blocked string
}

func (d EarlyDecision) key() string {
	data, _ := json.Marshal(d)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func replayDecision(b domain.Period, d *EarlyDecision) error {
	if d != nil && d.key() != b.EarlyConfirmation {
		return domain.ErrInvalidPayoutState
	}
	return nil
}

func periodToken(b domain.Period) string {
	data, _ := json.Marshal(b)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func (s *Service) OpenPeriods(ctx context.Context, id uuid.UUID) ([]PeriodPreview, error) {
	store, ok := s.Store.(domain.PeriodStore)
	if !ok {
		return nil, domain.ErrUnsupported
	}
	list, err := store.OpenPeriods(ctx, id)
	if err != nil {
		return nil, err
	}
	sort.Slice(list, func(i, j int) bool { return list[i].End.Before(list[j].End) })
	out := make([]PeriodPreview, 0, len(list))
	for _, batch := range list {
		preview := PeriodPreview{PeriodBreakdown: batch}
		for _, item := range batch.Items {
			preview.Amount += item.Amount
		}
		if id != uuid.Nil {
			b, err := store.LoadPeriod(ctx, id, false)
			if err != nil {
				return nil, err
			}
			if b.Closed || len(b.Lines) != len(batch.Items) {
				return nil, domain.ErrInvalidPayoutState
			}
			for i, item := range batch.Items {
				if item.PlacementID != b.Lines[i].PlacementID || item.Amount != b.Lines[i].Amount {
					return nil, domain.ErrInvalidPayoutState
				}
			}
			preview.Token = periodToken(b)
			if err := s.verifyEarly(b, EarlyDecision{Token: preview.Token, Amount: preview.Amount}, s.Clock.Now()); err != nil {
				preview.Blocked = "Проверьте состав и данные для акта"
				if batch.ReadyAt.After(s.Clock.Now()) {
					preview.Blocked = "Ещё не закончился срок публикации"
				}
				if !s.Clock.Now().Before(b.End) {
					preview.Blocked = "Наступило плановое закрытие"
				}
			}
		}
		out = append(out, preview)
	}
	return out, nil
}

func (s *Service) verifyEarly(b domain.Period, d EarlyDecision, at time.Time) error {
	total, err := b.Total()
	if err != nil {
		return err
	}
	if b.Closed || !at.Before(b.End) || total != d.Amount || periodToken(b) != d.Token {
		return domain.ErrInvalidPayoutState
	}
	first := b.Lines[0].Facts
	for _, line := range b.Lines {
		if line.AcceptedAt.After(at) || line.Facts.RemovedAt.After(at) {
			return domain.ErrInvalidPayoutState
		}
	}
	if first.LegalType == domain.LegalEntity {
		return nil
	}
	if s.Config.ActTemplates == nil || s.Config.AgreementTemplate == nil || !s.Config.ProviderEnabled {
		return domain.ErrProviderDisabled
	}
	p := domain.Payout{ID: b.ID, PlacementID: b.Anchor, BloggerOrganizationID: b.OrganizationID, Amount: total, CreatedAt: at, Method: domain.MethodRocketwork, IdempotencyKey: domain.PeriodKey(b.ID)}
	b.End = at
	terms := *s.Config.AgreementTemplate
	terms.Amount = total
	terms.ExecutorID = 1
	terms.EmploymentKind = "entrepreneur"
	if first.LegalType == domain.SelfEmployed {
		terms.EmploymentKind = "selfemployed"
	}
	_, err = terms.WithPeriodAct(p, b, *s.Config.ActTemplates, at)
	return err
}
