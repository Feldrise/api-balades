package testharness

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"time"

	"feldrise.com/balade/database"
	"feldrise.com/balade/database/dbmodel"
	"feldrise.com/balade/pkg/authentication"
	"feldrise.com/balade/pkg/model"
	"feldrise.com/balade/pkg/notifications/email"
	"feldrise.com/balade/pkg/security"
	"gorm.io/gorm"
)

// CreateUser inserts a user with the given roles ("admin", "user", "guide").
func (h *Harness) CreateUser(address string, roles ...string) *dbmodel.User {
	h.t.Helper()

	user := &dbmodel.User{
		Email:       address,
		UserProfile: dbmodel.UserProfile{FirstName: "Test"},
	}

	for _, roleName := range roles {
		var role dbmodel.Role
		if err := h.DB.Where("name = ?", roleName).First(&role).Error; err != nil {
			h.t.Fatalf("finding role %q: %v", roleName, err)
		}
		user.Roles = append(user.Roles, role)
	}

	if err := h.DB.Create(user).Error; err != nil {
		h.t.Fatalf("creating user %q: %v", address, err)
	}

	return user
}

// Token returns a valid JWT for the user.
func (h *Harness) Token(user *dbmodel.User) string {
	h.t.Helper()

	token, err := authentication.GenerateToken(jwtSecret, user.ID)
	if err != nil {
		h.t.Fatalf("generating token: %v", err)
	}

	return token
}

// Price is a ramble price for CreateRamble.
type Price struct {
	Label  string
	Amount float64
}

// RambleOptions describes a ramble created by CreateRamble.
type RambleOptions struct {
	Title string
	// Zone defaults to broceliande, the zone of the ramble's location.
	Zone model.Zone
	// Date defaults to 10 days after the clock's current time.
	Date            *time.Time
	MaxParticipants *int
	Prices          []Price
	Unpublished     bool
	// PaymentEnabled enables online payment, to a paying guide created with
	// Stripe credentials (see PaymentGuidePublicKey).
	PaymentEnabled  bool
	PaymentRequired bool
	// PaymentGuide, when not nil, is the paying guide of the ramble with
	// online payment, instead of a new one.
	PaymentGuide *dbmodel.Guide
}

// CreateRamble inserts a ramble, published by default.
func (h *Harness) CreateRamble(options RambleOptions) *dbmodel.Ramble {
	h.t.Helper()

	date := h.Clock.Now().AddDate(0, 0, 10)
	if options.Date != nil {
		date = *options.Date
	}

	title := options.Title
	if title == "" {
		title = "Balade des oiseaux"
	}
	location := "Forêt de Brocéliande"
	zone := options.Zone
	if zone == "" {
		zone = model.ZoneBroceliande
	}

	ramble := &dbmodel.Ramble{
		Title:           title,
		Date:            &date,
		Location:        &location,
		Zone:            zone,
		MaxParticipants: options.MaxParticipants,
		PaymentEnabled:  options.PaymentEnabled,
		PaymentRequired: options.PaymentRequired,
	}
	if !options.Unpublished {
		publishedAt := time.Now().Add(-time.Hour)
		ramble.PublishedAt = &publishedAt
	}
	for _, price := range options.Prices {
		ramble.Prices = append(ramble.Prices, dbmodel.RamblePrice{Label: price.Label, Amount: price.Amount})
	}

	if options.PaymentGuide != nil {
		ramble.PaymentEnabled = true
		ramble.PaymentGuideID = &options.PaymentGuide.ID
	} else if options.PaymentEnabled {
		guide := h.createPayingGuide()
		ramble.PaymentGuideID = &guide.ID
	}

	if err := h.DB.Create(ramble).Error; err != nil {
		h.t.Fatalf("creating ramble: %v", err)
	}

	return ramble
}

// PaymentGuidePublicKey is the Stripe public key of the paying guides of rambles with online payment.
const PaymentGuidePublicKey = "pk_test_guide"

// PaymentGuideWebhookSecret is the Stripe webhook secret of the paying guides.
const PaymentGuideWebhookSecret = "whsec_test_guide"

func (h *Harness) createPayingGuide() *dbmodel.Guide {
	h.t.Helper()

	return h.CreatePayingGuide(nil)
}

