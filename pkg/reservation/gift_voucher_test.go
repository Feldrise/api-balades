package reservation_test

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"feldrise.com/balade/database/dbmodel"
	"feldrise.com/balade/pkg/testharness"
	stripego "github.com/stripe/stripe-go/v83"
	"gorm.io/gorm"
)

type giftVoucherUseView struct {
	ID               uint   `json:"id"`
	Code             string `json:"code"`
	Kind             string `json:"kind"`
	Amount           int64  `json:"amount"`
	RecreditedAmount int64  `json:"recredited_amount"`
	NetAmount        int64  `json:"net_amount"`
}

type paidReservation struct {
	reservationWithPayment
	AmountPaid                 int64                `json:"amount_paid"`
	AmountDue                  int64                `json:"amount_due"`
	HasSuccessfulPayment       bool                 `json:"has_successful_payment"`
	AmountPaidByCard           int64                `json:"amount_paid_by_card"`
	AmountPaidByGiftVoucher    int64                `json:"amount_paid_by_gift_voucher"`
	AmountPaidByOfferedVoucher int64                `json:"amount_paid_by_offered_voucher"`
	GiftVoucherUses            []giftVoucherUseView `json:"gift_voucher_uses"`
}

type giftVoucherUsed struct {
	paidReservation
	Use struct {
		Code           string `json:"code"`
		Amount         int64  `json:"amount"`
		VoucherBalance int64  `json:"voucher_balance"`
	} `json:"gift_voucher_use"`
}

func useGiftVoucher(h *testharness.Harness, reservationID uint, code string, token string) *testharness.Response {
	return h.Do(http.MethodPost, fmt.Sprintf("/reservations/%d/gift-vouchers", reservationID), map[string]any{"code": code}, token)
}

// confirmedForVouchers is a confirmed reservation of 2 adults (25,00 €) on a
// ramble with online payment, with the payment of 25,00 € it was given, and the
// token of its booker alice. Vouchers are sold by the collector vera.
func confirmedForVouchers(t *testing.T, h *testharness.Harness) (confirmed reservationWithPayment, token string) {
	t.Helper()

	ramble := h.CreateRamble(payingFamilyRamble())
	created := reserve(t, h, reservationPayload{RambleID: ramble.ID, ContactEmail: "alice@example.com", Participants: people(2, "Adulte")})
	token = h.Login("alice@example.com")
	openConfirmation(h, ramble)
	confirmReservation(h, created.ID, token).JSON(t, &confirmed)
	if confirmed.Payment == nil || confirmed.Payment.Payment.Amount != 2500 {
		t.Fatalf("expected a payment of 25,00 € to make, got %+v", confirmed.Payment)
	}
	return confirmed, token
}

func expectUsed(t *testing.T, response *testharness.Response) giftVoucherUsed {
	t.Helper()

	if response.Code != http.StatusOK {
		t.Fatalf("using the voucher: expected 200, got %d: %s", response.Code, response.Body)
	}
	var used giftVoucherUsed
	response.JSON(t, &used)
	return used
}

