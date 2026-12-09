package giftvoucher

import (
	"context"
	stderrors "errors"
	"net/http"
	"time"

	"feldrise.com/balade/pkg/errors"
	"feldrise.com/balade/pkg/giftvouchers"
	"feldrise.com/balade/pkg/model"
	"feldrise.com/balade/pkg/ratelimit"
	"github.com/go-chi/render"
)

// GetAvailability tells whether gift vouchers can be bought
// @Summary Tell whether gift vouchers can be bought
// @Description Gift vouchers can be bought once a collector with online payment is designated (public)
// @Tags gift-vouchers
// @Produce json
// @Success 200 {object} model.GiftVoucherAvailability
// @Failure 500 {object} errors.ErrResponse
// @Router /gift-vouchers/availability [get]
func (config *Config) GetAvailability(w http.ResponseWriter, r *http.Request) {
	available, err := config.GiftVoucherService.Available()
	if err != nil {
		render.Render(w, r, errors.ErrServerError(err))
		return
	}
	render.JSON(w, r, model.GiftVoucherAvailability{Available: available})
}

// Purchase prepares the payment of a gift voucher
// @Summary Buy a gift voucher
// @Description Prepares the card payment of a gift voucher on the Stripe of the collector, without account. The voucher is issued, and emailed to the buyer with its code and a printable PDF, once the payment succeeds; the buyer is then subscribed to the newsletter if asked (public)
// @Tags gift-vouchers
// @Accept json
// @Produce json
// @Param payload body model.GiftVoucherPurchasePayload true "Purchase"
// @Success 201 {object} model.PaymentResponse
// @Failure 400 {object} errors.ErrResponse "reason: invalid_gift_voucher_amount (not a whole number of euros from 10 € to 300 €)"
// @Failure 409 {object} errors.ErrResponse "reason: gift_vouchers_unavailable (no collector with online payment)"
// @Failure 429 {object} errors.ErrResponse "reason: too_many_attempts (too many purchases started from the address lately)"
// @Failure 500 {object} errors.ErrResponse
// @Router /gift-vouchers/purchases [post]
func (config *Config) Purchase(w http.ResponseWriter, r *http.Request) {
	var payload model.GiftVoucherPurchasePayload
	if err := render.Bind(r, &payload); err != nil {
		render.Render(w, r, errors.ErrInvalidRequest(err))
		return
	}

	purchases := "ip:" + ratelimit.ClientIP(r)
	if config.GiftVoucherPurchases.Blocked(purchases) {
		render.Render(w, r, errors.ErrBusiness(http.StatusTooManyRequests, "too_many_attempts", "too many purchases were started lately, try again later"))
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	response, err := config.GiftVoucherService.Purchase(ctx, giftvouchers.Purchase{
		BuyerName:       payload.BuyerName,
		BuyerEmail:      payload.BuyerEmail,
		Amount:          payload.Amount,
		BeneficiaryName: payload.BeneficiaryName,
		Message:         payload.Message,
		Newsletter:      payload.Newsletter,
	})
	switch {
	case stderrors.Is(err, giftvouchers.ErrInvalidAmount):
		render.Render(w, r, errors.ErrBusiness(http.StatusBadRequest, "invalid_gift_voucher_amount", err.Error()))
		return
	case stderrors.Is(err, giftvouchers.ErrUnavailable):
		render.Render(w, r, errors.ErrBusiness(http.StatusConflict, "gift_vouchers_unavailable", err.Error()))
		return
	case err != nil:
		render.Render(w, r, errors.ErrServerError(err))
		return
	}

	// Every purchase started counts, whether paid or not: each is a Stripe payment.
	config.GiftVoucherPurchases.RecordFailure(purchases)
	render.Status(r, http.StatusCreated)
	render.JSON(w, r, response)
}
