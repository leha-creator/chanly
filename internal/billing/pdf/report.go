package pdf

import (
	"fmt"
	"strings"
	"time"

	"github.com/leha-creator/chanly/internal/billing/domain"
	"github.com/leha-creator/chanly/internal/platform/actref"
)

const (
	reportMargin = 8.0
	reportWidth  = pageWidth - 2*reportMargin
)

// AgentReport — отчёт агента за месяц. Суммы услуг и вознаграждения
// берём из проводок конкретного рекламодателя за закрытый период.
func (r Renderer) AgentReport(doc domain.ReportDoc) ([]byte, error) {
	d := r.start("Отчёт агента " + doc.Number)
	d.SetMargins(reportMargin, 6, reportMargin)
	d.SetXY(reportMargin, 6)
	d.SetAutoPageBreak(true, reportMargin)
	d.SetCellMargin(0.65)
	d.SetLineWidth(0.17)
	d.SetFont(family, "B", 10)
	d.MultiCell(reportWidth, 5, "Отчёт агента № "+doc.Number+" от "+dateText(doc.IssuedAt), "", "C", false)
	d.SetFont(family, "", 9)
	d.Ln(2)
	d.MultiCell(reportWidth, 4, "за "+periodText(doc.Period)+" (с "+dateText(doc.Period.Start())+" по "+dateText(doc.Period.End().Add(-time.Nanosecond))+")", "", "C", false)
	d.Ln(4)
	d.MultiCell(reportWidth, 4, "Агент: "+supplierText(doc.Supplier)+".\nПринципал: "+orgText(doc.Principal)+".\nАгент представляет отчёт о выполнении поручения Принципала за указанный период.", "", "L", false)
	d.Ln(2)
	d.SetFont(family, "B", 9)
	d.MultiCell(reportWidth, 4, "Наименование услуг: размещение рекламных материалов в сети Интернет в каналах MAX", "", "L", false)
	d.Ln(2)
	d.MultiCell(reportWidth, 4, "Публикации в каналах MAX", "", "L", false)
	d.Ln(3)
	d.reportTable(doc.Lines)
	d.reportSummary(doc)
	return r.finish(d, "agent_report")
}

func (d document) reportTable(lines []domain.ReportLine) {
	_, pageHeight := d.GetPageSize()
	header := []string{"№\nп/п", "Исполнитель,\nИНН", "Площадка / Ссылка на опубликованный пост", "Дата начала", "Дата окончания", "Услуги исполнителя, руб.", "Агентское вознаграждение, руб.", "Цена заказа, руб."}
	const totalHeight = 7.0
	printHeader := func() {
		d.SetFont(family, "B", 7.5)
		d.drawPlacementRow(d.placementCells(header), true)
		d.SetFont(family, "", 7.5)
	}
	printHeader()
	for i, line := range lines {
		cells := []string{fmt.Sprint(i + 1), strings.TrimSpace(line.ExecutorName + "\n" + line.ExecutorINN),
			placementDescription(line), placementDate(line.PublishedAt), placementDate(line.RemovedAt),
			FormatAmount(line.Payout), FormatAmount(line.Fee), FormatAmount(line.Payout + line.Fee)}
		row := d.placementCells(cells)
		if d.GetY()+row.height+totalHeight > pageHeight-reportMargin {
			d.AddPage()
			printHeader()
		}
		d.drawPlacementRow(row, false)
	}
	services, fee := domain.ReportTotals(lines)
	d.SetFont(family, "B", 7.5)
	labelWidth := reportWidth - placementWidths[5] - placementWidths[6] - placementWidths[7]
	d.CellFormat(labelWidth, totalHeight, "ИТОГО:", "1", 0, "L", false, 0, "")
	d.CellFormat(placementWidths[5], totalHeight, FormatAmount(services), "1", 0, "R", false, 0, "")
	d.CellFormat(placementWidths[6], totalHeight, FormatAmount(fee), "1", 0, "R", false, 0, "")
	d.CellFormat(placementWidths[7], totalHeight, FormatAmount(services+fee), "1", 1, "R", false, 0, "")
}