func TestAVoucherCoveringTheAmountDuePaysTheReservationWithoutStripe(t *testing.T) {
	h := testharness.New(t)
	collector := h.DesignateCollector("vera@example.com")
	code := h.BuyGiftVoucher(collector, 5000)
	confirmed, token := confirmedForVouchers(t, h)
	intentsBefore := len(h.Stripe.PaymentIntents())
	cardIntent := h.Stripe.PaymentIntents()[intentsBefore-1].ID

	used := expectUsed(t, useGiftVoucher(h, confirmed.ID, code, token))

	if used.Payment != nil || used.AmountDue != 0 || used.AmountPaid != 2500 || !used.HasSuccessfulPayment {
		t.Errorf("expected the reservation paid, nothing left to pay by card, got %+v", used.paidReservation)
	}
	if used.Use.Amount != 2500 || used.Use.VoucherBalance != 2500 {
		t.Errorf("expected 25,00 € taken from the voucher, 25,00 € left on it, got %+v", used.Use)
	}
	if intents := h.Stripe.PaymentIntents(); len(intents) != intentsBefore {
		t.Errorf("expected no other Stripe payment, got %+v", intents[intentsBefore:])
	}
	if cancelled := h.Stripe.CancelledPaymentIntents(); len(cancelled) != 1 || cancelled[0] != cardIntent {
		t.Errorf("expected the payment of 25,00 € by card cancelled on Stripe, got %v", cancelled)
	}

	var got paidReservation
	h.Do(http.MethodGet, fmt.Sprintf("/reservations/%d", confirmed.ID), nil, token).JSON(t, &got)
	if len(got.GiftVoucherUses) != 1 {
		t.Fatalf("expected the use in the detail of the reservation, got %+v", got.GiftVoucherUses)
	}
	if use := got.GiftVoucherUses[0]; use.Code != "****-****-****-"+code[len(code)-4:] || use.Kind != "purchased" || use.Amount != 2500 || use.NetAmount != 2500 {
		t.Errorf("expected a use of 25,00 € of a purchased voucher, its code masked but its last 4 characters, got %+v", use)
	}
	if got.AmountPaidByGiftVoucher != 2500 || got.AmountPaidByCard != 0 || got.AmountDue != 0 {
		t.Errorf("expected 25,00 € paid by gift voucher, nothing by card nor left, got %+v", got)
	}
	if balance := lookupBalance(t, h, code); balance != 2500 {
		t.Errorf("expected 25,00 € left on the voucher, got %d", balance)
	}
}

func lookupBalance(t *testing.T, h *testharness.Harness, code string) int64 {
	t.Helper()

	response := h.Do(http.MethodPost, "/gift-vouchers/lookup", map[string]any{"code": code}, "")
	if response.Code != http.StatusOK {
		t.Fatalf("looking up the voucher: expected 200, got %d: %s", response.Code, response.Body)
	}
	var voucher struct {
		Balance int64 `json:"balance"`
	}
	response.JSON(t, &voucher)
	return voucher.Balance
}

func TestTheRestNotCoveredByVouchersIsPaidByCardAndTheirUsesStayIfThePaymentIsAbandoned(t *testing.T) {
	h := testharness.New(t)
	collector := h.DesignateCollector("vera@example.com")
	first := h.BuyGiftVoucher(collector, 1000)
	second := h.BuyGiftVoucher(collector, 1000)
	confirmed, token := confirmedForVouchers(t, h)

	used := expectUsed(t, useGiftVoucher(h, confirmed.ID, first, token))
	if used.Use.Amount != 1000 || used.Use.VoucherBalance != 0 || used.AmountDue != 1500 {
		t.Errorf("expected 10,00 € taken from the voucher, 15,00 € left to pay, got %+v", used.Use)
	}
	if used.Payment == nil || used.Payment.Payment.Amount != 1500 || used.Payment.Payment.ID == confirmed.Payment.Payment.ID {
		t.Fatalf("expected a new payment of 15,00 € by card, got %+v", used.Payment)
	}

	used = expectUsed(t, useGiftVoucher(h, confirmed.ID, second, token))
	if used.Payment == nil || used.Payment.Payment.Amount != 500 || used.AmountDue != 500 {
		t.Fatalf("expected the vouchers added up and 5,00 € left by card, got %+v", used.Payment)
	}
	if cancelled := h.Stripe.CancelledPaymentIntents(); len(cancelled) != 2 {
		t.Errorf("expected the payments of 25,00 € and 15,00 € cancelled on Stripe, got %v", cancelled)
	}

	// The booker leaves the payment of the rest, then comes back to it.
	var later paidReservation
	confirmReservation(h, confirmed.ID, token).JSON(t, &later)
	if later.Payment == nil || later.Payment.Payment.ID != used.Payment.Payment.ID || later.AmountDue != 500 {
		t.Errorf("expected the payment of 5,00 € given back, got %+v", later.Payment)
	}
	if len(later.GiftVoucherUses) != 2 || later.AmountPaidByGiftVoucher != 2000 {
		t.Errorf("expected both uses kept, got %+v", later.GiftVoucherUses)
	}
}

