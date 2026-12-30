package giftvouchers

import (
	"bytes"
	_ "embed"
	"fmt"
	"image/png"
	"math"
	"strings"

	"feldrise.com/balade/database/dbmodel"
	"feldrise.com/balade/pkg/notifications/email"
	"feldrise.com/balade/pkg/valeurs"
	"github.com/signintech/gopdf"
)

// The fonts are embedded, as the image of the API has none. Lato and Zilla Slab
// are under the SIL Open Font License 1.1 (fonts/Lato-OFL.txt,
// fonts/ZillaSlab-OFL.txt), which allows it. They are the fonts of the design
// system.
var (
	//go:embed fonts/Lato-Regular.ttf
	latoRegular []byte
	//go:embed fonts/Lato-Bold.ttf
	latoBold []byte
	//go:embed fonts/Lato-Black.ttf
	latoBlack []byte
	//go:embed fonts/ZillaSlab-Bold.ttf
	zillaSlabBold []byte
)

// The logo, the characters drawn by the illustrator and the photo of the scene,
// from design-balades. The deer and the character of the scene are cut out: the
// colours of the card show around them.
var (
	//go:embed images/logo.png
	logoImage []byte
	//go:embed images/character-back.png
	characterImage []byte
	//go:embed images/deer.png
	deerImage []byte
	//go:embed images/guide-binoculars.png
	guideBinocularsImage []byte
	//go:embed images/guide-boots.png
	guideBootsImage []byte
	//go:embed images/guide-basket.png
	guideBasketImage []byte
)

const (
	lato    = "lato"
	latoB   = "lato-bold"
	latoBlk = "lato-black"
	zilla   = "zilla-slab-bold"

	mm         = 72 / 25.4 // points
	pageWidth  = 595.28    // A4
	pageHeight = 841.89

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
		Amount:          email.FormatCents(voucher.InitialAmount),
		Code:            DisplayCode(voucher.Code),
		ExpiresAt:       email.FormatDay(voucher.ExpiresAt),
		BalanceURL:      displayURL(balanceURL(applicationURL)),
		ApplicationURL:  displayURL(applicationURL),
	}
}

// singleLine is the text on a single line, its words separated by a space.
func singleLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// displayURL is the address as printed, without its scheme.
func displayURL(url string) string {
	return strings.TrimPrefix(strings.TrimPrefix(url, "https://"), "http://")
}

// fromLine tells who the voucher is for and who offers it, their names in bold.
func (p printable) fromLine() richText {
	var from richText
	if p.Offered {
		from = richText{{text: "offert par "}, {text: "Balade EcoLogique", bold: true}}
	} else if p.BuyerName != "" {
		from = richText{{text: "de la part de "}, {text: p.BuyerName, bold: true}}
	}
	if p.BeneficiaryName == "" {
		if len(from) > 0 {
			from[0].text = strings.ToUpper(from[0].text[:1]) + from[0].text[1:]
		}
		return from
	}
	line := richText{{text: "Pour "}, {text: p.BeneficiaryName, bold: true}}
	if len(from) > 0 {
		line = append(append(line, run{text: ", "}), from...)
	}
	return line
}

type color = [3]uint8

