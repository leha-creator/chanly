package pdf

import (
	"fmt"
	"time"

	"github.com/leha-creator/chanly/internal/billing/domain"
	"github.com/leha-creator/chanly/internal/platform/money"
)

// PlacementAct — услуги автора-юрлица. Платформа выступает заказчиком.
type PlacementAct struct {
	PeriodStart, PeriodEnd time.Time
	Number                 string
	IssuedAt               time.Time
	Executor               domain.OrgRequisites
	Customer               domain.Supplier
	Rows                   []PlacementRow
	Amount                 money.Kopecks
	VAT                    string
}

type PlacementRow struct {
	Order      int64
	Channel    string
	Start, End *time.Time
	Amount     money.Kopecks
}

func vatText(amount money.Kopecks, vat string) string {
	if vat == "none" {
		return "Без НДС"
	}
	rate := map[string]int64{"vat_5": 5, "vat_7": 7, "vat_22": 22}[vat]
	if rate == 0 {
		return ""
	}
	// Ставка включена в стоимость. Деление до умножения исключает переполнение.
	base := int64(amount)
	divisor := 100 + rate
	tax := base/divisor*rate + (base%divisor*rate+divisor/2)/divisor
	return fmt.Sprintf("В том числе НДС %d%%: %s руб.", rate, FormatAmount(money.Kopecks(tax)))
}

func (r Renderer) PlacementAct(doc PlacementAct) ([]byte, error) {
	d := r.start("Акт оказанных услуг")
	d.heading("Акт оказанных услуг от " + dateText(doc.IssuedAt))
	d.paragraph("№ " + doc.Number)
	if !doc.PeriodStart.IsZero() && doc.PeriodEnd.After(doc.PeriodStart) {
		// Конец периода в реестре исключающий.
		d.paragraph("Период с " + dateText(doc.PeriodStart) + " по " + dateText(doc.PeriodEnd.Add(-time.Nanosecond)))
	}
	d.Ln(3)
	d.labelled("Исполнитель:", orgText(doc.Executor))
	d.Ln(1)
	d.labelled("Заказчик:", supplierText(doc.Customer))
	d.Ln(3)
	d.paragraph("Услуги по размещению рекламы в каналах MAX")
	d.Ln(2)
	rows := make([][]string, 0, len(doc.Rows))
	for i, line := range doc.Rows {
		dates := ""
		if line.Start != nil {
			dates = dateText(*line.Start)
			if line.End != nil {
				dates += " — " + dateText(*line.End)
			}
		}
		rows = append(rows, []string{fmt.Sprint(i + 1), fmt.Sprint(line.Order), line.Channel, dates, FormatAmount(line.Amount)})
	}
	d.table([]column{{"№", 12, "C"}, {"Заказ", 26, "C"}, {"Канал", 68, "L"}, {"Размещение", 40, "C"}, {"Сумма, руб.", 34, "R"}}, rows)
	_, height := d.GetPageSize()
	if d.GetY()+56 > height-margin {
		d.AddPage()
	}
	d.Ln(3)
	d.SetFont(family, "B", 11)
	d.paragraph(fmt.Sprintf("Всего размещений: %d. Итого: %s руб.", len(rows), FormatAmount(doc.Amount)))
	d.SetFont(family, "B", 10)
	d.paragraph(AmountInWords(doc.Amount))
	d.SetFont(family, "", 10)
	if note := vatText(doc.Amount, doc.VAT); note != "" {
		d.paragraph(note)
	}
	d.Ln(3)
	d.paragraph("Исполнитель оказал, а заказчик принял услуги по размещению рекламы в указанном объёме.")
	d.signatures("Исполнитель", "Заказчик")
	return r.finish(d, "placement_act")
}