func expectRefusal(t *testing.T, response *testharness.Response, code int, reason string) {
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

// voucherWorth50 is a voucher of 50,00 € bought from the collector vera.
func voucherWorth50(h *testharness.Harness) string {
	return h.BuyGiftVoucher(h.DesignateCollector("vera@example.com"), 5000)
}

func TestAVoucherIsRefusedWithTheReasonAndNothingIsTakenFromIt(t *testing.T) {
	for _, c := range []struct {
		name   string
		code   int
		reason string
		// prepare returns the reservation, its booker's token and the code to use.
		prepare func(t *testing.T, h *testharness.Harness) (uint, string, string)
	}{
		{"unknown code", http.StatusNotFound, "gift_voucher_unknown", func(t *testing.T, h *testharness.Harness) (uint, string, string) {
			voucherWorth50(h)
			confirmed, token := confirmedForVouchers(t, h)
			return confirmed.ID, token, "ABCD-EFGH-JKMN-PQRS"
		}},
		{"expired voucher", http.StatusConflict, "gift_voucher_expired", func(t *testing.T, h *testharness.Harness) (uint, string, string) {
			code := voucherWorth50(h)
			h.Clock.Advance(366 * 24 * time.Hour)
			confirmed, token := confirmedForVouchers(t, h)
			return confirmed.ID, token, code
		}},
		{"exhausted voucher", http.StatusConflict, "gift_voucher_exhausted", func(t *testing.T, h *testharness.Harness) (uint, string, string) {
			code := h.BuyGiftVoucher(h.DesignateCollector("vera@example.com"), 1000)
			confirmed, token := confirmedForVouchers(t, h)
			expectUsed(t, useGiftVoucher(h, confirmed.ID, code, token))
			bob := bookerOfAnotherConfirmedReservation(t, h)
			return bob.id, bob.token, code
		}},
		{"cancelled voucher", http.StatusConflict, "gift_voucher_cancelled", func(t *testing.T, h *testharness.Harness) (uint, string, string) {
			code := voucherWorth50(h)
			h.CancelGiftVoucher(code)
			confirmed, token := confirmedForVouchers(t, h)
			return confirmed.ID, token, code
		}},
		{"ramble without online payment", http.StatusConflict, "online_payment_disabled", func(t *testing.T, h *testharness.Harness) (uint, string, string) {
			code := voucherWorth50(h)
			ramble := h.CreateRamble(familyRamble())
			created := reserve(t, h, reservationPayload{RambleID: ramble.ID, ContactEmail: "alice@example.com", Participants: people(2, "Adulte")})
			token := h.Login("alice@example.com")
			openConfirmation(h, ramble)
			confirmReservation(h, created.ID, token)
			return created.ID, token, code
		}},
		{"reservation not confirmed yet", http.StatusConflict, "reservation_not_confirmed", func(t *testing.T, h *testharness.Harness) (uint, string, string) {
			code := voucherWorth50(h)
			ramble := h.CreateRamble(payingFamilyRamble())
			created := reserve(t, h, reservationPayload{RambleID: ramble.ID, ContactEmail: "alice@example.com", Participants: people(2, "Adulte")})
			return created.ID, h.Login("alice@example.com"), code
		}},
		{"nothing left to pay", http.StatusConflict, "nothing_to_pay", func(t *testing.T, h *testharness.Harness) (uint, string, string) {
			code := voucherWorth50(h)
			confirmed, token := confirmedForVouchers(t, h)
			expectUsed(t, useGiftVoucher(h, confirmed.ID, code, token))
			return confirmed.ID, token, code
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := testharness.New(t)
			id, token, code := c.prepare(t, h)
			before := getReservation(t, h, id, token)
			known := c.reason != "gift_voucher_unknown"
			var balance int64
			if known {
				balance = lookupBalance(t, h, code)
			}

			expectRefusal(t, previewGiftVoucher(h, id, code, token), c.code, c.reason)
			expectRefusal(t, useGiftVoucher(h, id, code, token), c.code, c.reason)

			if known && lookupBalance(t, h, code) != balance {
				t.Errorf("expected nothing taken from the voucher, its balance went from %d to %d", balance, lookupBalance(t, h, code))
			}
			if after := getReservation(t, h, id, token); !slices.Equal(after.Payments, before.Payments) {
				t.Errorf("expected the payments of the reservation unchanged, got %+v then %+v", before.Payments, after.Payments)
			}
		})
	}
}

func previewGiftVoucher(h *testharness.Harness, reservationID uint, code string, token string) *testharness.Response {
	return h.Do(http.MethodPost, fmt.Sprintf("/reservations/%d/gift-vouchers/preview", reservationID), map[string]any{"code": code}, token)
}

type booker struct {
	id    uint
	token string
}

// bookerOfAnotherConfirmedReservation is bob, booker of a confirmed reservation
// of 25,00 € on another ramble with online payment.
func bookerOfAnotherConfirmedReservation(t *testing.T, h *testharness.Harness) booker {
	t.Helper()

	ramble := h.CreateRamble(payingFamilyRamble())
	created := reserve(t, h, reservationPayload{RambleID: ramble.ID, ContactEmail: "bob@example.com", Participants: people(2, "Adulte")})
	token := h.Login("bob@example.com")
	openConfirmation(h, ramble)
	if response := confirmReservation(h, created.ID, token); response.Code != http.StatusOK {
		t.Fatalf("confirming bob's reservation: expected 200, got %d: %s", response.Code, response.Body)
	}
	return booker{created.ID, token}
}

func TestThePreviewTellsWhatAVoucherWouldPayWithoutTakingAnything(t *testing.T) {
	h := testharness.New(t)
	code := h.BuyGiftVoucher(h.DesignateCollector("vera@example.com"), 1000)
	confirmed, token := confirmedForVouchers(t, h)

	response := previewGiftVoucher(h, confirmed.ID, " "+strings.ToLower(code)+" ", token)

	if response.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", response.Code, response.Body)
	}
	var preview struct {
		Code           string `json:"code"`
		Amount         int64  `json:"amount"`
		VoucherBalance int64  `json:"voucher_balance"`
		AmountDue      int64  `json:"amount_due"`
	}
	response.JSON(t, &preview)
	if preview.Code != code || preview.Amount != 1000 || preview.VoucherBalance != 0 || preview.AmountDue != 1500 {
		t.Errorf("expected 10,00 € taken, nothing left on the voucher and 15,00 € left to pay, got %+v", preview)
	}
	if balance := lookupBalance(t, h, code); balance != 1000 {
		t.Errorf("expected nothing taken from the voucher, got a balance of %d", balance)
	}
	if got := getReservation(t, h, confirmed.ID, token); len(got.Payments) != 1 || got.Payments[0].Status != "pending" {
		t.Errorf("expected the payment by card untouched, got %+v", got.Payments)
	}
}

