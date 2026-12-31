package pdf

import (
	"fmt"
	"strings"
	"time"

	"github.com/leha-creator/chanly/internal/billing/domain"
	"github.com/leha-creator/chanly/internal/platform/actref"
	"github.com/leha-creator/chanly/internal/platform/money"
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
	d.MultiCell(reportWidth, 4, "Агент: "+reportText(supplierText(doc.Supplier))+".\nПринципал: "+reportText(orgText(doc.Principal))+".", "", "L", false)
	d.Ln(2)
	d.SetFont(family, "B", 9)
	d.MultiCell(reportWidth, 4, "Наименование услуг: размещение рекламных материалов в сети Интернет в каналах MAX", "", "L", false)
	d.Ln(2)
	d.SetFont(family, "", 9)
	d.MultiCell(reportWidth, 4, "Принятием настоящего отчета Принципал подтверждает, что претензий к исполнению поручения не имеет, "+
		"поручение исполнено Агентом в срок и надлежащим образом, в следующем объеме:", "", "L", false)
	d.Ln(3)
	tax, err := d.reportTable(doc.Lines)
	if err != nil {
		return nil, err
	}
	d.reportSummary(doc, tax)
	return r.finish(d, "agent_report")
}

func (d document) reportTable(lines []domain.ReportLine) (money.Kopecks, error) {
	_, pageHeight := d.GetPageSize()
	header := []string{"№", "Исполнитель,\nИНН", "Площадка / ссылка на публикацию", "Дата начала", "Дата окончания",
		"Стоимость\nуслуг\nисполнителя,\nбез НДС, руб.", "НДС, руб.\n(ставка)", "Стоимость\nуслуг\nисполнителей,\nс НДС, руб.",
		"Агентское вознаграждение, руб.", "Цена заказа, руб."}
	const totalHeight = 7.0
	printHeader := func() {
		d.SetFont(family, "B", 7)
		d.drawPlacementRow(d.placementCells(header, nil), true)
		d.SetFont(family, "", 7.5)
	}
	printHeader()
	var taxTotal money.Kopecks
	for i, line := range lines {
		rate, tax, err := domain.ExecutorVAT(line.Payout, line.ExecutorVATRate)
		if err != nil {
			return 0, fmt.Errorf("order %d, placement %s: %w", line.OrderNumber, line.PlacementID, err)
		}
		taxTotal += tax
		taxCell := "Без НДС"
		if rate > 0 {
			taxCell = fmt.Sprintf("%s\n(%d%%)", FormatAmount(tax), rate)
		} else if line.ExecutorVATRate == "" {
			taxCell = "—"
		}
		cells := []string{fmt.Sprint(i + 1), strings.TrimSpace(reportText(line.ExecutorName) + "\n" + line.ExecutorINN),
			"", placementDate(line.PublishedAt), placementDate(line.RemovedAt),
			FormatAmount(line.Payout - tax), taxCell, FormatAmount(line.Payout), FormatAmount(line.Fee), FormatAmount(line.Payout + line.Fee)}
		row := d.placementCells(cells, &line)
		if d.GetY()+row.height+totalHeight > pageHeight-reportMargin {
			d.AddPage()
			printHeader()
		}
		d.drawPlacementRow(row, false)
	}
	services, fee := domain.ReportTotals(lines)
	d.SetFont(family, "B", 7.5)
	const amountStart = 5
	labelWidth := 0.0
	for _, w := range placementWidths[:amountStart] {
		labelWidth += w
	}
	d.CellFormat(labelWidth, totalHeight, "ИТОГО:", "1", 0, "L", false, 0, "")
	for i, amount := range []money.Kopecks{services - taxTotal, taxTotal, services, fee, services + fee} {
		d.CellFormat(placementWidths[amountStart+i], totalHeight, FormatAmount(amount), "1", 0, "R", false, 0, "")
	}
	d.Ln(totalHeight)
	return taxTotal, nil
}

