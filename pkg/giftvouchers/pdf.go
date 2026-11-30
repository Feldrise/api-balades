package giftvouchers

import (
	_ "embed"
	"fmt"
	"strings"

	"feldrise.com/balade/database/dbmodel"
	"feldrise.com/balade/pkg/notifications/email"
	"github.com/signintech/gopdf"
)

// The fonts are embedded, as the image of the API has none. Lato is under the
// SIL Open Font License 1.1 (fonts/OFL.txt), which allows it.
var (
	//go:embed fonts/Lato-Regular.ttf
	latoRegular []byte
	//go:embed fonts/Lato-Bold.ttf
	latoBold []byte
)

const (
	pageMargin = 56.0
	pageWidth  = 595.28 // A4
	pageHeight = 841.89 // A4
	textWidth  = pageWidth - 2*pageMargin
)

// printable is what is printed on a gift voucher.
type printable struct {
	BeneficiaryName string
	Message         string
	Amount          string
	Code            string
	ExpiresAt       string
	BalanceURL      string
	ApplicationURL  string
}

func printableOf(voucher *dbmodel.GiftVoucher, applicationURL string) printable {
	return printable{
		BeneficiaryName: valueOf(voucher.BeneficiaryName),
		Message:         valueOf(voucher.Message),
		Amount:          email.FormatCents(voucher.InitialAmount),
		Code:            DisplayCode(voucher.Code),
		ExpiresAt:       email.InParis(voucher.ExpiresAt).Format("02/01/2006"),
		BalanceURL:      balanceURL(applicationURL),
		ApplicationURL:  applicationURL,
	}
}

// voucherPDF renders the printable gift voucher, to offer.
func voucherPDF(voucher printable) ([]byte, error) {
	pdf := &gopdf.GoPdf{}
	pdf.Start(gopdf.Config{PageSize: *gopdf.PageSizeA4})
	pdf.SetInfo(gopdf.PdfInfo{Title: "Bon cadeau Balade EcoLogique", Author: "Balade EcoLogique"})
	pdf.AddPage()
	if err := pdf.AddTTFFontData("lato", latoRegular); err != nil {
		return nil, err
	}
	if err := pdf.AddTTFFontData("lato-bold", latoBold); err != nil {
		return nil, err
	}

	writer := &pdfWriter{pdf: pdf, y: pageMargin}
	writer.text("lato-bold", 14, green, "Balade EcoLogique")
	writer.text("lato-bold", 36, black, "Bon cadeau")
	writer.space(8)
	if voucher.BeneficiaryName != "" {
		writer.text("lato", 16, black, "Pour "+voucher.BeneficiaryName)
	}
	writer.text("lato-bold", 48, green, voucher.Amount)
	writer.space(8)
	if voucher.Message != "" {
		writer.paragraph("lato", 14, black, "« "+voucher.Message+" »")
		writer.space(12)
	}

	writer.text("lato", 12, grey, "Code du bon")
	writer.text("lato-bold", 26, black, voucher.Code)
	writer.text("lato", 12, black, "Valable jusqu'au "+voucher.ExpiresAt)
	writer.space(20)

	writer.text("lato-bold", 14, black, "Comment utiliser ce bon ?")
	for _, step := range []string{
		fmt.Sprintf("1. Réservez une balade avec paiement en ligne sur %s.", voucher.ApplicationURL),
		"2. Une fois votre réservation confirmée, au moment de la payer, saisissez le code ci-dessus.",
		"3. Le bon paie tout ou partie de la réservation : ce qui reste à payer se règle par carte, et le solde du bon reste utilisable pour d'autres balades jusqu'à sa date de validité.",
		fmt.Sprintf("Consultez le solde du bon sur %s.", voucher.BalanceURL),
	} {
		writer.paragraph("lato", 11, black, step)
	}
	if writer.err != nil {
		return nil, writer.err
	}

	return pdf.GetBytesPdf(), nil
}

type color [3]uint8

var (
	black = color{17, 17, 17}
	grey  = color{102, 102, 102}
	green = color{0, 109, 65}
)

// pdfWriter writes lines down the pages, keeping the first error.
type pdfWriter struct {
	pdf *gopdf.GoPdf
	y   float64
	err error
}

func (w *pdfWriter) space(height float64) {
	w.y += height
}

func (w *pdfWriter) setFont(family string, size float64, c color) {
	if w.err == nil {
		w.err = w.pdf.SetFont(family, "", size)
	}
	w.pdf.SetTextColor(c[0], c[1], c[2])
}

func (w *pdfWriter) text(family string, size float64, c color, text string) {
	w.setFont(family, size, c)
	w.line(size, text)
}

// paragraph writes text wrapped to the width of the page.
func (w *pdfWriter) paragraph(family string, size float64, c color, text string) {
	w.setFont(family, size, c)
	if w.err != nil {
		return
	}
	for _, paragraph := range strings.Split(text, "\n") {
		lines, err := w.pdf.SplitTextWithWordWrap(strings.TrimRight(paragraph, "\r"), textWidth)
		if err != nil {
			w.err = err
			return
		}
		for _, line := range lines {
			w.line(size, line)
		}
	}
	w.space(4)
}

// line writes the text on the next line, on a new page when the line does
// not fit at the bottom of the page.
func (w *pdfWriter) line(size float64, text string) {
	if w.err != nil {
		return
	}
	if w.y+size*1.4 > pageHeight-pageMargin {
		w.pdf.AddPage()
		w.y = pageMargin
	}
	w.pdf.SetXY(pageMargin, w.y)
	w.err = w.pdf.Cell(&gopdf.Rect{W: textWidth, H: size * 1.3}, text)
	w.y += size * 1.4
}

func valueOf(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}