func TestOnlyTheBookerUsesAVoucherOnTheReservationWhoeverBoughtIt(t *testing.T) {
	h := testharness.New(t)
	code := voucherWorth50(h)
	confirmed, token := confirmedForVouchers(t, h)
	ramble := getReservation(t, h, confirmed.ID, token).RambleID
	guide := h.CreateUser("guide@example.com", "guide")
	h.CreateGuide(guide, &dbmodel.Ramble{Model: gorm.Model{ID: ramble}})

	for _, c := range []struct {
		name  string
		token string
		code  int
	}{
		{"anonymous visitor", "", http.StatusUnauthorized},
		{"another user", h.Token(h.CreateUser("bob@example.com", "user")), http.StatusForbidden},
		{"guide of the ramble", h.Token(guide), http.StatusForbidden},
		{"admin", h.Token(h.CreateUser("admin@example.com", "admin")), http.StatusForbidden},
	} {
		if response := previewGiftVoucher(h, confirmed.ID, code, c.token); response.Code != c.code {
			t.Errorf("%s previewing: expected %d, got %d: %s", c.name, c.code, response.Code, response.Body)
		}
		if response := useGiftVoucher(h, confirmed.ID, code, c.token); response.Code != c.code {
			t.Errorf("%s using: expected %d, got %d: %s", c.name, c.code, response.Code, response.Body)
		}
	}
	if balance := lookupBalance(t, h, code); balance != 5000 {
		t.Fatalf("expected nothing taken by others, got a balance of %d", balance)
	}

	// The voucher was bought by buyer@example.com: it is to the bearer.
	expectUsed(t, useGiftVoucher(h, confirmed.ID, code, token))
}