func (d document) reportSummary(doc domain.ReportDoc, tax money.Kopecks) {
	services, fee := domain.ReportTotals(doc.Lines)
	_, height := d.GetPageSize()
	if d.GetY()+84 > height-reportMargin {
		d.AddPage()
	}
	d.Ln(3)
	d.SetFont(family, "", 9)
	d.MultiCell(reportWidth, 4, fmt.Sprintf("Всего размещений: %d. НДС рассчитан по каждому размещению и включён в стоимость услуг исполнителей.", len(doc.Lines)), "", "L", false)
	d.Ln(2)
	d.SetFont(family, "B", 9)
	d.MultiCell(reportWidth, 4, "Стоимость услуг исполнителей: "+FormatAmount(services)+" руб. ("+AmountInWords(services)+").", "", "L", false)
	d.Ln(2)
	d.MultiCell(reportWidth, 4, "В том числе НДС исполнителей: "+FormatAmount(tax)+" руб.", "", "L", false)
	d.Ln(2)
	d.MultiCell(reportWidth, 4, "Агентское вознаграждение: "+FormatAmount(fee)+" руб. ("+AmountInWords(fee)+"). Без НДС.", "", "L", false)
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

// fpdf индексирует таблицу ширин шрифта по коду символа (0..65535).
// Убираем неподдерживаемые символы и служебные части эмодзи только при выводе.
func reportText(s string) string {
	return strings.Map(func(r rune) rune {
		if r > 0xffff || r == '\u200d' || r == '\ufe0f' {
			return -1
		}
		return r
	}, s)
}

func (d document) placementDescription(row domain.ReportLine, width float64) ([]string, map[int]string) {
	parts := d.SplitText(strings.Join(strings.Fields(reportText(row.ChannelTitle)), " "), width)
	links := make(map[int]string)
	for _, link := range []struct{ url, label string }{{row.ChannelURL, "Канал"}, {row.PublicationURL, "Публикация"}} {
		if !actref.ValidURL(link.url) || strings.ContainsAny(link.url, "\r\n\t") {
			continue
		}
		display := link.url
		if reportText(display) != display {
			display = link.label
		} else if len(d.SplitText(display, width)) > 1 {
			display = strings.TrimPrefix(display, "https://")
		}
		if len(d.SplitText(display, width)) > 1 {
			display = link.label
		}
		links[len(parts)] = link.url
		parts = append(parts, display)
	}
	return append(parts, fmt.Sprintf("Заказ № %d", row.OrderNumber)), links
}

// Размеры в миллиметрах, в сумме 194 мм на А4 с полями 8 мм.
var placementWidths = [...]float64{8, 22, 37, 15, 15, 20, 15, 21, 24, 17}

const placementLine = 3.2

type placementLayout struct {
	lines  [len(placementWidths)][]string
	links  map[int]string
	height float64
}

func (d document) placementCells(cells []string, line *domain.ReportLine) placementLayout {
	var row placementLayout
	for i, value := range cells {
		if i == 2 && line != nil {
			row.lines[i], row.links = d.placementDescription(*line, placementWidths[i])
		} else {
			row.lines[i] = d.SplitText(value, placementWidths[i])
		}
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
			case 5, 6, 7, 8, 9:
				align = "R"
			}
		}
		top := y + (height-float64(len(lines[i]))*placementLine)/2
		for j, part := range lines[i] {
			d.SetXY(x, top+float64(j)*placementLine)
			link := ""
			if i == 2 {
				link = row.links[j]
			}
			d.CellFormat(w, placementLine, part, "", 0, align, false, 0, link)
		}
		x += w
	}
	d.SetXY(reportMargin, y+height)
}

func (d document) reportSignatures(doc domain.ReportDoc) {
	const half = reportWidth / 2
	d.SetFont(family, "", 9)
	left, right := reportText(doc.Supplier.Name), reportText(doc.Principal.Name)
	lines := max(len(d.SplitText(left, half-2)), len(d.SplitText(right, half-2)))
	height := float64(lines)*4 + 30
	signed := doc.Supplier.INN == signerINN
	if signed {
		height += 12
	}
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
		if i == 0 && signed {
			d.issuerSignature(x+3, y+height-25, 26)
			continue
		}
		d.SetXY(x+1, y+height-8)
		d.CellFormat(half-2, 4, "___________________ / ______________________", "", 0, "L", false, 0, "")
	}
}
