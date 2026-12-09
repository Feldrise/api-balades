// Package giftvouchers holds the rules of the gift vouchers: their purchase
// from the collector, their issue once paid, and their lookup by code.
package giftvouchers

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"

	"feldrise.com/balade/database/dbmodel"
	"feldrise.com/balade/pkg/clock"
	"feldrise.com/balade/pkg/model"
	"feldrise.com/balade/pkg/notifications/email"
	"feldrise.com/balade/pkg/notifications/newsletter"
	"feldrise.com/balade/pkg/payments"
	"feldrise.com/balade/pkg/payments/stripe"
	"feldrise.com/balade/pkg/security"
)

// Errors telling why the collector cannot be designated.
var (
	ErrGuideNotFound                 = errors.New("guide not found")
	ErrCollectorWithoutOnlinePayment = errors.New("the collector must be a guide with online payment")
)

// Errors telling why a gift voucher cannot be bought.
var (
	ErrUnavailable   = errors.New("gift vouchers cannot be bought: no collector with online payment is designated")
	ErrInvalidAmount = errors.New("the amount of a gift voucher is a whole number of euros from 10 € to 300 €")
)

// Limits of the amount of a gift voucher bought, in cents.
const (
	MinimumAmount = 1000
	MaximumAmount = 30000
)

type Service struct {
	vouchers   dbmodel.GiftVoucherRepository
	guides     dbmodel.GuideRepository
	stripe     stripe.StripeService
	encryption security.EncryptionService
	emails     email.EmailService
	newsletter newsletter.NewsletterService
	clock      clock.Clock
	// applicationURL is the address of the application, printed on the vouchers.
	applicationURL string
}

func NewService(
	vouchers dbmodel.GiftVoucherRepository,
	guides dbmodel.GuideRepository,
	stripeService stripe.StripeService,
	encryption security.EncryptionService,
	emails email.EmailService,
	newsletterService newsletter.NewsletterService,
	clock clock.Clock,
	applicationURL string,
) *Service {
	return &Service{
		vouchers:       vouchers,
		guides:         guides,
		stripe:         stripeService,
		encryption:     encryption,
		emails:         emails,
		newsletter:     newsletterService,
		clock:          clock,
		applicationURL: applicationURL,
	}
}

// Collector returns the guide designated to collect the sales, nil when none is.
func (s *Service) Collector() (*dbmodel.Guide, error) {
	return s.vouchers.Collector()
}

// DesignateCollector designates the guide, which must have online payment, as
// the collector of the sales of gift vouchers, or none when guideID is nil.
// The vouchers sold so far stay the former collector's.
func (s *Service) DesignateCollector(guideID *uint) error {
	if guideID != nil {
		guide, err := s.guides.FindByID(*guideID)
		if err != nil {
			return fmt.Errorf("failed to find guide: %w", err)
		}
		if guide == nil {
			return ErrGuideNotFound
		}
		if !hasOnlinePayment(guide) {
			return ErrCollectorWithoutOnlinePayment
		}
	}
	return s.vouchers.SetCollector(guideID)
}

// hasOnlinePayment tells whether the guide can be paid online on Stripe.
func hasOnlinePayment(guide *dbmodel.Guide) bool {
	return guide.PaymentEnabled && guide.StripePublicKey != nil && guide.StripeSecretKey != nil
}

// payingCollector returns the collector, nil when none can be paid online.
func (s *Service) payingCollector() (*dbmodel.Guide, error) {
	collector, err := s.vouchers.Collector()
	if err != nil {
		return nil, fmt.Errorf("failed to find the collector: %w", err)
	}
	if collector == nil || !hasOnlinePayment(collector) {
		return nil, nil
	}
	return collector, nil
}

// Available tells whether gift vouchers can be bought.
func (s *Service) Available() (bool, error) {
	collector, err := s.payingCollector()
	return collector != nil, err
}

// Purchase is what the buyer of a gift voucher chose.
type Purchase struct {
	BuyerName       string
	BuyerEmail      string
	Amount          int64 // in cents
	BeneficiaryName *string
	Message         *string
	// Newsletter subscribes the buyer to the newsletter once the voucher is paid.
	Newsletter bool
}

// Purchase prepares the payment of a gift voucher on the Stripe of the
// collector. The voucher is issued once the payment succeeds.
func (s *Service) Purchase(ctx context.Context, purchase Purchase) (*model.PaymentResponse, error) {
	if purchase.Amount < MinimumAmount || purchase.Amount > MaximumAmount || purchase.Amount%100 != 0 {
		return nil, ErrInvalidAmount
	}
	collector, err := s.payingCollector()
	if err != nil {
		return nil, err
	}
	if collector == nil {
		return nil, ErrUnavailable
	}
	credentials, err := payments.GuideCredentials(s.encryption, collector)
	if err != nil {
		return nil, err
	}

	metadata := map[string]string{
		payments.GiftVoucherPurchaseMetadataKey: "true",
		"payer_email":                           purchase.BuyerEmail,
		"payer_name":                            purchase.BuyerName,
	}
	// Each purchase is another payment: the key only makes a retry of this
	// creation by the Stripe library give back the same payment intent.
	idempotencyKey, err := randomKey()
	if err != nil {
		return nil, err
	}
	paymentIntent, err := s.stripe.CreatePaymentIntent(ctx, credentials, purchase.Amount, "eur", metadata, "gift-voucher-purchase-"+idempotencyKey)
	if err != nil {
		return nil, fmt.Errorf("failed to create payment intent: %w", err)
	}

	payment := &dbmodel.Payment{
		StripePaymentIntentID: paymentIntent.ID,
		Amount:                purchase.Amount,
		Currency:              "eur",
		Status:                "pending",
		PaymentMethod:         "card",
		PayerEmail:            purchase.BuyerEmail,
		PayerName:             purchase.BuyerName,
		GuideID:               collector.ID,
	}
	err = s.vouchers.CreatePurchase(payment, &dbmodel.GiftVoucherPurchase{
		BeneficiaryName: purchase.BeneficiaryName,
		Message:         purchase.Message,
		Newsletter:      purchase.Newsletter,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to record the purchase: %w", err)
	}
	payment.Guide = *collector

	return &model.PaymentResponse{
		Payment:        payment.ToModel(),
		ClientSecret:   paymentIntent.ClientSecret,
		PublishableKey: *collector.StripePublicKey,
	}, nil
}

func randomKey() (string, error) {
	bytes := make([]byte, 16)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes), nil
}
