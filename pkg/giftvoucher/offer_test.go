package giftvoucher_test

import (
	"net/http"
	"strings"
	"testing"

	"feldrise.com/balade/database/dbmodel"
	"feldrise.com/balade/pkg/testharness"
	"gorm.io/gorm"
)

type offerPayload struct {
	Amount          int64  `json:"amount"`
	RecipientEmail  string `json:"recipient_email"`
	BeneficiaryName string `json:"beneficiary_name,omitempty"`
	Message         string `json:"message,omitempty"`
	InternalReason  string `json:"internal_reason,omitempty"`
}

type voucherView struct {
	ID                 uint    `json:"id"`
	Code               string  `json:"code"`
	Kind               string  `json:"kind"`
	InitialAmount      int64   `json:"initial_amount"`
	Balance            int64   `json:"balance"`
	Status             string  `json:"status"`
	BuyerName          *string `json:"buyer_name"`
	BuyerEmail         *string `json:"buyer_email"`
	RecipientEmail     *string `json:"recipient_email"`
	InternalReason     *string `json:"internal_reason"`
	CancellationReason *string `json:"cancellation_reason"`
	CollectorGuideID   uint    `json:"collector_guide_id"`
	Uses               []struct {
		ReservationID    uint   `json:"reservation_id"`
		RambleTitle      string `json:"ramble_title"`
		GuideID          uint   `json:"guide_id"`
		Amount           int64  `json:"amount"`
		RecreditedAmount int64  `json:"recredited_amount"`
		NetAmount        int64  `json:"net_amount"`
	} `json:"uses"`
}

func offer(h *testharness.Harness, payload offerPayload, token string) *testharness.Response {
	return h.Do(http.MethodPost, "/gift-vouchers/offered", payload, token)
}

// collectorToken is the token of the account of the collector.
func collectorToken(h *testharness.Harness, collector *dbmodel.Guide) string {
	return h.Token(&dbmodel.User{Model: gorm.Model{ID: *collector.UserID}})
}

// lookedUp is what the lookup of the code tells.
func lookedUp(t *testing.T, h *testharness.Harness, code string) voucherBody {
	t.Helper()

	response := lookup(h, code)
	if response.Code != http.StatusOK {
		t.Fatalf("looking up %s: expected 200, got %d: %s", code, response.Code, response.Body)
	}
	var balance voucherBody
	response.JSON(t, &balance)
	return balance
}

func TestTheCollectorOffersAVoucherOfAnyAmountEmailedToItsRecipientAsABoughtOne(t *testing.T) {
	h := testharness.New(t)
	vera := h.DesignateCollector("vera@example.com")

	response := offer(h, offerPayload{
		Amount:          45000,
		RecipientEmail:  "winner@example.com",
		BeneficiaryName: "Bob",
		Message:         "Bravo pour le jeu concours !",
		InternalReason:  "Jeu concours de Noël",
	}, collectorToken(h, vera))
	if response.Code != http.StatusCreated {
		t.Fatalf("offering: expected 201, got %d: %s", response.Code, response.Body)
	}
	var offered voucherView
	response.JSON(t, &offered)
	if offered.Kind != "offered" || offered.InitialAmount != 45000 || offered.Balance != 45000 || offered.Status != "active" {
		t.Errorf("expected an active offered voucher of 450,00 €, got %+v", offered)
	}
	if offered.InternalReason == nil || *offered.InternalReason != "Jeu concours de Noël" || offered.CollectorGuideID != vera.ID {
		t.Errorf("expected the internal reason kept and Vera as its collector, got %+v", offered)
	}

	sent := h.Emails.SentWithTemplate("gift_voucher")
	if len(sent) != 1 || sent[0].To != "winner@example.com" {
		t.Fatalf("expected the voucher emailed to its recipient, got %+v", sent)
	}
	body := sent[0].Body
	code := codePattern.FindString(body)
	if code == "" || code != offered.Code {
		t.Fatalf("expected the code %s in the email, got %s", offered.Code, body)
	}
	if strings.Contains(body, "merci pour votre achat") || strings.Contains(body, "Jeu concours de Noël") {
		t.Errorf("expected neither a thank for a purchase nor the internal reason in the email, got %s", body)
	}
	if len(sent[0].Attachments) != 1 {
		t.Fatalf("expected the printable voucher attached, got %d attachments", len(sent[0].Attachments))
	}
	text := pdfText(t, sent[0].Attachments[0].Content)
	for _, expected := range []string{code, "450 €", "OFFERT !", "Pour Bob, offert par Balade EcoLogique", "Bravo pour le jeu concours !"} {
		if !strings.Contains(text, expected) {
			t.Errorf("expected %q on the printable voucher, got %q", expected, text)
		}
	}
	if balance := lookedUp(t, h, code); balance.Balance != 45000 || balance.Status != "active" {
		t.Errorf("expected the voucher usable for 450,00 €, got %+v", balance)
	}
}

