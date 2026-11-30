package reservation_test

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"feldrise.com/balade/database/dbmodel"
	"feldrise.com/balade/pkg/testharness"
	"gorm.io/gorm"
)

func recredit(h *testharness.Harness, reservationID uint, useID uint, amount int64, token string) *testharness.Response {
	return h.Do(http.MethodPost, fmt.Sprintf("/reservations/%d/gift-voucher-uses/%d/recredit", reservationID, useID), map[string]any{"amount": amount}, token)
}

// paidByVoucher is a confirmed reservation of 25,00 € paid entirely by a
// voucher of 50,00 € bought from the collector vera, with the token of its
// booker, the use, and the token of the guide of the ramble.
type paidByVoucher struct {
	reservation paidReservation
	booker      string
	use         giftVoucherUseView
	guide       string
	code        string
}

func reservationPaidByVoucher(t *testing.T, h *testharness.Harness) paidByVoucher {
	t.Helper()

	code := voucherWorth50(h)
	confirmed, token := confirmedForVouchers(t, h)
	used := expectUsed(t, useGiftVoucher(h, confirmed.ID, code, token))
	guide := h.CreateUser("guide@example.com", "guide")
	h.CreateGuide(guide, &dbmodel.Ramble{Model: gorm.Model{ID: confirmed.RambleID}})
	return paidByVoucher{used.paidReservation, token, used.GiftVoucherUses[0], h.Token(guide), code}
}

func expectRecredited(t *testing.T, response *testharness.Response) paidReservation {
	t.Helper()

	if response.Code != http.StatusOK {
		t.Fatalf("recrediting: expected 200, got %d: %s", response.Code, response.Body)
	}
	var got paidReservation
	response.JSON(t, &got)
	return got
}

func voucherExpiry(t *testing.T, h *testharness.Harness, code string) time.Time {
	t.Helper()

	var voucher struct {
		ExpiresAt time.Time `json:"expires_at"`
	}
	h.Do(http.MethodPost, "/gift-vouchers/lookup", map[string]any{"code": code}, "").JSON(t, &voucher)
	return voucher.ExpiresAt
}

func TestTheGuideOfTheRambleRecreditsAUseWithinItsNetWithoutExtendingTheVoucher(t *testing.T) {
	h := testharness.New(t)
	paid := reservationPaidByVoucher(t, h)
	expiry := voucherExpiry(t, h, paid.code)
	h.Clock.Advance(30 * 24 * time.Hour)

	got := expectRecredited(t, recredit(h, paid.reservation.ID, paid.use.ID, 1000, paid.guide))

	if use := got.GiftVoucherUses[0]; use.Amount != 2500 || use.RecreditedAmount != 1000 || use.NetAmount != 1500 {
		t.Errorf("expected 10,00 € of the use of 25,00 € recredited, got %+v", use)
	}
	if got.AmountDue != 1000 || got.AmountPaidByGiftVoucher != 1500 {
		t.Errorf("expected 10,00 € due again, 15,00 € paid by gift voucher, got %+v", got)
	}
	if balance := lookupBalance(t, h, paid.code); balance != 3500 {
		t.Errorf("expected 35,00 € on the voucher, got %d", balance)
	}
	if after := voucherExpiry(t, h, paid.code); !after.Equal(expiry) {
		t.Errorf("expected the expiry unchanged at %v, got %v", expiry, after)
	}

	expectRefusal(t, recredit(h, paid.reservation.ID, paid.use.ID, 1501, paid.guide), http.StatusConflict, "recredit_exceeds_net_amount")
	if response := recredit(h, paid.reservation.ID, paid.use.ID, 0, paid.guide); response.Code != http.StatusBadRequest {
		t.Errorf("expected a recredit of nothing refused, got %d: %s", response.Code, response.Body)
	}
	got = expectRecredited(t, recredit(h, paid.reservation.ID, paid.use.ID, 1500, paid.guide))
	if use := got.GiftVoucherUses[0]; use.NetAmount != 0 || got.AmountDue != 2500 {
		t.Errorf("expected the whole use recredited and 25,00 € due, got %+v", got)
	}
	if balance := lookupBalance(t, h, paid.code); balance != 5000 {
		t.Errorf("expected 50,00 € on the voucher, got %d", balance)
	}

	// The booker pays again what is due, by card or voucher.
	var later reservationWithPayment
	confirmReservation(h, paid.reservation.ID, paid.booker).JSON(t, &later)
	if later.Payment == nil || later.Payment.Payment.Amount != 2500 {
		t.Errorf("expected a payment of 25,00 € to make, got %+v", later.Payment)
	}
}

func TestAUseOfAnExpiredOrCancelledVoucherIsNotRecredited(t *testing.T) {
	for name, c := range map[string]struct {
		reason string
		end    func(h *testharness.Harness, code string)
	}{
		"expired": {"gift_voucher_expired", func(h *testharness.Harness, code string) {
			h.Clock.Advance(366 * 24 * time.Hour)
		}},
		"cancelled": {"gift_voucher_cancelled", func(h *testharness.Harness, code string) {
			h.CancelGiftVoucher(code)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			h := testharness.New(t)
			paid := reservationPaidByVoucher(t, h)
			c.end(h, paid.code)
			balance := lookupBalance(t, h, paid.code)

			expectRefusal(t, recredit(h, paid.reservation.ID, paid.use.ID, 1000, paid.guide), http.StatusConflict, c.reason)

			if after := lookupBalance(t, h, paid.code); after != balance {
				t.Errorf("expected the balance unchanged at %d, got %d", balance, after)
			}
			if got := getPaidReservation(t, h, paid.reservation.ID, paid.booker); got.GiftVoucherUses[0].NetAmount != 2500 || got.AmountDue != 0 {
				t.Errorf("expected the use still kept, got %+v", got)
			}
		})
	}
}