// CreatePayingGuide inserts a guide with online payment, Stripe credentials
// (see PaymentGuidePublicKey) and a webhook signed with
// PaymentGuideWebhookSecret, linked to user when not nil.
func (h *Harness) CreatePayingGuide(user *dbmodel.User) *dbmodel.Guide {
	h.t.Helper()

	encryption := security.NewEncryptionService(jwtSecret)
	secretKey, err := encryption.Encrypt("sk_test_guide")
	if err != nil {
		h.t.Fatalf("encrypting Stripe secret key: %v", err)
	}
	webhookSecret, err := encryption.Encrypt(PaymentGuideWebhookSecret)
	if err != nil {
		h.t.Fatalf("encrypting Stripe webhook secret: %v", err)
	}
	publicKey := PaymentGuidePublicKey

	var count int64
	h.DB.Model(&dbmodel.Guide{}).Count(&count)
	guide := &dbmodel.Guide{
		FirstName:           "Guide",
		LastName:            "Payant",
		Email:               fmt.Sprintf("paying-guide-%d@example.com", count+1),
		StripePublicKey:     &publicKey,
		StripeSecretKey:     &secretKey,
		StripeWebhookSecret: &webhookSecret,
		PaymentEnabled:      true,
	}
	if user != nil {
		guide.UserID = &user.ID
		guide.Email = user.Email
	}
	if err := h.DB.Create(guide).Error; err != nil {
		h.t.Fatalf("creating paying guide: %v", err)
	}
	return guide
}

// Int returns a pointer to value.
func Int(value int) *int {
	return &value
}

// Login goes through the email verification login flow and returns the token.
func (h *Harness) Login(address string) string {
	h.t.Helper()

	firstName := "Test"
	response := h.Do("POST", "/authentication/authenticate", map[string]any{
		"email":      address,
		"first_name": firstName,
	}, "")
	if response.Code != 200 {
		h.t.Fatalf("authenticate %q: expected 200, got %d: %s", address, response.Code, response.Body)
	}

	sent := h.Emails.SentWithTemplate("authentication")
	if len(sent) == 0 {
		h.t.Fatalf("authenticate %q: no authentication email sent", address)
	}
	data, ok := sent[len(sent)-1].Data.(email.AuthenticationData)
	if !ok {
		h.t.Fatalf("authenticate %q: unexpected authentication email data %T", address, sent[len(sent)-1].Data)
	}

	response = h.Do("POST", "/authentication/verify-authentication", map[string]any{
		"email": address,
		"code":  data.Code,
	}, "")
	if response.Code != 200 {
		h.t.Fatalf("verify authentication %q: expected 200, got %d: %s", address, response.Code, response.Body)
	}

	var body struct {
		Token string `json:"token"`
	}
	response.JSON(h.t, &body)

	return body.Token
}

// CreateGuide inserts a guide profile linked to user and assigned to the rambles.
func (h *Harness) CreateGuide(user *dbmodel.User, rambles ...*dbmodel.Ramble) *dbmodel.Guide {
	h.t.Helper()

	guide := &dbmodel.Guide{
		UserID:    &user.ID,
		FirstName: "Guide",
		LastName:  "Nature",
		Email:     user.Email,
	}
	if err := h.DB.Create(guide).Error; err != nil {
		h.t.Fatalf("creating guide: %v", err)
	}

	for _, ramble := range rambles {
		if err := h.DB.Create(&dbmodel.RambleGuide{RambleID: ramble.ID, GuideID: guide.ID}).Error; err != nil {
			h.t.Fatalf("assigning guide to ramble %d: %v", ramble.ID, err)
		}
	}

	return guide
}

// MigrateAtStartup runs the database migration the API runs when it starts.
func (h *Harness) MigrateAtStartup() {
	h.t.Helper()

	database.Migrate(h.DB)
}

// ShrinkStoredImagesAtStartup runs the shrinking of the stored images the API
// runs when it starts.
func (h *Harness) ShrinkStoredImagesAtStartup() {
	h.t.Helper()

	if err := database.ShrinkStoredImages(h.DB, h.Config.Constants.DataPath); err != nil {
		h.t.Fatalf("shrinking stored images: %v", err)
	}
}