func TestOnlyTheCurrentCollectorAndTheAdminsAllowedToManagePaymentsOfferVouchers(t *testing.T) {
	h := testharness.New(t)
	vera := h.DesignateCollector("vera@example.com")
	gift := offerPayload{Amount: 2000, RecipientEmail: "winner@example.com"}

	guide := h.CreateUser("guide@example.com", "guide")
	h.CreateGuide(guide)
	otherGuide := h.Token(guide)
	for name, token := range map[string]string{"anonymous": "", "booker": h.Token(h.CreateUser("alice@example.com", "user")), "other guide": otherGuide} {
		if response := offer(h, gift, token); response.Code != http.StatusUnauthorized && response.Code != http.StatusForbidden {
			t.Errorf("%s: expected 401 or 403, got %d: %s", name, response.Code, response.Body)
		}
	}

	admin := h.Token(h.CreateUserWithPermissions("treasurer@example.com", "manage:payments"))
	response := offer(h, gift, admin)
	if response.Code != http.StatusCreated {
		t.Fatalf("admin offering: expected 201, got %d: %s", response.Code, response.Body)
	}
	var offered voucherView
	response.JSON(t, &offered)
	if offered.CollectorGuideID != vera.ID {
		t.Errorf("expected the voucher offered by an admin collected by Vera, got %d", offered.CollectorGuideID)
	}

	// Once another guide collects, Vera no longer offers.
	h.DesignateCollector("val@example.com")
	if response := offer(h, gift, collectorToken(h, vera)); response.Code != http.StatusForbidden {
		t.Errorf("former collector: expected 403, got %d: %s", response.Code, response.Body)
	}
}

func TestAnAdminCannotOfferAVoucherWithoutACollector(t *testing.T) {
	h := testharness.New(t)
	admin := h.Token(h.CreateUserWithPermissions("treasurer@example.com", "manage:payments"))

	expectReason(t, offer(h, offerPayload{Amount: 2000, RecipientEmail: "winner@example.com"}, admin), http.StatusConflict, "no_collector")
}

func TestAnOfferedVoucherHasAnAmountAndAValidRecipientEmail(t *testing.T) {
	h := testharness.New(t)
	vera := collectorToken(h, h.DesignateCollector("vera@example.com"))

	for _, payload := range []offerPayload{
		{Amount: 0, RecipientEmail: "winner@example.com"},
		{Amount: 2000, RecipientEmail: ""},
		{Amount: 2000, RecipientEmail: "not an email"},
	} {
		if response := offer(h, payload, vera); response.Code != http.StatusBadRequest {
			t.Errorf("%+v: expected 400, got %d: %s", payload, response.Code, response.Body)
		}
	}
	if sent := h.Emails.SentWithTemplate("gift_voucher"); len(sent) != 0 {
		t.Errorf("expected no voucher offered, got %d emailed", len(sent))
	}
}

func TestTheTextsPrintedOnAnOfferedVoucherAreLimitedToFitItsPage(t *testing.T) {
	h := testharness.New(t)
	token := collectorToken(h, h.DesignateCollector("vera@example.com"))

	longest := offerPayload{Amount: 2000, RecipientEmail: "winner@example.com", BeneficiaryName: strings.Repeat("é", 60), Message: strings.Repeat("é", 300)}
	if response := offer(h, longest, token); response.Code != http.StatusCreated {
		t.Fatalf("texts at their limit: expected 201, got %d: %s", response.Code, response.Body)
	}

	for name, tooLong := range map[string]offerPayload{
		"beneficiary name": {Amount: 2000, RecipientEmail: "winner@example.com", BeneficiaryName: strings.Repeat("é", 61)},
		"message":          {Amount: 2000, RecipientEmail: "winner@example.com", Message: strings.Repeat("é", 301)},
	} {
		if response := offer(h, tooLong, token); response.Code != http.StatusBadRequest {
			t.Errorf("%s too long: expected 400, got %d: %s", name, response.Code, response.Body)
		}
	}
}
