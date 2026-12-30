package bridge

import (
	billing "github.com/leha-creator/chanly/internal/billing/domain"
	billingpdf "github.com/leha-creator/chanly/internal/billing/pdf"
	"github.com/leha-creator/chanly/internal/payout/domain"
)

type LegalActRenderer struct {
	PDF      billingpdf.Renderer
	Customer billing.Supplier
}

func (r LegalActRenderer) RenderLegalAct(act domain.LegalAct) ([]byte, error) {
	p, b := act.Payout, act.Executor
	doc := billingpdf.PlacementAct{
		PeriodStart: act.PeriodStart, PeriodEnd: act.PeriodEnd,
		Number: p.ID.String(), IssuedAt: p.CreatedAt, Customer: r.Customer,
		Executor: billing.OrgRequisites{Name: b.Name, INN: b.INN, KPP: b.KPP, Address: act.Address},
		Amount:   p.Amount, VAT: b.VAT,
	}
	for _, line := range act.Lines {
		doc.Rows = append(doc.Rows, billingpdf.PlacementRow{Order: line.OrderNumber, Channel: line.Channel, Start: line.PublishedAt, End: line.RemovedAt, Amount: line.Amount})
	}
	return r.PDF.PlacementAct(doc)
}