// PayReservation records a succeeded payment of amount cents for the reservation,
// as if the booker had paid it.
func (h *Harness) PayReservation(reservationID uint, amount int64) *dbmodel.Payment {
	h.t.Helper()

	var reservation dbmodel.Reservation
	if err := h.DB.First(&reservation, reservationID).Error; err != nil {
		h.t.Fatalf("finding reservation %d: %v", reservationID, err)
	}

	guide := h.createPayingGuide()

	var count int64
	h.DB.Model(&dbmodel.Payment{}).Count(&count)
	paidAt := h.Clock.Now()
	payment := &dbmodel.Payment{
		StripePaymentIntentID: fmt.Sprintf("pi_paid_%d", count+1),
		Amount:                amount,
		Status:                "succeeded",
		ReservationID:         &reservationID,
		PayerEmail:            reservation.ContactEmail,
		PayerName:             "Payer",
		GuideID:               guide.ID,
		PaidAt:                &paidAt,
	}
	if err := h.DB.Create(payment).Error; err != nil {
		h.t.Fatalf("creating payment: %v", err)
	}
	h.Stripe.Charge(payment.StripePaymentIntentID, amount)

	return payment
}

// CreateUserWithPermissions inserts a user whose single role grants exactly the
// given permissions, to test what each permission allows on its own.
func (h *Harness) CreateUserWithPermissions(address string, permissions ...string) *dbmodel.User {
	h.t.Helper()

	role := dbmodel.Role{Name: "only-" + address}
	for _, name := range permissions {
		var permission dbmodel.Permission
		if err := h.DB.Where("name = ?", name).First(&permission).Error; err != nil {
			h.t.Fatalf("finding permission %q: %v", name, err)
		}
		role.Permissions = append(role.Permissions, permission)
	}
	if err := h.DB.Create(&role).Error; err != nil {
		h.t.Fatalf("creating role for %q: %v", address, err)
	}

	user := &dbmodel.User{
		Email:       address,
		UserProfile: dbmodel.UserProfile{FirstName: "Test"},
		Roles:       []dbmodel.Role{role},
	}
	if err := h.DB.Create(user).Error; err != nil {
		h.t.Fatalf("creating user %q: %v", address, err)
	}

	return user
}

// SendStripeWebhook sends the paying guide's webhook a Stripe event of the
// given type (payment_intent.succeeded, payment_intent.payment_failed...) on
// the payment intent, signed as Stripe would.
func (h *Harness) SendStripeWebhook(guideID uint, eventType string, paymentIntentID string) *Response {
	h.t.Helper()

	return h.SendStripeWebhookWithMetadata(guideID, eventType, paymentIntentID, nil)
}

// SendStripeWebhookWithMetadata sends the paying guide's webhook a Stripe
// event on the payment intent, which carries metadata.
func (h *Harness) SendStripeWebhookWithMetadata(guideID uint, eventType string, paymentIntentID string, metadata map[string]string) *Response {
	h.t.Helper()

	event := map[string]any{
		"id":     fmt.Sprintf("evt_%s_%s", eventType, paymentIntentID),
		"object": "event",
		"type":   eventType,
		"data": map[string]any{
			"object": map[string]any{"id": paymentIntentID, "object": "payment_intent", "metadata": metadata},
		},
	}
	return h.sendStripeEvent(guideID, event)
}

// SendStripeChargeRefunded sends the paying guide's webhook the charge.refunded
// event Stripe sends once the charge of the payment intent is refunded, from
// the dashboard too: amountRefunded is the amount refunded on the charge so
// far, all refunds included. The charge carries metadata.
func (h *Harness) SendStripeChargeRefunded(guideID uint, paymentIntentID string, amountRefunded int64, metadata map[string]string) *Response {
	h.t.Helper()

	event := map[string]any{
		"id":     fmt.Sprintf("evt_charge.refunded_%s_%d", paymentIntentID, amountRefunded),
		"object": "event",
		"type":   "charge.refunded",
		"data": map[string]any{
			"object": map[string]any{
				"id":              "ch_" + paymentIntentID,
				"object":          "charge",
				"payment_intent":  paymentIntentID,
				"amount_refunded": amountRefunded,
				"metadata":        metadata,
			},
		},
	}
	return h.sendStripeEvent(guideID, event)
}

