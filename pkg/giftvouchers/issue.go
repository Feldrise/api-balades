package giftvouchers

import (
	"context"
	"fmt"
	"log"
	"time"

	"feldrise.com/balade/database/dbmodel"
	"feldrise.com/balade/pkg/notifications/email"
)

// validity is how long a gift voucher can be used once issued.
const validityYears = 1

// expiryOf returns when a voucher issued at issuedAt expires: 12 months later,
// at the same time in Paris.
func expiryOf(issuedAt time.Time) time.Time {
	return email.InParis(issuedAt).AddDate(validityYears, 0, 0)
}

// IssueForPayment issues the voucher bought by the payment, once it is paid,
// and emails it to the buyer with its code and the printable voucher. It is
// meant to be called whenever the payment is known paid: the voucher is issued
// once, and emailed once, however often it is called. It does nothing when the
// payment is not the purchase of a voucher. It fails while the email cannot be
// sent, so that it is called again. When the buyer asked for it, it subscribes
// the buyer to the newsletter once, as the voucher is issued; a failure to
// subscribe is only logged, never retried.
func (s *Service) IssueForPayment(paymentID uint) error {
	// subscribe is the email to subscribe to the newsletter, when the voucher
	// is issued by this call for a buyer who asked for it.
	var subscribe string
	voucher, err := s.vouchers.IssueForPayment(paymentID, func(payment *dbmodel.Payment, purchase *dbmodel.GiftVoucherPurchase) (*dbmodel.GiftVoucher, error) {
		// A payment refunded, even in part, or disputed, before its success
		// was received buys no voucher.
		if !payment.IsCollected() || payment.RefundedAmount() > 0 || payment.DisputedAt != nil {
			return nil, nil
		}
		code, err := newCode()
		if err != nil {
			return nil, fmt.Errorf("failed to generate a code: %w", err)
		}
		issuedAt := s.clock.Now()
		if purchase.Newsletter {
			subscribe = payment.PayerEmail
		}
		return &dbmodel.GiftVoucher{
			Code:          code,
			Kind:          dbmodel.GiftVoucherKindPurchased,
			InitialAmount: payment.Amount,
			Balance:       payment.Amount,
			IssuedAt:      issuedAt,
			ExpiresAt:     expiryOf(issuedAt),
			Status:        dbmodel.GiftVoucherStatusActive,
			// The collector who collected the payment, whoever it is now.
			CollectorGuideID: payment.GuideID,
			BuyerName:        &payment.PayerName,
			BuyerEmail:       &payment.PayerEmail,
			BeneficiaryName:  purchase.BeneficiaryName,
			Message:          purchase.Message,
		}, nil
	})
	if err != nil {
		return fmt.Errorf("failed to issue the gift voucher of payment %d: %w", paymentID, err)
	}
	if voucher == nil {
		return nil
	}
	if subscribe != "" {
		s.subscribeBuyer(paymentID, subscribe)
	}

	return s.vouchers.SendEmailOnce(voucher.ID, s.clock.Now(), s.sendVoucher)
}

// subscribeBuyer subscribes the buyer of the voucher paid by the payment to
// the newsletter. The voucher never depends on it: a failure is only logged.
func (s *Service) subscribeBuyer(paymentID uint, address string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.newsletter.Subscribe(ctx, address); err != nil {
		log.Printf("Error subscribing the buyer of the gift voucher of payment %d to the newsletter: %s", paymentID, err)
	}
}

// sendVoucher emails the voucher, with its code and the printable voucher.
func (s *Service) sendVoucher(voucher *dbmodel.GiftVoucher) error {
	printable := printableOf(voucher, s.applicationURL)
	document, err := voucherPDF(printable)
	if err != nil {
		return fmt.Errorf("failed to render the printable voucher: %w", err)
	}

	to := valueOf(voucher.BuyerEmail)
	if voucher.Kind == dbmodel.GiftVoucherKindOffered {
		to = valueOf(voucher.RecipientEmail)
	}
	data := email.GiftVoucherData{
		Offered:         voucher.Kind == dbmodel.GiftVoucherKindOffered,
		BuyerName:       valueOf(voucher.BuyerName),
		BeneficiaryName: printable.BeneficiaryName,
		Message:         printable.Message,
		Amount:          email.FormatCents(voucher.InitialAmount),
		Code:            printable.Code,
		ExpiresAt:       email.FormatDay(voucher.ExpiresAt),
		BalanceURL:      balanceURL(s.applicationURL),
		NewsletterURL:   newsletterURL(s.applicationURL),
	}
	attachment := email.Attachment{
		Name:        "bon-cadeau-balade-ecologique.pdf",
		ContentType: "application/pdf",
		Content:     document,
	}
	if err := s.emails.Send(to, "Votre bon cadeau Balade EcoLogique", "gift_voucher", data, attachment); err != nil {
		return fmt.Errorf("failed to email the gift voucher %d: %w", voucher.ID, err)
	}
	return nil
}

// balanceURL is the page of the application where a voucher is looked up.
func balanceURL(applicationURL string) string {
	return applicationURL + "/bon-cadeau/solde"
}

// newsletterURL is the form subscribing to the newsletter, on the page of the
// application where a voucher is looked up.
func newsletterURL(applicationURL string) string {
	return balanceURL(applicationURL) + "#newsletter"
}

// CancelForPayment cancels the voucher bought by the payment, if any, with the
// reason, unless it is cancelled already. Its uses stay due.
func (s *Service) CancelForPayment(paymentID uint, reason string) error {
	cancelled, err := s.vouchers.CancelForPayment(paymentID, s.clock.Now(), reason)
	if err != nil {
		return fmt.Errorf("failed to cancel the gift voucher of payment %d: %w", paymentID, err)
	}
	if cancelled {
		log.Printf("Gift voucher of payment %d cancelled: %s", paymentID, reason)
	}
	return nil
}
