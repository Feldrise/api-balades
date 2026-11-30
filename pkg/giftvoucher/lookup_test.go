package giftvoucher_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"feldrise.com/balade/pkg/testharness"
)

type voucherBody struct {
	Code          string    `json:"code"`
	InitialAmount int64     `json:"initial_amount"`
	Balance       int64     `json:"balance"`
	ExpiresAt     time.Time `json:"expires_at"`
	Status        string    `json:"status"`
}

func lookup(h *testharness.Harness, code string) *testharness.Response {
	return h.Do(http.MethodPost, "/gift-vouchers/lookup", map[string]any{"code": code}, "")
}

// lastCode is the code of the last voucher emailed.
func lastCode(t *testing.T, h *testharness.Harness) string {
	t.Helper()

	sent := h.Emails.SentWithTemplate("gift_voucher")
	if len(sent) == 0 {
		t.Fatalf("no voucher emailed")
	}
	code := codePattern.FindString(sent[len(sent)-1].Body)
	if code == "" {
		t.Fatalf("no code in the email of the voucher")
	}
	return code
}

func TestAnyoneLooksUpTheBalanceAndExpiryOfAVoucherFromItsCode(t *testing.T) {
	h := testharness.New(t)
	collector := designateCollector(t, h, "vera@example.com")
	buy(t, h, collector, purchasePayload{BuyerName: "Alice", BuyerEmail: "alice@example.com", Amount: 5000, Message: "Bon anniversaire"})
	code := lastCode(t, h)
	issuedAt := h.Clock.Now()

	response := lookup(h, code)
	if response.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", response.Code, response.Body)
	}
	var got voucherBody
	response.JSON(t, &got)
	if got.Code != code || got.InitialAmount != 5000 || got.Balance != 5000 || got.Status != "active" {
		t.Errorf("expected an active voucher of 50,00 € left of 50,00 €, got %+v", got)
	}
	if !got.ExpiresAt.Equal(issuedAt.AddDate(1, 0, 0)) {
		t.Errorf("expected it to expire 12 months after its issue, on %v, got %v", issuedAt.AddDate(1, 0, 0), got.ExpiresAt)
	}
	for _, private := range []string{"Alice", "alice@example.com", "Bon anniversaire"} {
		if strings.Contains(string(response.Body), private) {
			t.Errorf("expected nothing about the buyer nor the message, got %s", response.Body)
		}
	}
}

func TestTheCodeIsFoundWhateverItsCaseSpacesAndDashes(t *testing.T) {
	h := testharness.New(t)
	collector := designateCollector(t, h, "vera@example.com")
	buy(t, h, collector, aliceBuys(5000))
	code := lastCode(t, h)
	bare := strings.ReplaceAll(code, "-", "")

	for _, typed := range []string{
		strings.ToLower(code),
		bare,
		" " + strings.ReplaceAll(code, "-", " ") + " ",
		bare[:3] + "-" + strings.ToLower(bare[3:9]) + " " + bare[9:],
	} {
		if response := lookup(h, typed); response.Code != http.StatusOK {
			t.Errorf("%q: expected 200, got %d: %s", typed, response.Code, response.Body)
		}
	}
}

func TestAVoucherExpires12MonthsAfterItsIssue(t *testing.T) {
	h := testharness.New(t)
	collector := designateCollector(t, h, "vera@example.com")
	buy(t, h, collector, aliceBuys(5000))
	code := lastCode(t, h)
	issuedAt := h.Clock.Now()

	for _, c := range []struct {
		at     time.Time
		status string
	}{
		{issuedAt.AddDate(1, 0, 0).Add(-time.Minute), "active"},
		{issuedAt.AddDate(1, 0, 0), "expired"},
	} {
		h.Clock.Set(c.at)
		var got voucherBody
		lookup(h, code).JSON(t, &got)
		if got.Status != c.status || got.Balance != 5000 {
			t.Errorf("at %v: expected %s with its balance, got %+v", c.at, c.status, got)
		}
	}
}

func TestAnUnknownCodeIsRefused(t *testing.T) {
	h := testharness.New(t)

	expectReason(t, lookup(h, "ABCD-EFGH-JKMN-PQRS"), http.StatusNotFound, "gift_voucher_unknown")
}

func TestTheCodeOfAVoucherBoughtThroughTheHarnessIsTheOneEmailed(t *testing.T) {
	h := testharness.New(t)
	collector := h.DesignateCollector("vera@example.com")

	code := h.BuyGiftVoucher(collector, 2000)

	if code != lastCode(t, h) {
		t.Errorf("expected the code emailed, got %s", code)
	}
	var got voucherBody
	lookup(h, code).JSON(t, &got)
	if got.Balance != 2000 {
		t.Errorf("expected a voucher of 20,00 €, got %+v", got)
	}
}
