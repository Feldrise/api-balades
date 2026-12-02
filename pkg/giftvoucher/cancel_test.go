package giftvoucher_test

import (
	"fmt"
	"net/http"
	"testing"

	"feldrise.com/balade/pkg/testharness"
)

func itoa(id uint) string {
	return fmt.Sprint(id)
}

func cancelVoucher(h *testharness.Harness, id uint, reason string, token string) *testharness.Response {
	return h.Do(http.MethodPost, "/gift-vouchers/"+itoa(id)+"/cancel", map[string]any{"reason": reason}, token)
}

// voucherOf returns the voucher of the code as its collector sees it.
func voucherOf(t *testing.T, h *testharness.Harness, code string, token string) voucherView {
	t.Helper()

	vouchers := listVouchers(t, h, map[string][]string{"search": {code}}, token)
	if len(vouchers) != 1 {
		t.Fatalf("expected the voucher %s, got %v", code, codesOf(vouchers))
	}
	return vouchers[0]
}

func TestTheCollectorCancelsAVoucherWithAReasonAndItsBalanceGoesTo0(t *testing.T) {
	h := testharness.New(t)
	vera := h.DesignateCollector("vera@example.com")
	token := collectorToken(h, vera)
	code := h.BuyGiftVoucher(vera, 5000)
	voucher := voucherOf(t, h, code, token)

	if response := cancelVoucher(h, voucher.ID, " ", token); response.Code != http.StatusBadRequest {
		t.Fatalf("without reason: expected 400, got %d: %s", response.Code, response.Body)
	}
	response := cancelVoucher(h, voucher.ID, "Bon émis par erreur", token)
	if response.Code != http.StatusOK {
		t.Fatalf("cancelling: expected 200, got %d: %s", response.Code, response.Body)
	}
	var cancelled voucherView
	response.JSON(t, &cancelled)
	if cancelled.Status != "cancelled" || cancelled.Balance != 0 || cancelled.CancellationReason == nil || *cancelled.CancellationReason != "Bon émis par erreur" {
		t.Errorf("expected the voucher cancelled with its reason and no balance, got %+v", cancelled)
	}
	if balance := lookedUp(t, h, code); balance.Status != "cancelled" || balance.Balance != 0 {
		t.Errorf("expected its bearer to see it cancelled, got %+v", balance)
	}

	expectReason(t, cancelVoucher(h, voucher.ID, "Encore", token), http.StatusConflict, "gift_voucher_cancelled")
	if got := voucherOf(t, h, code, token); *got.CancellationReason != "Bon émis par erreur" {
		t.Errorf("expected the first reason kept, got %q", *got.CancellationReason)
	}
}

func TestOnlyItsCollectorAndTheAdminsAllowedToManagePaymentsCancelAVoucher(t *testing.T) {
	h := testharness.New(t)
	vera := h.DesignateCollector("vera@example.com")
	code := h.BuyGiftVoucher(vera, 5000)
	voucher := voucherOf(t, h, code, collectorToken(h, vera))

	guide := h.CreateUser("guide@example.com", "guide")
	h.CreateGuide(guide)
	for name, token := range map[string]string{"anonymous": "", "buyer": h.Token(h.CreateUser("buyer@example.com", "user")), "other guide": h.Token(guide)} {
		if response := cancelVoucher(h, voucher.ID, "Fraude", token); response.Code != http.StatusUnauthorized && response.Code != http.StatusForbidden {
			t.Errorf("%s: expected 401 or 403, got %d: %s", name, response.Code, response.Body)
		}
	}
	if balance := lookedUp(t, h, code); balance.Status != "active" {
		t.Fatalf("expected the voucher still active, got %+v", balance)
	}

	admin := h.Token(h.CreateUserWithPermissions("treasurer@example.com", "manage:payments"))
	if response := cancelVoucher(h, voucher.ID, "Fraude", admin); response.Code != http.StatusOK {
		t.Errorf("admin: expected 200, got %d: %s", response.Code, response.Body)
	}
}