// SendStripeDisputeCreated sends the paying guide's webhook the
// charge.dispute.created event Stripe sends once the payer disputes the charge
// of the payment intent. A dispute carries no metadata of the payment intent.
func (h *Harness) SendStripeDisputeCreated(guideID uint, paymentIntentID string) *Response {
	h.t.Helper()

	event := map[string]any{
		"id":     "evt_charge.dispute.created_" + paymentIntentID,
		"object": "event",
		"type":   "charge.dispute.created",
		"data": map[string]any{
			"object": map[string]any{
				"id":             "dp_" + paymentIntentID,
				"object":         "dispute",
				"charge":         "ch_" + paymentIntentID,
				"payment_intent": paymentIntentID,
				"reason":         "fraudulent",
				"status":         "needs_response",
			},
		},
	}
	return h.sendStripeEvent(guideID, event)
}

// sendStripeEvent sends the paying guide's webhook the event, signed as Stripe would.
func (h *Harness) sendStripeEvent(guideID uint, event map[string]any) *Response {
	h.t.Helper()

	encoded, err := json.Marshal(event)
	if err != nil {
		h.t.Fatalf("encoding webhook event: %v", err)
	}

	request := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/v1/payments/webhook?guide_id=%d", guideID), bytes.NewReader(encoded))
	request.Header.Set("Stripe-Signature", FakeWebhookSignature(PaymentGuideWebhookSecret))
	recorder := httptest.NewRecorder()
	h.Router.ServeHTTP(recorder, request)

	return &Response{Code: recorder.Code, Body: recorder.Body.Bytes()}
}

// DesignateCollector makes a guide with online payment, linked to an account
// created with address, the collector of the sales of gift vouchers, as an
// admin does through the API.
func (h *Harness) DesignateCollector(address string) *dbmodel.Guide {
	h.t.Helper()

	guide := h.CreatePayingGuide(h.CreateUser(address, "guide"))
	admin := h.Token(h.CreateUser("admin-"+address, "admin"))
	response := h.Do(http.MethodPut, "/gift-vouchers/collector", map[string]any{"guide_id": guide.ID}, admin)
	if response.Code != http.StatusOK {
		h.t.Fatalf("designating the collector: expected 200, got %d: %s", response.Code, response.Body)
	}
	return guide
}

// BuyGiftVoucher buys a gift voucher of amount cents from the collector, as a
// visitor does through the API, and pays it: its payment intent succeeds on
// the Stripe of the collector. It returns the code of the voucher, as
// emailed to the buyer.
func (h *Harness) BuyGiftVoucher(collector *dbmodel.Guide, amount int64) string {
	h.t.Helper()

	response := h.Do(http.MethodPost, "/gift-vouchers/purchases", map[string]any{
		"buyer_name":  "Acheteur",
		"buyer_email": "buyer@example.com",
		"amount":      amount,
	}, "")
	if response.Code != http.StatusCreated {
		h.t.Fatalf("buying a gift voucher: expected 201, got %d: %s", response.Code, response.Body)
	}
	intents := h.Stripe.PaymentIntents()
	if response := h.SendStripeWebhook(collector.ID, "payment_intent.succeeded", intents[len(intents)-1].ID); response.Code != http.StatusOK {
		h.t.Fatalf("paying the gift voucher: expected 200, got %d: %s", response.Code, response.Body)
	}

	sent := h.Emails.SentWithTemplate("gift_voucher")
	if len(sent) == 0 {
		h.t.Fatalf("buying a gift voucher: no voucher emailed")
	}
	data, ok := sent[len(sent)-1].Data.(email.GiftVoucherData)
	if !ok {
		h.t.Fatalf("buying a gift voucher: unexpected email data %T", sent[len(sent)-1].Data)
	}
	return data.Code
}

// CancelGiftVoucher cancels the gift voucher of the code, as an admin allowed
// to manage payments does through the API, its balance going to 0.
func (h *Harness) CancelGiftVoucher(code string) {
	h.t.Helper()

	admin := h.Token(h.CreateUserWithPermissions(fmt.Sprintf("canceller-%d@example.com", time.Now().UnixNano()), "manage:payments"))
	response := h.Do(http.MethodGet, "/gift-vouchers?search="+url.QueryEscape(code), nil, admin)
	var vouchers []struct {
		ID uint `json:"id"`
	}
	if response.Code != http.StatusOK {
		h.t.Fatalf("finding gift voucher %s: expected 200, got %d: %s", code, response.Code, response.Body)
	}
	response.JSON(h.t, &vouchers)
	if len(vouchers) != 1 {
		h.t.Fatalf("finding gift voucher %s: expected a single voucher, got %d", code, len(vouchers))
	}

	response = h.Do(http.MethodPost, fmt.Sprintf("/gift-vouchers/%d/cancel", vouchers[0].ID), map[string]any{"reason": "Annulé pour le test"}, admin)
	if response.Code != http.StatusOK {
		h.t.Fatalf("cancelling gift voucher %s: expected 200, got %d: %s", code, response.Code, response.Body)
	}
}

