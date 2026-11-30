package guide_test

import (
	"fmt"
	"net/http"
	"testing"

	"feldrise.com/balade/pkg/testharness"
)

type guideBody struct {
	StripePublicKey *string `json:"stripe_public_key"`
	PaymentEnabled  bool    `json:"payment_enabled"`
}

func publicKeyOf(t *testing.T, h *testharness.Harness, guideID uint) guideBody {
	t.Helper()

	var got guideBody
	response := h.Do(http.MethodGet, fmt.Sprintf("/guides/%d", guideID), nil, "")
	if response.Code != http.StatusOK {
		t.Fatalf("reading guide %d: expected 200, got %d: %s", guideID, response.Code, response.Body)
	}
	response.JSON(t, &got)
	return got
}

func TestOnlyTheGuideHerselfOrAnAdminConfiguresTheGuidePayments(t *testing.T) {
	h := testharness.New(t)
	vera := h.CreatePayingGuide(h.CreateUser("vera@example.com", "guide"))

	for i, c := range []struct {
		name  string
		token string
		code  int
	}{
		{"anonymous visitor", "", http.StatusUnauthorized},
		{"user who booked once", h.Login("bob@example.com"), http.StatusForbidden},
		{"another guide", h.Token(h.CreateUser("val@example.com", "guide")), http.StatusForbidden},
		{"staff allowed to view payments only", h.Token(h.CreateUserWithPermissions("viewer@example.com", "view:payments")), http.StatusForbidden},
		{"the guide herself", h.Login("vera@example.com"), http.StatusOK},
		{"admin", h.Token(h.CreateUser("admin@example.com", "admin")), http.StatusOK},
		{"staff allowed to configure guide payments", h.Token(h.CreateUserWithPermissions("config@example.com", "configure:guide-payments")), http.StatusOK},
		{"staff allowed to manage payments", h.Token(h.CreateUserWithPermissions("treasurer@example.com", "manage:payments")), http.StatusOK},
	} {
		key := fmt.Sprintf("pk_test_%d", i)
		response := h.Do(http.MethodPut, fmt.Sprintf("/guides/%d/payment-config", vera.ID), map[string]any{
			"stripe_public_key": key,
			"stripe_secret_key": "sk_test_rewritten",
		}, c.token)
		if response.Code != c.code {
			t.Errorf("%s: expected %d, got %d: %s", c.name, c.code, response.Code, response.Body)
		}

		after := publicKeyOf(t, h, vera.ID)
		changed := after.StripePublicKey != nil && *after.StripePublicKey == key
		if want := c.code == http.StatusOK; changed != want {
			t.Errorf("%s: expected the key changed=%v, got %v", c.name, want, changed)
		}
	}
}

func TestTheGuideProfileUpdatesLeaveThePaymentConfigurationAlone(t *testing.T) {
	h := testharness.New(t)
	vera := h.CreatePayingGuide(h.CreateUser("vera@example.com", "guide"))
	attack := map[string]any{
		"bio":                   "Rewritten",
		"stripe_public_key":     "pk_attacker",
		"stripe_secret_key":     "sk_attacker",
		"stripe_webhook_secret": "whsec_attacker",
		"StripeAccountID":       "acct_attacker",
		"payment_enabled":       false,
		"user_id":               nil,
	}

	for _, c := range []struct {
		name  string
		path  string
		token string
	}{
		{"an admin through the guide route", fmt.Sprintf("/guides/%d", vera.ID), h.Token(h.CreateUser("admin@example.com", "admin"))},
		{"the guide through her profile route", "/guides/me", h.Login("vera@example.com")},
	} {
		if response := h.Do(http.MethodPut, c.path, attack, c.token); response.Code != http.StatusOK {
			t.Fatalf("%s: expected 200, got %d: %s", c.name, response.Code, response.Body)
		}

		got := publicKeyOf(t, h, vera.ID)
		if got.StripePublicKey == nil || *got.StripePublicKey != testharness.PaymentGuidePublicKey || !got.PaymentEnabled {
			t.Errorf("%s: expected the payment configuration untouched, got %+v", c.name, got)
		}
	}

	if response := h.Do(http.MethodGet, "/guides/me", nil, h.Login("vera@example.com")); response.Code != http.StatusOK {
		t.Errorf("expected Vera still linked to her guide profile, got %d: %s", response.Code, response.Body)
	}
}