// voucherPDF renders the printable gift voucher, on a single A4 page, after the
// models « bon-cadeau » and « bon-cadeau-long » of design-balades: a voucher to
// cut out, and how to use it.
func voucherPDF(voucher printable) ([]byte, error) {
	pdf := &gopdf.GoPdf{}
	pdf.Start(gopdf.Config{PageSize: *gopdf.PageSizeA4})
	pdf.SetInfo(gopdf.PdfInfo{Title: "Bon cadeau Balade EcoLogique", Author: "Balade EcoLogique"})
	pdf.AddPage()
	for family, font := range map[string][]byte{lato: latoRegular, latoB: latoBold, latoBlk: latoBlack, zilla: zillaSlabBold} {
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
	return inFrench(pdf.GetBytesPdf())
}

// The measures of the ticket follow its width, as in the model.
const (
	unit          = contentWidth / 100
	ticketTop     = margin
	stubLeft      = margin + 73*unit
	textLeft      = margin + 4.4*unit
	textWidth     = stubLeft - 4*unit - textLeft
	ticketLeading = 1.35

	// The logo stays intact on the coloured card: it has its own white label.
	logoWidth   = 19 * unit
	labelWidth  = logoWidth + 2*1.5*unit
	labelHeight = logoWidth*logoRatio + 2*1.1*unit
	labelTop    = ticketTop + 4*unit
	labelBottom = labelTop + labelHeight

	// smallestPrint is the smallest text allowed on paper, in points.
	smallestPrint = 9.0
)

// ticketLayout is how the texts and the scene share the face of the ticket.
type ticketLayout struct {
	height                   float64
	title, from, message     float64 // font sizes
	scene                    float64 // height of the deer
	fromLines, messageLines  []richText
	fromTop, messageTop, end float64
}

// layOut finds room for the texts: the title and the scene shrink when the
// names take more than a line or the message more than three, then the message
// does, then the names. Nothing is cut: at worst, the ticket grows.
func (d *drawer) layOut(v printable) ticketLayout {
	message := func(text string) richText {
		if text == "" {
			return nil
		}
		return richText{{text: "«\u00a0" + text + "\u00a0»"}}
	}
	place := func(l ticketLayout, text richText, width float64) (ticketLayout, bool) {
		l.fromLines = d.wrap(v.fromLine(), l.from, textWidth)
		l.messageLines = d.wrap(text, l.message, width)
		l.fromTop = labelBottom + 1.6*unit + l.title + 1.6*unit
		l.messageTop = l.fromTop + float64(len(l.fromLines))*l.from*ticketLeading + unit
		l.end = l.messageTop + float64(len(l.messageLines))*l.message*ticketLeading
		return l, l.end+unit <= min(l.codeLabelTop(), l.sceneTop())
	}

	normal := ticketLayout{height: 60 * unit, title: 10.6 * unit, from: 3 * unit, message: 2.5 * unit, scene: 27 * unit}
	l, _ := place(normal, message(v.Message), 42*unit)
	if len(l.fromLines) <= 1 && len(l.messageLines) <= 3 {
		return l
	}

	long := ticketLayout{height: 60 * unit, title: 6.4 * unit, from: 2.3 * unit, message: 1.95 * unit, scene: 13 * unit}
	paragraph := message(singleLine(v.Message))
	for _, text := range []richText{message(v.Message), paragraph} {
		for l = long; l.message > smallestPrint; l.message = max(l.message-0.25, smallestPrint) {
			if l, fits := place(l, text, textWidth); fits {
				return l
			}
		}
		if l, fits := place(l, text, textWidth); fits {
			return l
		}
	}
	for l.from > smallestPrint {
		l.from = max(l.from-0.25, smallestPrint)
		if l, fits := place(l, paragraph, textWidth); fits {
			return l
		}
	}
	for {
		placed, fits := place(l, paragraph, textWidth)
		if fits {
			return placed
		}
		l.height += unit
	}
}

func (l ticketLayout) bottom() float64 { return ticketTop + l.height }

// The deer and the sun stand over the bottom of the ticket.
const (
	deerRise = 2.4 * unit
	sunRise  = 5 * unit
)

func (l ticketLayout) sunSize() float64 { return 0.86 * l.scene }

// sceneTop is the top of the deer or of the sun, whichever is higher.
func (l ticketLayout) sceneTop() float64 {
	return l.bottom() - max(deerRise+l.scene, sunRise+l.sunSize())
}

// The code keeps its size and its distance to the bottom of the ticket.
const (
	codeSize      = 2.7 * unit
	codeBorder    = 1.5
	codeHeight    = codeSize*ticketLeading + 2.2*unit + 2*codeBorder
	codeLabelSize = 2.3 * unit
)

func (l ticketLayout) codeTop() float64 { return l.bottom() - 5*unit - codeHeight }
func (l ticketLayout) codeLabelTop() float64 {
	return l.codeTop() - 0.6*unit - codeLabelSize*ticketLeading
}

// ticket draws the voucher to cut out, and returns its bottom.
func (d *drawer) ticket(v printable) float64 {
	l := d.layOut(v)
	bottom := l.bottom()
	outline := roundedRectangle(margin, ticketTop, margin+contentWidth, bottom, 6*mm)

	d.font(latoBlk, codeSize)
	codeWidth := d.measure(v.Code) + 3.6*unit + 2*codeBorder

	d.pdf.SaveGraphicsState()
	d.pdf.ClipPolygon(outline)
	d.fill(valeurs.CouleurVanilleRVB)
	d.pdf.RectFromUpperLeftWithStyle(stubLeft, ticketTop, margin+contentWidth-stubLeft, l.height, "F")
	d.landscape(l, textLeft+codeWidth)
	d.pdf.RestoreGraphicsState()

	d.fill(valeurs.CouleurSurfaceRVB)
	d.pdf.Polygon(roundedRectangle(textLeft, labelTop, textLeft+labelWidth, labelBottom, 1.4*unit), "F")
	d.image(logoImage, textLeft+1.5*unit, labelTop+1.1*unit, logoWidth*logoRatio)
	d.line(zilla, l.title, 1, valeurs.CouleurEncreRVB, textLeft, labelBottom+1.6*unit, "Bon cadeau")
	d.rich(l.fromLines, l.from, ticketLeading, textLeft, l.fromTop)
	d.rich(l.messageLines, l.message, ticketLeading, textLeft, l.messageTop)

	d.line(lato, codeLabelSize, ticketLeading, valeurs.CouleurEncreRVB, textLeft, l.codeLabelTop(), "À saisir en ligne")
	d.fill(valeurs.CouleurJauneRVB)
	d.stroke(valeurs.CouleurEncreRVB)
	d.pdf.SetLineWidth(codeBorder)
	const half = codeBorder / 2
	d.pdf.Polygon(roundedRectangle(textLeft+half, l.codeTop()+half, textLeft+codeWidth-half, l.codeTop()+codeHeight-half, 1.4*unit), "FD")
	d.line(latoBlk, codeSize, ticketLeading, valeurs.CouleurEncreRVB, textLeft+codeBorder+1.8*unit, l.codeTop()+codeBorder+1.1*unit, v.Code)

	d.stub(v, l)
	return bottom
}

// The curves of a hill, from composants/colline.css of design-balades: its
// left end, then cubic curves of two control points and an end each, in
// fractions of the width and of the relief.
var (
	hillPage = []gopdf.Point{
		{X: 0, Y: 0.625},
		{X: 0.15, Y: 0.0625}, {X: 0.3167, Y: 0.125}, {X: 0.5, Y: 0.45},
		{X: 0.6833, Y: 0.775}, {X: 0.8417, Y: 0.825}, {X: 1, Y: 0.275},
	}
	hillRising = []gopdf.Point{
		{X: 0, Y: 0.6},
		{X: 0.1833, Y: 0}, {X: 0.35, Y: 0.75}, {X: 0.575, Y: 0.425},
		{X: 0.8, Y: 0.1}, {X: 0.8917, Y: 0.1}, {X: 1, Y: 0.45},
	}
)

// landscape draws the face of the ticket: two hills, a sun, and a character
// looking at the deer, cut by the perforation. It follows the height of the
// scene, and never covers a text. The character stays clear of the code, which
// ends at codeRight.
func (d *drawer) landscape(l ticketLayout, codeRight float64) {
	bottom := l.bottom()
	face := roundedRectangle(margin, ticketTop, stubLeft, bottom, 0)
	d.pdf.SaveGraphicsState()
	d.pdf.ClipPolygon(face)
	d.fill(valeurs.CouleurMentheRVB)
	d.pdf.Polygon(face, "F")

	radius := l.sunSize() / 2
	d.disc(valeurs.CouleurFondRVB, stubLeft-1.4*unit-radius, bottom-sunRise-radius, radius, radius)
	d.hill(valeurs.CouleurVanilleRVB, hillRising, bottom, 10.5*unit, 7*unit)
	d.imageEndingAt(deerImage, stubLeft+0.1*l.scene, bottom-deerRise-l.scene, l.scene)
	characterHeight := 0.42 * l.scene
	d.image(characterImage, max(margin+42*unit, codeRight+unit), bottom-3*unit-characterHeight, characterHeight)
	d.hill(valeurs.CouleurVertRVB, hillPage, bottom, 5.5*unit, 4.5*unit)
	d.pdf.RestoreGraphicsState()
}

// hill fills the face of the ticket under the curve, which takes the relief
// from the top of the hill.
func (d *drawer) hill(c color, curve []gopdf.Point, bottom, height, relief float64) {
	const (
		segments = 48
		left     = margin - 2*unit
		width    = stubLeft + 2*unit - left
	)
	at := func(p gopdf.Point) gopdf.Point {
		return gopdf.Point{X: left + p.X*width, Y: bottom - height + p.Y*relief}
	}
	points := []gopdf.Point{{X: left + width, Y: bottom}, {X: left, Y: bottom}, at(curve[0])}
	for i := 0; i+3 < len(curve); i += 3 {
		for step := 1; step <= segments; step++ {
			points = append(points, at(cubic(curve[i:i+4], float64(step)/segments)))
		}
	}
	d.fill(c)
	d.pdf.Polygon(points, "F")
}

// cubic is the point at t, from 0 to 1, of the Bézier curve of the 4 points.
func cubic(p []gopdf.Point, t float64) gopdf.Point {
	u := 1 - t
	a, b, c, e := u*u*u, 3*u*u*t, 3*u*t*t, t*t*t
	return gopdf.Point{
		X: a*p[0].X + b*p[1].X + c*p[2].X + e*p[3].X,
		Y: a*p[0].Y + b*p[1].Y + c*p[2].Y + e*p[3].Y,
	}
}

// stub draws the perforation, then the amount in its oval, and again in ink
// with the validity: yellow on green is no text to rely on.
func (d *drawer) stub(v printable, l ticketLayout) {
	const perforation = 2.25
	d.pdf.SetLineWidth(perforation)
	d.pdf.SetCustomLineType([]float64{2 * perforation, 1.4 * perforation}, 0)
	d.stroke(valeurs.CouleurAvertissementRVB)
	d.pdf.Line(stubLeft+perforation/2, ticketTop, stubLeft+perforation/2, l.bottom())
	d.pdf.SetLineType("")

	const (
		left       = stubLeft + perforation + 3*unit
		width      = margin + contentWidth - 3*unit - left
		centerX    = left + width/2
		ovalHeight = 12.5 * unit
		gap        = 4 * unit
		size       = 2.2 * unit
	)
	validity := d.wrap(richText{
		{text: "Bon de "}, {text: unbroken(v.Amount), bold: true},
		{text: ", valable jusqu'au "}, {text: v.ExpiresAt, bold: true},
		{text: " sur toutes les balades avec paiement en ligne"},
	}, size, width)
	top := ticketTop + (l.height-ovalHeight-gap-float64(len(validity))*size*ticketLeading)/2

	amountSize := 5.6 * unit
	d.font(latoBlk, amountSize)
	amountWidth := d.measure(v.Amount)
	if widest := width - 4*unit; amountWidth > widest {
		amountSize *= widest / amountWidth
		amountWidth = widest
	}
	centerY := top + ovalHeight/2
	d.pdf.Rotate(6, centerX, centerY)
	d.disc(valeurs.CouleurVertRVB, centerX, centerY, max(19*unit, amountWidth+4*unit)/2, ovalHeight/2)
	d.line(latoBlk, amountSize, 1, valeurs.CouleurJauneRVB, centerX-amountWidth/2, centerY-amountSize/2, v.Amount)
	d.pdf.RotateReset()

	d.richCentered(validity, size, ticketLeading, centerX, top+ovalHeight+gap)
}

// unbroken is the text kept on a single line.
func unbroken(text string) string {
	return strings.ReplaceAll(text, " ", "\u00a0")
}

// instructions draws the cut line, then how to use the voucher, a guide per
// step, and where to look up its balance.
func (d *drawer) instructions(v printable, ticketBottom float64) {
	const leading = 1.5
	y := ticketBottom + 6*mm
	d.pdf.SetLineWidth(0.75)
	d.pdf.SetCustomLineType([]float64{2.25, 2.25}, 0)
	d.stroke(valeurs.CouleurTexteSecondRVB)
	d.pdf.Line(margin, y, margin+contentWidth, y)
	d.pdf.SetLineType("")
	d.line(lato, 9, leading, valeurs.CouleurTexteSecondRVB, margin, y+2*mm, "Découpez le bon cadeau, gardez le mode d'emploi")

	y += 15 * mm
	d.line(zilla, 24, 1.1, valeurs.CouleurEncreRVB, margin, y, "Mode d'emploi")
	y += 24*1.1 + 6*mm

	steps := []struct {
		image       []byte
		title, text string
	}{
		{guideBinocularsImage, "1. Choisissez une balade", "avec paiement en ligne sur " + v.ApplicationURL + ", et réservez."},
		{guideBootsImage, "2. Saisissez le code", "au moment de payer, une fois votre réservation confirmée."},
		{guideBasketImage, "3. Gardez le solde", "Le bon paie tout ou partie de la réservation. Le reste sert pour une prochaine balade."},
	}
	const (
		gap         = 8 * mm
		columnWidth = (contentWidth - 2*gap) / 3
		imageHeight = 46 * mm
	)
	for i, step := range steps {
		left := margin + float64(i)*(columnWidth+gap)
		d.image(step.image, left, y, imageHeight)
		top := y + imageHeight + 4*mm
		d.line(zilla, 14, 1.15, valeurs.CouleurEncreRVB, left, top, step.title)
		d.rich(d.wrap(richText{{text: step.text}}, 11, columnWidth), 11, leading, left, top+14*1.15+mm)
	}

	balance := richText{{text: "Solde du bon\u00a0: "}, {text: v.BalanceURL, bold: true}}
	d.rich([]richText{balance}, 11, leading, margin, pageHeight-margin-11*leading)
}

// run is a text of a single weight, richText a text with parts in bold.
type run struct {
	text string
	bold bool
}

type richText []run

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

// baseline is how far the baseline of a line is below its top.
func baseline(family string, size, leading float64) float64 {
	if family == zilla {
		return size * ((leading-1.2)/2 + 0.944)
	}
	return size * ((leading-1.2)/2 + 0.987)
}

// line writes the text on a line of the leading, whose top is at y.
func (d *drawer) line(family string, size, leading float64, c color, x, y float64, text string) {
	d.font(family, size)
	d.pdf.SetTextColor(c[0], c[1], c[2])
	d.pdf.SetXY(x, y+baseline(family, size, leading))
	d.call(d.pdf.Text(text))
}

func family(bold bool) string {
	if bold {
		return latoB
	}
	return lato
}

// rich writes the lines in ink from y.
func (d *drawer) rich(lines []richText, size, leading, x, y float64) {
	for _, line := range lines {
		left := x
		for _, part := range line {
			d.line(family(part.bold), size, leading, valeurs.CouleurEncreRVB, left, y, part.text)
			left += d.measure(part.text)
		}
		y += size * leading
	}
}

// richCentered writes the lines in ink from y, centered on x.
func (d *drawer) richCentered(lines []richText, size, leading, x, y float64) {
	for i, line := range lines {
		width := 0.0
		for j, part := range line {
			d.font(family(part.bold), size)
			if j == len(line)-1 {
				part.text = strings.TrimRight(part.text, " ")
			}
			width += d.measure(part.text)
		}
		d.rich([]richText{line}, size, leading, x-width/2, y+float64(i)*size*leading)
	}
}

// wrap splits the text in lines of the width, keeping its line breaks. A line
// ends after a space or a hyphen, or inside a word wider than the line.
func (d *drawer) wrap(text richText, size, width float64) []richText {
	type letter struct {
		char rune
		bold bool
	}
	var letters []letter
	widths := map[letter]float64{}
	for _, part := range text {
		d.font(family(part.bold), size)
		for _, char := range strings.NewReplacer("\r", "", "\t", " ").Replace(part.text) {
			l := letter{char, part.bold}
			letters = append(letters, l)
			if _, known := widths[l]; !known && char != '\n' {
				widths[l] = d.measure(string(char))
			}
		}
	}

	var lines []richText
	end := func(line []letter) {
		var parts richText
		for _, l := range line {
			if len(parts) == 0 || parts[len(parts)-1].bold != l.bold {
				parts = append(parts, run{bold: l.bold})
			}
			parts[len(parts)-1].text += string(l.char)
		}
		lines = append(lines, parts)
	}
	start, breakAt, used := 0, 0, 0.0
	for i := 0; i < len(letters); i++ {
		l := letters[i]
		if l.char == '\n' {
			end(letters[start:i])
			start, breakAt, used = i+1, i+1, 0
			continue
		}
		used += widths[l]
		// A space may hang over the end of the line.
		if used > width && l.char != ' ' && i > start {
			if breakAt <= start {
				breakAt = i
			}
			end(letters[start:breakAt])
			start, used = breakAt, 0
			for _, kept := range letters[start : i+1] {
				used += widths[kept]
			}
		}
		if l.char == ' ' || l.char == '-' {
			breakAt = i + 1
		}
	}
	if start < len(letters) {
		end(letters[start:])
	}
	return lines
}

// logoRatio is the height of the logo for a width of 1.
const logoRatio = 280.0 / 955

// image draws the PNG at its top left corner, scaled to the height.
func (d *drawer) image(data []byte, x, y, height float64) {
	d.imageEndingAt(data, x+d.widthOf(data, height), y, height)
}

// imageEndingAt draws the PNG at its top right corner, scaled to the height.
func (d *drawer) imageEndingAt(data []byte, right, y, height float64) {
	holder, err := gopdf.ImageHolderByBytes(data)
	if err != nil {
		d.call(err)
		return
	}
	width := d.widthOf(data, height)
	d.call(d.pdf.ImageByHolder(holder, right-width, y, &gopdf.Rect{W: width, H: height}))
}

// widthOf is the width of the PNG scaled to the height.
func (d *drawer) widthOf(data []byte, height float64) float64 {
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		d.call(err)
		return 0
	}
	return height * float64(config.Width) / float64(config.Height)
}

