package payments

import (
	"context"
	"errors"
	"fmt"
	"log"

	"feldrise.com/balade/database/dbmodel"
)

// Errors telling why a gift voucher cannot pay the reservation. Nothing was
// taken from the voucher.
var (
	ErrGiftVoucherUnknown    = errors.New("no gift voucher has this code")
	ErrGiftVoucherExpired    = errors.New("the gift voucher is expired")
	ErrGiftVoucherExhausted  = errors.New("the gift voucher has no balance left")
	ErrGiftVoucherCancelled  = errors.New("the gift voucher is cancelled")
	ErrOnlinePaymentDisabled = errors.New("gift vouchers pay only the rambles with online payment")
	// ErrPaymentBeingCollected tells that a payment by card of the reservation
	// is being paid: the amount due is known once Stripe tells whether it is.
	ErrPaymentBeingCollected = errBeingCollected
)

// GiftVoucherUse is what a gift voucher pays, or would pay, of a reservation.
type GiftVoucherUse struct {
	// Code of the voucher, normalized.
	Code string
	// Amount in cents taken from the voucher.
	Amount int64
	// VoucherBalance is the balance in cents left on the voucher after the use.
	VoucherBalance int64
	// AmountDue is the amount in cents the reservation still owes after the use.
	AmountDue int64
}

// ReservationPaidNotifier tells the booker that the reservation is paid.
type ReservationPaidNotifier interface {
	// ReservationPaid tells the booker that the reservation is paid, if it
	// has nothing left to pay. A failure is only logged.
	ReservationPaid(reservationID uint)
}

// PreviewGiftVoucher tells what the voucher would pay of the reservation, as
// they are, without taking anything from it: the least of its balance and
// the amount due. voucher is nil when no voucher has the code typed.
func (s *paymentService) PreviewGiftVoucher(reservation *dbmodel.Reservation, voucher *dbmodel.GiftVoucher) (*GiftVoucherUse, error) {
	if _, err := s.giftVoucherPayee(reservation); err != nil {
		return nil, err
	}
	if err := s.checkUsable(voucher); err != nil {
		return nil, err
	}
	return giftVoucherUse(reservation, voucher), nil
}

// giftVoucherUse is what the voucher, usable, pays of the reservation, payable.
func giftVoucherUse(reservation *dbmodel.Reservation, voucher *dbmodel.GiftVoucher) *GiftVoucherUse {
	amountDue := reservation.AmountDue()
	amount := min(voucher.Balance, amountDue)
	return &GiftVoucherUse{
		Code:           voucher.Code,
		Amount:         amount,
		VoucherBalance: voucher.Balance - amount,
		AmountDue:      amountDue - amount,
	}
}

