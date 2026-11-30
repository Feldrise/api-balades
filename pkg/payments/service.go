package payments

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"feldrise.com/balade/database/dbmodel"
	"feldrise.com/balade/pkg/clock"
	"feldrise.com/balade/pkg/model"
	"feldrise.com/balade/pkg/payments/stripe"
	"feldrise.com/balade/pkg/security"
	stripego "github.com/stripe/stripe-go/v83"
	"gorm.io/gorm"
)

type PaymentService interface {
	// CreatePaymentForReservation creates the payment of the amount due by the
	// reservation, as it is once locked: the payments of a reservation are
	// decided one at a time. It fails with one of the errors above when the
	// reservation, once locked, cannot be paid. It gives back the pending
	// payment of the same amount to the same guide, if any, rather than
	// creating another one, and cancels every other open payment.
	CreatePaymentForReservation(reservation *dbmodel.Reservation, payerInfo PayerInfo) (*model.PaymentResponse, error)
	// CancelObsoletePayments reconciles the open payments of the reservation,
	// as it is once locked: it cancels, on Stripe too, every open payment but
	// the single one it may still pay (payable, of the amount due, to the guide
	// of the ramble), so that the others cannot be paid.
	CancelObsoletePayments(reservation *dbmodel.Reservation) error
	// ReconcileObsoletePayments is CancelObsoletePayments for a reconciliation
	// in the background: it skips the reservation while an operation of the
	// user holds it, and gives up early on a slow Stripe, so that it never
	// makes the user wait. The next reconciliation catches up.
	ReconcileObsoletePayments(reservation *dbmodel.Reservation) error
	// PreviewGiftVoucher tells what the voucher would pay of the reservation,
	// as they are, without taking anything from it: the least of its balance
	// and the amount due. voucher is nil when no voucher has the code typed.
	// It fails with ErrGiftVoucherUnknown and the other errors of gift
	// vouchers, or the errors of a reservation not payable.
	PreviewGiftVoucher(reservation *dbmodel.Reservation, voucher *dbmodel.GiftVoucher) (*GiftVoucherUse, error)
	// UseGiftVoucher takes from the voucher of the normalized code what it
	// pays of the reservation, once both are locked, and fails as
	// PreviewGiftVoucher does, or with ErrPaymentBeingCollected. See
	// paymentService.UseGiftVoucher.
	UseGiftVoucher(reservationID uint, code string) (*GiftVoucherUse, error)
	// RecreditGiftVoucherUse gives back amount cents of the use of a gift
	// voucher on the reservation to the voucher, and fails with
	// ErrGiftVoucherUseNotFound, ErrRecreditExceedsNetAmount,
	// ErrGiftVoucherExpired or ErrGiftVoucherCancelled when it cannot. See
	// paymentService.RecreditGiftVoucherUse.
	RecreditGiftVoucherUse(reservationID uint, useID uint, amount int64) error
	ProcessPaymentSuccess(paymentIntentID string) error
	ProcessPaymentFailure(paymentIntentID string, failureReason ...string) error
	RefundPayment(paymentID uint, amount *int64, reason *string) error
	GetPaymentByID(id uint) (*model.Payment, error)
	VerifyWebhookAndProcess(payload []byte, signature string, guideID uint) error
}

// Errors telling why the reservation, as it is once locked, cannot be paid.
var (
	ErrReservationCancelled    = errors.New("the reservation is cancelled")
	ErrReservationWaitingList  = errors.New("the reservation is in the waiting list")
	ErrReservationNotConfirmed = errors.New("the reservation is not confirmed")
	ErrRambleCancelled         = errors.New("the ramble is cancelled")
	ErrMissingPrices           = errors.New("the price of every participant must be specified first")
	ErrNothingToPay            = errors.New("nothing to pay for this reservation")
)

// Errors telling why the payment, as it is once locked, cannot be refunded as
// requested. Nothing was refunded.
var (
	ErrInvalidRefundAmount     = errors.New("the refund must be of at least 1 cent")
	ErrPaymentNotRefundable    = errors.New("only a succeeded payment can be refunded")
	ErrRefundExceedsRefundable = errors.New("the refund is greater than is left to refund")
	ErrRefundRefused           = errors.New("stripe refused the refund")
)

// GiftVoucherPurchaseMetadataKey marks the payment intents of the purchases
// of gift vouchers, so that their events are told from those of payment
// intents of other applications.
const GiftVoucherPurchaseMetadataKey = "gift_voucher_purchase"