// roundedRectangle is the outline of a rectangle whose corners have the radius.
func roundedRectangle(left, top, right, bottom, radius float64) []gopdf.Point {
	if radius == 0 {
		return []gopdf.Point{{X: left, Y: top}, {X: right, Y: top}, {X: right, Y: bottom}, {X: left, Y: bottom}}
	}
	const segments = 16
	centers := []gopdf.Point{
		{X: right - radius, Y: top + radius}, {X: right - radius, Y: bottom - radius},
		{X: left + radius, Y: bottom - radius}, {X: left + radius, Y: top + radius},
	}
	var points []gopdf.Point
	for corner, center := range centers {
		for i := 0; i <= segments; i++ {
			angle := math.Pi / 2 * (float64(corner) - 1 + float64(i)/segments)
			points = append(points, gopdf.Point{X: center.X + radius*math.Cos(angle), Y: center.Y + radius*math.Sin(angle)})
		}
	}
	return points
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

func valueOf(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}

// inFrench tells screen readers the language of the PDF, which gopdf cannot: it
// adds a revision of the catalog, always its first object, at the end.
func inFrench(content []byte) ([]byte, error) {
	const catalog = "<<\n  /Type /Catalog\n  /Pages 2 0 R\n>>"
	if !bytes.Contains(content, []byte("1 0 obj\n"+catalog)) {
		return nil, fmt.Errorf("unexpected catalog in the PDF")
	}
	trailer := content[bytes.LastIndex(content, []byte("trailer")):]
	entries := trailer[bytes.Index(trailer, []byte("<<"))+2 : bytes.LastIndex(trailer, []byte(">>"))]
	var previous int
	if _, err := fmt.Sscanf(string(trailer[bytes.Index(trailer, []byte("startxref")):]), "startxref\n%d", &previous); err != nil {
		return nil, fmt.Errorf("unexpected trailer in the PDF: %w", err)
	}

	revised := bytes.NewBuffer(content)
	revised.WriteString("\n")
	object := revised.Len()
	fmt.Fprintf(revised, "1 0 obj\n<<\n  /Type /Catalog\n  /Pages 2 0 R\n  /Lang (fr-FR)\n  /ViewerPreferences << /DisplayDocTitle true >>\n>>\nendobj\n")
	table := revised.Len()
	fmt.Fprintf(revised, "xref\n1 1\n%010d 00000 n \ntrailer\n<<%s/Prev %d\n>>\nstartxref\n%d\n%%%%EOF\n", object, entries, previous, table)
	return revised.Bytes(), nil
}
