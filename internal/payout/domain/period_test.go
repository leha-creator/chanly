package domain

import (
	"math"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/leha-creator/chanly/internal/platform/money"
)

func TestPayoutMonthBoundary(t *testing.T) {
	boundary := time.Date(2026, 12, 31, 21, 0, 0, 0, time.UTC)
	dec, jan := MonthWindow(boundary.Add(-time.Nanosecond))
	start, end := MonthWindow(boundary)
	if !jan.Equal(boundary) || !start.Equal(boundary) || !dec.Equal(start.AddDate(0, -1, 0)) || !end.Equal(start.AddDate(0, 1, 0)) {
		t.Fatal(dec, jan, start, end)
	}
}

func periodFixture() (AgreementTerms, Payout, Period, ActTemplates, time.Time) {
	terms, p, facts, templates, at := actFixture()
	start, end := MonthWindow(at)
	p.Method = MethodRocketwork
	p.PlacementID = uuid.New()
	p.IdempotencyKey = PeriodKey(p.ID)
	p.Amount, terms.Amount = 2650000, 2650000
	p.CreatedAt = end
	period := Period{ID: p.ID, OrganizationID: p.BloggerOrganizationID, Anchor: p.PlacementID, Start: start, End: end}
	for i, amount := range []int64{750000, 1000000, 900000} {
		line := PeriodLine{PlacementID: uuid.New(), AcceptedAt: at.Add(time.Duration(i) * time.Hour), Facts: facts}
		if i == 0 {
			line.PlacementID = p.PlacementID
		}
		line.Facts.OrderNumber += int64(i)
		line.Facts.PublishedAt = facts.PublishedAt.Add(-time.Duration(i) * 24 * time.Hour)
		line.Facts.RemovedAt = facts.RemovedAt.Add(time.Duration(i) * time.Hour)
		line.Amount = money.Kopecks(amount)
		period.Lines = append(period.Lines, line)
	}
	return terms, p, period, templates, end.Add(time.Hour)
}

func TestPeriodActTotalRowCostsAndSnapshot(t *testing.T) {
	base, p, b, templates, at := periodFixture()
	got, err := base.WithPeriodAct(p, b, templates, at)
	if err != nil {
		t.Fatal(err)
	}
	if got.Amount != 2650000 || !got.ActRequired || len(got.Variables.Table) != 3 || got.PeriodFrom != "2026-11-13" || got.PeriodTo != "2026-11-16" || got.DocumentDate != "2026-12-01" {
		t.Fatalf("unexpected period terms: %+v", got)
	}
	for i, cost := range []string{"7500.00", "10000.00", "9000.00"} {
		if got.Variables.Table[i].Cost != cost {
			t.Fatal(i, cost)
		}
	}
	_, hash, err := got.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	b.Lines[1].Facts.OrderNumber++
	changed, err := base.WithPeriodAct(p, b, templates, at)
	if err != nil {
		t.Fatal(err)
	}
	_, other, err := changed.Snapshot()
	if err != nil || hash == other {
		t.Fatal("act line missing from approved terms")
	}
}

func TestPeriodRefusesInvalidComposition(t *testing.T) {
	for name, change := range map[string]func(*Payout, *Period){
		"duplicate":   func(_ *Payout, b *Period) { b.Lines[1].PlacementID = b.Anchor },
		"other payee": func(_ *Payout, b *Period) { b.Lines[1].Facts.OrganizationID = uuid.New() },
		"other offer": func(_ *Payout, b *Period) {
			b.Lines[1].Facts.OfferAcceptedAt = b.Lines[1].Facts.OfferAcceptedAt.Add(time.Hour)
		},
		"different tax": func(_ *Payout, b *Period) { b.Lines[1].Facts.TaxRegime = "other" },
		"late":          func(_ *Payout, b *Period) { b.Lines[2].AcceptedAt = b.End },
		"overflow":      func(_ *Payout, b *Period) { b.Lines[2].Amount = math.MaxInt64 },
		"wrong total":   func(p *Payout, _ *Period) { p.Amount++ },
		"wrong row":     func(_ *Payout, b *Period) { b.Lines[1].Facts.PublicationURL = "" },
		"wrong route":   func(p *Payout, _ *Period) { p.IdempotencyKey = IdempotencyKey(p.ID) },
		"early":         func(p *Payout, _ *Period) { p.CreatedAt = p.CreatedAt.Add(-time.Second) },
		"empty":         func(_ *Payout, b *Period) { b.Lines = nil },
	} {
		t.Run(name, func(t *testing.T) {
			terms, p, b, templates, at := periodFixture()
			change(&p, &b)
			terms.Amount = p.Amount
			if _, err := terms.WithPeriodAct(p, b, templates, at); err == nil {
				t.Fatal("accepted invalid batch")
			}
		})
	}
}
