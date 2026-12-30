package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/leha-creator/chanly/internal/payout/domain"
	"github.com/leha-creator/chanly/internal/platform/logx"
)

type legalActFixture struct {
	monthlyStore
	payout  domain.Payout
	lines   []domain.PeriodLine
	body    []byte
	renders int
}

func (f *legalActFixture) PayoutByID(context.Context, uuid.UUID, bool) (domain.Payout, error) {
	return f.payout, nil
}
func (f *legalActFixture) LegalActPDF(context.Context, uuid.UUID) ([]byte, error) {
	if f.body == nil {
		return nil, domain.ErrNotFound
	}
	return f.body, nil
}
func (f *legalActFixture) LegalActData(_ context.Context, p domain.Payout, lines []domain.PeriodLine) (domain.LegalAct, error) {
	f.lines = lines
	return domain.LegalAct{Payout: p}, nil
}
func (f *legalActFixture) RenderLegalAct(domain.LegalAct) ([]byte, error) {
	f.renders++
	return []byte("act"), nil
}
func (f *legalActFixture) SaveLegalAct(_ context.Context, _ uuid.UUID, pdf []byte) ([]byte, error) {
	f.body = pdf
	return pdf, nil
}

func TestLegalActDownload(t *testing.T) {
	ctx := context.Background()
	org, anchor := uuid.New(), uuid.New()
	at := time.Now()
	from, to := domain.MonthWindow(at)
	for _, period := range []bool{false, true} {
		f := &legalActFixture{payout: domain.Payout{ID: uuid.New(), PlacementID: anchor, BloggerOrganizationID: org, CreatedAt: to, Method: domain.MethodBankTransfer, Status: domain.StatusCreated, Amount: 300}}
		p := &f.payout
		if period {
			p.IdempotencyKey = domain.PeriodKey(p.ID)
			facts := domain.ActData{LegalType: domain.LegalEntity, OrganizationID: org}
			f.b = domain.Period{ID: p.ID, OrganizationID: org, Anchor: anchor, Start: from, End: to, Closed: true, Lines: []domain.PeriodLine{
				{PlacementID: anchor, Amount: 100, AcceptedAt: at, Facts: facts},
				{PlacementID: uuid.New(), Amount: 200, AcceptedAt: at, Facts: facts},
			}}
		}
		svc := New(Deps{Log: logx.Discard(), Store: f, LegalActs: f})
		if _, err := svc.BloggerAct(ctx, uuid.New(), p.ID); !errors.Is(err, domain.ErrNotFound) || f.renders != 0 {
			t.Fatal("foreign access", err)
		}
		if period {
			p.Amount++
			if _, err := svc.AdminAct(ctx, p.ID); !errors.Is(err, domain.ErrInvalidPayout) {
				t.Fatal("wrong period total", err)
			}
			p.Amount--
		}
		body, err := svc.BloggerAct(ctx, org, p.ID)
		if err != nil || string(body) != "act" {
			t.Fatal(err)
		}
		if period {
			if len(f.lines) != 2 || f.lines[0].Amount != 100 || f.lines[1].Amount != 200 {
				t.Fatal(f.lines)
			}
		} else if len(f.lines) != 1 || f.lines[0].PlacementID != anchor || f.lines[0].Amount != 300 {
			t.Fatal(f.lines)
		}
		p.Status = domain.StatusSucceeded
		if _, err := svc.AdminAct(ctx, p.ID); err != nil || f.renders != 1 {
			t.Fatal("repeat render", err)
		}
		if _, err := svc.BloggerAct(ctx, uuid.New(), p.ID); !errors.Is(err, domain.ErrNotFound) {
			t.Fatal("foreign cached act", err)
		}
		p.Method = domain.MethodRocketwork
		if _, err := svc.AdminAct(ctx, p.ID); !errors.Is(err, domain.ErrNotFound) {
			t.Fatal("rocketwork act", err)
		}
	}
}
