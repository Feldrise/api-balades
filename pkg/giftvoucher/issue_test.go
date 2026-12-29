package giftvoucher_test

import (
	"bytes"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"feldrise.com/balade/pkg/testharness"
	"github.com/ledongthuc/pdf"
)

// codePattern is a code as displayed: groups of characters without the
// ambiguous 0, O, 1, I and L, separated by dashes, 12 characters at least.
var codePattern = regexp.MustCompile(`\b[A-HJKMNP-Z2-9]{4}(?:-[A-HJKMNP-Z2-9]{4}){2,}\b`)

// buy pays a purchase: its payment intent succeeds on the collector's Stripe.
func buy(t *testing.T, h *testharness.Harness, collector uint, payload purchasePayload) string {
	t.Helper()

	response := purchase(h, payload)
	if response.Code != http.StatusCreated {
		t.Fatalf("purchase: expected 201, got %d: %s", response.Code, response.Body)
	}
	intents := h.Stripe.PaymentIntents()
	paymentIntent := intents[len(intents)-1].ID
	if response := h.SendStripeWebhook(collector, "payment_intent.succeeded", paymentIntent); response.Code != http.StatusOK {
		t.Fatalf("payment succeeded: expected 200, got %d: %s", response.Code, response.Body)
	}
	return paymentIntent
}

// pdfText returns the text of the PDF.
func pdfText(t *testing.T, content []byte) string {
	t.Helper()

	reader, err := pdf.NewReader(bytes.NewReader(content), int64(len(content)))
	if err != nil {
		t.Fatalf("reading the PDF: %v", err)
	}
	text, err := reader.GetPlainText()
	if err != nil {
		t.Fatalf("reading the text of the PDF: %v", err)
	}
	var buffer bytes.Buffer
	buffer.ReadFrom(text)
	return strings.ReplaceAll(buffer.String(), "\u00a0", " ")
}

func TestAPaidPurchaseIssuesASingleVoucherEmailedWithItsCodeAndAPrintablePDF(t *testing.T) {
	h := testharness.New(t)
	collector := designateCollector(t, h, "vera@example.com")
	paymentIntent := buy(t, h, collector, purchasePayload{
		BuyerName:       "Alice Martin",
		BuyerEmail:      "alice@example.com",
		Amount:          5000,
		BeneficiaryName: "Bob",
		Message:         "Joyeux anniversaire !",
	})

	// Stripe delivers the event again.
	if response := h.SendStripeWebhook(collector, "payment_intent.succeeded", paymentIntent); response.Code != http.StatusOK {
		t.Fatalf("replayed event: expected 200, got %d: %s", response.Code, response.Body)
	}

	sent := h.Emails.SentWithTemplate("gift_voucher")
	if len(sent) != 1 {
		t.Fatalf("expected a single email with the voucher, got %d", len(sent))
	}
	email := sent[0]
	if email.To != "alice@example.com" {
		t.Errorf("expected the email sent to the buyer, got %s", email.To)
	}
	code := codePattern.FindString(email.Body)
	if code == "" {
		t.Fatalf("expected the code in the email, got %s", email.Body)
	}
	if !strings.Contains(email.Body, "50 €") {
		t.Errorf("expected the amount in the email, got %s", email.Body)
	}
	if !strings.Contains(email.Body, `href="https://app.balade.test/bon-cadeau/solde"`) {
		t.Errorf("expected a link to the balance in the email, got %s", email.Body)
	}

	if len(email.Attachments) != 1 {
		t.Fatalf("expected the voucher as a single attachment, got %d", len(email.Attachments))
	}
	attachment := email.Attachments[0]
	if attachment.ContentType != "application/pdf" || !strings.HasSuffix(attachment.Name, ".pdf") {
		t.Errorf("expected a PDF, got %s (%s)", attachment.Name, attachment.ContentType)
	}
	text := pdfText(t, attachment.Content)
	for _, expected := range []string{code, "50 €", "Bob", "Joyeux anniversaire !", "valable jusqu'au"} {
		if !strings.Contains(text, expected) {
			t.Errorf("expected %q on the printable voucher, got %q", expected, text)
		}
	}
}

func TestNoVoucherIsIssuedWhenThePaymentFails(t *testing.T) {
	h := testharness.New(t)
	collector := designateCollector(t, h, "vera@example.com")
	if response := purchase(h, aliceBuys(5000)); response.Code != http.StatusCreated {
		t.Fatalf("purchase: expected 201, got %d: %s", response.Code, response.Body)
	}
	paymentIntent := h.Stripe.PaymentIntents()[0].ID

	for _, event := range []string{"payment_intent.payment_failed", "payment_intent.canceled"} {
		if response := h.SendStripeWebhook(collector, event, paymentIntent); response.Code != http.StatusOK {
			t.Fatalf("%s: expected 200, got %d: %s", event, response.Code, response.Body)
		}
	}

	if sent := h.Emails.SentWithTemplate("gift_voucher"); len(sent) != 0 {
		t.Errorf("expected no voucher sent, got %d", len(sent))
	}
}

