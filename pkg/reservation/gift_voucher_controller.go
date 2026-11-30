package reservation

import (
	stderrors "errors"
	"fmt"
	"net/http"

	"feldrise.com/balade/pkg/errors"
	"feldrise.com/balade/pkg/giftvouchers"
	"feldrise.com/balade/pkg/model"
	"feldrise.com/balade/pkg/payments"
	"feldrise.com/balade/pkg/ratelimit"
	"github.com/go-chi/render"
)

// UseGiftVoucher pays the reservation with a gift voucher
// @Summary Pay a reservation with a gift voucher
// @Description For the booker of a confirmed reservation of a ramble with online payment: takes from the gift voucher of the code (whatever its case, spaces and dashes), whoever bought it, the least of its balance and the amount due. The use is final. The open payments by card are cancelled; payment holds the payment by card of the rest, null when the vouchers paid it all.
// @Tags reservations
// @Accept json
// @Produce json
// @Param id path int true "Reservation ID"
// @Param payload body model.GiftVoucherUsePayload true "Code"
// @Success 200 {object} model.ReservationPaidByGiftVoucher
// @Failure 400 {object} errors.ErrResponse
// @Failure 401 {object} errors.ErrResponse
// @Failure 403 {object} errors.ErrResponse
// @Failure 404 {object} errors.ErrResponse "reason: gift_voucher_unknown"
// @Failure 409 {object} errors.ErrResponse "reason: gift_voucher_expired, gift_voucher_exhausted, gift_voucher_cancelled, online_payment_disabled, reservation_not_confirmed, reservation_waiting_list, reservation_cancelled, ramble_cancelled, missing_prices, nothing_to_pay or payment_being_collected"
// @Failure 429 {object} errors.ErrResponse "reason: too_many_attempts (too many unknown codes tried lately from the address or for the reservation)"
// @Router /reservations/{id}/gift-vouchers [post]
func (config *Config) UseGiftVoucher(w http.ResponseWriter, r *http.Request) {
	reservation, ok := config.bookerReservation(w, r)
	if !ok {
		return
	}
	code, attempts, ok := config.giftVoucherCode(w, r, reservation.ID)
	if !ok {
		return
	}

	use, err := config.PaymentService.UseGiftVoucher(reservation.ID, code)
	if err != nil {
		config.renderGiftVoucherRefusal(w, r, err, attempts)
		return
	}

	result, ok := config.withPayment(w, r, reservation.ID)
	if !ok {
		return
	}
	render.JSON(w, r, &model.ReservationPaidByGiftVoucher{ReservationWithPayment: result, GiftVoucherUse: useModel(use)})
}

// PreviewGiftVoucher tells what a gift voucher would pay of the reservation
// @Summary Preview the payment of a reservation with a gift voucher
// @Description What the gift voucher of the code would pay of the reservation, and what would be left on it and to pay by card, without taking anything from it. Refused as the use is.
// @Tags reservations
// @Accept json
// @Produce json
// @Param id path int true "Reservation ID"
// @Param payload body model.GiftVoucherUsePayload true "Code"
// @Success 200 {object} model.GiftVoucherUse
// @Failure 400 {object} errors.ErrResponse
// @Failure 401 {object} errors.ErrResponse
// @Failure 403 {object} errors.ErrResponse
// @Failure 404 {object} errors.ErrResponse "reason: gift_voucher_unknown"
// @Failure 409 {object} errors.ErrResponse "reason: as for the use"
// @Failure 429 {object} errors.ErrResponse "reason: too_many_attempts"
// @Router /reservations/{id}/gift-vouchers/preview [post]
func (config *Config) PreviewGiftVoucher(w http.ResponseWriter, r *http.Request) {
	reservation, ok := config.bookerReservation(w, r)
	if !ok {
		return
	}
	code, attempts, ok := config.giftVoucherCode(w, r, reservation.ID)
	if !ok {
		return
	}

	voucher, err := config.GiftVoucherRepository.FindByCode(code)
	if err != nil {
		render.Render(w, r, errors.ErrServerError(err))
		return
	}
	use, err := config.PaymentService.PreviewGiftVoucher(reservation, voucher)
	if err != nil {
		config.renderGiftVoucherRefusal(w, r, err, attempts)
		return
	}
	render.JSON(w, r, useModel(use))
}

// giftVoucherCode returns the code of the request, normalized, and the keys
// its unknown codes are counted by: the address of the client and the
// reservation. It renders the error when the code is missing or too many
// unknown codes were tried lately.
func (config *Config) giftVoucherCode(w http.ResponseWriter, r *http.Request, reservationID uint) (string, []string, bool) {
	var payload model.GiftVoucherUsePayload
	if err := render.Bind(r, &payload); err != nil {
		render.Render(w, r, errors.ErrInvalidRequest(err))
		return "", nil, false
	}

	attempts := []string{"ip:" + ratelimit.ClientIP(r), fmt.Sprintf("reservation:%d", reservationID)}
	for _, key := range attempts {
		if config.GiftVoucherAttempts.Blocked(key) {
			render.Render(w, r, errors.ErrBusiness(http.StatusTooManyRequests, "too_many_attempts", "too many unknown codes were tried lately, try again later"))
			return "", nil, false
		}
	}
	return giftvouchers.NormalizeCode(payload.Code), attempts, true
}

