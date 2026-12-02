package giftvouchers

import (
	"bytes"
	_ "embed"
	"fmt"
	"image/png"
	"math"
	"strconv"
	"strings"
	"time"

	"feldrise.com/balade/database/dbmodel"
	"feldrise.com/balade/pkg/notifications/email"
	"github.com/signintech/gopdf"
)

// The fonts are embedded, as the image of the API has none. Lato and Lora are
// under the SIL Open Font License 1.1 (fonts/Lato-OFL.txt, fonts/Lora-OFL.txt),
// which allows it. They are the fonts of baladeecologique.com.
var (
	//go:embed fonts/Lato-Regular.ttf
	latoRegular []byte
	//go:embed fonts/Lato-Bold.ttf
	latoBold []byte
	//go:embed fonts/Lato-Black.ttf
	latoBlack []byte
	//go:embed fonts/Lora-Regular.ttf
	loraRegular []byte
	//go:embed fonts/Lora-Italic.ttf
	loraItalic []byte
)

// The logo of baladeecologique.com and the guides drawn by the illustrator.
var (
	//go:embed images/logo.png
	logoImage []byte
	//go:embed images/guide-binoculars.png
	guideBinocularsImage []byte
	//go:embed images/guide-child.png
	guideChildImage []byte
	//go:embed images/guide-basket.png
	guideBasketImage []byte
)

const (
	lato      = "lato"
	latoB     = "lato-bold"
	latoBlk   = "lato-black"
	lora      = "lora"
	loraIt    = "lora-italic"
	mm        = 2.8346 // points
	pageWidth = 595.28 // A4

	margin       = 12 * mm
	contentWidth = pageWidth - 2*margin
)

// printable is what is printed on a gift voucher.
type printable struct {
	Offered         bool
	BuyerName       string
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
		Offered:         voucher.Kind == dbmodel.GiftVoucherKindOffered,
		BuyerName:       singleLine(valueOf(voucher.BuyerName)),
		BeneficiaryName: singleLine(valueOf(voucher.BeneficiaryName)),
		Message:         valueOf(voucher.Message),
		Amount:          printedAmount(voucher.InitialAmount),
		Code:            DisplayCode(voucher.Code),
		ExpiresAt:       printedDate(email.InParis(voucher.ExpiresAt)),
		BalanceURL:      displayURL(balanceURL(applicationURL)),
		ApplicationURL:  displayURL(applicationURL),
	}
}

// singleLine is the text on a single line, its words separated by a space.
func singleLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// printedAmount is the amount in euros, without cents when there are none:
// "50 €", "1 200 €", "12,50 €".
func printedAmount(cents int64) string {
	euros := groupThousands(strconv.FormatInt(cents/100, 10))
	if cents%100 == 0 {
		return euros + " €"
	}
	return fmt.Sprintf("%s,%02d €", euros, cents%100)
}

func groupThousands(digits string) string {
	var grouped strings.Builder
	for i, digit := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			grouped.WriteByte(' ')
		}
		grouped.WriteRune(digit)
	}
	return grouped.String()
}

var months = [...]string{"janvier", "février", "mars", "avril", "mai", "juin", "juillet", "août", "septembre", "octobre", "novembre", "décembre"}

// printedDate is the date in words: "2 décembre 2027".
func printedDate(date time.Time) string {
	return fmt.Sprintf("%d %s %d", date.Day(), months[date.Month()-1], date.Year())
}

// displayURL is the address as printed, without its scheme.
func displayURL(url string) string {
	return strings.TrimPrefix(strings.TrimPrefix(url, "https://"), "http://")
}

// fromLine tells who the voucher is for and who offers it.
func (p printable) fromLine() string {
	var from string
	if p.Offered {
		from = "offert par Balade EcoLogique"
	} else if p.BuyerName != "" {
		from = "de la part de " + p.BuyerName
	}
	switch {
	case p.BeneficiaryName != "" && from != "":
		return "Pour " + p.BeneficiaryName + ", " + from
	case p.BeneficiaryName != "":
		return "Pour " + p.BeneficiaryName
	default:
		return capitalized(from)
	}
}

func capitalized(text string) string {
	if text == "" {
		return ""
	}
	return strings.ToUpper(text[:1]) + text[1:]
}

type color [3]uint8

var (
	white      = color{255, 255, 255}
	ink        = color{20, 20, 20}
	text       = color{58, 58, 58}
	grey       = color{110, 110, 110}
	lightGrey  = color{160, 160, 160}
	logoGreen  = color{19, 190, 34}
	darkGreen  = color{14, 140, 25}
	shadow     = color{11, 109, 20}
	logoYellow = color{255, 203, 0}
	logoRed    = color{255, 21, 21}
	logoPink   = color{255, 186, 182}
	logoCyan   = color{55, 219, 255}
	codeFill   = color{255, 246, 214}
)