// OfferGiftVoucher offers a gift voucher of amount cents to
// winner@example.com, as the collector does through the API, and returns its
// code, as emailed to its recipient. The collector must be linked to an
// account (see DesignateCollector).
func (h *Harness) OfferGiftVoucher(collector *dbmodel.Guide, amount int64) string {
	h.t.Helper()

	if collector.UserID == nil {
		h.t.Fatalf("offering a gift voucher: the collector has no account")
	}
	token := h.Token(&dbmodel.User{Model: gorm.Model{ID: *collector.UserID}})
	response := h.Do(http.MethodPost, "/gift-vouchers/offered", map[string]any{
		"amount":          amount,
		"recipient_email": "winner@example.com",
		"internal_reason": "Jeu concours",
	}, token)
	if response.Code != http.StatusCreated {
		h.t.Fatalf("offering a gift voucher: expected 201, got %d: %s", response.Code, response.Body)
	}
	var offered struct {
		Code string `json:"code"`
	}
	response.JSON(h.t, &offered)
	return offered.Code
}

// PayWithGiftVoucher books a place at the first price of the ramble, which
// must be open to confirmation (within 3 days), for a new booker, who
// confirms it then pays it with the gift voucher of the code, as the booker
// does through the API. It returns the reservation and the use of the voucher.
func (h *Harness) PayWithGiftVoucher(ramble *dbmodel.Ramble, code string) (reservationID uint, useID uint) {
	h.t.Helper()

	booker := fmt.Sprintf("booker-%d@example.com", time.Now().UnixNano())
	response := h.Do(http.MethodPost, "/reservations", map[string]any{
		"ramble_id":     ramble.ID,
		"contact_email": booker,
		"participants": []map[string]any{
			{"first_name": "Personne", "last_name": "Dupont", "price_label": ramble.Prices[0].Label},
		},
	}, "")
	if response.Code != http.StatusCreated {
		h.t.Fatalf("reserving to pay with a gift voucher: expected 201, got %d: %s", response.Code, response.Body)
	}
	var created struct {
		ID uint `json:"id"`
	}
	response.JSON(h.t, &created)

	token := h.Login(booker)
	if response := h.Do(http.MethodPut, fmt.Sprintf("/reservations/%d/confirm", created.ID), nil, token); response.Code != http.StatusOK {
		h.t.Fatalf("confirming to pay with a gift voucher: expected 200, got %d: %s", response.Code, response.Body)
	}
	response = h.Do(http.MethodPost, fmt.Sprintf("/reservations/%d/gift-vouchers", created.ID), map[string]any{"code": code}, token)
	if response.Code != http.StatusOK {
		h.t.Fatalf("paying with gift voucher %s: expected 200, got %d: %s", code, response.Code, response.Body)
	}
	var paid struct {
		Uses []struct {
			ID uint `json:"id"`
		} `json:"gift_voucher_uses"`
	}
	response.JSON(h.t, &paid)
	return created.ID, paid.Uses[len(paid.Uses)-1].ID
}

// RecreditGiftVoucherUse gives back amount cents of the use of a gift voucher
// on the reservation to the voucher, as an admin allowed to manage payments
// does through the API.
func (h *Harness) RecreditGiftVoucherUse(reservationID uint, useID uint, amount int64) {
	h.t.Helper()

	admin := h.Token(h.CreateUserWithPermissions(fmt.Sprintf("recrediter-%d@example.com", time.Now().UnixNano()), "manage:payments"))
	response := h.Do(http.MethodPost, fmt.Sprintf("/reservations/%d/gift-voucher-uses/%d/recredit", reservationID, useID), map[string]any{"amount": amount}, admin)
	if response.Code != http.StatusOK {
		h.t.Fatalf("recrediting use %d: expected 200, got %d: %s", useID, response.Code, response.Body)
	}
}