// renderGiftVoucherRefusal renders why the gift voucher cannot pay the
// reservation, and counts an unknown code against the attempts.
func (config *Config) renderGiftVoucherRefusal(w http.ResponseWriter, r *http.Request, err error, attempts []string) {
	if stderrors.Is(err, payments.ErrGiftVoucherUnknown) {
		for _, key := range attempts {
			config.GiftVoucherAttempts.RecordFailure(key)
		}
		render.Render(w, r, errors.ErrBusiness(http.StatusNotFound, "gift_voucher_unknown", err.Error()))
		return
	}
	for _, refusal := range []struct {
		err    error
		reason string
	}{
		{payments.ErrGiftVoucherExpired, "gift_voucher_expired"},
		{payments.ErrGiftVoucherExhausted, "gift_voucher_exhausted"},
		{payments.ErrGiftVoucherCancelled, "gift_voucher_cancelled"},
		{payments.ErrOnlinePaymentDisabled, "online_payment_disabled"},
		{payments.ErrNothingToPay, "nothing_to_pay"},
		{payments.ErrPaymentBeingCollected, "payment_being_collected"},
	} {
		if stderrors.Is(err, refusal.err) {
			render.Render(w, r, errors.ErrBusiness(http.StatusConflict, refusal.reason, err.Error()))
			return
		}
	}
	if notPayable := notPayableError(err); notPayable != nil {
		render.Render(w, r, renderError(notPayable))
		return
	}
	render.Render(w, r, errors.ErrServerError(err))
}

// RecreditGiftVoucherUse gives back a use of a gift voucher to the voucher
// @Summary Recredit a use of a gift voucher
// @Description For the guide of the ramble, or an admin allowed to manage payments: gives back to the gift voucher all or part of the net amount of its use on the reservation. The voucher must be neither expired nor cancelled, and its expiry is unchanged. The reservation owes as much again. Nothing is ever recredited automatically.
// @Tags reservations
// @Accept json
// @Produce json
// @Param id path int true "Reservation ID"
// @Param useId path int true "Use ID"
// @Param payload body model.GiftVoucherRecreditPayload true "Amount"
// @Success 200 {object} model.Reservation
// @Failure 400 {object} errors.ErrResponse
// @Failure 401 {object} errors.ErrResponse
// @Failure 403 {object} errors.ErrResponse
// @Failure 404 {object} errors.ErrResponse "the reservation has no such use"
// @Failure 409 {object} errors.ErrResponse "reason: recredit_exceeds_net_amount, gift_voucher_expired or gift_voucher_cancelled"
// @Failure 500 {object} errors.ErrResponse
// @Router /reservations/{id}/gift-voucher-uses/{useId}/recredit [post]
func (config *Config) RecreditGiftVoucherUse(w http.ResponseWriter, r *http.Request) {
	user, reservation, ok := config.requestReservation(w, r)
	if !ok {
		return
	}
	allowed := user.HasPermission("manage:payments")
	if !allowed {
		owns, err := config.GuideRepository.UserOwnsRamble(user.ID, reservation.RambleID)
		if err != nil {
			render.Render(w, r, errors.ErrServerError(err))
			return
		}
		allowed = owns
	}
	if !allowed {
		render.Render(w, r, errors.ErrForbidden("only the guide of the ramble recredits a gift voucher"))
		return
	}
	useID, ok := parseID(w, r, "useId")
	if !ok {
		return
	}
	var payload model.GiftVoucherRecreditPayload
	if err := render.Bind(r, &payload); err != nil {
		render.Render(w, r, errors.ErrInvalidRequest(err))
		return
	}

	err := config.PaymentService.RecreditGiftVoucherUse(reservation.ID, useID, payload.Amount)
	switch {
	case stderrors.Is(err, payments.ErrGiftVoucherUseNotFound):
		render.Render(w, r, errors.ErrNotFound())
		return
	case stderrors.Is(err, payments.ErrRecreditExceedsNetAmount):
		render.Render(w, r, errors.ErrBusiness(http.StatusConflict, "recredit_exceeds_net_amount", err.Error()))
		return
	case stderrors.Is(err, payments.ErrGiftVoucherExpired):
		render.Render(w, r, errors.ErrBusiness(http.StatusConflict, "gift_voucher_expired", err.Error()))
		return
	case stderrors.Is(err, payments.ErrGiftVoucherCancelled):
		render.Render(w, r, errors.ErrBusiness(http.StatusConflict, "gift_voucher_cancelled", err.Error()))
		return
	case err != nil:
		render.Render(w, r, errors.ErrServerError(err))
		return
	}

	updated, err := config.ReservationRepository.FindByID(reservation.ID)
	if err != nil {
		render.Render(w, r, errors.ErrServerError(err))
		return
	}
	// The open payments, of an amount no longer due, are cancelled; the
	// booker pays the new amount due from the reservation.
	config.cancelObsoletePayments(updated)
	render.JSON(w, r, updated.ToModel())
}

func useModel(use *payments.GiftVoucherUse) model.GiftVoucherUse {
	return model.GiftVoucherUse{
		Code:           giftvouchers.DisplayCode(use.Code),
		Amount:         use.Amount,
		VoucherBalance: use.VoucherBalance,
		AmountDue:      use.AmountDue,
	}
}