// voucherPDF renders the printable gift voucher, on a single A4 page: a
// ticket to cut out, and how to use it told by the guides.
func voucherPDF(voucher printable) ([]byte, error) {
	pdf := &gopdf.GoPdf{}
	pdf.Start(gopdf.Config{PageSize: *gopdf.PageSizeA4})
	pdf.SetInfo(gopdf.PdfInfo{Title: "Bon cadeau Balade EcoLogique", Author: "Balade EcoLogique"})
	pdf.AddPage()
	for family, font := range map[string][]byte{lato: latoRegular, latoB: latoBold, latoBlk: latoBlack, lora: loraRegular, loraIt: loraItalic} {
		if err := pdf.AddTTFFontData(family, font); err != nil {
			return nil, err
		}
	}

	d := &drawer{pdf: pdf}
	ticketBottom := d.ticket(voucher)
	d.instructions(voucher, ticketBottom)
	if d.err != nil {
		return nil, d.err
	}
	return pdf.GetBytesPdf(), nil
}

// Layout of the ticket.
const (
	ticketTop     = margin
	ticketHeight  = 112 * mm
	stubWidth     = 52 * mm
	ticketPadding = 8 * mm
	stubLeft      = margin + contentWidth - stubWidth
	textLeft      = margin + ticketPadding
	textWidth     = stubLeft - textLeft - 6*mm
)

// ticket draws the voucher to cut out, and returns its bottom.
func (d *drawer) ticket(v printable) float64 {
	bottom := ticketTop + ticketHeight
	d.pdf.SetLineType("")
	d.pdf.SetLineWidth(1.2 * mm)
	d.stroke(logoGreen)
	d.call(d.pdf.Rectangle(margin, ticketTop, margin+contentWidth, bottom, "D", 6*mm, 8))
	d.pdf.SetLineWidth(0.8 * mm)
	d.pdf.SetCustomLineType([]float64{2.4 * mm, 1.6 * mm}, 0)
	d.pdf.Line(stubLeft, ticketTop+0.6*mm, stubLeft, bottom-0.6*mm)
	d.pdf.SetLineType("")
	d.stub(v, bottom)

	y := ticketTop + 7*mm
	d.image(logoImage, textLeft, y, 52*mm, 0)
	y += 52*mm*280/955 + 4*mm
	d.write(latoBlk, 26, darkGreen, textLeft, y, "BON CADEAU")
	y += 26 * 1.2

	// From the bottom up: the validity, then the code.
	validity := fmt.Sprintf("Valable jusqu'au %s sur toutes les balades avec paiement en ligne", v.ExpiresAt)
	validityLines := d.wrap(lora, 9, validity, textWidth)
	validityTop := bottom - 7*mm - float64(len(validityLines))*9*1.35
	d.lines(lora, 9, grey, textLeft, validityTop, 1.35, validityLines, false)
	codeHeight := 9 * mm
	codeTop := validityTop - 2*mm - codeHeight
	d.code(v.Code, codeTop, codeHeight)

	if from := v.fromLine(); from != "" {
		size, lines, _ := d.fit(latoB, from, textWidth, 13, 9, 3*13*1.25)
		d.lines(latoB, size, text, textLeft, y, 1.25, lines, false)
		y += float64(len(lines))*size*1.25 + 2*mm
	}
	if v.Message != "" {
		message := "« " + v.Message + " »"
		height := codeTop - 4*mm - y
		size, lines, fits := d.fit(loraIt, message, textWidth, 11, 6, height)
		if !fits {
			// Too many line breaks to fit: the message goes on in a paragraph.
			size, lines, _ = d.fit(loraIt, singleLine(message), textWidth, 11, 6, height)
		}
		d.lines(loraIt, size, text, textLeft, y, 1.4, lines, false)
	}
	return bottom
}

// code draws the code of the voucher, to type to use it, in a dashed box.
func (d *drawer) code(code string, top, height float64) {
	d.write(lato, 8.5, grey, textLeft, top+(height-8.5)/2, "CODE")
	boxLeft := textLeft + 12*mm
	d.font(latoBlk, 16)
	codeWidth := d.measure(code)
	d.pdf.SetLineWidth(0.5 * mm)
	d.pdf.SetCustomLineType([]float64{1.2 * mm, 0.8 * mm}, 0)
	d.fill(codeFill)
	d.stroke(logoYellow)
	d.call(d.pdf.Rectangle(boxLeft, top, boxLeft+codeWidth+6*mm, top+height, "FD", 2*mm, 4))
	d.pdf.SetLineType("")
	d.write(latoBlk, 16, ink, boxLeft+3*mm, top+(height-16)/2, code)
}