func TestSimultaneousUsesOfAVoucherNeverTakeMoreThanItsBalance(t *testing.T) {
	h := testharness.New(t)
	code := h.BuyGiftVoucher(h.DesignateCollector("vera@example.com"), 3000)
	alice, aliceToken := confirmedForVouchers(t, h)
	bob := bookerOfAnotherConfirmedReservation(t, h)
	// Each use cancels the payment by card of its reservation first, slowly.
	h.Stripe.SetCancellationDelay(200 * time.Millisecond)

	uses := []struct {
		reservation uint
		token       string
		used        giftVoucherUsed
	}{{reservation: alice.ID, token: aliceToken}, {reservation: bob.id, token: bob.token}}
	var wg sync.WaitGroup
	for i := range uses {
		wg.Add(1)
		go func() {
			defer wg.Done()
			response := useGiftVoucher(h, uses[i].reservation, code, uses[i].token)
			if response.Code != http.StatusOK {
				t.Errorf("use %d: expected 200, got %d: %s", i, response.Code, response.Body)
				return
			}
			response.JSON(t, &uses[i].used)
		}()
	}
	wg.Wait()

	taken := []int64{uses[0].used.Use.Amount, uses[1].used.Use.Amount}
	slices.Sort(taken)
	if !slices.Equal(taken, []int64{500, 2500}) {
		t.Errorf("expected 25,00 € taken by the first use and the 5,00 € left by the second, got %v", taken)
	}
	if balance := lookupBalance(t, h, code); balance != 0 {
		t.Errorf("expected the voucher exhausted, got a balance of %d", balance)
	}
}

func TestAVoucherIsRefusedOnAReservationForAnHourAfter10UnknownCodesForIt(t *testing.T) {
	h := testharness.New(t)
	code := voucherWorth50(h)
	confirmed, token := confirmedForVouchers(t, h)
	path := fmt.Sprintf("/reservations/%d/gift-vouchers", confirmed.ID)

	// Guessed from many addresses, through both the preview and the use.
	for i := range 10 {
		client := testharness.Client{RemoteAddr: fmt.Sprintf("203.0.113.%d:4242", i+1)}
		route := path
		if i%2 == 0 {
			route += "/preview"
		}
		if response := h.DoFrom(client, http.MethodPost, route, map[string]any{"code": fmt.Sprintf("WRNG-CODE-%04d", i)}, token); response.Code != http.StatusNotFound {
			t.Fatalf("unknown code %d: expected 404, got %d: %s", i, response.Code, response.Body)
		}
	}

	expectRefusal(t, useGiftVoucher(h, confirmed.ID, code, token), http.StatusTooManyRequests, "too_many_attempts")
	expectRefusal(t, previewGiftVoucher(h, confirmed.ID, code, token), http.StatusTooManyRequests, "too_many_attempts")

	h.Clock.Advance(time.Hour)
	expectUsed(t, useGiftVoucher(h, confirmed.ID, code, token))
}