func getPaidReservation(t *testing.T, h *testharness.Harness, id uint, token string) paidReservation {
	t.Helper()

	response := h.Do(http.MethodGet, fmt.Sprintf("/reservations/%d", id), nil, token)
	if response.Code != http.StatusOK {
		t.Fatalf("GET /reservations/%d: expected 200, got %d: %s", id, response.Code, response.Body)
	}
	var got paidReservation
	response.JSON(t, &got)
	return got
}

func TestOnlyTheGuideOfTheRambleAndTheAdminsAllowedToManagePaymentsRecreditAUse(t *testing.T) {
	h := testharness.New(t)
	paid := reservationPaidByVoucher(t, h)
	otherGuide := h.CreateUser("other-guide@example.com", "guide")
	h.CreateGuide(otherGuide)

	for _, c := range []struct {
		name  string
		token string
		code  int
	}{
		{"anonymous visitor", "", http.StatusUnauthorized},
		{"booker", paid.booker, http.StatusForbidden},
		{"guide of another ramble", h.Token(otherGuide), http.StatusForbidden},
	} {
		if response := recredit(h, paid.reservation.ID, paid.use.ID, 1000, c.token); response.Code != c.code {
			t.Errorf("%s: expected %d, got %d: %s", c.name, c.code, response.Code, response.Body)
		}
	}
	if balance := lookupBalance(t, h, paid.code); balance != 2500 {
		t.Fatalf("expected nothing recredited, got a balance of %d", balance)
	}

	admin := h.Token(h.CreateUserWithPermissions("treasurer@example.com", "manage:payments"))
	expectRecredited(t, recredit(h, paid.reservation.ID, paid.use.ID, 1000, admin))

	// A use is recredited on its own reservation only.
	other := bookerOfAnotherConfirmedReservation(t, h)
	if response := recredit(h, other.id, paid.use.ID, 100, admin); response.Code != http.StatusNotFound {
		t.Errorf("expected the use not found on another reservation, got %d: %s", response.Code, response.Body)
	}
}

func TestNothingIsRecreditedAutomaticallyWhenTheReservationOrTheRambleIsCancelled(t *testing.T) {
	h := testharness.New(t)
	paid := reservationPaidByVoucher(t, h)

	if response := cancelReservation(h, paid.reservation.ID, paid.booker); response.Code != http.StatusOK {
		t.Fatalf("cancelling the reservation: expected 200, got %d: %s", response.Code, response.Body)
	}
	cancelRamble(t, h, paid.reservation.RambleID)

	if got := getPaidReservation(t, h, paid.reservation.ID, paid.booker); got.GiftVoucherUses[0].NetAmount != 2500 || got.GiftVoucherUses[0].RecreditedAmount != 0 {
		t.Errorf("expected the use kept, got %+v", got.GiftVoucherUses)
	}
	if balance := lookupBalance(t, h, paid.code); balance != 2500 {
		t.Errorf("expected nothing given back to the voucher, got a balance of %d", balance)
	}

	// The guide recredits it himself.
	got := expectRecredited(t, recredit(h, paid.reservation.ID, paid.use.ID, 2500, paid.guide))
	if got.GiftVoucherUses[0].NetAmount != 0 {
		t.Errorf("expected the use recredited, got %+v", got.GiftVoucherUses)
	}
}

func TestTheUsesOfACancelledVoucherStayDueAndItsCollectorSeesThem(t *testing.T) {
	h := testharness.New(t)
	collector := h.DesignateCollector("vera@example.com")
	code := h.BuyGiftVoucher(collector, 5000)
	confirmed, token := confirmedForVouchers(t, h)
	expectUsed(t, useGiftVoucher(h, confirmed.ID, code, token))

	h.CancelGiftVoucher(code)

	if got := getPaidReservation(t, h, confirmed.ID, token); got.AmountDue != 0 || got.AmountPaidByGiftVoucher != 2500 || got.GiftVoucherUses[0].NetAmount != 2500 {
		t.Errorf("expected the reservation still paid by the voucher, got %+v", got)
	}

	collectorToken := h.Token(&dbmodel.User{Model: gorm.Model{ID: *collector.UserID}})
	response := h.Do(http.MethodGet, "/gift-vouchers?status=cancelled", nil, collectorToken)
	if response.Code != http.StatusOK {
		t.Fatalf("listing the vouchers: expected 200, got %d: %s", response.Code, response.Body)
	}
	var vouchers []struct {
		Uses []struct {
			ReservationID uint   `json:"reservation_id"`
			RambleTitle   string `json:"ramble_title"`
			GuideID       uint   `json:"guide_id"`
			NetAmount     int64  `json:"net_amount"`
		} `json:"uses"`
	}
	response.JSON(t, &vouchers)
	if len(vouchers) != 1 || len(vouchers[0].Uses) != 1 {
		t.Fatalf("expected the cancelled voucher with its use, got %+v", vouchers)
	}
	if use := vouchers[0].Uses[0]; use.ReservationID != confirmed.ID || use.RambleTitle != "Balade des oiseaux" || use.GuideID != confirmed.Payment.Payment.GuideID || use.NetAmount != 2500 {
		t.Errorf("expected the use of 25,00 € on the ramble, owed to its paying guide, got %+v", use)
	}
}