// GiftVoucherIssuer issues the gift voucher bought by a payment, once paid.
type GiftVoucherIssuer interface {
	// IssueForPayment issues, once however often it is called, the voucher
	// bought by the payment, and does nothing when the payment is not the
	// purchase of a voucher. It fails when it must be called again.
	IssueForPayment(paymentID uint) error
	// CancelForPayment cancels, once however often it is called, the voucher
	// bought by the payment, with the reason, and does nothing when the
	// payment bought none.
	CancelForPayment(paymentID uint, reason string) error
}

// Reasons of the automatic cancellation of a gift voucher.
const (
	cancelledForRefund  = "Annulé automatiquement : le paiement du bon a été remboursé sur Stripe"
	cancelledForDispute = "Annulé automatiquement : le paiement du bon est contesté sur Stripe"
)

type PayerInfo struct {
	Email string
	Name  string
}

type paymentService struct {
	paymentRepo       dbmodel.PaymentRepository
	rambleRepo        dbmodel.RambleRepository
	guideRepo         dbmodel.GuideRepository
	stripeService     stripe.StripeService
	encryptionService security.EncryptionService
	clock             clock.Clock
	giftVouchers      GiftVoucherIssuer
	notifier          ReservationPaidNotifier
	// loggedBeingCollected are the IDs of the obsolete payments found being
	// collected on Stripe and logged, so as to log each once.
	loggedBeingCollected sync.Map
}

func NewPaymentService(
	paymentRepo dbmodel.PaymentRepository,
	rambleRepo dbmodel.RambleRepository,
	guideRepo dbmodel.GuideRepository,
	stripeService stripe.StripeService,
	encryptionService security.EncryptionService,
	clock clock.Clock,
	giftVouchers GiftVoucherIssuer,
	notifier ReservationPaidNotifier,
) PaymentService {
	return &paymentService{
		paymentRepo:       paymentRepo,
		rambleRepo:        rambleRepo,
		guideRepo:         guideRepo,
		stripeService:     stripeService,
		encryptionService: encryptionService,
		clock:             clock,
		giftVouchers:      giftVouchers,
		notifier:          notifier,
	}
}