// UseGiftVoucher takes from the voucher of the code, normalized, the least of
// its balance and the amount due by the reservation, with the reservation then
// the voucher locked, so that two uses of a voucher never take more than its
// balance.
//
// As the amount due changes, every open payment of the reservation is
// cancelled on Stripe first, so that none can be paid on top of the voucher.
// The use is recorded only once they are: when Stripe cannot cancel one, the
// use is refused (one being paid) or fails, and the voucher is left untouched.
// Once recorded, the use is final, whatever happens to the payment of the
// rest. The rest is paid by card, with a new payment.
func (s *paymentService) UseGiftVoucher(reservationID uint, code string) (*GiftVoucherUse, error) {
	var used *GiftVoucherUse
	var refusal error
	err := s.paymentRepo.ForReservation(reservationID, func(ctx context.Context, payments dbmodel.PaymentRepository, reservation *dbmodel.Reservation) error {
		var err error
		used, err = s.useGiftVoucher(ctx, payments, reservation, code)
		if isRefusal(err) || isGiftVoucherRefusal(err) {
			// The payments cancelled on the way stay cancelled.
			refusal = err
			return nil
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if refusal != nil {
		return nil, refusal
	}
	if used.AmountDue == 0 && s.notifier != nil {
		s.notifier.ReservationPaid(reservationID)
	}
	return used, nil
}

func isGiftVoucherRefusal(err error) bool {
	for _, refusal := range []error{
		ErrGiftVoucherUnknown, ErrGiftVoucherExpired, ErrGiftVoucherExhausted, ErrGiftVoucherCancelled, ErrOnlinePaymentDisabled,
	} {
		if errors.Is(err, refusal) {
			return true
		}
	}
	return false
}

// useGiftVoucher takes from the voucher of the code what it pays of the
// reservation, locked.
func (s *paymentService) useGiftVoucher(ctx context.Context, payments dbmodel.PaymentRepository, reservation *dbmodel.Reservation, code string) (*GiftVoucherUse, error) {
	guide, err := s.giftVoucherPayee(reservation)
	if err != nil {
		return nil, err
	}
	voucher, err := payments.LockGiftVoucher(code)
	if err != nil {
		return nil, fmt.Errorf("failed to lock the gift voucher: %w", err)
	}
	if err := s.checkUsable(voucher); err != nil {
		return nil, err
	}

	// Every open payment is of an amount that will no longer be due.
	if _, err := s.cancelObsoletePayments(ctx, payments, reservation, nil); err != nil {
		return nil, err
	}
	for i := range reservation.Payments {
		if reservation.Payments[i].IsOpen() {
			return nil, errBeingCollected
		}
	}
	// A payment found paid without its webhook lowered the amount due.
	if reservation.AmountDue() <= 0 {
		return nil, ErrNothingToPay
	}

	use := giftVoucherUse(reservation, voucher)
	err = payments.RecordGiftVoucherUse(&dbmodel.GiftVoucherUse{
		GiftVoucherID: voucher.ID,
		ReservationID: reservation.ID,
		GuideID:       guide.ID,
		Amount:        use.Amount,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to record the use of the gift voucher: %w", err)
	}
	log.Printf("Gift voucher %d paid %d cents of reservation %d", voucher.ID, use.Amount, reservation.ID)
	return use, nil
}

// giftVoucherPayee returns the guide a gift voucher pays the reservation to,
// or tells why the reservation cannot be paid by a gift voucher.
func (s *paymentService) giftVoucherPayee(reservation *dbmodel.Reservation) (*dbmodel.Guide, error) {
	if err := s.checkPayable(reservation); err != nil {
		return nil, err
	}
	guide, err := s.payableTo(reservation)
	if err != nil {
		return nil, err
	}
	if guide == nil {
		return nil, ErrOnlinePaymentDisabled
	}
	return guide, nil
}

// checkUsable tells why the voucher, nil when unknown, cannot pay now.
func (s *paymentService) checkUsable(voucher *dbmodel.GiftVoucher) error {
	if voucher == nil {
		return ErrGiftVoucherUnknown
	}
	switch voucher.StatusAt(s.clock.Now()) {
	case dbmodel.GiftVoucherStatusCancelled:
		return ErrGiftVoucherCancelled
	case dbmodel.GiftVoucherStatusExpired:
		return ErrGiftVoucherExpired
	case dbmodel.GiftVoucherStatusExhausted:
		return ErrGiftVoucherExhausted
	}
	return nil
}

// Errors telling why a use of a gift voucher cannot be recredited. Nothing was
// recredited.
var (
	ErrGiftVoucherUseNotFound   = errors.New("the reservation has no such use of a gift voucher")
	ErrRecreditExceedsNetAmount = dbmodel.ErrRecreditExceedsNetAmount
)

// RecreditGiftVoucherUse gives back amount cents of the use of a gift voucher
// on the reservation to the balance of the voucher, within the net amount of
// the use, with the reservation then the voucher locked. The voucher must be
// neither expired nor cancelled, and its expiry is unchanged. The reservation
// owes as much again.
func (s *paymentService) RecreditGiftVoucherUse(reservationID uint, useID uint, amount int64) error {
	var refusal error
	err := s.paymentRepo.ForReservation(reservationID, func(ctx context.Context, payments dbmodel.PaymentRepository, reservation *dbmodel.Reservation) error {
		refusal = s.recreditGiftVoucherUse(payments, reservation, useID, amount)
		if errors.Is(refusal, ErrGiftVoucherUseNotFound) || errors.Is(refusal, ErrRecreditExceedsNetAmount) ||
			errors.Is(refusal, ErrGiftVoucherExpired) || errors.Is(refusal, ErrGiftVoucherCancelled) {
			return nil
		}
		return refusal
	})
	if err != nil {
		return err
	}
	return refusal
}

func (s *paymentService) recreditGiftVoucherUse(payments dbmodel.PaymentRepository, reservation *dbmodel.Reservation, useID uint, amount int64) error {
	var use *dbmodel.GiftVoucherUse
	for i := range reservation.GiftVoucherUses {
		if reservation.GiftVoucherUses[i].ID == useID {
			use = &reservation.GiftVoucherUses[i]
		}
	}
	if use == nil {
		return ErrGiftVoucherUseNotFound
	}
	if amount > use.NetAmount() {
		return ErrRecreditExceedsNetAmount
	}

	voucher, err := payments.LockGiftVoucherByID(use.GiftVoucherID)
	if err != nil {
		return fmt.Errorf("failed to lock the gift voucher: %w", err)
	}
	if voucher == nil {
		return ErrGiftVoucherUseNotFound
	}
	// An exhausted voucher is recredited: only an expired or cancelled one
	// would keep a balance nobody can use.
	switch voucher.StatusAt(s.clock.Now()) {
	case dbmodel.GiftVoucherStatusCancelled:
		return ErrGiftVoucherCancelled
	case dbmodel.GiftVoucherStatusExpired:
		return ErrGiftVoucherExpired
	}

	if err := payments.RecreditGiftVoucherUse(use, amount); err != nil {
		if errors.Is(err, dbmodel.ErrRecreditExceedsNetAmount) {
			return err
		}
		return fmt.Errorf("failed to recredit the use of the gift voucher: %w", err)
	}
	log.Printf("Use %d of gift voucher %d recredited of %d cents on reservation %d", use.ID, voucher.ID, amount, reservation.ID)
	return nil
}
