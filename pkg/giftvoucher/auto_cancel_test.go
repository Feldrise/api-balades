package giftvoucher_test

import (
	"net/http"
	"testing"

	"feldrise.com/balade/pkg/testharness"
)

// purchaseMetadata is the metadata of the payment intent of a purchase, which
// its charge carries.
var purchaseMetadata = map[string]string{"gift_voucher_purchase": "true"}

func TestABoughtVoucherIsCancelledOnceItsPaymentIsRefundedOrDisputed(t *testing.T) {
	for name, event := range map[string]func(h *testharness.Harness, collector uint, paymentIntent string) *testharness.Response{
		"partial refund": func(h *testharness.Harness, collector uint, paymentIntent string) *testharness.Response {
			return h.SendStripeChargeRefunded(collector, paymentIntent, 1000, purchaseMetadata)
		},
		"full refund": func(h *testharness.Harness, collector uint, paymentIntent string) *testharness.Response {
			return h.SendStripeChargeRefunded(collector, paymentIntent, 5000, purchaseMetadata)
		},
		"dispute": func(h *testharness.Harness, collector uint, paymentIntent string) *testharness.Response {
			return h.SendStripeDisputeCreated(collector, paymentIntent)
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := testharness.New(t)
			vera := h.DesignateCollector("vera@example.com")
			paymentIntent := buy(t, h, vera.ID, aliceBuys(5000))
			code := lastCode(t, h)

			for range 2 { // Stripe delivers the event again.
				if response := event(h, vera.ID, paymentIntent); response.Code != http.StatusOK {
					t.Fatalf("expected 200, got %d: %s", response.Code, response.Body)
				}
			}

			if balance := lookedUp(t, h, code); balance.Status != "cancelled" || balance.Balance != 0 {
				t.Errorf("expected the voucher cancelled without balance, got %+v", balance)
			}
			voucher := voucherOf(t, h, code, collectorToken(h, vera))
			if voucher.CancellationReason == nil || *voucher.CancellationReason == "" {
				t.Errorf("expected the reason of the cancellation told, got %+v", voucher)
			}
		})
	}
}

func TestNoVoucherIsIssuedForAPaymentRefundedOrDisputedBeforeItsSuccessIsReceived(t *testing.T) {
	for name, event := range map[string]func(h *testharness.Harness, collector uint, paymentIntent string) *testharness.Response{
		"refund": func(h *testharness.Harness, collector uint, paymentIntent string) *testharness.Response {
			return h.SendStripeChargeRefunded(collector, paymentIntent, 5000, purchaseMetadata)
		},
		"dispute": func(h *testharness.Harness, collector uint, paymentIntent string) *testharness.Response {
			return h.SendStripeDisputeCreated(collector, paymentIntent)
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := testharness.New(t)
			vera := h.DesignateCollector("vera@example.com")
			if response := purchase(h, aliceBuys(5000)); response.Code != http.StatusCreated {
				t.Fatalf("purchase: expected 201, got %d: %s", response.Code, response.Body)
			}
			paymentIntent := h.Stripe.PaymentIntents()[0].ID

			if response := event(h, vera.ID, paymentIntent); response.Code != http.StatusOK {
				t.Fatalf("%s: expected 200, got %d: %s", name, response.Code, response.Body)
			}
			if response := h.SendStripeWebhook(vera.ID, "payment_intent.succeeded", paymentIntent); response.Code != http.StatusOK {
				t.Fatalf("late success: expected 200, got %d: %s", response.Code, response.Body)
			}
			if sent := h.Emails.SentWithTemplate("gift_voucher"); len(sent) != 0 {
				t.Errorf("expected no voucher issued, got %d emailed", len(sent))
			}
		})
	}
}

func TestADisputeOnAPaymentUnknownIsIgnored(t *testing.T) {
	h := testharness.New(t)
	vera := h.DesignateCollector("vera@example.com")

	if response := h.SendStripeDisputeCreated(vera.ID, "pi_of_another_application"); response.Code != http.StatusOK {
		t.Errorf("expected 200, got %d: %s", response.Code, response.Body)
	}
}
