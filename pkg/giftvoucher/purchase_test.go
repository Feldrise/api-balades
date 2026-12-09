package giftvoucher_test

import (
	"net/http"
	"strings"
	"testing"

	"feldrise.com/balade/pkg/testharness"
)

type purchasePayload struct {
	BuyerName       string `json:"buyer_name"`
	BuyerEmail      string `json:"buyer_email"`
	Amount          int64  `json:"amount"`
	BeneficiaryName string `json:"beneficiary_name,omitempty"`
	Message         string `json:"message,omitempty"`
	Newsletter      bool   `json:"newsletter,omitempty"`
}

type paymentToMake struct {
	Payment struct {
		ID      uint   `json:"id"`
		Amount  int64  `json:"amount"`
		Status  string `json:"status"`
		GuideID uint   `json:"guide_id"`
	} `json:"payment"`
	ClientSecret   string `json:"client_secret"`
	PublishableKey string `json:"publishable_key"`
}

type errorBody struct {
	Reason string `json:"reason"`
}

func purchase(h *testharness.Harness, payload purchasePayload) *testharness.Response {
	return h.Do(http.MethodPost, "/gift-vouchers/purchases", payload, "")
}

func aliceBuys(amount int64) purchasePayload {
	return purchasePayload{BuyerName: "Alice Martin", BuyerEmail: "alice@example.com", Amount: amount}
}

func expectReason(t *testing.T, response *testharness.Response, code int, reason string) {
	t.Helper()

	if response.Code != code {
		t.Fatalf("expected %d %s, got %d: %s", code, reason, response.Code, response.Body)
	}
	var body errorBody
	response.JSON(t, &body)
	if body.Reason != reason {
		t.Errorf("expected reason %s, got %q", reason, body.Reason)
	}
}

// designateCollector makes a guide with online payment, linked to an account,
// the collector.
func designateCollector(t *testing.T, h *testharness.Harness, address string) uint {
	t.Helper()

	return h.DesignateCollector(address).ID
}

func availability(t *testing.T, h *testharness.Harness) bool {
	t.Helper()

	var body struct {
		Available bool `json:"available"`
	}
	response := h.Do(http.MethodGet, "/gift-vouchers/availability", nil, "")
	if response.Code != http.StatusOK {
		t.Fatalf("availability: expected 200, got %d: %s", response.Code, response.Body)
	}
	response.JSON(t, &body)
	return body.Available
}

func TestGiftVouchersCannotBeBoughtWithoutACollector(t *testing.T) {
	h := testharness.New(t)

	if availability(t, h) {
		t.Errorf("expected the purchase announced unavailable")
	}
	expectReason(t, purchase(h, aliceBuys(5000)), http.StatusConflict, "gift_vouchers_unavailable")
	if intents := h.Stripe.PaymentIntents(); len(intents) != 0 {
		t.Errorf("expected no payment on Stripe, got %+v", intents)
	}
}

func TestGiftVouchersCannotBeBoughtOnceTheCollectorHasNoOnlinePayment(t *testing.T) {
	h := testharness.New(t)
	collector := designateCollector(t, h, "vera@example.com")
	h.DB.Exec("UPDATE guides SET payment_enabled = false WHERE id = ?", collector)

	if availability(t, h) {
		t.Errorf("expected the purchase announced unavailable")
	}
	expectReason(t, purchase(h, aliceBuys(5000)), http.StatusConflict, "gift_vouchers_unavailable")
}

func TestAVisitorWithoutAccountPaysAGiftVoucherOnTheStripeOfTheCollector(t *testing.T) {
	h := testharness.New(t)
	collector := designateCollector(t, h, "vera@example.com")

	if !availability(t, h) {
		t.Errorf("expected the purchase announced available")
	}
	response := purchase(h, aliceBuys(5000))
	if response.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", response.Code, response.Body)
	}
	var got paymentToMake
	response.JSON(t, &got)

	intents := h.Stripe.PaymentIntents()
	if len(intents) != 1 || intents[0].Amount != 5000 || intents[0].Credentials.PublicKey != testharness.PaymentGuidePublicKey {
		t.Fatalf("expected a payment of 50,00 € on the collector's Stripe, got %+v", intents)
	}
	if got.ClientSecret != intents[0].ID+"_secret" || got.PublishableKey != testharness.PaymentGuidePublicKey {
		t.Errorf("expected what to pay the payment intent with, got %+v", got)
	}
	if got.Payment.Amount != 5000 || got.Payment.Status != "pending" || got.Payment.GuideID != collector {
		t.Errorf("expected a pending payment of 50,00 € to the collector, got %+v", got.Payment)
	}
}

func TestTheAmountOfAGiftVoucherIsAWholeNumberOfEurosFrom10To300(t *testing.T) {
	h := testharness.New(t)
	designateCollector(t, h, "vera@example.com")

	for _, refused := range []int64{999, 30001, 30100, 2550, 0, -1000} {
		expectReason(t, purchase(h, aliceBuys(refused)), http.StatusBadRequest, "invalid_gift_voucher_amount")
	}
	if intents := h.Stripe.PaymentIntents(); len(intents) != 0 {
		t.Fatalf("expected no payment for amounts refused, got %+v", intents)
	}

	for _, accepted := range []int64{1000, 2300, 30000} {
		if response := purchase(h, aliceBuys(accepted)); response.Code != http.StatusCreated {
			t.Errorf("%d cents: expected 201, got %d: %s", accepted, response.Code, response.Body)
		}
	}
}

func TestTheBuyerGivesTheirNameAndAValidEmail(t *testing.T) {
	h := testharness.New(t)
	designateCollector(t, h, "vera@example.com")

	for name, payload := range map[string]purchasePayload{
		"no name":       {BuyerEmail: "alice@example.com", Amount: 5000},
		"no email":      {BuyerName: "Alice", Amount: 5000},
		"invalid email": {BuyerName: "Alice", BuyerEmail: "alice", Amount: 5000},
	} {
		if response := purchase(h, payload); response.Code != http.StatusBadRequest {
			t.Errorf("%s: expected 400, got %d: %s", name, response.Code, response.Body)
		}
	}
}

func TestTheTextsPrintedOnABoughtVoucherAreLimitedToFitItsPage(t *testing.T) {
	h := testharness.New(t)
	designateCollector(t, h, "vera@example.com")

	longest := aliceBuys(5000)
	longest.BuyerName = strings.Repeat("é", 60)
	longest.BeneficiaryName = strings.Repeat("é", 60)
	longest.Message = strings.Repeat("é", 300)
	if response := purchase(h, longest); response.Code != http.StatusCreated {
		t.Fatalf("texts at their limit: expected 201, got %d: %s", response.Code, response.Body)
	}

	for name, tooLong := range map[string]func(*purchasePayload){
		"buyer name":       func(p *purchasePayload) { p.BuyerName = strings.Repeat("é", 61) },
		"beneficiary name": func(p *purchasePayload) { p.BeneficiaryName = strings.Repeat("é", 61) },
		"message":          func(p *purchasePayload) { p.Message = strings.Repeat("é", 301) },
	} {
		payload := aliceBuys(5000)
		tooLong(&payload)
		if response := purchase(h, payload); response.Code != http.StatusBadRequest {
			t.Errorf("%s too long: expected 400, got %d: %s", name, response.Code, response.Body)
		}
	}
}
