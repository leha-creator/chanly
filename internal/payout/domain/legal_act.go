package domain

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/leha-creator/chanly/internal/platform/money"
)

type LegalAct struct {
	PeriodStart, PeriodEnd time.Time
	Payout                 Payout
	Executor               BankDetails
	Address                string
	Lines                  []LegalActLine
}

type LegalActLine struct {
	OrderNumber            int64
	Channel                string
	PublishedAt, RemovedAt *time.Time
	Amount                 money.Kopecks
}

type LegalActStore interface {
	LegalActPDF(context.Context, uuid.UUID) ([]byte, error)
	LegalActData(context.Context, Payout, []PeriodLine) (LegalAct, error)
	SaveLegalAct(context.Context, uuid.UUID, []byte) ([]byte, error)
}

type LegalActRenderer interface {
	RenderLegalAct(LegalAct) ([]byte, error)
}