func (d document) reportSummary(doc domain.ReportDoc) {
	services, fee := domain.ReportTotals(doc.Lines)
	_, height := d.GetPageSize()
	if d.GetY()+72 > height-reportMargin {
		d.AddPage()
	}
	d.Ln(3)
	d.SetFont(family, "", 9)
	d.MultiCell(reportWidth, 4, fmt.Sprintf("Всего размещений: %d. Вознаграждение агента рассчитано по каждому размещению с учётом фактического объёма оказанных услуг.", len(doc.Lines)), "", "L", false)
	d.Ln(2)
	d.SetFont(family, "B", 9)
	d.MultiCell(reportWidth, 4, "Стоимость услуг исполнителей: "+FormatAmount(services)+" руб. ("+AmountInWords(services)+").", "", "L", false)
	d.Ln(2)
	d.MultiCell(reportWidth, 4, "Агентское вознаграждение: "+FormatAmount(fee)+" руб. ("+AmountInWords(fee)+").", "", "L", false)
	d.Ln(2)
	d.MultiCell(reportWidth, 4, "Итого по отчёту: "+FormatAmount(services+fee)+" руб.", "", "L", false)
	d.Ln(4)
	d.reportSignatures(doc)
}

func placementDate(at *time.Time) string {
	if at == nil {
		return "—"
	}
	return dateText(*at)
}

func placementDescription(row domain.ReportLine) string {
	parts := []string{strings.Join(strings.Fields(row.ChannelTitle), " ")}
	for _, link := range []string{row.ChannelURL, row.PublicationURL} {
		if actref.ValidURL(link) && !strings.ContainsAny(link, "\r\n\t") {
			parts = append(parts, link)
		}
	}
	parts = append(parts, fmt.Sprintf("Заказ № %d", row.OrderNumber))
	return strings.Join(parts, "\n")
}

// Размеры в миллиметрах, в сумме 194 мм на А4 с полями 8 мм.
var placementWidths = [...]float64{9, 30, 45, 19, 19, 23, 25, 24}

const placementLine = 3.2

type placementLayout struct {
	lines  [len(placementWidths)][]string
	height float64
}

func (d document) placementCells(cells []string) placementLayout {
	var row placementLayout
	for i, value := range cells {
		row.lines[i] = d.SplitText(value, placementWidths[i])
		row.height = max(row.height, float64(len(row.lines[i]))*placementLine+1.6)
	}
	return row
}

func (d document) drawPlacementRow(row placementLayout, header bool) {
	lines, height := row.lines, row.height
	x, y := d.GetX(), d.GetY()
	for i, w := range placementWidths {
		d.Rect(x, y, w, height, "D")
		align := "C"
		if !header {
			switch i {
			case 1, 2:
				align = "L"
			case 5, 6, 7:
				align = "R"
			}
		}
		top := y + (height-float64(len(lines[i]))*placementLine)/2
		for j, part := range lines[i] {
			d.SetXY(x, top+float64(j)*placementLine)
			d.CellFormat(w, placementLine, part, "", 0, align, false, 0, "")
		}
		x += w
	}
	d.SetXY(reportMargin, y+height)
}

func (d document) reportSignatures(doc domain.ReportDoc) {
	const half = reportWidth / 2
	d.SetFont(family, "", 9)
	left, right := doc.Supplier.Name, doc.Principal.Name
	lines := max(len(d.SplitText(left, half-2)), len(d.SplitText(right, half-2)))
	height := float64(lines)*4 + 30
	_, pageHeight := d.GetPageSize()
	if d.GetY()+height > pageHeight-reportMargin {
		d.AddPage()
	}
	y := d.GetY()
	for i, party := range []struct{ label, role, name string }{
		{"Отчёт представил:", "Агент", left}, {"Отчёт принял:", "Принципал", right},
	} {
		x := reportMargin + float64(i)*half
		d.Rect(x, y, half, height, "D")
		d.SetXY(x+1, y+2)
		d.CellFormat(half-2, 4, party.label, "", 1, "L", false, 0, "")
		d.SetX(x + 1)
		d.CellFormat(half-2, 5, party.role, "", 1, "L", false, 0, "")
		d.SetXY(x+1, y+12)
		d.MultiCell(half-2, 4, party.name, "", "L", false)
		d.SetXY(x+1, y+height-8)
		d.CellFormat(half-2, 4, "___________________ / ______________________", "", 0, "L", false, 0, "")
	}
}