// stub draws the amount in the green oval of the logo, under its label.
func (d *drawer) stub(v printable, bottom float64) {
	centerX := stubLeft + stubWidth/2
	centerY := ticketTop + ticketHeight/2

	d.disc(logoYellow, stubLeft+10*mm+3*mm, ticketTop+16*mm+3*mm, 3*mm, 3*mm)
	d.disc(logoCyan, margin+contentWidth-12*mm-2*mm, ticketTop+24*mm+2*mm, 2*mm, 2*mm)
	d.disc(logoPink, margin+contentWidth-16*mm-2.5*mm, bottom-14*mm-2.5*mm, 2.5*mm, 2.5*mm)

	d.pdf.Rotate(4, centerX, centerY)
	d.disc(logoGreen, centerX, centerY, 22*mm, 14*mm)
	size := 28.0
	d.font(latoBlk, size)
	for width := d.measure(v.Amount); width > 38*mm && size > 12; width = d.measure(v.Amount) {
		size--
		d.font(latoBlk, size)
	}
	amountWidth := d.measure(v.Amount)
	amountTop := centerY - size*0.6
	d.write(latoBlk, size, shadow, centerX-amountWidth/2+0.4*mm, amountTop+0.4*mm, v.Amount)
	d.write(latoBlk, size, logoYellow, centerX-amountWidth/2, amountTop, v.Amount)
	d.pdf.RotateReset()

	label := "À OFFRIR"
	if v.Offered {
		label = "OFFERT !"
	}
	labelLeft := centerX - 22*mm + 1*mm
	labelTop := centerY + 14*mm + 1*mm
	d.font(latoBlk, 16)
	labelWidth := d.measure(label)
	d.pdf.Rotate(9, labelLeft, labelTop)
	d.fill(white)
	d.pdf.RectFromUpperLeftWithStyle(labelLeft, labelTop, labelWidth+4*mm, 16*1.15, "F")
	d.write(latoBlk, 16, logoRed, labelLeft+2*mm, labelTop, label)
	d.pdf.RotateReset()
}

// instructions draws the cut line, then how to use the voucher, a guide per
// step, and where to look up its balance.
func (d *drawer) instructions(v printable, ticketBottom float64) {
	y := ticketBottom + 6*mm
	cut := "Découpez le bon cadeau, gardez le mode d'emploi"
	d.scissors(margin, y+4)
	cutLeft := margin + 8*mm
	d.write(lato, 8, lightGrey, cutLeft, y, cut)
	d.font(lato, 8)
	d.pdf.SetLineWidth(0.4 * mm)
	d.pdf.SetCustomLineType([]float64{1.2 * mm, 1 * mm}, 0)
	d.stroke(lightGrey)
	d.pdf.Line(cutLeft+d.measure(cut)+2*mm, y+4, margin+contentWidth, y+4)
	d.pdf.SetLineType("")

	y += 11 * mm
	d.write(latoBlk, 18, ink, margin, y, "Mode d'emploi, par nos guides")
	y += 18*1.2 + 5*mm

	steps := []struct {
		image       []byte
		color       color
		title, text string
	}{
		{guideBinocularsImage, logoGreen, "Choisissez une balade", "avec paiement en ligne sur " + v.ApplicationURL + " et réservez."},
		{guideChildImage, logoCyan, "Saisissez le code", "au moment de payer, une fois votre réservation confirmée."},
		{guideBasketImage, logoRed, "Gardez le solde", "Le bon paie tout ou partie de la réservation, son solde sert pour une prochaine balade."},
	}
	gap := 6 * mm
	columnWidth := (contentWidth - 2*gap) / 3
	imageHeight := 72 * mm
	for i, step := range steps {
		left := margin + float64(i)*(columnWidth+gap)
		center := left + columnWidth/2
		d.image(step.image, 0, y, 0, imageHeight, center)
		top := y + imageHeight + 4*mm
		d.disc(step.color, center, top+4.5*mm, 4.5*mm, 4.5*mm)
		number := strconv.Itoa(i + 1)
		d.font(latoBlk, 13)
		d.write(latoBlk, 13, white, center-d.measure(number)/2, top+4.5*mm-13*0.6, number)
		top += 9*mm + 2.5*mm
		d.lines(latoB, 10, text, left, top, 1.5, []string{step.title}, true, columnWidth)
		top += 10 * 1.5
		d.lines(lora, 10, text, left, top, 1.5, d.wrap(lora, 10, step.text, columnWidth), true, columnWidth)
	}

	footer := "Solde du bon : " + v.BalanceURL
	d.font(lora, 9.5)
	d.write(lora, 9.5, grey, margin+(contentWidth-d.measure(footer))/2, 841.89-margin-9.5, footer)
}