func TestTheEventOfAPurchaseNotRecordedYetIsDeliveredAgain(t *testing.T) {
	h := testharness.New(t)
	collector := designateCollector(t, h, "vera@example.com")

	response := h.SendStripeWebhookWithMetadata(collector, "payment_intent.succeeded", "pi_not_recorded_yet", map[string]string{"gift_voucher_purchase": "true"})
	if response.Code == http.StatusOK {
		t.Errorf("expected an error for Stripe to deliver the event again, got 200")
	}
}

func TestTheVoucherIsEmailedOnceTheEmailCanBeSent(t *testing.T) {
	h := testharness.New(t)
	collector := designateCollector(t, h, "vera@example.com")
	if response := purchase(h, aliceBuys(5000)); response.Code != http.StatusCreated {
		t.Fatalf("purchase: expected 201, got %d: %s", response.Code, response.Body)
	}
	paymentIntent := h.Stripe.PaymentIntents()[0].ID

	h.Emails.SetFailing(true)
	if response := h.SendStripeWebhook(collector, "payment_intent.succeeded", paymentIntent); response.Code == http.StatusOK {
		t.Fatalf("expected an error for Stripe to deliver the event again while the email cannot be sent, got 200")
	}

	h.Emails.SetFailing(false)
	for range 2 {
		if response := h.SendStripeWebhook(collector, "payment_intent.succeeded", paymentIntent); response.Code != http.StatusOK {
			t.Fatalf("delivered again: expected 200, got %d: %s", response.Code, response.Body)
		}
	}
	if sent := h.Emails.SentWithTemplate("gift_voucher"); len(sent) != 1 {
		t.Errorf("expected the voucher emailed once, got %d", len(sent))
	}
}

func TestTheFreeTextOfTheBuyerIsNeverRenderedAsHTML(t *testing.T) {
	h := testharness.New(t)
	collector := designateCollector(t, h, "vera@example.com")
	buy(t, h, collector, purchasePayload{
		BuyerName:       "<b>Alice</b>",
		BuyerEmail:      "alice@example.com",
		Amount:          5000,
		BeneficiaryName: "<i>Bob</i>",
		Message:         `<script>alert("x")</script>`,
	})

	body := h.Emails.SentWithTemplate("gift_voucher")[0].Body
	for _, raw := range []string{"<b>Alice", "<i>Bob", "<script>"} {
		if strings.Contains(body, raw) {
			t.Errorf("expected %q escaped in the email, got %s", raw, body)
		}
	}
	if !strings.Contains(body, "&lt;script&gt;") {
		t.Errorf("expected the message shown escaped, got %s", body)
	}
}

// pdfPages returns the number of pages of the PDF.
func pdfPages(t *testing.T, content []byte) int {
	t.Helper()

	reader, err := pdf.NewReader(bytes.NewReader(content), int64(len(content)))
	if err != nil {
		t.Fatalf("reading the PDF: %v", err)
	}
	return reader.NumPage()
}

// pdfTextOutOfPage returns the texts of the PDF written, even in part, off
// their A4 page.
func pdfTextOutOfPage(t *testing.T, content []byte) []string {
	t.Helper()

	const pageWidth, pageHeight = 595.28, 841.89
	reader, err := pdf.NewReader(bytes.NewReader(content), int64(len(content)))
	if err != nil {
		t.Fatalf("reading the PDF: %v", err)
	}
	var outside []string
	for i := 1; i <= reader.NumPage(); i++ {
		for _, text := range reader.Page(i).Content().Text {
			if text.Y < 0 || text.Y+text.FontSize > pageHeight || text.X < 0 || text.X+text.W > pageWidth {
				outside = append(outside, text.S)
			}
		}
	}
	return outside
}

func TestTheWholePrintableVoucherIsPrintedWhateverTheLinesOfItsMessage(t *testing.T) {
	h := testharness.New(t)
	collector := designateCollector(t, h, "vera@example.com")
	buy(t, h, collector, purchasePayload{
		BuyerName:  "Alice Martin",
		BuyerEmail: "alice@example.com",
		Amount:     5000,
		Message:    strings.Repeat("Bon\n", 74) + "Bon",
	})

	sent := h.Emails.SentWithTemplate("gift_voucher")
	if len(sent) != 1 || len(sent[0].Attachments) != 1 {
		t.Fatalf("expected the voucher emailed with its PDF, got %+v", sent)
	}
	content := sent[0].Attachments[0].Content
	if pages := pdfPages(t, content); pages != 1 {
		t.Errorf("expected the voucher on a single page, got %d", pages)
	}
	if outside := pdfTextOutOfPage(t, content); len(outside) != 0 {
		t.Errorf("expected every text printed on a page, got %d off the page: %q", len(outside), outside)
	}
	text := pdfText(t, content)
	for _, expected := range []string{codePattern.FindString(sent[0].Body), "valable jusqu'au", "Mode d'emploi", "Solde du bon"} {
		if !strings.Contains(text, expected) {
			t.Errorf("expected %q on the printable voucher, got %q", expected, text)
		}
	}
}
