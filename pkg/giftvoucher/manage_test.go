package giftvoucher_test

import (
	"net/http"
	"net/url"
	"slices"
	"testing"
	"time"

	"feldrise.com/balade/pkg/testharness"
)

func listVouchers(t *testing.T, h *testharness.Harness, query url.Values, token string) []voucherView {
	t.Helper()

	response := h.Do(http.MethodGet, "/gift-vouchers?"+query.Encode(), nil, token)
	if response.Code != http.StatusOK {
		t.Fatalf("listing the vouchers: expected 200, got %d: %s", response.Code, response.Body)
	}
	var vouchers []voucherView
	response.JSON(t, &vouchers)
	return vouchers
}

func codesOf(vouchers []voucherView) []string {
	codes := []string{}
	for _, voucher := range vouchers {
		codes = append(codes, voucher.Code)
	}
	return codes
}

func TestTheCollectorListsTheVouchersBySearchStatusAndKind(t *testing.T) {
	h := testharness.New(t)
	vera := h.DesignateCollector("vera@example.com")
	token := collectorToken(h, vera)
	bought := h.BuyGiftVoucher(vera, 5000) // by buyer@example.com
	h.Clock.Advance(24 * time.Hour)
	offered := h.OfferGiftVoucher(vera, 2000) // to winner@example.com
	h.Clock.Advance(24 * time.Hour)
	cancelled := h.OfferGiftVoucher(vera, 1000)
	h.CancelGiftVoucher(cancelled)

	all := listVouchers(t, h, nil, token)
	if !slices.Equal(codesOf(all), []string{cancelled, offered, bought}) {
		t.Fatalf("expected every voucher, newest first, got %v", codesOf(all))
	}
	if voucher := all[2]; voucher.Kind != "purchased" || voucher.BuyerEmail == nil || *voucher.BuyerEmail != "buyer@example.com" || voucher.InitialAmount != 5000 || voucher.Balance != 5000 || voucher.Status != "active" {
		t.Errorf("expected the bought voucher with its buyer, amounts and status, got %+v", voucher)
	}
	if voucher := all[0]; voucher.Status != "cancelled" || voucher.Balance != 0 || voucher.CancellationReason == nil {
		t.Errorf("expected the cancelled voucher without balance and with its reason, got %+v", voucher)
	}

	for name, c := range map[string]struct {
		query url.Values
		codes []string
	}{
		"code typed loosely":   {url.Values{"search": {" " + bought[5:12] + " "}}, []string{bought}},
		"email of the buyer":   {url.Values{"search": {"BUYER@"}}, []string{bought}},
		"email of a recipient": {url.Values{"search": {"winner"}}, []string{cancelled, offered}},
		"status":               {url.Values{"status": {"cancelled"}}, []string{cancelled}},
		"kind":                 {url.Values{"kind": {"offered"}}, []string{cancelled, offered}},
		"kind and status":      {url.Values{"kind": {"offered"}, "status": {"active"}}, []string{offered}},
	} {
		if got := codesOf(listVouchers(t, h, c.query, token)); !slices.Equal(got, c.codes) {
			t.Errorf("%s: expected %v, got %v", name, c.codes, got)
		}
	}

	// A year later, the uncancelled vouchers are expired, their balance kept.
	h.Clock.Advance(366 * 24 * time.Hour)
	expired := listVouchers(t, h, url.Values{"status": {"expired"}}, token)
	if !slices.Equal(codesOf(expired), []string{offered, bought}) || expired[1].Balance != 5000 {
		t.Errorf("expected the uncancelled vouchers expired with their balance, got %+v", expired)
	}
	if active := listVouchers(t, h, url.Values{"status": {"active"}}, token); len(active) != 0 {
		t.Errorf("expected no voucher active, got %v", codesOf(active))
	}
}

func access(t *testing.T, h *testharness.Harness, token string) (manage bool, offer bool) {
	t.Helper()

	response := h.Do(http.MethodGet, "/gift-vouchers/access", nil, token)
	if response.Code != http.StatusOK {
		t.Fatalf("access: expected 200, got %d: %s", response.Code, response.Body)
	}
	var body struct {
		Manage bool `json:"manage"`
		Offer  bool `json:"offer"`
	}
	response.JSON(t, &body)
	return body.Manage, body.Offer
}

func TestAFormerCollectorStillSeesAndCancelsTheVouchersHeCollectedOnly(t *testing.T) {
	h := testharness.New(t)
	vera := h.DesignateCollector("vera@example.com")
	veraToken := collectorToken(h, vera)
	sold := h.BuyGiftVoucher(vera, 5000)
	val := h.DesignateCollector("val@example.com")
	valToken := collectorToken(h, val)
	soldByVal := h.BuyGiftVoucher(val, 3000)

	if manage, offer := access(t, h, veraToken); !manage || offer {
		t.Errorf("expected Vera to manage her vouchers without offering any, got manage %v offer %v", manage, offer)
	}
	if manage, offer := access(t, h, valToken); !manage || !offer {
		t.Errorf("expected Val to manage and offer vouchers, got manage %v offer %v", manage, offer)
	}
	if got := codesOf(listVouchers(t, h, nil, veraToken)); !slices.Equal(got, []string{sold}) {
		t.Errorf("expected Vera to see the voucher she sold only, got %v", got)
	}
	if got := codesOf(listVouchers(t, h, nil, valToken)); !slices.Equal(got, []string{soldByVal}) {
		t.Errorf("expected Val to see the voucher he sold only, got %v", got)
	}
	admin := h.Token(h.CreateUserWithPermissions("treasurer@example.com", "manage:payments"))
	if got := listVouchers(t, h, nil, admin); len(got) != 2 {
		t.Errorf("expected the admin to see every voucher, got %v", codesOf(got))
	}

	valsVoucher := listVouchers(t, h, nil, valToken)[0]
	if response := h.Do(http.MethodGet, "/gift-vouchers/"+itoa(valsVoucher.ID), nil, veraToken); response.Code != http.StatusNotFound {
		t.Errorf("expected Vera not to see the voucher of Val, got %d: %s", response.Code, response.Body)
	}
	if response := cancelVoucher(h, valsVoucher.ID, "Fraude", veraToken); response.Code != http.StatusNotFound {
		t.Errorf("expected Vera not to cancel the voucher of Val, got %d: %s", response.Code, response.Body)
	}
}

func TestAGuideWhoNeverCollectedSeesNoVoucher(t *testing.T) {
	h := testharness.New(t)
	h.BuyGiftVoucher(h.DesignateCollector("vera@example.com"), 5000)
	guide := h.CreateUser("guide@example.com", "guide")
	h.CreateGuide(guide)
	token := h.Token(guide)

	if manage, offer := access(t, h, token); manage || offer {
		t.Errorf("expected no access, got manage %v offer %v", manage, offer)
	}
	if response := h.Do(http.MethodGet, "/gift-vouchers", nil, token); response.Code != http.StatusForbidden {
		t.Errorf("expected 403, got %d: %s", response.Code, response.Body)
	}
	if response := h.Do(http.MethodGet, "/gift-vouchers", nil, ""); response.Code != http.StatusUnauthorized {
		t.Errorf("anonymous: expected 401, got %d: %s", response.Code, response.Body)
	}
}
