package giftvoucher_test

import (
	"bytes"
	"io"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"feldrise.com/balade/pkg/testharness"
	"feldrise.com/balade/pkg/valeurs"
	"github.com/ledongthuc/pdf"
)

// emailedPDF returns the code and the printable voucher of the single voucher
// emailed.
func emailedPDF(t *testing.T, h *testharness.Harness) (string, []byte) {
	t.Helper()

	sent := h.Emails.SentWithTemplate("gift_voucher")
	if len(sent) != 1 || len(sent[0].Attachments) != 1 {
		t.Fatalf("expected a single voucher emailed with its PDF, got %+v", sent)
	}
	return codePattern.FindString(sent[0].Body), sent[0].Attachments[0].Content
}

func expectPrinted(t *testing.T, text string, expected ...string) {
	t.Helper()

	for _, e := range expected {
		if !strings.Contains(text, e) {
			t.Errorf("expected %q on the printable voucher, got %q", e, text)
		}
	}
}

func expectNotPrinted(t *testing.T, text string, unexpected ...string) {
	t.Helper()

	for _, u := range unexpected {
		if strings.Contains(text, u) {
			t.Errorf("expected no %q on the printable voucher, got %q", u, text)
		}
	}
}

func TestABoughtVoucherIsPrintedToBeOfferedFromItsBuyer(t *testing.T) {
	h := testharness.New(t)
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	h.Clock.Set(time.Date(2026, 12, 2, 10, 0, 0, 0, paris))
	collector := designateCollector(t, h, "vera@example.com")
	buy(t, h, collector, purchasePayload{
		BuyerName:       "Léa",
		BuyerEmail:      "lea@example.com",
		Amount:          5000,
		BeneficiaryName: "Camille",
		Message:         "Joyeux Noël !",
	})

	code, content := emailedPDF(t, h)
	text := pdfText(t, content)
	expectPrinted(t, text, "Bon cadeau", "Pour Camille, de la part de Léa", "« Joyeux Noël ! »", "À saisir en ligne", code, "Bon de 50 €, valable jusqu'au 2 décembre 2027", "Mode d'emploi", "Solde du bon : app.balade.test/bon-cadeau/solde")
	expectNotPrinted(t, text, "50,00 €", "À OFFRIR", "Offert par")
	if printed := strings.Count(text, "50 €"); printed != 2 {
		t.Errorf("expected the amount printed twice, in the oval and in ink, got %d times", printed)
	}
}

// painted returns the colours that the page of the PDF is drawn with.
func painted(t *testing.T, content []byte) map[[3]uint8]bool {
	t.Helper()

	reader, err := pdf.NewReader(bytes.NewReader(content), int64(len(content)))
	if err != nil {
		t.Fatalf("reading the PDF: %v", err)
	}
	drawing, err := io.ReadAll(reader.Page(1).V.Key("Contents").Reader())
	if err != nil {
		t.Fatalf("reading the page: %v", err)
	}
	colors := map[[3]uint8]bool{}
	for _, match := range regexp.MustCompile(`([\d.]+) ([\d.]+) ([\d.]+) (?:rg|RG)\b`).FindAllSubmatch(drawing, -1) {
		var color [3]uint8
		for i := range color {
			part, err := strconv.ParseFloat(string(match[i+1]), 64)
			if err != nil {
				t.Fatal(err)
			}
			color[i] = uint8(math.Round(part * 255))
		}
		colors[color] = true
	}
	return colors
}

func TestTheVoucherIsAColouredCardInTheColoursOfTheDesignSystem(t *testing.T) {
	h := testharness.New(t)
	collector := designateCollector(t, h, "vera@example.com")
	buy(t, h, collector, aliceBuys(5000))

	_, content := emailedPDF(t, h)
	colors := painted(t, content)
	for name, color := range map[string][3]uint8{"menthe": valeurs.CouleurMentheRVB, "vanille": valeurs.CouleurVanilleRVB, "vert": valeurs.CouleurVertRVB} {
		if !colors[color] {
			t.Errorf("expected the card in %s, got %v", name, colors)
		}
	}
	palette := [][3]uint8{
		valeurs.CouleurMentheRVB, valeurs.CouleurVanilleRVB, valeurs.CouleurVertRVB, valeurs.CouleurEncreRVB, valeurs.CouleurTexteSecondRVB,
		valeurs.CouleurJauneRVB, valeurs.CouleurFondRVB, valeurs.CouleurSurfaceRVB, valeurs.CouleurAvertissementRVB,
	}
	for color := range colors {
		if !slices.Contains(palette, color) {
			t.Errorf("expected only the colours of the design system, got %v", color)
		}
	}
}

var longMessage = strings.Repeat("Joyeux anniversaire à tous les deux, profitez bien ! ", 6)[:300]

