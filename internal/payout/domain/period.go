package domain

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/leha-creator/chanly/internal/platform/money"
)

// MonthWindow uses the final acceptance instant, with an exclusive upper bound.
func MonthWindow(accepted time.Time) (time.Time, time.Time) {
	local := accepted.In(moscow)
	start := time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, moscow)
	return start, start.AddDate(0, 1, 0)
}

const periodPrefix = "rw-period:"

func PeriodKey(id uuid.UUID) string { return periodPrefix + id.String() }
func (p Payout) IsPeriod() bool     { return strings.HasPrefix(p.IdempotencyKey, periodPrefix) }

type PeriodLine struct {
	PlacementID uuid.UUID
	Amount      money.Kopecks
	AcceptedAt  time.Time
	Facts       ActData
}

// Anchor is the representative placement used by the existing registry and retry index.
// All financial and document operations use the complete, ordered membership.
type Period struct {
	ID, OrganizationID, Anchor uuid.UUID
	Start, End                 time.Time
	Closed, AllowAutomatic     bool
	EarlyConfirmation          string
	Lines                      []PeriodLine
}

// PeriodBreakdown contains only statement data. Facts stay private to the workflow.
type PeriodBreakdown struct {
	ID, OrganizationID              uuid.UUID
	OrganizationName, LegalType     string
	Start, End, PlannedEnd, ReadyAt time.Time
	Month                           string
	Items                           []PeriodAmount
}

type PeriodAmount struct {
	OrderID, ChannelID uuid.UUID
	OrderNumber        int64
	ChannelTitle       string
	PlacementID        uuid.UUID
	Amount             money.Kopecks
}

type WindowStore interface {
	Window(context.Context, uuid.UUID, time.Time) (time.Time, time.Time, error)
	LockPeriods(context.Context, uuid.UUID) error
}
type PeriodStore interface {
	OpenPeriods(context.Context, uuid.UUID) ([]PeriodBreakdown, error)
	PeriodBreakdowns(context.Context, []uuid.UUID, uuid.UUID) (map[uuid.UUID]PeriodBreakdown, error)
	ReservedPeriod(context.Context, uuid.UUID) (uuid.UUID, error)
	Accumulate(context.Context, Period, PeriodLine) (uuid.UUID, bool, error)
	LoadPeriod(context.Context, uuid.UUID, bool) (Period, error)
	PeriodForAnchor(context.Context, uuid.UUID) (Period, error)
	SealPeriod(context.Context, uuid.UUID, time.Time, string) error
}

func (b Period) Total() (money.Kopecks, error) {
	if b.ID == uuid.Nil || b.OrganizationID == uuid.Nil || len(b.Lines) == 0 || len(b.Lines) > 1000 || b.Anchor == uuid.Nil {
		return 0, ErrInvalidPayout
	}
	seen := make(map[uuid.UUID]bool, len(b.Lines))
	var sum money.Kopecks
	for _, line := range b.Lines {
		if line.PlacementID == uuid.Nil || seen[line.PlacementID] || b.Start.IsZero() || line.AcceptedAt.Before(b.Start) || !line.AcceptedAt.Before(b.End) ||
			line.Amount <= 0 || line.Amount > math.MaxInt64-sum || line.Facts.OrganizationID != b.OrganizationID {
			return 0, fmt.Errorf("%w: invalid period line", ErrInvalidPayout)
		}
		seen[line.PlacementID] = true
		sum += line.Amount
	}
	if !seen[b.Anchor] {
		return 0, ErrInvalidPayout
	}
	return sum, nil
}

func (b Period) ValidatePayout(p Payout) error {
	total, err := b.Total()
	if err != nil {
		return err
	}
	if !p.IsPeriod() || p.Method != MethodFor(b.Lines[0].Facts.LegalType) || p.PlacementID != b.Anchor || p.BloggerOrganizationID != b.OrganizationID || total != p.Amount || p.CreatedAt.Before(b.End) {
		return fmt.Errorf("%w: payout period mismatch", ErrInvalidPayout)
	}
	return nil
}

// WithPeriodAct reuses the per-placement rules and checks offer and tax compatibility
// before assembling the final document. The service dates enclose the actual publications.
func (t AgreementTerms) WithPeriodAct(p Payout, b Period, templates ActTemplates, at time.Time) (AgreementTerms, error) {
	if err := b.ValidatePayout(p); err != nil {
		return t, err
	}
	if t.Amount != p.Amount {
		return t, ErrInvalidPayout
	}
	first := b.Lines[0].Facts
	var frozen AgreementTerms
	for i, line := range b.Lines {
		data := line.Facts
		if data.LegalType != first.LegalType || data.TaxRegime != first.TaxRegime || !data.OfferAcceptedAt.Equal(first.OfferAcceptedAt) {
			return t, fmt.Errorf("%w: incompatible act data", ErrInvalidPayout)
		}
		item := p
		item.PlacementID, item.Amount, item.CreatedAt = line.PlacementID, line.Amount, line.AcceptedAt
		one := t
		one.Amount = line.Amount
		row, err := one.WithAct(item, data, templates, at)
		if err != nil {
			return t, err
		}
		if i == 0 {
			frozen = row
			frozen.Amount = p.Amount
			continue
		}
		if row.PeriodFrom < frozen.PeriodFrom {
			frozen.PeriodFrom = row.PeriodFrom
		}
		if row.PeriodTo > frozen.PeriodTo {
			frozen.PeriodTo = row.PeriodTo
		}
		frozen.Variables.Table = append(frozen.Variables.Table, row.Variables.Table[0])
	}
	return frozen, frozen.Validate()
}