func TestUnknownCodesTriedOnReservationsCountAgainstTheAddressAsLookupsDo(t *testing.T) {
	h := testharness.New(t)
	code := voucherWorth50(h)
	confirmed, token := confirmedForVouchers(t, h)
	bob := bookerOfAnotherConfirmedReservation(t, h)
	guesser := testharness.Client{RemoteAddr: "203.0.113.7:4242"}

	for i := range 5 {
		for _, reservation := range []booker{{confirmed.ID, token}, bob} {
			path := fmt.Sprintf("/reservations/%d/gift-vouchers", reservation.id)
			h.DoFrom(guesser, http.MethodPost, path, map[string]any{"code": fmt.Sprintf("WRNG-CODE-%04d", i)}, reservation.token)
		}
	}

	expectRefusal(t, h.DoFrom(guesser, http.MethodPost, "/gift-vouchers/lookup", map[string]any{"code": code}, ""), http.StatusTooManyRequests, "too_many_attempts")
	path := fmt.Sprintf("/reservations/%d/gift-vouchers", confirmed.ID)
	expectRefusal(t, h.DoFrom(guesser, http.MethodPost, path, map[string]any{"code": code}, token), http.StatusTooManyRequests, "too_many_attempts")
}

func TestTheGuideOfTheRambleSeesThePartsPaidByGiftVoucherOfferedVoucherAndCard(t *testing.T) {
	h := testharness.New(t)
	collector := h.DesignateCollector("vera@example.com")
	purchased := h.BuyGiftVoucher(collector, 1000)
	offered := h.OfferGiftVoucher(collector, 1000)
	confirmed, token := confirmedForVouchers(t, h)
	expectUsed(t, useGiftVoucher(h, confirmed.ID, purchased, token))
	used := expectUsed(t, useGiftVoucher(h, confirmed.ID, offered, token))
	intents := h.Stripe.PaymentIntents()
	if response := h.SendStripeWebhook(used.Payment.Payment.GuideID, "payment_intent.succeeded", intents[len(intents)-1].ID); response.Code != http.StatusOK {
		t.Fatalf("paying the rest by card: expected 200, got %d: %s", response.Code, response.Body)
	}
	guide := h.CreateUser("guide@example.com", "guide")
	h.CreateGuide(guide, &dbmodel.Ramble{Model: gorm.Model{ID: confirmed.RambleID}})

	var got paidReservation
	response := h.Do(http.MethodGet, fmt.Sprintf("/reservations/%d", confirmed.ID), nil, h.Token(guide))
	if response.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", response.Code, response.Body)
	}
	response.JSON(t, &got)

	if got.AmountPaidByCard != 500 || got.AmountPaidByGiftVoucher != 1000 || got.AmountPaidByOfferedVoucher != 1000 || got.AmountPaid != 2500 || got.AmountDue != 0 {
		t.Errorf("expected 5,00 € by card, 10,00 € by gift voucher and 10,00 € by offered voucher, got %+v", got)
	}
	kinds := []string{}
	for _, use := range got.GiftVoucherUses {
		kinds = append(kinds, use.Kind)
	}
	if !slices.Equal(kinds, []string{"purchased", "offered"}) {
		t.Errorf("expected a use of a purchased voucher then of an offered one, got %+v", got.GiftVoucherUses)
	}
}

