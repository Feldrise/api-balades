package giftvoucher_test

import (
	"strings"
	"testing"
	"time"

	"feldrise.com/balade/pkg/testharness"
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
	expectPrinted(t, text, "BON CADEAU", "À OFFRIR", "Pour Camille, de la part de Léa", "« Joyeux Noël ! »", code, "50 €", "Valable jusqu'au 2 décembre 2027", "Mode d'emploi")
	expectNotPrinted(t, text, "50,00 €", "OFFERT !", "Offert par")
}

func TestAVoucherWithItsLongestTextsIsPrintedOnASinglePage(t *testing.T) {
	h := testharness.New(t)
	collector := designateCollector(t, h, "vera@example.com")
	buy(t, h, collector, purchasePayload{
		BuyerName:       strings.Repeat("Marie-Charlotte ", 4)[:60],
		BuyerEmail:      "marie@example.com",
		Amount:          30000,
		BeneficiaryName: strings.Repeat("Jean-Baptiste ", 5)[:60],
		Message:         strings.Repeat("Joyeux anniversaire à tous les deux, profitez bien ! ", 6)[:300],
	})

	code, content := emailedPDF(t, h)
	if pages := pdfPages(t, content); pages != 1 {
		t.Errorf("expected the voucher on a single page, got %d", pages)
	}
	if outside := pdfTextOutOfPage(t, content); len(outside) != 0 {
		t.Errorf("expected every text printed on the page, got %q off the page", outside)
	}
	expectPrinted(t, pdfText(t, content), code, "300 €", "Joyeux anniversaire", "Mode d'emploi", "Solde du bon")
}

func TestAnOfferedVoucherIsPrintedAsOfferedByBaladeEcoLogique(t *testing.T) {
	h := testharness.New(t)
	token := collectorToken(h, h.DesignateCollector("vera@example.com"))
	if response := offer(h, offerPayload{Amount: 1250, RecipientEmail: "winner@example.com"}, token); response.Code != 201 {
		t.Fatalf("offer: expected 201, got %d: %s", response.Code, response.Body)
	}

	code, content := emailedPDF(t, h)
	text := pdfText(t, content)
	expectPrinted(t, text, code, "OFFERT !", "Offert par Balade EcoLogique", "12,50 €")
	expectNotPrinted(t, text, "À OFFRIR", "de la part de", "Pour ")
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
