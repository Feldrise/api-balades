package giftvoucher_test

import (
	"net/http"
	"testing"

	"feldrise.com/balade/pkg/testharness"
)

type collectorBody struct {
	GuideID *uint `json:"guide_id"`
}

func designate(h *testharness.Harness, guideID *uint, token string) *testharness.Response {
	return h.Do(http.MethodPut, "/gift-vouchers/collector", map[string]any{"guide_id": guideID}, token)
}

func TestAnAdminDesignatesTheCollectorAmongTheGuidesWithOnlinePayment(t *testing.T) {
	h := testharness.New(t)
	admin := h.Token(h.CreateUser("admin@example.com", "admin"))
	vera := h.CreatePayingGuide(h.CreateUser("vera@example.com", "guide"))

	if response := designate(h, &vera.ID, admin); response.Code != http.StatusOK {
		t.Fatalf("designating: expected 200, got %d: %s", response.Code, response.Body)
	}

	var got collectorBody
	response := h.Do(http.MethodGet, "/gift-vouchers/collector", nil, admin)
	if response.Code != http.StatusOK {
		t.Fatalf("reading: expected 200, got %d: %s", response.Code, response.Body)
	}
	response.JSON(t, &got)
	if got.GuideID == nil || *got.GuideID != vera.ID {
		t.Errorf("expected Vera (%d) to be the collector, got %v", vera.ID, got.GuideID)
	}
}

func TestAGuideWithoutOnlinePaymentCannotBeTheCollector(t *testing.T) {
	h := testharness.New(t)
	admin := h.Token(h.CreateUser("admin@example.com", "admin"))
	unpaid := h.CreateGuide(h.CreateUser("val@example.com", "guide"))

	var refusal struct {
		Reason string `json:"reason"`
	}
	response := designate(h, &unpaid.ID, admin)
	if response.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d: %s", response.Code, response.Body)
	}
	response.JSON(t, &refusal)
	if refusal.Reason != "collector_without_online_payment" {
		t.Errorf("expected reason collector_without_online_payment, got %q", refusal.Reason)
	}

	var got collectorBody
	h.Do(http.MethodGet, "/gift-vouchers/collector", nil, admin).JSON(t, &got)
	if got.GuideID != nil {
		t.Errorf("expected no collector, got %d", *got.GuideID)
	}
}

func TestOnlyAnAdminAllowedToManagePaymentsDesignatesTheCollector(t *testing.T) {
	h := testharness.New(t)
	vera := h.CreatePayingGuide(h.CreateUser("vera@example.com", "guide"))

	for _, c := range []struct {
		name  string
		token string
		code  int
	}{
		{"anonymous visitor", "", http.StatusUnauthorized},
		{"user", h.Token(h.CreateUser("bob@example.com", "user")), http.StatusForbidden},
		{"guide", h.Token(h.CreateUser("val@example.com", "guide")), http.StatusForbidden},
		{"the paying guide herself", h.Login("vera@example.com"), http.StatusForbidden},
		{"staff allowed to manage payments", h.Token(h.CreateUserWithPermissions("staff@example.com", "manage:payments")), http.StatusOK},
	} {
		if response := designate(h, &vera.ID, c.token); response.Code != c.code {
			t.Errorf("%s designating: expected %d, got %d: %s", c.name, c.code, response.Code, response.Body)
		}
		if response := h.Do(http.MethodGet, "/gift-vouchers/collector", nil, c.token); response.Code != c.code {
			t.Errorf("%s reading: expected %d, got %d: %s", c.name, c.code, response.Code, response.Body)
		}
	}
}

func TestAPurchaseStartedBeforeTheCollectorChangesIsStillIssuedOnceItsPaymentSucceeds(t *testing.T) {
	h := testharness.New(t)
	admin := h.Token(h.CreateUser("admin@example.com", "admin"))
	vera := designateCollector(t, h, "vera@example.com")
	var started paymentToMake
	purchase(h, aliceBuys(5000)).JSON(t, &started)

	val := h.CreatePayingGuide(h.CreateUser("val@example.com", "guide"))
	if response := designate(h, &val.ID, admin); response.Code != http.StatusOK {
		t.Fatalf("designating Val: expected 200, got %d: %s", response.Code, response.Body)
	}
	if response := h.SendStripeWebhook(vera, "payment_intent.succeeded", h.Stripe.PaymentIntents()[0].ID); response.Code != http.StatusOK {
		t.Fatalf("Vera's payment succeeded: expected 200, got %d: %s", response.Code, response.Body)
	}

	if started.Payment.GuideID != vera {
		t.Errorf("expected the purchase paid to Vera, got guide %d", started.Payment.GuideID)
	}
	var balance voucherBody
	lookup(h, lastCode(t, h)).JSON(t, &balance)
	if balance.Balance != 5000 {
		t.Errorf("expected the voucher sold by Vera issued, got %+v", balance)
	}

	var next paymentToMake
	purchase(h, aliceBuys(3000)).JSON(t, &next)
	if next.Payment.GuideID != val.ID {
		t.Errorf("expected the next purchase paid to Val (%d), got guide %d", val.ID, next.Payment.GuideID)
	}
}

func TestAnAdminCanLeaveNoCollector(t *testing.T) {
	h := testharness.New(t)
	admin := h.Token(h.CreateUser("admin@example.com", "admin"))
	designateCollector(t, h, "vera@example.com")

	if response := designate(h, nil, admin); response.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", response.Code, response.Body)
	}
	var got collectorBody
	h.Do(http.MethodGet, "/gift-vouchers/collector", nil, admin).JSON(t, &got)
	if got.GuideID != nil {
		t.Errorf("expected no collector, got %d", *got.GuideID)
	}
}