func TestTheBookerIsEmailedThePaymentWithThePartPaidByGiftVoucherOnceThereIsNothingLeftToPay(t *testing.T) {
	t.Run("paid by vouchers only", func(t *testing.T) {
		h := testharness.New(t)
		code := voucherWorth50(h)
		confirmed, token := confirmedForVouchers(t, h)

		expectUsed(t, useGiftVoucher(h, confirmed.ID, code, token))

		sent := h.Emails.SentWithTemplate("payment_confirmation")
		if len(sent) != 1 || sent[0].To != "alice@example.com" {
			t.Fatalf("expected alice emailed the payment once, got %+v", sent)
		}
		for _, told := range []string{"Balade des oiseaux", "25,00 €", "Bon cadeau", "****-****-****-" + code[len(code)-4:]} {
			if !strings.Contains(sent[0].Body, told) {
				t.Errorf("expected the email to tell %q, got %s", told, sent[0].Body)
			}
		}
	})

	t.Run("rest paid by card", func(t *testing.T) {
		h := testharness.New(t)
		code := h.BuyGiftVoucher(h.DesignateCollector("vera@example.com"), 1000)
		confirmed, token := confirmedForVouchers(t, h)
		used := expectUsed(t, useGiftVoucher(h, confirmed.ID, code, token))
		if sent := h.Emails.SentWithTemplate("payment_confirmation"); len(sent) != 0 {
			t.Fatalf("expected no email while 15,00 € are left to pay, got %+v", sent)
		}

		intents := h.Stripe.PaymentIntents()
		for range 2 { // The webhook delivered twice.
			if response := h.SendStripeWebhook(used.Payment.Payment.GuideID, "payment_intent.succeeded", intents[len(intents)-1].ID); response.Code != http.StatusOK {
				t.Fatalf("paying the rest by card: expected 200, got %d: %s", response.Code, response.Body)
			}
		}

		sent := h.Emails.SentWithTemplate("payment_confirmation")
		if len(sent) != 1 {
			t.Fatalf("expected the payment emailed once, got %d emails", len(sent))
		}
		for _, told := range []string{"10,00 €", "15,00 €", "Carte bancaire", "Bon cadeau"} {
			if !strings.Contains(sent[0].Body, told) {
				t.Errorf("expected the email to tell %q, got %s", told, sent[0].Body)
			}
		}
	})
}

func TestAVoucherIsNotUsedWhileThePaymentByCardIsBeingPaidNorOnTopOfItOncePaid(t *testing.T) {
	for _, c := range []struct {
		status stripego.PaymentIntentStatus
		code   int
		reason string
	}{
		{stripego.PaymentIntentStatusProcessing, http.StatusConflict, "payment_being_collected"},
		{stripego.PaymentIntentStatusSucceeded, http.StatusConflict, "nothing_to_pay"},
	} {
		t.Run(string(c.status), func(t *testing.T) {
			h := testharness.New(t)
			code := voucherWorth50(h)
			confirmed, token := confirmedForVouchers(t, h)
			intents := h.Stripe.PaymentIntents()
			// Paid by the booker in another tab, the webhook not received yet.
			h.Stripe.SetPaymentIntentStatus(intents[len(intents)-1].ID, c.status)

			expectRefusal(t, useGiftVoucher(h, confirmed.ID, code, token), c.code, c.reason)

			if balance := lookupBalance(t, h, code); balance != 5000 {
				t.Errorf("expected nothing taken from the voucher, got a balance of %d", balance)
			}
		})
	}
}

func TestAVoucherIsNotUsedWhenStripeCannotCancelThePaymentByCard(t *testing.T) {
	h := testharness.New(t)
	code := voucherWorth50(h)
	confirmed, token := confirmedForVouchers(t, h)
	h.Stripe.SetCancellationFailing(true)

	if response := useGiftVoucher(h, confirmed.ID, code, token); response.Code < 500 {
		t.Fatalf("expected a failure while Stripe is unavailable, got %d: %s", response.Code, response.Body)
	}
	if balance := lookupBalance(t, h, code); balance != 5000 {
		t.Fatalf("expected nothing taken from the voucher, got a balance of %d", balance)
	}

	h.Stripe.SetCancellationFailing(false)
	expectUsed(t, useGiftVoucher(h, confirmed.ID, code, token))
}