// expectReadable expects no text smaller than 9 points, the smallest
// allowed on paper.
func expectReadable(t *testing.T, content []byte) {
	t.Helper()

	reader, err := pdf.NewReader(bytes.NewReader(content), int64(len(content)))
	if err != nil {
		t.Fatalf("reading the PDF: %v", err)
	}
	for _, text := range reader.Page(1).Content().Text {
		if text.FontSize < 9 {
			t.Errorf("expected every text of 9 points at least, got %q of %.1f", text.S, text.FontSize)
			return
		}
	}
}

func TestNothingOfAVoucherIsCutWhateverTheWidthOfItsTexts(t *testing.T) {
	h := testharness.New(t)
	collector := designateCollector(t, h, "vera@example.com")
	buy(t, h, collector, purchasePayload{
		BuyerName:       strings.Repeat("W", 60),
		BuyerEmail:      "w@example.com",
		Amount:          30000,
		BeneficiaryName: strings.Repeat("M", 60),
		Message:         strings.Repeat("W", 300),
	})

	code, content := emailedPDF(t, h)
	text := pdfText(t, content)
	// The code is random and may hold this letter too.
	if printed := strings.Count(text, "W") - strings.Count(code, "W"); printed != 360 {
		t.Errorf("expected the 360 letters of the buyer and the message printed, got %d", printed)
	}
	expectPrinted(t, text, strings.Repeat("M", 10), code)
	expectReadable(t, content)
	if outside := pdfTextOutOfPage(t, content); len(outside) != 0 {
		t.Errorf("expected every text printed on the page, got %q off the page", outside)
	}
}

func TestThePrintableVoucherTellsItsTitleAndItsLanguage(t *testing.T) {
	h := testharness.New(t)
	collector := designateCollector(t, h, "vera@example.com")
	buy(t, h, collector, aliceBuys(5000))

	_, content := emailedPDF(t, h)
	reader, err := pdf.NewReader(bytes.NewReader(content), int64(len(content)))
	if err != nil {
		t.Fatalf("reading the PDF: %v", err)
	}
	if language := reader.Trailer().Key("Root").Key("Lang").Text(); language != "fr-FR" {
		t.Errorf("expected the voucher in French for screen readers, got %q", language)
	}
	if title := reader.Trailer().Key("Info").Key("Title").Text(); title != "Bon cadeau Balade EcoLogique" {
		t.Errorf("expected the title of the voucher, got %q", title)
	}
}

func TestAVoucherWithItsLongestTextsIsPrintedOnASinglePage(t *testing.T) {
	h := testharness.New(t)
	collector := designateCollector(t, h, "vera@example.com")
	buy(t, h, collector, purchasePayload{
		BuyerName:       strings.Repeat("Marie-Charlotte ", 4)[:60],
		BuyerEmail:      "marie@example.com",
		Amount:          30000,
		BeneficiaryName: strings.Repeat("Jean-Baptiste ", 5)[:60],
		Message:         longMessage,
	})

	code, content := emailedPDF(t, h)
	if pages := pdfPages(t, content); pages != 1 {
		t.Errorf("expected the voucher on a single page, got %d", pages)
	}
	if outside := pdfTextOutOfPage(t, content); len(outside) != 0 {
		t.Errorf("expected every text printed on the page, got %q off the page", outside)
	}
	expectPrinted(t, pdfText(t, content), code, "300 €", strings.TrimSpace(longMessage)+" »", "Mode d'emploi", "Solde du bon")
	expectReadable(t, content)
}

func TestAnOfferedVoucherIsPrintedAsOfferedByBaladeEcoLogique(t *testing.T) {
	h := testharness.New(t)
	token := collectorToken(h, h.DesignateCollector("vera@example.com"))
	if response := offer(h, offerPayload{Amount: 1250, RecipientEmail: "winner@example.com"}, token); response.Code != 201 {
		t.Fatalf("offer: expected 201, got %d: %s", response.Code, response.Body)
	}

	code, content := emailedPDF(t, h)
	text := pdfText(t, content)
	expectPrinted(t, text, code, "Offert par Balade EcoLogique", "12,50 €")
	expectNotPrinted(t, text, "À OFFRIR", "OFFERT !", "de la part de", "Pour ")
}

func TestAVoucherWithLineBreaksInItsNamesIsPrintedOnASinglePage(t *testing.T) {
	h := testharness.New(t)
	collector := designateCollector(t, h, "vera@example.com")
	buy(t, h, collector, purchasePayload{
		BuyerName:       "A" + strings.Repeat("\nA", 29),
		BuyerEmail:      "a@example.com",
		Amount:          5000,
		BeneficiaryName: "B" + strings.Repeat("\nB", 29),
		Message:         strings.Repeat("Joyeux anniversaire à tous les deux, profitez bien ! ", 6)[:300],
	})

	_, content := emailedPDF(t, h)
	if pages := pdfPages(t, content); pages != 1 {
		t.Errorf("expected the voucher on a single page, got %d", pages)
	}
	if outside := pdfTextOutOfPage(t, content); len(outside) != 0 {
		t.Errorf("expected every text printed on the page, got %q off the page", outside)
	}
	expectPrinted(t, pdfText(t, content), "Pour B B B")
}