// scissors draws open scissors, their rings at left and their blades
// pointing right along the cut line at y.
func (d *drawer) scissors(left, y float64) {
	d.stroke(grey)
	d.pdf.SetLineType("")
	d.pdf.SetLineWidth(0.35 * mm)
	ring := 0.9 * mm
	for _, side := range []float64{-1, 1} {
		ringY := y + side*1.3*mm
		d.pdf.Oval(left, ringY-ring, left+2*ring, ringY+ring)
		// Each blade crosses the cut line, from one ring to the opposite side.
		d.pdf.Line(left+2*ring, ringY-side*0.3*mm, left+6*mm, y-side*1.6*mm)
	}
}

// drawer draws on the page, keeping the first error.
type drawer struct {
	pdf *gopdf.GoPdf
	err error
}

func (d *drawer) call(err error) {
	if d.err == nil {
		d.err = err
	}
}

func (d *drawer) font(family string, size float64) {
	d.call(d.pdf.SetFont(family, "", size))
}

func (d *drawer) measure(text string) float64 {
	width, err := d.pdf.MeasureTextWidth(text)
	d.call(err)
	return width
}

func (d *drawer) fill(c color)   { d.pdf.SetFillColor(c[0], c[1], c[2]) }
func (d *drawer) stroke(c color) { d.pdf.SetStrokeColor(c[0], c[1], c[2]) }

// write writes the text with its top at y.
func (d *drawer) write(family string, size float64, c color, x, y float64, text string) {
	d.font(family, size)
	d.pdf.SetTextColor(c[0], c[1], c[2])
	d.pdf.SetXY(x, y)
	d.call(d.pdf.Cell(nil, text))
}

// wrap splits the text in lines of the width, keeping its line breaks.
func (d *drawer) wrap(family string, size float64, text string, width float64) []string {
	d.font(family, size)
	if d.err != nil || text == "" {
		return nil
	}
	lines, err := d.pdf.SplitTextWithWordWrap(text, width)
	d.call(err)
	return lines
}

// fit returns the largest size, from largest down to smallest, at which the text
// wrapped to the width fits the height, and its lines. When the text does not
// fit even at smallest, its lines are cut to the height, ending with "…", and fits
// is false.
func (d *drawer) fit(family, text string, width, largest, smallest, height float64) (size float64, lines []string, fits bool) {
	size = largest
	lines = d.wrap(family, size, text, width)
	for size > smallest && float64(len(lines))*size*1.4 > height {
		size -= 0.5
		lines = d.wrap(family, size, text, width)
	}
	room := int(height / (size * 1.4))
	if len(lines) <= room {
		return size, lines, true
	}
	lines = lines[:max(room, 0)]
	if len(lines) > 0 {
		lines[len(lines)-1] = strings.TrimRight(lines[len(lines)-1], " ") + "…"
	}
	return size, lines, false
}

// lines writes the lines from y, centered in the width when asked.
func (d *drawer) lines(family string, size float64, c color, x, y, leading float64, lines []string, centered bool, width ...float64) {
	for _, line := range lines {
		left := x
		if centered {
			d.font(family, size)
			left = x + (width[0]-d.measure(line))/2
		}
		d.write(family, size, c, left, y, line)
		y += size * leading
	}
}

// image draws the PNG at its top left corner, or centered on center, scaled
// to the width or the height given.
func (d *drawer) image(data []byte, x, y, width, height float64, center ...float64) {
	holder, err := gopdf.ImageHolderByBytes(data)
	if err != nil {
		d.call(err)
		return
	}
	config, err := pngSize(data)
	if err != nil {
		d.call(err)
		return
	}
	if width == 0 {
		width = height * config[0] / config[1]
	} else {
		height = width * config[1] / config[0]
	}
	if len(center) > 0 {
		x = center[0] - width/2
	}
	d.call(d.pdf.ImageByHolder(holder, x, y, &gopdf.Rect{W: width, H: height}))
}

// disc fills an ellipse of the radii around the center.
func (d *drawer) disc(c color, centerX, centerY, radiusX, radiusY float64) {
	const segments = 72
	points := make([]gopdf.Point, segments)
	for i := range points {
		angle := 2 * math.Pi * float64(i) / segments
		points[i] = gopdf.Point{X: centerX + radiusX*math.Cos(angle), Y: centerY + radiusY*math.Sin(angle)}
	}
	d.fill(c)
	d.pdf.Polygon(points, "F")
}

// pngSize is the width and the height of the PNG, in pixels.
func pngSize(data []byte) ([2]float64, error) {
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return [2]float64{}, err
	}
	return [2]float64{float64(config.Width), float64(config.Height)}, nil
}

func valueOf(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}