func (s *paymentService) CreatePaymentForReservation(reservation *dbmodel.Reservation, payerInfo PayerInfo) (*model.PaymentResponse, error) {
	var response *model.PaymentResponse
	var refusal error
	err := s.paymentRepo.ForReservation(reservation.ID, func(ctx context.Context, payments dbmodel.PaymentRepository, locked *dbmodel.Reservation) error {
		var err error
		response, err = s.createPayment(ctx, payments, locked, payerInfo)
		if isRefusal(err) {
			// What was learnt on the way (payments cancelled, or paid without
			// the webhook being received) is kept.
			refusal = err
			return nil
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return response, refusal
}

// isRefusal tells whether err is a decision not to create the payment, rather
// than a failure.
func isRefusal(err error) bool {
	for _, refusal := range []error{
		ErrReservationCancelled, ErrReservationWaitingList, ErrReservationNotConfirmed,
		ErrRambleCancelled, ErrMissingPrices, ErrNothingToPay, errBeingCollected,
	} {
		if errors.Is(err, refusal) {
			return true
		}
	}
	return false
}

// createPayment gives the payment of the amount due by the reservation, locked.
func (s *paymentService) createPayment(ctx context.Context, payments dbmodel.PaymentRepository, reservation *dbmodel.Reservation, payerInfo PayerInfo) (*model.PaymentResponse, error) {
	if err := s.checkPayable(reservation); err != nil {
		return nil, err
	}
	ramble := &reservation.Ramble
	if !ramble.PaymentEnabled {
		return nil, errors.New("payment is not enabled for this ramble")
	}
	amountCents := reservation.AmountDue()

	guide, err := s.getPaymentGuide(ramble)
	if err != nil {
		return nil, err
	}

	credentials, err := s.getGuideCredentials(guide)
	if err != nil {
		return nil, err
	}

	collecting, err := s.cancelObsoletePayments(ctx, payments, reservation, guide)
	if err != nil {
		return nil, err
	}
	if collecting {
		kept := keptPayment(reservation, guide)
		for i := range reservation.Payments {
			if open := &reservation.Payments[i]; open.IsOpen() && open != kept {
				// Being paid: another payment could be paid twice.
				return nil, errBeingCollected
			}
		}
		// Paid on Stripe without the webhook being received: the amount due
		// is another.
		return s.createPayment(ctx, payments, reservation, payerInfo)
	}

	if kept := keptPayment(reservation, guide); kept != nil {
		paymentIntent, err := s.stripeService.RetrievePaymentIntent(ctx, credentials, kept.StripePaymentIntentID)
		if err != nil {
			return nil, fmt.Errorf("failed to retrieve payment intent: %w", err)
		}
		switch paymentIntent.Status {
		case stripego.PaymentIntentStatusCanceled:
			// Cancelled on Stripe without the webhook being received.
			kept.Status = "cancelled"
			if err := payments.UpdateStatus(kept.ID, kept.Status); err != nil {
				return nil, fmt.Errorf("failed to update payment: %w", err)
			}
		case stripego.PaymentIntentStatusSucceeded:
			// Paid on Stripe without the webhook being received: what is
			// left to pay, if anything, is another payment.
			if err := recordCollected(payments, kept); err != nil {
				return nil, err
			}
			return s.createPayment(ctx, payments, reservation, payerInfo)
		case stripego.PaymentIntentStatusProcessing:
			return nil, errBeingCollected
		default:
			kept.Guide = *guide
			return &model.PaymentResponse{
				Payment:        kept.ToModel(),
				ClientSecret:   paymentIntent.ClientSecret,
				PublishableKey: *guide.StripePublicKey,
			}, nil
		}
	}

	reservationID := reservation.ID
	metadata := map[string]string{
		"reservation_id": strconv.FormatUint(uint64(reservationID), 10),
		"ramble_id":      strconv.FormatUint(uint64(ramble.ID), 10),
		"participants":   strconv.Itoa(len(reservation.Participants)),
		"payer_email":    payerInfo.Email,
		"payer_name":     payerInfo.Name,
	}

	idempotencyKey := paymentIdempotencyKey(reservationID, len(reservation.Payments)+1, amountCents, "eur", metadata)
	paymentIntent, err := s.stripeService.CreatePaymentIntent(ctx, credentials, amountCents, "eur", metadata, idempotencyKey)
	if err != nil {
		return nil, fmt.Errorf("failed to create payment intent: %w", err)
	}

	payment, err := payments.Create(&dbmodel.Payment{
		StripePaymentIntentID: paymentIntent.ID,
		Amount:                amountCents,
		Currency:              "eur",
		Status:                "pending",
		PaymentMethod:         "card",
		ReservationID:         &reservationID,
		PayerEmail:            payerInfo.Email,
		PayerName:             payerInfo.Name,
		GuideID:               guide.ID,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create payment record: %w", err)
	}
	payment.Guide = *guide

	return &model.PaymentResponse{
		Payment:        payment.ToModel(),
		ClientSecret:   paymentIntent.ClientSecret,
		PublishableKey: *guide.StripePublicKey,
	}, nil
}

// paymentIdempotencyKey is the idempotency key of the creation of a payment
// intent. It changes with every payment recorded and with the parameters sent,
// so that a retry after a failure to record the payment gives back the same
// payment intent, and other parameters (amount due, payer...) a new one:
// Stripe refuses a key reused with other parameters.
func paymentIdempotencyKey(reservationID uint, paymentNumber int, amount int64, currency string, metadata map[string]string) string {
	hash := sha256.New()
	fmt.Fprintf(hash, "amount=%d\ncurrency=%s\n", amount, currency)
	for _, key := range slices.Sorted(maps.Keys(metadata)) {
		fmt.Fprintf(hash, "metadata[%q]=%q\n", key, metadata[key])
	}
	return fmt.Sprintf("reservation-%d-payment-%d-%x", reservationID, paymentNumber, hash.Sum(nil))
}

func (s *paymentService) CancelObsoletePayments(reservation *dbmodel.Reservation) error {
	return s.paymentRepo.ForReservation(reservation.ID, s.cancelUnpayablePayments)
}

func (s *paymentService) ReconcileObsoletePayments(reservation *dbmodel.Reservation) error {
	return s.paymentRepo.ForIdleReservation(reservation.ID, s.cancelUnpayablePayments)
}

// cancelUnpayablePayments cancels every open payment of the reservation,
// locked, but the one it may still pay (see keptPayment).
func (s *paymentService) cancelUnpayablePayments(ctx context.Context, payments dbmodel.PaymentRepository, reservation *dbmodel.Reservation) error {
	guide, err := s.payableTo(reservation)
	if err != nil {
		return err
	}
	_, err = s.cancelObsoletePayments(ctx, payments, reservation, guide)
	return err
}

// payableTo returns the guide the reservation, locked, pays what it owes to,
// nil when it cannot be paid.
func (s *paymentService) payableTo(reservation *dbmodel.Reservation) (*dbmodel.Guide, error) {
	ramble := &reservation.Ramble
	if s.checkPayable(reservation) != nil || !ramble.PaymentEnabled || ramble.PaymentGuideID == nil {
		return nil, nil
	}
	guide, err := s.guideRepo.FindByID(*ramble.PaymentGuideID)
	if err != nil {
		return nil, fmt.Errorf("failed to find payment guide: %w", err)
	}
	if guide == nil || !guide.PaymentEnabled {
		return nil, nil
	}
	return guide, nil
}

// keptPayment returns the single open payment the reservation, locked, may
// still pay to guide: the first of the amount it owes to guide. It is nil when
// guide is nil, the reservation being then not payable.
func keptPayment(reservation *dbmodel.Reservation, guide *dbmodel.Guide) *dbmodel.Payment {
	if guide == nil {
		return nil
	}
	amountDue := reservation.AmountDue()
	for i := range reservation.Payments {
		open := &reservation.Payments[i]
		if open.IsOpen() && open.Amount == amountDue && open.GuideID == guide.ID {
			return open
		}
	}
	return nil
}

// cancelObsoletePayments cancels every open payment of the reservation, locked,
// but the one it may still pay to guide (see keptPayment), so that a single
// payment can be paid at a time. A payment Stripe refuses to cancel as it is
// paid is recorded paid, and one being paid is left to its webhook: collecting
// tells that one of them was found, the amount due being then other or unknown.
func (s *paymentService) cancelObsoletePayments(ctx context.Context, payments dbmodel.PaymentRepository, reservation *dbmodel.Reservation, guide *dbmodel.Guide) (collecting bool, err error) {
	kept := keptPayment(reservation, guide)

	for i := range reservation.Payments {
		open := &reservation.Payments[i]
		if !open.IsOpen() || open == kept {
			continue
		}

		guide, err := s.guideRepo.FindByID(open.GuideID)
		if err != nil {
			return false, fmt.Errorf("failed to find payment guide: %w", err)
		}
		if guide == nil {
			return false, errors.New("payment guide not found")
		}
		credentials, err := s.getGuideCredentials(guide)
		if err != nil {
			return false, err
		}
		if err := s.stripeService.CancelPaymentIntent(ctx, credentials, open.StripePaymentIntentID); err != nil {
			// Stripe refuses to cancel a payment intent cancelled already, or
			// paid, or being paid, without the webhook being received.
			paymentIntent, retrieveErr := s.stripeService.RetrievePaymentIntent(ctx, credentials, open.StripePaymentIntentID)
			if retrieveErr != nil {
				return false, fmt.Errorf("failed to cancel obsolete payment %d: %w", open.ID, err)
			}
			switch paymentIntent.Status {
			case stripego.PaymentIntentStatusCanceled:
			case stripego.PaymentIntentStatusSucceeded:
				if err := recordCollected(payments, open); err != nil {
					return false, err
				}
				collecting = true
				continue
			case stripego.PaymentIntentStatusProcessing:
				// The webhook tells whether it is paid; it stays open till then.
				if _, logged := s.loggedBeingCollected.LoadOrStore(open.ID, true); !logged {
					log.Printf("Obsolete payment %d of reservation %d is being collected on Stripe, awaiting its webhook", open.ID, reservation.ID)
				}
				collecting = true
				continue
			default:
				return false, fmt.Errorf("failed to cancel obsolete payment %d: %w", open.ID, err)
			}
		}

		open.Status = "cancelled"
		if err := payments.UpdateStatus(open.ID, open.Status); err != nil {
			return false, fmt.Errorf("failed to update payment: %w", err)
		}
	}
	return collecting, nil
}

// recordCollected records that the open payment of the reservation, locked,
// was paid on Stripe without the webhook being received, as the webhook would
// have: it never downgrades a payment collected already.
func recordCollected(payments dbmodel.PaymentRepository, open *dbmodel.Payment) error {
	if _, err := payments.UpdateByStripePaymentIntentID(open.StripePaymentIntentID, dbmodel.CollectedPaymentStatuses, collectedChanges()); err != nil {
		return fmt.Errorf("failed to update payment: %w", err)
	}
	open.Status = "succeeded"
	return nil
}

// collectedChanges are the changes recording that a payment is paid, keeping
// the date it was paid when known.
func collectedChanges() map[string]any {
	return map[string]any{
		"status":  "succeeded",
		"paid_at": gorm.Expr("COALESCE(paid_at, ?)", time.Now()),
	}
}

// checkPayable tells why the reservation, locked, cannot be paid, if it cannot.
func (s *paymentService) checkPayable(reservation *dbmodel.Reservation) error {
	switch {
	case reservation.DeletedAt.Valid || reservation.Status == dbmodel.ReservationStatusCancelled:
		return ErrReservationCancelled
	case reservation.Status == dbmodel.ReservationStatusWaitingList:
		return ErrReservationWaitingList
	case reservation.Status != dbmodel.ReservationStatusConfirmed:
		return ErrReservationNotConfirmed
	case reservation.Ramble.IsCancelled:
		return ErrRambleCancelled
	case reservation.HasMissingPrices():
		return ErrMissingPrices
	case reservation.AmountDue() <= 0:
		return ErrNothingToPay
	}
	return nil
}

func (s *paymentService) ProcessPaymentSuccess(paymentIntentID string) error {
	// A late event never brings back a refunded payment.
	updated, err := s.paymentRepo.UpdateByStripePaymentIntentID(paymentIntentID, dbmodel.CollectedPaymentStatuses, collectedChanges())
	if err != nil {
		return fmt.Errorf("failed to update payment: %w", err)
	}

	// Whether the status was recorded now or by a previous delivery of the
	// event, which may have failed to issue the voucher.
	payment, err := s.paymentRepo.FindByStripePaymentIntentID(paymentIntentID)
	if err != nil {
		return fmt.Errorf("failed to find payment: %w", err)
	}
	if payment == nil {
		return errPaymentNotFound
	}
	if updated && payment.ReservationID != nil && s.notifier != nil {
		// Told once, when the payment is recorded paid.
		s.notifier.ReservationPaid(*payment.ReservationID)
	}
	return s.giftVouchers.IssueForPayment(payment.ID)
}

func (s *paymentService) ProcessPaymentFailure(paymentIntentID string, failureReason ...string) error {
	return s.closePayment(paymentIntentID, "failed", failureReason...)
}

// closePayment records that the payment failed, or was cancelled on Stripe.
func (s *paymentService) closePayment(paymentIntentID string, status string, failureReason ...string) error {
	changes := map[string]any{"status": status}
	if len(failureReason) > 0 && failureReason[0] != "" {
		changes["failure_reason"] = failureReason[0]
	}
	return s.recordStatus(paymentIntentID, uncollectedOnly, changes)
}

// uncollectedOnly are the statuses a failure, a cancellation or a required
// action never replaces: a late event never downgrades a payment collected,
// nor reopens a payment cancelled.
var uncollectedOnly = append([]string{"cancelled"}, dbmodel.CollectedPaymentStatuses...)

// recordStatus applies the changes to the payment of the payment intent, in a
// single statement, unless its status is one of kept when it runs, so that a
// concurrent event is never overwritten.
func (s *paymentService) recordStatus(paymentIntentID string, kept []string, changes map[string]any) error {
	updated, err := s.paymentRepo.UpdateByStripePaymentIntentID(paymentIntentID, kept, changes)
	if err != nil {
		return fmt.Errorf("failed to update payment: %w", err)
	}
	if updated {
		return nil
	}

	payment, err := s.paymentRepo.FindByStripePaymentIntentID(paymentIntentID)
	if err != nil {
		return fmt.Errorf("failed to find payment: %w", err)
	}
	if payment == nil {
		return errPaymentNotFound
	}
	return nil
}

var errPaymentNotFound = errors.New("payment not found")

var errBeingCollected = errors.New("the payment is being collected, awaiting its confirmation by Stripe")

// recordRefund records that refunded cents of the payment of the payment intent
// are refunded so far, all refunds included, as Stripe knows it: refunds made
// from the Stripe dashboard count too. A late event never lowers the amount
// refunded recorded.
func (s *paymentService) recordRefund(paymentIntentID string, refunded int64) error {
	if paymentIntentID == "" {
		return errPaymentNotFound
	}
	if _, err := s.paymentRepo.RecordRefundedAmount(paymentIntentID, refunded, time.Now()); err != nil {
		return fmt.Errorf("failed to update payment: %w", err)
	}

	payment, err := s.paymentRepo.FindByStripePaymentIntentID(paymentIntentID)
	if err != nil {
		return fmt.Errorf("failed to find payment: %w", err)
	}
	if payment == nil {
		return errPaymentNotFound
	}
	// A voucher refunded, even in part, is no longer paid.
	return s.giftVouchers.CancelForPayment(payment.ID, cancelledForRefund)
}

// recordDispute records that the payment of the payment intent is disputed,
// and cancels the gift voucher it bought: a voucher is never issued for a
// payment disputed, even when its success is received after the dispute. A
// dispute on a payment of a reservation changes nothing more: the guide
// settles it on Stripe.
func (s *paymentService) recordDispute(paymentIntentID string) error {
	if paymentIntentID == "" {
		return errPaymentNotFound
	}
	if _, err := s.paymentRepo.RecordDispute(paymentIntentID, time.Now()); err != nil {
		return fmt.Errorf("failed to update payment: %w", err)
	}
	payment, err := s.paymentRepo.FindByStripePaymentIntentID(paymentIntentID)
	if err != nil {
		return fmt.Errorf("failed to find payment: %w", err)
	}
	if payment == nil {
		return errPaymentNotFound
	}
	return s.giftVouchers.CancelForPayment(payment.ID, cancelledForDispute)
}

// ignoreForeignPayment ignores the failure to find the payment of the event when
// its payment intent was not created by the application (it has neither a
// reservation nor the purchase of a gift voucher in its metadata), as another
// application on the same Stripe account may create some. A payment of the
// application not recorded yet fails, so that Stripe delivers the event again.
func ignoreForeignPayment(eventData *stripe.WebhookEventData, err error) error {
	if !errors.Is(err, errPaymentNotFound) {
		return err
	}
	for _, key := range []string{"reservation_id", GiftVoucherPurchaseMetadataKey} {
		if _, ok := eventData.Metadata[key]; ok {
			return err
		}
	}
	log.Printf("Ignoring webhook event %s on payment intent %s, not created by the application", eventData.EventType, eventData.PaymentIntentID)
	return nil
}

// RefundPayment refunds the payment, locked while each step is decided, so
// that simultaneous refunds add up and never exceed the amount paid.
//
// The refund is recorded pending, with the idempotency key that identifies it
// on Stripe, before Stripe is called, and stays pending until Stripe's answer
// is recorded. A refund of the amount pending is the pending refund retried:
// it reuses its key, so that a refund whose answer was lost is not made twice,
// even once the charge.refunded webhook recorded it. A refund of another
// amount, or of the rest (amount nil), settles the pending refund first by
// retrying it, then is made on what is left to refund.
//
// A refund Stripe refused is no longer pending, as Stripe refunded nothing: it
// does not hold back the next one. A refund whose answer is unknown stays
// pending.
func (s *paymentService) RefundPayment(paymentID uint, amount *int64, reason *string) error {
	settledOther := false
	for {
		request, err := s.requestRefund(paymentID, amount, settledOther)
		if err != nil {
			return err
		}
		if request == nothingLeftToRefund {
			return nil
		}
		err = s.settlePendingRefund(paymentID)
		if request != otherRefundPending {
			return err
		}
		// The other refund refused is not this one: this one is made on.
		if err != nil && !errors.Is(err, ErrRefundRefused) && !errors.Is(err, ErrRefundExceedsRefundable) {
			return err
		}
		settledOther = true
	}
}

// refundRequest is what requestRefund found to do.
type refundRequest int

const (
	// refundPending: the refund requested is pending, to be made.
	refundPending refundRequest = iota
	// otherRefundPending: another refund is pending, to be settled first.
	otherRefundPending
	// nothingLeftToRefund: the rest was requested, and the pending refund
	// settled refunded it all.
	nothingLeftToRefund
)

// requestRefund records the refund of amount cents, or of the rest when amount
// is nil, pending, unless a refund is pending already: the same amount is the
// pending refund retried, another one waits for it.
func (s *paymentService) requestRefund(paymentID uint, amount *int64, settledOther bool) (request refundRequest, err error) {
	err = s.paymentRepo.ForPayment(paymentID, func(ctx context.Context, payments dbmodel.PaymentRepository, payment *dbmodel.Payment) error {
		if payment == nil {
			return errors.New("payment not found")
		}
		if payment.PendingRefundAmount != nil {
			request = otherRefundPending
			if amount != nil && *amount == *payment.PendingRefundAmount {
				request = refundPending
			}
			return nil
		}

		refundable := payment.Amount - payment.RefundedAmount()
		if amount == nil && settledOther && refundable <= 0 {
			request = nothingLeftToRefund
			return nil
		}
		if payment.Status == "refunded" {
			return fmt.Errorf("%w: the payment is refunded entirely", ErrRefundExceedsRefundable)
		}
		if payment.Status != "succeeded" && payment.Status != "partially_refunded" {
			return ErrPaymentNotRefundable
		}
		requested := refundable
		if amount != nil {
			requested = *amount
		}
		if amount != nil && requested <= 0 {
			return ErrInvalidRefundAmount
		}
		if requested <= 0 || requested > refundable {
			return fmt.Errorf("%w: %d cents left to refund", ErrRefundExceedsRefundable, max(refundable, 0))
		}

		// Keyed on what is refunded before it, so that two refunds of the
		// same amount are two refunds
		key := fmt.Sprintf("payment-%d-refund-%d-after-%d", payment.ID, requested, payment.RefundedAmount())
		request = refundPending
		return payments.SetPendingRefund(payment.ID, &requested, &key)
	})
	return request, err
}

// settlePendingRefund makes the pending refund of the payment on Stripe, with
// its idempotency key, so that it is made once however often it is retried,
// and records the amount refunded as Stripe knows it, which catches up on a
// refund not recorded. The refund is no longer pending once Stripe answered,
// whether it made the refund or refused it.
func (s *paymentService) settlePendingRefund(paymentID uint) error {
	var refused error
	err := s.paymentRepo.ForPayment(paymentID, func(ctx context.Context, payments dbmodel.PaymentRepository, payment *dbmodel.Payment) error {
		if payment == nil {
			return errors.New("payment not found")
		}
		if payment.PendingRefundAmount == nil || payment.PendingRefundKey == nil {
			return nil
		}

		credentials, err := s.getGuideCredentials(&payment.Guide)
		if err != nil {
			return err
		}
		refunded, err := s.stripeService.RefundPayment(ctx, credentials, payment.StripePaymentIntentID, *payment.PendingRefundAmount, *payment.PendingRefundKey)
		var refusal *stripe.RefundRefusedError
		if errors.As(err, &refusal) {
			refused = fmt.Errorf("%w: %s", ErrRefundRefused, refusal.Message)
			if refusal.ExceedsRefundable {
				refused = fmt.Errorf("%w: %s", ErrRefundExceedsRefundable, refusal.Message)
			}
		} else if err != nil {
			// Stripe may have made the refund: it stays pending.
			return fmt.Errorf("failed to process refund: %w", err)
		} else if _, err := payments.RecordRefundedAmount(payment.StripePaymentIntentID, refunded, time.Now()); err != nil {
			return fmt.Errorf("failed to update payment record: %w", err)
		}

		if err := payments.SetPendingRefund(payment.ID, nil, nil); err != nil {
			return fmt.Errorf("failed to update payment record: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	return refused
}

func (s *paymentService) GetPaymentByID(id uint) (*model.Payment, error) {
	payment, err := s.paymentRepo.FindByID(id)
	if err != nil {
		return nil, fmt.Errorf("failed to find payment: %w", err)
	}
	if payment == nil {
		return nil, nil
	}

	paymentModel := payment.ToModel()
	return &paymentModel, nil
}

func (s *paymentService) VerifyWebhookAndProcess(payload []byte, signature string, guideID uint) error {
	// Get guide's Stripe credentials
	guide, err := s.guideRepo.FindByID(guideID)
	if err != nil {
		return fmt.Errorf("failed to get guide: %w", err)
	}

	if guide == nil {
		return fmt.Errorf("guide %d not found", guideID)
	}

	// Decrypt the webhook secret
	if guide.StripeWebhookSecret == nil || *guide.StripeWebhookSecret == "" {
		return fmt.Errorf("guide %d does not have webhook secret configured", guideID)
	}

	webhookSecret, err := s.encryptionService.Decrypt(*guide.StripeWebhookSecret)
	if err != nil {
		return fmt.Errorf("failed to decrypt webhook secret: %w", err)
	}

	// Verify webhook signature
	event, err := s.stripeService.VerifyWebhookSignature(payload, signature, webhookSecret)
	if err != nil {
		return fmt.Errorf("webhook signature verification failed: %w", err)
	}

	// Process the webhook event
	eventData, err := s.stripeService.ProcessWebhookEvent(event)
	if err != nil {
		// Log but don't fail for unsupported events
		if strings.Contains(err.Error(), "unsupported event type") {
			log.Printf("Ignoring unsupported webhook event: %s", event.Type)
			return nil
		}
		return fmt.Errorf("failed to process webhook event: %w", err)
	}

	// Update payment status based on event type
	switch eventData.EventType {
	case "payment_intent.succeeded":
		err = ignoreForeignPayment(eventData, s.ProcessPaymentSuccess(eventData.PaymentIntentID))
		if err != nil {
			log.Printf("Failed to process payment success for %s: %v", eventData.PaymentIntentID, err)
			return err
		}
		log.Printf("Successfully processed payment success for %s", eventData.PaymentIntentID)

	case "payment_intent.payment_failed":
		// Extract failure reason if available
		var failureReason string
		if eventData.PaymentIntentData != nil && eventData.PaymentIntentData.LastPaymentError != nil {
			failureReason = string(eventData.PaymentIntentData.LastPaymentError.Code)
		}
		if failureReason == "" {
			failureReason = "Payment failed"
		}

		err = ignoreForeignPayment(eventData, s.ProcessPaymentFailure(eventData.PaymentIntentID, failureReason))
		if err != nil {
			log.Printf("Failed to process payment failure for %s: %v", eventData.PaymentIntentID, err)
			return err
		}
		log.Printf("Successfully processed payment failure for %s", eventData.PaymentIntentID)

	case "payment_intent.canceled":
		err = ignoreForeignPayment(eventData, s.closePayment(eventData.PaymentIntentID, "cancelled", "Payment canceled"))
		if err != nil {
			log.Printf("Failed to process payment cancellation for %s: %v", eventData.PaymentIntentID, err)
			return err
		}
		log.Printf("Successfully processed payment cancellation for %s", eventData.PaymentIntentID)

	case "payment_intent.requires_action":
		err = ignoreForeignPayment(eventData, s.recordStatus(eventData.PaymentIntentID, uncollectedOnly, map[string]any{"status": "requires_action"}))
		if err != nil {
			log.Printf("Failed to update payment status to requires_action for %s: %v", eventData.PaymentIntentID, err)
			return err
		}
		log.Printf("Updated payment status to requires_action for %s", eventData.PaymentIntentID)

	case "charge.refunded":
		err = ignoreForeignPayment(eventData, s.recordRefund(eventData.PaymentIntentID, eventData.AmountRefunded))
		if err != nil {
			log.Printf("Failed to record the refund of %s: %v", eventData.PaymentIntentID, err)
			return err
		}
		log.Printf("Recorded %d cents refunded on %s", eventData.AmountRefunded, eventData.PaymentIntentID)

	case "charge.dispute.created":
		// A dispute carries no metadata: a payment unknown is ignored.
		err = ignoreForeignPayment(eventData, s.recordDispute(eventData.PaymentIntentID))
		if err != nil {
			log.Printf("Failed to record the dispute of %s: %v", eventData.PaymentIntentID, err)
			return err
		}
		log.Printf("Recorded the dispute of %s", eventData.PaymentIntentID)

	default:
		log.Printf("Unhandled webhook event type: %s", eventData.EventType)
	}

	return nil
}

func (s *paymentService) getPaymentGuide(ramble *dbmodel.Ramble) (*dbmodel.Guide, error) {
	if ramble.PaymentGuideID == nil {
		return nil, errors.New("no payment guide configured for this ramble")
	}

	guide, err := s.guideRepo.FindByID(*ramble.PaymentGuideID)
	if err != nil {
		return nil, fmt.Errorf("failed to find payment guide: %w", err)
	}
	if guide == nil {
		return nil, errors.New("payment guide not found")
	}

	if !guide.PaymentEnabled {
		return nil, errors.New("payment is not enabled for the guide")
	}

	return guide, nil
}

func (s *paymentService) getGuideCredentials(guide *dbmodel.Guide) (stripe.GuideStripeCredentials, error) {
	return GuideCredentials(s.encryptionService, guide)
}

// GuideCredentials returns the Stripe credentials of the guide, decrypted.
func GuideCredentials(encryptionService security.EncryptionService, guide *dbmodel.Guide) (stripe.GuideStripeCredentials, error) {
	if guide.StripeSecretKey == nil || guide.StripePublicKey == nil {
		return stripe.GuideStripeCredentials{}, errors.New("guide stripe credentials not configured")
	}

	// Decrypt secret key
	secretKey, err := encryptionService.Decrypt(*guide.StripeSecretKey)
	if err != nil {
		return stripe.GuideStripeCredentials{}, fmt.Errorf("failed to decrypt secret key: %w", err)
	}

	credentials := stripe.GuideStripeCredentials{
		SecretKey: secretKey,
		PublicKey: *guide.StripePublicKey,
	}

	if guide.StripeAccountID != nil {
		credentials.AccountID = *guide.StripeAccountID
	}

	if guide.StripeWebhookSecret != nil {
		webhookSecret, err := encryptionService.Decrypt(*guide.StripeWebhookSecret)
		if err != nil {
			return stripe.GuideStripeCredentials{}, fmt.Errorf("failed to decrypt webhook secret: %w", err)
		}
		credentials.WebhookSecret = webhookSecret
	}

	return credentials, nil
}
